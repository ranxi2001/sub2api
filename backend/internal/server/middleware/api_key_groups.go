package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func isMultiGroupBillingInfoRequest(c *gin.Context, key *service.APIKey) bool {
	return (c.Request.URL.Path == "/v1/sub2api/billing" || isKeyGroupHealthRequest(c)) && len(key.ConfiguredGroupIDs()) > 1
}

func isKeyGroupHealthRequest(c *gin.Context) bool {
	return c.Request.Method == http.MethodGet && c.FullPath() == "/v1/sub2api/group-health"
}

const gatewayUsageRecordsPath = "/v1/usage/records"

// IsGatewayUsagePath identifies the two read-only accounting endpoints.
func IsGatewayUsagePath(path string) bool {
	return path == "/v1/usage" || path == gatewayUsageRecordsPath
}

const modelListingGroupsKey = "api_key.model_listing_groups"
const modelListingRefreshKey = "api_key.model_listing_refresh"
const groupClientPolicySettingsKey = "api_key.group_client_policy_settings"

type modelListingRefresh func(context.Context) ([]*service.APIKey, error)

// ModelListingClientPolicy supplies configured Codex policy during candidate
// selection for the model directory and all standalone tool/file requests.
// Supplying settings does not read an upload body before admission.
func ModelListingClientPolicy(settings *service.SettingService, auth APIKeyAuthMiddleware) APIKeyAuthMiddleware {
	return APIKeyAuthMiddleware(func(c *gin.Context) {
		listing := c.Request.Method == http.MethodGet &&
			(c.Request.URL.Path == "/v1/models" || c.Request.URL.Path == "/models") &&
			!c.Request.URL.Query().Has("model") && c.Query("client_version") == ""
		if settings != nil && (listing || service.IsDeepseekToolsRoute(c.FullPath())) {
			c.Set(groupClientPolicySettingsKey, settings)
		}
		auth(c)
	})
}

func isDeepseekJSONToolRequest(c *gin.Context) bool {
	return c.Request.Method == http.MethodPost && (c.FullPath() == "/v1/tools/search" || c.FullPath() == "/v1/tools/fetch" || c.FullPath() == "/v1/tools/tts")
}

// Only the ordinary collection uses a union. Explicit model selection, model
// retrieval and Codex manifests retain their existing request-group semantics.
func isMultiGroupModelListing(c *gin.Context, key *service.APIKey) bool {
	return key != nil && len(key.ConfiguredGroupIDs()) > 1 && c.Request.Method == http.MethodGet &&
		(c.Request.URL.Path == "/v1/models" || c.Request.URL.Path == "/models") &&
		!c.Request.URL.Query().Has("model") && c.Query("client_version") == ""
}

func GetModelListingGroups(c *gin.Context) ([]*service.APIKey, bool) {
	value, ok := c.Get(modelListingGroupsKey)
	groups, valid := value.([]*service.APIKey)
	return groups, ok && valid
}

// RefreshModelListingGroups runs synchronously after a queued directory request
// acquires its key slot. Queue revalidation pins one billing group; discovery
// must also recheck every other bound group's current permissions.
func RefreshModelListingGroups(c *gin.Context) ([]*service.APIKey, error) {
	value, _ := c.Get(modelListingRefreshKey)
	refresh, ok := value.(modelListingRefresh)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("MODEL_LISTING_UNAVAILABLE", "Model listing authorization is unavailable")
	}
	return refresh(c.Request.Context())
}

func selectAPIKeyRequestGroup(c *gin.Context, keys *service.APIKeyService, subscriptions *service.SubscriptionService, cfg *config.Config, key *service.APIKey, google bool) (*service.APIKey, error) {
	var err error
	key, err = applySecurityPenalty(c, keys, key)
	if err != nil {
		if google {
			abortWithGoogleError(c, infraerrors.Code(err), infraerrors.Message(err))
		} else {
			AbortWithError(c, infraerrors.Code(err), infraerrors.Reason(err), infraerrors.Message(err))
		}
		return nil, err
	}
	if key == nil || c.IsAborted() {
		return nil, nil
	}
	if target, ok := c.Request.Context().Value(webChatGroupKey{}).(webChatGroup); ok {
		return pinWebChatGroup(c, keys, key, target)
	}
	if groupID, self := service.PelicanSelfTarget(c.Request.Context(), key); self {
		if _, penalized := c.Get("security_penalty.original_group_id"); !penalized && groupID > 0 {
			pinned, pinErr := keys.PinAPIKeyGroup(c.Request.Context(), key, groupID)
			if pinErr == nil {
				return pinned, nil
			}
		}
		AbortWithError(c, http.StatusForbidden, "PELICAN_SELF_ACCESS", "Self-test group unavailable")
		return nil, service.ErrGroupNotAllowed
	}
	if target, ok := c.Get("security_penalty.original_group_id"); ok && target != nil {
		return key, nil
	}
	// This capability comes only from the owner-authenticated panel's stored
	// task, never from an HTTP header. Keep async lookups on their original
	// authorized group instead of selecting a new cheapest group without a model.
	if v, ok := c.Request.Context().Value(prepaidVideoRead{}).(*service.VideoPrecharge); ok && v.Task.GroupID != nil && v.Task.APIKeyID == key.ID && v.Task.UserID == key.UserID {
		pinned, pinErr := keys.PinAPIKeyGroup(c.Request.Context(), key, *v.Task.GroupID)
		if pinErr != nil {
			AbortWithError(c, 403, "VIDEO_TASK_GROUP_UNAVAILABLE", "Video task group is unavailable")
			return nil, pinErr
		}
		return pinned, nil
	}
	if groupID, _, ok := service.VideoTaskOwnerRoute(c.Request.Context(), key); ok && groupID != nil {
		pinned, pinErr := keys.PinAPIKeyGroup(c.Request.Context(), key, *groupID)
		if pinErr != nil {
			AbortWithError(c, http.StatusForbidden, "VIDEO_TASK_GROUP_UNAVAILABLE", "Video task group is unavailable")
			return nil, pinErr
		}
		return pinned, nil
	}
	if len(key.ConfiguredGroupIDs()) < 2 || isMultiGroupBillingInfoRequest(c, key) || IsGatewayUsagePath(c.Request.URL.Path) || isAsyncImageTaskRead(c.Request.Method, c.Request.URL.Path) {
		return key, nil
	}
	// Reserved IDs belong to the local store, even after the bridge is
	// disabled. The handler checks the authenticated user and key before
	// deletion. Never probe a provider for a staged ID.
	if (c.FullPath() == "/v1/files/:file_id" || c.FullPath() == "/v1/files/:file_id/content") && strings.HasPrefix(c.Param("file_id"), "file-cvx-") {
		return key, nil
	}
	toolsRoute := service.IsDeepseekToolsRoute(c.FullPath())
	var models []string
	var body []byte
	if model := groupModelAllowlistModelFromParams(c); model != "" {
		models = []string{model}
	}
	if !toolsRoute && (c.Request.Method == http.MethodPost || c.Request.Method == http.MethodPut || c.Request.Method == http.MethodPatch) {
		var ok bool
		body, ok = readAdmissionRequestBody(c)
		if !ok {
			return nil, nil
		}
		if len(models) == 0 {
			models = requestmodel.FromBodyCandidates(c.FullPath(), c.GetHeader("Content-Type"), body)
		}
	}
	if !toolsRoute && len(models) == 0 && c.Query("model") != "" {
		models = []string{c.Query("model")}
	}
	if !toolsRoute && service.IsAPIKeyModelPolicyPath(c.Request.URL.Path) {
		models = service.APIKeyModelCandidates(key, models)
	}
	// Keep multipart uploads unread. Only explicit staging and subsequent
	// Responses references require a video-capable account.
	videoBridge := IsExplicitVideoUpload(c) || (c.Request.Method == http.MethodPost &&
		strings.HasSuffix(strings.TrimRight(c.Request.URL.Path, "/"), "/responses") && openaivideo.HasBridgeFileReference(body))
	kind := "token"
	if toolsRoute {
		kind = service.DeepseekToolsGroupKind
		models = nil
	}
	path := c.Request.URL.Path
	customAPI := service.IsCustomAPIPath(path)
	if !customAPI && strings.Contains(path, "/images/") {
		kind = "image"
	}
	if !customAPI && strings.Contains(path, "/videos") {
		kind = "video"
	}
	checkBilling := cfg.RunMode != config.RunModeSimple && c.Request.Method != http.MethodGet && !strings.HasSuffix(path, "/count_tokens")
	penaltyConfig, penaltyErr := keys.SecurityPenaltyConfig(c.Request.Context())
	if penaltyErr != nil {
		return nil, infraerrors.ServiceUnavailable("security_penalty_unavailable", "请求权限检查暂时不可用")
	}
	canRecoverBalance := false
	var needsRecovery bool
	if checkBilling && key.User != nil {
		balance, readErr := keys.GroupSelectionBalance(c.Request.Context(), key)
		if readErr != nil {
			return nil, infraerrors.ServiceUnavailable("BILLING_SERVICE_ERROR", "Balance unavailable")
		}
		needsRecovery = groupBalanceNeedsRecovery(balance, cfg)
	}
	if needsRecovery {
		canRecoverBalance, err = keys.CanRecoverAutoCreditAdmission(c.Request.Context(), key)
		if err != nil {
			return nil, infraerrors.ServiceUnavailable("AUTO_CREDIT_UNAVAILABLE", "Credit authorization unavailable")
		}
	}
	balanceDenied := false
	readToolPolicyBody := isDeepseekJSONToolRequest(c)
	failover := service.APIKeyGroupFailoverFromContext(c.Request.Context())
	if failover != nil {
		_, oauth := c.Get("oauth.principal")
		eligible := !google && !oauth && !cfg.UsesSharedSimpleModePool() && !penaltyConfig.Applies(key.UserID) && keys.APIKeyGroupFailoverEnabled(c.Request.Context())
		// Strict-session groups own their pre-dispatch claim. Keep the entire
		// key on the original routing path rather than replacing/escaping that
		// ownership contract with success-only, movable affinity.
		for _, strictGroup := range cfg.Gateway.OpenAIScheduler.StrictSessionAffinityGroupIDs {
			for _, groupID := range key.ConfiguredGroupIDs() {
				if strictGroup == groupID {
					eligible = false
				}
			}
		}
		if !failover.ActivateForPath(c.Request.Context(), key, body, eligible, path) && failover.Retrying() {
			AbortWithError(c, http.StatusServiceUnavailable, "NO_ELIGIBLE_API_KEY_GROUP", "No selected group is currently available for this request")
			return nil, service.ErrGroupNotAllowed
		}
	}
	messagesRoute := path == "/v1/messages" || path == "/v1/messages/count_tokens" || path == "/messages/count_tokens"
	accepts := func(candidate *service.APIKey) bool {
		group := candidate.Group
		if messagesRoute && group.Platform == service.PlatformOpenAI && !group.AllowMessagesDispatch {
			return false
		}
		if failover.Excludes(group.ID) || (failover.Retrying() && group.Platform != service.PlatformOpenAI) {
			return false
		}
		if videoBridge {
			if group.Platform != service.PlatformOpenAI && group.Platform != service.PlatformComposite {
				return false
			}
		} else if toolsRoute && group.Platform != service.PlatformDeepseek && group.Platform != service.PlatformComposite {
			return false
		}
		// Binding the restricted target must not make the normal cheapest-group
		// selector send healthy conversations there. Forced penalties returned
		// above already passed the normal target authorization checks.
		if penaltyConfig.Applies(key.UserID) && !penaltyConfig.ObserveOnly && penaltyConfig.Policy == "session_route_then_block" && penaltyConfig.TargetGroupID != nil && group.ID == *penaltyConfig.TargetGroupID {
			return false
		}
		if google && !groupAllowsGooglePlatform(path, group) {
			return false
		}
		if customAPI && group.Platform != service.PlatformOpenAI && group.Platform != service.PlatformComposite {
			return false
		}
		if strings.HasPrefix(path, "/antigravity/") && group.Platform != service.PlatformAntigravity {
			return false
		}
		if kind == "image" && !service.GroupAllowsImageGeneration(group) {
			return false
		}
		if group.StreamOnly && c.Request.Method == http.MethodPost {
			if streamOnlyJSONRoutes[c.FullPath()] && !jsonBodyRequestsStream(body) {
				return false
			}
			if streamOnlyGeminiRoutes[c.FullPath()] && strings.HasSuffix(c.Param("modelAction"), ":generateContent") {
				return false
			}
		}
		if readToolPolicyBody && (group.BlockSubagents || group.CodexCLIOnly) {
			// Only these bounded JSON routes can be read before upload admission.
			readToolPolicyBody = false
			var ok bool
			body, ok = readAdmissionRequestBody(c)
			if !ok {
				return false
			}
		}
		if group.BlockSubagents && service.IsCodexSubagentRequest(c, body) {
			return false
		}
		if group.CodexCLIOnly {
			value, _ := c.Get(groupClientPolicySettingsKey)
			settings, _ := value.(*service.SettingService)
			policy := groupCodexClientPolicy(c, settings, c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead || c.Request.Method == http.MethodDelete)
			if !service.DetectCodexGroupClient(c, group, policy, body).Matched {
				return false
			}
		}
		// Report balance only after this group passes every request policy.
		// A forbidden model/client must not become a misleading top-up prompt.
		if checkBilling && !group.IsSubscriptionType() && needsRecovery && !canRecoverBalance {
			balanceDenied = true
			return false
		}
		return true
	}
	ctx := context.WithValue(c.Request.Context(), ctxkey.UserID, key.UserID)
	if videoBridge {
		ctx = service.WithCodexVideoGroupProbe(ctx)
	} else if toolsRoute && strings.HasPrefix(c.FullPath(), "/v1/files") && !service.IsDeepseekFilesAnthropicRequest(c) {
		ctx = service.WithOpenAIFileProbe(ctx)
	}
	if toolsRoute && (c.FullPath() == "/v1/files/:file_id" || c.FullPath() == "/v1/files/:file_id/content") {
		ctx = service.WithDeepseekGroupFile(ctx, c.Param("file_id"))
	}
	if isMultiGroupModelListing(c, key) {
		groups, err := keys.ModelListingGroups(ctx, key, accepts)
		if err != nil {
			AbortWithError(c, infraerrors.Code(err), "MODEL_LISTING_UNAVAILABLE", "Model listing authorization is unavailable")
			return nil, err
		}
		c.Set(modelListingGroupsKey, groups)
		if key.ConcurrencyLimit > 0 {
			c.Set(modelListingRefreshKey, modelListingRefresh(func(ctx context.Context) ([]*service.APIKey, error) {
				latest, err := keys.GetByKeyUncached(ctx, key.Key)
				if err != nil {
					return nil, err
				}
				if latest == nil || latest.ID != key.ID || latest.UserID != key.UserID || latest.User == nil ||
					!latest.User.IsActive() || !latest.IsActive() || latest.IsExpired() || latest.IsQuotaExhausted() {
					return nil, infraerrors.Forbidden("MODEL_LISTING_UNAVAILABLE", "Model listing authorization changed")
				}
				return keys.ModelListingGroups(ctx, latest, accepts)
			}))
		}
		SetOpsFallbackAPIKey(c, groups[0])
		return groups[0], nil
	}
	// Group routing uses explicit identities, independently of account sticky keys.
	var routeRequest *service.GroupRouteRequest
	ctx, routeRequest = service.WithGroupRouteRequest(ctx, service.ExtractOpenAIClientSessionID(c, body), c.FullPath()+":"+c.Request.Method+":"+gjson.GetBytes(body, "service_tier").String())
	routeRequest.PreserveOwner = gjson.GetBytes(body, "previous_response_id").String() != "" || strings.HasPrefix(path, "/v1/files")
	if failover.Active() {
		if id, sessionKind, valid := service.GroupFailoverClientSession(c.Request.Header); valid && id == service.ExtractOpenAIClientSessionID(c, body) {
			routeRequest.FailoverSessionKind = sessionKind
		}
	}
	selected, err := keys.SelectRequestGroup(ctx, key, models, kind, subscriptions, accepts, checkBilling)
	if err == nil {
		c.Set("api_key.group_route_request", routeRequest)
		c.Request = c.Request.WithContext(ctx)
	}
	if c.IsAborted() {
		return nil, nil
	}
	if err != nil {
		if balanceDenied && infraerrors.Reason(err) == "NO_ELIGIBLE_API_KEY_GROUP" {
			err = infraerrors.Forbidden("INSUFFICIENT_BALANCE", service.InsufficientUserBalanceMessage)
		}
		status := infraerrors.Code(err)
		message, reason := infraerrors.Message(err), infraerrors.Reason(err)
		if status >= 500 {
			message = "No selected group is currently available for this request"
		}
		if toolsRoute && strings.HasPrefix(path, "/v1/files") && service.IsDeepseekFilesAnthropicRequest(c) {
			c.AbortWithStatusJSON(status, gin.H{"type": "error", "error": gin.H{"type": reason, "message": message}})
		} else if google {
			abortWithGoogleError(c, status, message)
		} else {
			AbortWithError(c, status, reason, message)
		}
		return nil, err
	}
	SetOpsFallbackAPIKey(c, selected)
	if failover.Active() {
		failover.Select(selected)
	}
	return selected, nil
}

// Multi-group choice must use the same spendable floor as billing preflight;
// authentication's <=0 threshold remains unchanged for ordinary single groups.
func groupBalanceNeedsRecovery(balance float64, cfg *config.Config) bool {
	return balance <= 0 || cfg != nil && cfg.Billing.MinimumBalanceReserve > 0 && balance < cfg.Billing.MinimumBalanceReserve
}

// groupAllowsGooglePlatform 决定 Google 入站（/v1beta）能否使用这个分组。
// Gemini、Antigravity、Composite 维持原语义。其他分组只在 /v1beta/models 上放行，
// 后续把请求转成该分组上游实际支持的协议，而不是一律打上游 /v1beta/models。
func groupAllowsGooglePlatform(path string, group *service.Group) bool {
	if group == nil {
		return false
	}
	switch group.Platform {
	case service.PlatformGemini, service.PlatformAntigravity, service.PlatformComposite:
		return true
	}
	if strings.HasPrefix(path, "/antigravity/") {
		return false
	}
	if path != "/v1beta/models" && !strings.HasPrefix(path, "/v1beta/models/") {
		return false
	}
	return service.PlatformAcceptsGeminiInboundBridge(group.Platform)
}
