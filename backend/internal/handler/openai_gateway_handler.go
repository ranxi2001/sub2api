package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requesttiming"
	"github.com/Wei-Shaw/sub2api/internal/pkg/transporttrace"
	"io"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/cyberevidence"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	openaiwsv2 "github.com/Wei-Shaw/sub2api/internal/service/openai_ws_v2"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

// OpenAIGatewayHandler handles OpenAI API gateway requests
type OpenAIGatewayHandler struct {
	compositeResolver          *service.CompositeRouteResolver
	gatewayService             *service.OpenAIGatewayService
	billingCacheService        *service.BillingCacheService
	apiKeyService              *service.APIKeyService
	videoTasks                 service.VideoTaskRepository
	customUpstream             *service.CustomUpstreamService
	usageRecordWorkerPool      *service.UsageRecordWorkerPool
	errorPassthroughService    *service.ErrorPassthroughService
	contentModerationService   *service.ContentModerationService
	securityAuditCoordinator   *securityaudit.Coordinator
	grokMediaEligibilityProber grokMediaEligibilityProber
	opsService                 *service.OpsService
	concurrencyHelper          *ConcurrencyHelper
	imageLimiter               *imageConcurrencyLimiter
	responsesForwardBudget     *responsesForwardBudget
	alphaSearchLimiter         *alphaSearchLimiter
	maxAccountSwitches         int
	cfg                        *config.Config
}

func (h *OpenAIGatewayHandler) ShouldDeclineOpenAIWebSocketUpgradeInAutoMode(ctx context.Context, apiKey *service.APIKey) bool {
	return h != nil && h.gatewayService != nil && h.gatewayService.ShouldDeclineOpenAIWebSocketUpgradeInAutoMode(ctx, apiKey)
}

const openAICyberIdentityMetricsLogInterval = 1024

var openAICyberIdentityMetricsLogCounter atomic.Uint64

type openAIWSTurnChannelMappingSnapshot struct {
	turn    int
	mapping service.ChannelMappingResult
}

type openAIWSCyberTurnContext struct {
	body     []byte
	identity service.CyberSessionIdentityResolution
}

type openAIWSCyberIdentityBinding struct {
	mu                       sync.Mutex
	bound                    service.CyberSessionIdentityResolution
	connectionHeaderIdentity service.CyberSessionIdentityResolution
	headersCaptured          bool
}

type openAIWSCyberIdentityDecision struct {
	observed     service.CyberSessionIdentityResolution
	effective    service.CyberSessionIdentityResolution
	reject       bool
	identitySwap bool
}

func (b *openAIWSCyberIdentityBinding) resolve(apiKeyID int64, c *gin.Context, payload []byte, enabled, strict bool) openAIWSCyberIdentityDecision {
	observed := service.ResolveCyberSessionIdentity(apiKeyID, c, payload)
	decision := openAIWSCyberIdentityDecision{observed: observed, effective: observed}
	if !enabled {
		return decision
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.headersCaptured {
		b.connectionHeaderIdentity = service.ResolveCyberSessionIdentity(apiKeyID, c, nil)
		b.headersCaptured = true
	}

	switch observed.Metadata.Status {
	case service.OpenAIClientSessionIdentityResolved:
		if !b.bound.Resolved() {
			b.bound = observed
			return decision
		}
		if b.bound.BlockKey != observed.BlockKey {
			// Upgrade headers are connection-static. If the first frame bound a
			// higher-priority body thread and a later frame omits it, the lower-
			// priority static session header is not an explicit identity switch.
			if observed.Metadata.Source == service.OpenAIClientSessionIdentitySourceHeader &&
				b.connectionHeaderIdentity.Resolved() &&
				observed.BlockKey == b.connectionHeaderIdentity.BlockKey {
				decision.effective = service.InheritCyberSessionIdentity(b.bound)
				return decision
			}
			decision.reject = true
			decision.identitySwap = true
		}
		return decision
	case service.OpenAIClientSessionIdentityMissing:
		if b.bound.Resolved() {
			decision.effective = service.InheritCyberSessionIdentity(b.bound)
			return decision
		}
	case service.OpenAIClientSessionIdentityConflict, service.OpenAIClientSessionIdentityInvalid:
		// Once a connection has a trusted identity, an explicitly ambiguous
		// follow-up must never silently inherit that identity.
		if b.bound.Resolved() {
			decision.reject = true
			return decision
		}
	}
	decision.reject = strict
	return decision
}

func cyberIdentityRejectionMetadata(decision openAIWSCyberIdentityDecision) service.OpenAIClientSessionIdentityMetadata {
	if !decision.identitySwap {
		return decision.observed.Metadata
	}
	return service.OpenAIClientSessionIdentityMetadata{
		Status: service.OpenAIClientSessionIdentityConflict,
		Kind:   decision.observed.Metadata.Kind,
		Source: service.OpenAIClientSessionIdentitySourceConnection,
	}
}

func advanceOpenAIWSCyberBlockState(blocked, pending, marked bool, turnErr error) (bool, bool) {
	var failoverErr *service.UpstreamFailoverError
	isFailover := errors.As(turnErr, &failoverErr)
	if marked {
		if isFailover {
			return false, true
		}
		return true, false
	}
	if pending && !isFailover {
		return true, false
	}
	return blocked, pending
}

var errOpenAIWSUnsupportedModelSwitch = errors.New("selected account does not support websocket model switch")
var errOpenAIWSLocalAdmissionRejected = errors.New("openai websocket request rejected by local admission policy")

func newOpenAIWSUnsupportedModelSwitchError(model string) error {
	cause := fmt.Errorf("%w: model %q", errOpenAIWSUnsupportedModelSwitch, strings.TrimSpace(model))
	return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "model switch requires reconnect", cause)
}

func newOpenAIWSLocalAdmissionCloseError(reason string) error {
	return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, reason, errOpenAIWSLocalAdmissionRejected)
}

func shouldReportOpenAIWSProxyAccountFailure(err error) bool {
	var recovery *service.OpenAIAgentRecoveryError
	return err != nil &&
		!errors.Is(err, service.ErrOpenAIWSUnsupportedWarmup) &&
		!openAIWSIngressEndedByClient(err) &&
		!errors.As(err, &recovery) &&
		!errors.Is(err, errOpenAIWSUnsupportedModelSwitch) &&
		!errors.Is(err, service.ErrResponsesWSBridgeHistoryLimit) &&
		!errors.Is(err, errOpenAIWSLocalAdmissionRejected) &&
		!errors.Is(err, service.ErrOpenAIWSNodeOwner) &&
		!service.IsOpenAIWSSessionPreemptedError(err)
}

// shouldReportOpenAIHTTPAccountFailure excludes deterministic client request
// errors and account-neutral rejections so malformed or policy-blocked requests
// do not inflate healthy accounts' scheduler error rates.
func shouldReportOpenAIHTTPAccountFailure(c *gin.Context, err error) bool {
	return err != nil && !service.IsOpenAITurnAdmissionError(err) && !shouldSkipOpenAIAccountFailureReport(c, err)
}

// openAIWSIngressEndedByClient reports whether a finished ingress WebSocket turn
// ended the way a healthy client ends one, rather than through an upstream or
// account fault.
//
// Three error shapes describe that same benign outcome and only the first was
// recognised:
//
//   - *service.OpenAIWSClientCloseError carrying 1000 — the gateway closing the
//     socket on its own terms, e.g. the inter-turn idle timeout.
//   - a bare coderws.CloseError{Code: 1000} — what coder/websocket returns when
//     the client closes cleanly. ReadOpenAIWSClientMessage hands conn.Read's
//     error back verbatim, so nothing ever wraps it into the type above and an
//     errors.As against that type cannot see it.
//   - context.Canceled — the client went away mid-turn. That path closes with
//     StatusGoingAway (1001) and carries the cancellation as its cause, so a
//     check for 1000 alone never matched it either.
//
// The last two fell through to shouldReportOpenAIWSProxyAccountFailure.
// Everything not identified as a client-side or local-admission outcome reaches
// ObserveOpenAIAPIKeyHealthFailure and scheduler.ReportResult(false), so a
// client that merely disconnected counted against the upstream account's health
// and could trip it out of scheduling.
//
// failoverClientGone already states the rule this restores for the HTTP failover
// path — a cancelled client context "被误报成账号耗尽" is a bug, not a signal —
// and summarizeWSCloseErrorForLog already reads the close code the correct way,
// which is why the resulting WARN printed close_status=1000(StatusNormalClosure)
// for an error that was, in the same breath, being charged to the account.
//
// Deliberately narrow. StatusGoingAway is not matched on its own: the gateway
// emits 1001 when it tears a session down for its own reasons too, and the
// client-cancellation case is already covered by context.Canceled.
// context.DeadlineExceeded is left out as well — the idle-timeout path wraps it
// in a 1000 close error and stays benign through the first check, while any
// other deadline is a genuine stall worth reporting.
func openAIWSIngressEndedByClient(err error) bool {
	if err == nil {
		return true
	}
	var closeErr *service.OpenAIWSClientCloseError
	if errors.As(err, &closeErr) && closeErr.StatusCode() == coderws.StatusNormalClosure {
		return true
	}
	if errors.Is(err, context.Canceled) {
		return true
	}
	// A peer's 1000 is only a transport handshake. An upstream read/write
	// failure still belongs to the provider; a completed turn returns nil.
	var turnErr interface{ OpenAIWSIngressStage() string }
	if errors.As(err, &turnErr) {
		switch turnErr.OpenAIWSIngressStage() {
		case "read_upstream", "write_upstream":
			return false
		}
	}
	return coderws.CloseStatus(err) == coderws.StatusNormalClosure
}

// admitOpenAIWSTurn acquires one WebSocket turn's key reservation and user
// slot. The key wait runs on a worker so the connection's single frame
// consumer stays responsive; a peer that leaves during the wait is reported
// before any user slot is taken. The release is single-shot and is only safe
// after the turn's upstream work has actually stopped.
func admitOpenAIWSTurn(
	h *ConcurrencyHelper,
	ctx context.Context,
	c *gin.Context,
	userID int64,
	maxConcurrency int,
	apiKeyID int64,
	keyLimit int,
) (func(), bool, error) {
	var userRelease func()
	reservation, err := service.WaitOpenAIWSKeyAdmission(ctx, c, func(waitCtx context.Context) (*service.APIKeySlotReservation, error) {
		reservation, err := h.ReserveWSAPIKeySlotWithWait(waitCtx, apiKeyID, keyLimit)
		if err != nil {
			return nil, err
		}
		// Keep the sole WS reader responsive during both key and user waits.
		// The key is already reserved, so user waiting must not acquire it again.
		userRelease, err = h.AcquireUserSlotForAPIKeyWithWait(waitCtx, userID, maxConcurrency, 0, openAIWSUserSlotWait)
		if err != nil {
			if reservation != nil {
				reservation.Release()
			}
			return nil, err
		}
		return reservation, nil
	})
	if err != nil {
		// WaitOpenAIWSKeyAdmission drains the worker before returning, including
		// cancellation and late grants. Release the user half of any late grant.
		if userRelease != nil {
			userRelease()
		}
		return nil, false, err
	}
	return sync.OnceFunc(func() {
		if userRelease != nil {
			userRelease()
		}
		if reservation != nil {
			reservation.Release()
		}
	}), true, nil
}

// openAIWSQueueTurnPermissions builds one WS response.create turn's immutable
// queue-permission snapshot: the actual/effective model plus every client model
// candidate in the frame, and the turn's explicit image-generation intent. Each
// turn gets its own value so a waiting worker never reads shared Gin state.
func openAIWSQueueTurnPermissions(model string, payload []byte) service.APIKeyQueueRequestPermissions {
	candidates := append([]string{model}, requestmodel.FromBodyCandidates("", "application/json", payload)...)
	capabilities := service.APIKeyQueueCapability(0)
	if service.IsExplicitImageGenerationIntent("/v1/responses", model, payload) {
		capabilities = service.APIKeyQueueCapabilityImageGeneration
	}
	return service.APIKeyQueueRequestPermissions{Models: candidates, Capabilities: capabilities}
}

// closeOpenAIWSAdmissionError maps a first-turn admission failure to the same
// close semantics the ingress uses: control loss keeps its typed retryable
// close, a departed peer closes nothing, and queue failures keep 1013.
func closeOpenAIWSAdmissionError(wsConn *coderws.Conn, reqLog *zap.Logger, logMessage string, err error) {
	switch {
	case service.IsOpenAIWSSessionPreemptedError(err):
		return
	case errors.Is(err, service.ErrOpenAIWSIngressLeaseLost):
		if reqLog != nil {
			reqLog.Warn(logMessage, zap.Error(err))
		}
		closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "websocket ingress capacity lease lost; please reconnect")
		return
	case service.IsOpenAIWSClientGoneError(err):
		if reqLog != nil {
			reqLog.Info("openai.websocket_client_gone_while_waiting_key", zap.Error(err))
		}
		return
	}
	var closeErr *service.OpenAIWSClientCloseError
	if errors.As(err, &closeErr) {
		closeOpenAIClientWS(wsConn, closeErr.StatusCode(), closeErr.Reason())
		return
	}
	if reqLog != nil {
		reqLog.Warn(logMessage, zap.Error(err))
	}
	closeErr = openAIWSUserSlotAcquireError(err)
	closeOpenAIClientWS(wsConn, closeErr.StatusCode(), closeErr.Reason())
}

// mapOpenAIWSTurnAdmissionError keeps control and client-gone causes intact for
// the ingress loops and maps queue failures to the existing 1013 close.
func mapOpenAIWSTurnAdmissionError(err error) error {
	if err == nil {
		return nil
	}
	if service.IsOpenAIWSSessionPreemptedError(err) ||
		service.IsOpenAIWSClientGoneError(err) ||
		errors.Is(err, service.ErrOpenAIWSIngressLeaseLost) {
		return err
	}
	var closeErr *service.OpenAIWSClientCloseError
	if errors.As(err, &closeErr) {
		return err
	}
	return openAIWSUserSlotAcquireError(err)
}

// admitOpenAIWSTurnForPricing admits a subsequent WS turn: it waits for the
// API key slot while the connection's single reader stays responsive, takes
// the user and account slots, and only then rechecks the profit gate and
// freezes this turn's pricing. Plan 6.2.1 requires that order so time spent in
// the key queue is never billed at the pre-wait instant. A failover retry of
// the same logical turn reuses the frozen snapshot because BeforeTurn is not
// invoked again. Both returned releases belong to the caller until the turn
// settles.
func (h *OpenAIGatewayHandler) admitOpenAIWSTurnForPricing(
	ctx context.Context,
	c *gin.Context,
	userID int64,
	userConcurrency int,
	apiKey *service.APIKey,
	account *service.Account,
	accountConcurrency int,
	turn int,
	reqLog *zap.Logger,
	turnPricing *openAIWSTurnPricing,
) (func(), func(), error) {
	userRelease, userAcquired, err := admitOpenAIWSTurn(h.concurrencyHelper, ctx, c, userID, userConcurrency, apiKey.ID, apiKey.ConcurrencyLimit)
	if err != nil {
		return nil, nil, mapOpenAIWSTurnAdmissionError(err)
	}
	if !userAcquired {
		return nil, nil, service.NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "too many concurrent requests, please retry later", nil)
	}
	accountRelease, accountAcquired, err := h.concurrencyHelper.TryAcquireAccountSlot(ctx, account.ID, accountConcurrency)
	if err != nil {
		if userRelease != nil {
			userRelease()
		}
		return nil, nil, service.NewOpenAIWSClientCloseError(coderws.StatusInternalError, "failed to acquire account concurrency slot", err)
	}
	if !accountAcquired {
		if userRelease != nil {
			userRelease()
		}
		return nil, nil, service.NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "account is busy, please retry later", nil)
	}
	// 复核既有账务/权限策略；全部准入完成后才冻结本轮定价（计划 6.2.1）：
	// 排队时间不得按排队前时刻计价，同一逻辑 turn 的换号重试不再进入这里。
	turnCtx, turnAt := h.gatewayService.WithOpenAITurnPricingContext(ctx, apiKey.GroupID)
	if _, vetoed, reason := h.gatewayService.ProfitControlVetoLatest(turnCtx, account); vetoed {
		if accountRelease != nil {
			accountRelease()
		}
		if userRelease != nil {
			userRelease()
		}
		if reqLog != nil {
			reqLog.Info("openai.websocket_turn_profit_vetoed",
				zap.Int("turn", turn),
				zap.Int64("account_id", account.ID),
				zap.String("reason", reason))
		}
		return nil, nil, service.NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "account is no longer eligible for this connection, please reconnect", nil)
	}
	turnPricing.freeze(turnAt)
	return userRelease, accountRelease, nil
}

func openAIWSTurnBillingModel(result *service.OpenAIForwardResult, mapping service.ChannelMappingResult, requestedModel, upstreamModel string) string {
	billingModel := ""
	if result != nil {
		billingModel = strings.TrimSpace(result.BillingModel)
	}
	if billingModel == "" {
		billingModel = strings.TrimSpace(upstreamModel)
	}
	if billingModel == "" {
		billingModel = strings.TrimSpace(requestedModel)
	}

	requestedModel = strings.TrimSpace(requestedModel)
	switch mapping.BillingModelSource {
	case service.BillingModelSourceRequested:
		if requestedModel != "" {
			billingModel = requestedModel
		}
	case service.BillingModelSourceChannelMapped:
		mappedModel := strings.TrimSpace(mapping.MappedModel)
		if mappedModel != "" && mappedModel != requestedModel {
			billingModel = mappedModel
		}
	}
	return billingModel
}

// openAIChannelForwardModel returns the model used for upstream capability
// routing. The client-requested model remains separate for logs, billing, and
// responses.
func openAIChannelForwardModel(mapping service.ChannelMappingResult, requestedModel string) string {
	if mapping.Mapped {
		if mappedModel := strings.TrimSpace(mapping.MappedModel); mappedModel != "" {
			return mappedModel
		}
	}
	return requestedModel
}

type grokMediaEligibilityProber interface {
	ProbeMediaEligibility(ctx context.Context, accountID int64) (bool, string, error)
}

const defaultOpenAIFirstOutputTimeoutMaxSwitches = 1

func openAIForwardSucceededForScheduling(result *service.OpenAIForwardResult) bool {
	return result.SucceededForScheduling()
}

func openAIAccountScheduleModel(c *gin.Context, account *service.Account, forwardModel string, requireCompact bool, result *service.OpenAIForwardResult) string {
	if result != nil {
		if actual := strings.TrimSpace(result.UpstreamModel); actual != "" {
			return actual
		}
	}
	if c != nil {
		if value, ok := c.Get(service.OpsUpstreamModelKey); ok {
			if actual, ok := value.(string); ok && strings.TrimSpace(actual) != "" {
				return strings.TrimSpace(actual)
			}
		}
	}
	return service.ResolveOpenAIAccountUpstreamModelForRequest(account, forwardModel, requireCompact)
}

func resolveOpenAIMessagesDispatchMappedModel(c *gin.Context, apiKey *service.APIKey, requestedModel string) string {
	if apiKey == nil || apiKey.Group == nil {
		return ""
	}
	// composite 解析到 grok/CN/OpenCode 目标时调度级映射不适用（Group 级映射的
	// gpt-5.x 默认值是 openai 专属,发给这些上游必错）,模型改写交给账号级 model_mapping。
	if apiKey.Group.Platform == service.PlatformComposite && c != nil && c.Request != nil {
		if platform, ok := service.ResolvedTargetPlatformFromContext(c.Request.Context()); ok &&
			(platform == service.PlatformGrok || service.IsMultiProtocolAPIKeyProvider(platform)) {
			return ""
		}
		// 账号池候选含任一 grok/CN/OpenCode Go 时同样不套 gpt-5.x 默认映射
		// （与对应单平台语义一致，否则 claude-* 别名被改写成 gpt 默认后账号
		// 声明失配）；候选全为 openai 时保留既有分组默认。
		if candidates := service.CompositeCandidatePlatformsFromContext(c.Request.Context()); len(candidates) > 0 {
			for _, platform := range candidates {
				if platform == service.PlatformGrok || service.IsMultiProtocolAPIKeyProvider(platform) {
					return ""
				}
			}
		}
	}
	return strings.TrimSpace(apiKey.Group.ResolveMessagesDispatchModel(requestedModel))
}

type openAIModelBodyReplaceFunc func([]byte, string) []byte

func openAIModelMappedBody(body []byte, mapped bool, mappedModel string, replace openAIModelBodyReplaceFunc) []byte {
	if !mapped || replace == nil {
		return body
	}
	mappedModel = strings.TrimSpace(mappedModel)
	if mappedModel == "" {
		return body
	}
	return replace(body, mappedModel)
}

func seedOpenAIForwardImageIntentHint(c *gin.Context, channelMapped bool, imageIntent bool) {
	if channelMapped {
		// 渠道映射改变了规范请求，保持 unknown，由 Forward 按映射后的 model/body 初始化。
		return
	}
	service.SetOpenAIImageIntentHint(c, imageIntent)
}

func newOpenAIModelMappedBodyCache(body []byte, replace openAIModelBodyReplaceFunc) func(bool, string) []byte {
	replacedBodies := make(map[string][]byte)
	return func(mapped bool, mappedModel string) []byte {
		if !mapped {
			return body
		}
		if cachedBody, ok := replacedBodies[mappedModel]; ok {
			return cachedBody
		}
		replacedBody := openAIModelMappedBody(body, true, mappedModel, replace)
		replacedBodies[mappedModel] = replacedBody
		return replacedBody
	}
}

func usageRecordContext(parent context.Context, base context.Context) context.Context {
	if base == nil {
		base = context.Background()
	}
	if parent == nil {
		return base
	}
	if clientRequestID, _ := parent.Value(ctxkey.ClientRequestID).(string); strings.TrimSpace(clientRequestID) != "" {
		base = context.WithValue(base, ctxkey.ClientRequestID, strings.TrimSpace(clientRequestID))
	}
	if requestID, _ := parent.Value(ctxkey.RequestID).(string); strings.TrimSpace(requestID) != "" {
		base = context.WithValue(base, ctxkey.RequestID, strings.TrimSpace(requestID))
	}
	base = service.CopyPricingRequest(parent, base)
	base = transporttrace.CopyContext(parent, base)
	return service.CopyTeamRequestContext(parent, requesttiming.With(base, requesttiming.From(parent)))
}

// wrapUsageRecordTaskContext 包装计费任务：复制请求级 context 值，并接管请求的在途余额预留引用。
// 返回的 abandon 在任务未被执行（被丢弃）时必须调用以归还预留引用；任务执行结束时（含 panic）
// 自动归还，此时余额缓存已在计费路径中同步扣减。
func wrapUsageRecordTaskContext(parent context.Context, task service.UsageRecordTask) (service.UsageRecordTask, func()) {
	if task == nil {
		return nil, func() {}
	}
	done := func() {}
	if parent != nil {
		inflightDone := service.InflightReservationFromContext(parent).Acquire()
		teamDone := service.TeamRequestFromContext(parent).Acquire()
		done = func() { inflightDone(); teamDone() }
	}
	return func(ctx context.Context) {
		defer done()
		completed := false
		defer func() {
			if !completed {
				service.TeamRequestFromContext(parent).Hold()
			}
		}()
		task(usageRecordContext(parent, ctx))
		completed = true
	}, func() { service.TeamRequestFromContext(parent).Hold(); done() }
}

func openAICompatibleRequestPlatform(ctx context.Context, apiKey *service.APIKey) string {
	if platform, ok := service.ResolvedTargetPlatformFromContext(ctx); ok {
		// 保留 grok 与国产供应商原值，其他归一为 openai（与调度器精确匹配语义一致）。
		return service.NormalizeOpenAICompatiblePlatform(platform)
	}
	if apiKey != nil && apiKey.Group != nil {
		return service.NormalizeOpenAICompatiblePlatform(apiKey.Group.Platform)
	}
	return service.PlatformOpenAI
}

func openAIResponsesRequiredCapability(imageIntent bool, platform string) service.OpenAIEndpointCapability {
	if imageIntent && platform == service.PlatformOpenAI {
		return service.OpenAIEndpointCapabilityResponses
	}
	return service.OpenAIEndpointCapabilityChatCompletions
}

// openAIResponsesRequiredCapabilityForRequest returns the endpoint capability
// required by an image or Responses request. needsResponses includes both the
// legacy /responses/compact endpoint and native remote compaction v2.
func openAIResponsesRequiredCapabilityForRequest(imageIntent bool, needsResponses bool, platform string) service.OpenAIEndpointCapability {
	if needsResponses && platform == service.PlatformOpenAI {
		return service.OpenAIEndpointCapabilityResponses
	}
	return openAIResponsesRequiredCapability(imageIntent, platform)
}

func allowOpenAICompatibleMessagesDispatch(c *gin.Context, apiKey *service.APIKey) bool {
	if openAICompatibleMessagesDispatchExempt(c, apiKey) {
		return true
	}
	return apiKey.Group.AllowMessagesDispatch
}

// openAICompatibleMessagesDispatchExempt reports platforms whose native
// protocol is /v1/messages: Grok, CN providers, and composite groups resolved
// to either. Those must not record the group dispatch switch as a requirement.
func openAICompatibleMessagesDispatchExempt(c *gin.Context, apiKey *service.APIKey) bool {
	if apiKey == nil || apiKey.Group == nil {
		return true
	}
	if apiKey.Group.Platform == service.PlatformGrok {
		return true
	}
	// 国产供应商分组与 grok 同语义:/v1/messages 就是其主要服务形态(anthropic
	// 协议账号原生直通 Claude Code),无需 allow_messages_dispatch 开关授权——
	// 该开关对非 openai/composite 平台恒被 sanitizeGroupMessagesDispatchFields 置 false,
	// 若不豁免,CN 分组将永远 403。
	if service.IsMultiProtocolAPIKeyProvider(apiKey.Group.Platform) {
		return true
	}
	// composite 分组解析到 grok/CN/OpenCode Go 目标时与对应独立分组同语义豁免；
	// 解析到 openai 目标则受 composite 分组自身的可配置开关控制。
	if apiKey.Group.Platform == service.PlatformComposite && c != nil && c.Request != nil {
		if platform, ok := service.ResolvedTargetPlatformFromContext(c.Request.Context()); ok &&
			(platform == service.PlatformGrok || service.IsMultiProtocolAPIKeyProvider(platform)) {
			return true
		}
		// 账号池候选与单目标同语义：候选全部为 grok/CN/OpenCode Go 时豁免；
		// 混有 openai 候选时仍受分组开关控制，不折叠候选。
		if candidates := service.CompositeCandidatePlatformsFromContext(c.Request.Context()); len(candidates) > 0 {
			allExempt := true
			for _, platform := range candidates {
				if platform != service.PlatformGrok && !service.IsMultiProtocolAPIKeyProvider(platform) {
					allExempt = false
					break
				}
			}
			if allExempt {
				return true
			}
		}
	}
	return false
}

// requireMessagesDispatchQueueCapability records the group dispatch switch as a
// required permission only when that switch actually governs this request.
func requireMessagesDispatchQueueCapability(c *gin.Context, apiKey *service.APIKey) {
	if openAICompatibleMessagesDispatchExempt(c, apiKey) {
		return
	}
	requireAPIKeyQueueCapability(c, service.APIKeyQueueCapabilityMessagesDispatch)
}

func openAICompatibleTextTargetAllowed(c *gin.Context, apiKey *service.APIKey, model string) bool {
	return compositeTargetPlatformAllowed(c, apiKey, model,
		domain.PlatformIDsWhere(func(spec domain.PlatformSpec) bool {
			return spec.Gateway == domain.PlatformGatewayOpenAI
		})...)
}

// isResponsesWebSocketCompositePlatform 限定 composite 分组在 Responses WebSocket
// 上可服务的目标平台。CN 供应商（kimi/zhipu/deepseek）刻意排除：其账号无法通过
// WSv2 ingress 的 transport 过滤，且 WS HTTP 桥没有面向 CN 的 Responses 转换，
// 放行只会把明确的策略拒绝变成误导性的 "no available account"。
func isResponsesWebSocketCompositePlatform(platform string) bool {
	switch platform {
	case service.PlatformOpenAI, service.PlatformGrok:
		return true
	default:
		return false
	}
}

// NewOpenAIGatewayHandler creates a new OpenAIGatewayHandler
func NewOpenAIGatewayHandler(
	gatewayService *service.OpenAIGatewayService,
	concurrencyService *service.ConcurrencyService,
	billingCacheService *service.BillingCacheService,
	apiKeyService *service.APIKeyService,
	usageRecordWorkerPool *service.UsageRecordWorkerPool,
	errorPassthroughService *service.ErrorPassthroughService,
	contentModerationService *service.ContentModerationService,
	opsService *service.OpsService,
	cfg *config.Config,
) *OpenAIGatewayHandler {
	pingInterval := defaultPingInterval
	maxAccountSwitches := 3
	var searchLimiter *alphaSearchLimiter
	if cfg != nil {
		searchLimiter = newAlphaSearchLimiter(cfg.Gateway.AlphaSearch)
		pingInterval = time.Duration(cfg.Concurrency.PingInterval) * time.Second
		if cfg.Gateway.MaxAccountSwitches > 0 {
			maxAccountSwitches = cfg.Gateway.MaxAccountSwitches
		}
	}
	return &OpenAIGatewayHandler{
		gatewayService:           gatewayService,
		billingCacheService:      billingCacheService,
		apiKeyService:            apiKeyService,
		usageRecordWorkerPool:    usageRecordWorkerPool,
		errorPassthroughService:  errorPassthroughService,
		contentModerationService: contentModerationService,
		opsService:               opsService,
		concurrencyHelper:        NewConcurrencyHelper(concurrencyService, SSEPingFormatComment, pingInterval),
		imageLimiter:             &imageConcurrencyLimiter{},
		responsesForwardBudget:   newResponsesForwardBudget(cfg),
		alphaSearchLimiter:       searchLimiter,
		maxAccountSwitches:       maxAccountSwitches,
		cfg:                      cfg,
	}
}

// Responses handles OpenAI Responses API endpoint
// POST /openai/v1/responses
func (h *OpenAIGatewayHandler) Responses(c *gin.Context) {
	if c.GetHeader("X-Image-Usage") != "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "X-Image-Usage is supported only by /v1/images/generations and /v1/images/edits")
		return
	}

	// 局部兜底：确保该 handler 内部任何 panic 都不会击穿到进程级。
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)
	compactStartedAt := time.Now()
	defer h.logOpenAIRemoteCompactOutcome(c, compactStartedAt)
	setOpenAIClientTransportHTTP(c)

	requestStart := time.Now()
	requesttiming.Mark(c.Request.Context(), "handler_start")
	defer requesttiming.Observe(c.Request.Context(), "handler")()

	// Get apiKey and user from context (set by ApiKeyAuth middleware)
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}

	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.openai_gateway.responses",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)
	if !h.ensureResponsesDependencies(c, reqLog) {
		return
	}

	// Read request body
	bodyReadDone := requesttiming.Observe(c.Request.Context(), "handler_body_read")
	body, err := readLenientJSONRequestBodyWithPrealloc(c.Request, h.cfg)
	bodyReadDone()
	if err != nil {
		if middleware2.RejectRequestBodyReadError(c, err) {
			return
		}
		if maxErr, ok := extractMaxBytesError(err); ok {
			h.errorResponse(c, http.StatusRequestEntityTooLarge, "invalid_request_error", buildBodyTooLargeMessage(maxErr.Limit))
			return
		}
		logRequestBodyReadFailure(reqLog, c.Request, err)
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to read request body")
		return
	}

	if len(body) == 0 {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body is empty")
		return
	}

	// Reject invalid UTF-8 before JSON transformation so malformed bytes do not
	// become retryable upstream errors.
	if !utf8.Valid(body) {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body must be valid UTF-8 JSON. Send UTF-8 encoded bytes.")
		return
	}

	// Scope legacy text compatibility to the complete original HTTP request.
	if mayContainCodexLegacyContext(body) {
		c.Request = c.Request.WithContext(apicompat.WithCodexLegacyContextSource(c.Request.Context(), body))
	}
	service.PreserveOpenAIWSHandshakeClientSource(c, body)
	setOpsRequestContext(c, "", false)
	sessionHashBody := body
	body, ok = h.normalizeOpenAIResponsesCompactRequest(c, reqLog, body)
	if !ok {
		return
	}
	legacyCompact := service.IsOpenAIResponsesCompactPath(c)
	nativeV2 := isBareOpenAIResponsesPath(c) && isOpenAIRemoteCompactionV2Request(body)
	if nativeV2 {
		// 原生 v2 压缩出站前补注 x-codex-beta-features: remote_compaction_v2，
		// 与真实 Codex 线型一致（网关链剥头后本级负责恢复，#5586）。
		service.MarkOpenAINativeCompactionV2(c)
	}
	// body-signal compact：上游 unary 等待期间向下游发 SSE 注释行心跳，防止
	// 反向代理空闲超时掐断长压缩连接（#3887）。首拍延迟一个心跳间隔，快速
	// 失败仍走 JSON+状态码链路；未标记客户端流式或间隔为 0 时是 no-op。
	stopCompactKeepalive := service.StartOpenAICompactSSEKeepalive(c, h.openAICompactKeepaliveInterval())
	defer stopCompactKeepalive()

	// 校验请求体 JSON 合法性
	if !gjson.ValidBytes(body) {
		logRequestBodyParseFailure(reqLog, body, nil)
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
		return
	}
	service.MarkOpenAIRequestBodyJSONValidated(c)

	// 单次只读扫描顶层校验与路由字段，避免对大请求体重复调用 gjson.GetBytes。
	ingressFields := parseOpenAIResponsesIngressFields(body)
	if !ingressFields.ModelValid {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	reqModel := ingressFields.Model
	ensureCompositeTargetPlatform(c, apiKey, reqModel)
	if !openAICompatibleTextTargetAllowed(c, apiKey, reqModel) {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Model is not supported by this OpenAI-compatible endpoint for composite groups")
		return
	}
	ingressBodyChanged := false
	if cappedBody, changed, err := applyOpenAIReasoningEffortPolicyForRequestWithFields(
		c, apiKey, body, reqModel,
		ingressFields.ReasoningEffort, ingressFields.ReasoningEffortTop, ingressFields.OutputConfigEffort,
		ingressFields.HasExperimentalPersistent,
	); err != nil {
		respondOpenAIReasoningEffortPolicyError(c, err, h.errorResponse)
		return
	} else if changed {
		body = cappedBody
	}
	c.Request = c.Request.WithContext(service.WithUpstreamEffectiveEffort(c.Request.Context(), body))
	videoRead, videoRelease, videoHandled := h.prepareResponsesVideoRead(c, reqLog, apiKey, subject, body, reqModel, legacyCompact, nativeV2, openAICompatibleRequestPlatform(c.Request.Context(), apiKey))
	if videoRelease != nil {
		defer videoRelease()
	}
	if videoHandled {
		return
	}

	if !videoRead {
		c.Request = c.Request.WithContext(h.gatewayService.WithOpenAIMediaRequest(c.Request.Context(), body))
		if next, err := h.gatewayService.BindOpenAIMediaFiles(c.Request.Context(), apiKey.UserID, body); err != nil {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Referenced media file unavailable")
			return
		} else if next != c.Request.Context() {
			c.Request = c.Request.WithContext(next)
		}
		if !h.bindDeepseekFileReferences(c, apiKey, service.APIProtocolResponses, &body, h.errorResponse) {
			return
		}
	}
	// File binding may rewrite the input while preserving the routing model.
	ingressBodyChanged = true
	if legacyCompact {
		if normalizedBody, changed := apicompat.ApplyCodexLegacyContext(c.Request.Context(), body); changed {
			body = normalizedBody
			reqLog.Info("openai.codex_untrusted_context_normalized",
				zap.String("normalization", "call_output_to_user_message"),
			)
		}
		if err := service.ValidateOpenAICompactStandaloneInput(body); err != nil {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
	}
	if normalizedBody, changed := normalizeCodexAutomationBootstrap(body); changed {
		body = normalizedBody
		ingressBodyChanged = true
		reqLog.Info("openai.codex_automation_bootstrap_normalized",
			zap.String("normalization", "call_output_to_user_message"),
		)
	}
	if normalizedBody, changed := normalizeCodexDelegationBootstrap(body); changed {
		body = normalizedBody
		ingressBodyChanged = true
		reqLog.Info("openai.codex_delegation_bootstrap_normalized",
			zap.String("normalization", "call_output_to_user_message"),
		)
	}
	if ingressBodyChanged {
		ingressFields = parseOpenAIResponsesIngressFields(body)
	}

	if !ingressFields.StreamValid {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", invalidStreamFieldTypeMessage)
		return
	}
	reqStream := ingressFields.Stream
	if _, err := service.ValidateOpenAIServiceTierResult(ingressFields.ServiceTier); err != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	stopHeaderWait := service.WrapOpenAIResponsesHeaderWait(c, reqStream)
	defer stopHeaderWait()
	reqLog = reqLog.With(zap.String("model", reqModel), zap.Bool("stream", reqStream))
	previousResponseID := ingressFields.PreviousResponseID
	mustDiscardUnownedPointer := false
	if previousResponseID != "" {
		previousResponseIDKind := service.ClassifyOpenAIPreviousResponseIDKind(previousResponseID)
		reqLog = reqLog.With(
			zap.Bool("has_previous_response_id", true),
			zap.String("previous_response_id_kind", previousResponseIDKind),
			zap.Int("previous_response_id_len", len(previousResponseID)),
		)
		if previousResponseIDKind == service.OpenAIPreviousResponseIDKindMessageID {
			reqLog.Warn("openai.request_validation_failed",
				zap.String("reason", "previous_response_id_looks_like_message_id"),
			)
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "previous_response_id must be a response.id (resp_*), not a message id")
			return
		}
		groupID := int64(0)
		if apiKey.GroupID != nil {
			groupID = *apiKey.GroupID
		}
		owned, ownershipErr := h.gatewayService.ValidateOpenAIHTTPResponseOwner(
			c.Request.Context(),
			groupID,
			previousResponseID,
			subject.UserID,
			apiKey.ID,
		)
		if ownershipErr != nil {
			reqLog.Warn("openai.previous_response_owner_lookup_failed", zap.Error(ownershipErr))
		}
		if !owned && ownershipErr == nil && openAICompatibleRequestPlatform(c.Request.Context(), apiKey) == service.PlatformOpenAI {
			mustDiscardUnownedPointer = h.gatewayService.CanDiscardOpenAI409ResponsePointer(c.Request.Context(), body, groupID, previousResponseID)
		}
		if !owned && !mustDiscardUnownedPointer {
			reqLog.Warn("openai.request_validation_failed", zap.String("reason", "previous_response_owner_mismatch"))
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "previous_response_id is not available for this user")
			return
		}
	}
	service.SetOpenAIHTTPResponseOwner(c, subject.UserID, apiKey.ID)
	if openAICompatibleRequestPlatform(c.Request.Context(), apiKey) == service.PlatformOpenAI {
		shadowCtx, restored := h.gatewayService.RestoreOpenAIReadableShadow(c.Request.Context(), c, body, h.gatewayService.GenerateSessionHash(c, sessionHashBody))
		c.Request = c.Request.WithContext(shadowCtx)
		body = restored
	}

	setOpsRequestContext(c, reqModel, reqStream)
	bindOpenAIPriorityObservation(c, apiKey.GroupID, reqModel, body)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(reqStream, false)))

	groupFailover := service.APIKeyGroupFailoverFromContext(c.Request.Context())
	prepareGroupFailover := groupFailover.Active() && !legacyCompact && !nativeV2 && !videoRead &&
		apiKey.Group != nil && apiKey.Group.Platform == service.PlatformOpenAI &&
		!compositePoolAttemptPolicyApplies(c, apiKey) && service.SafeGroupFailoverBody(body) &&
		!service.IsExplicitImageGenerationIntentValidated("/v1/responses", reqModel, body)
	if prepareGroupFailover {
		groupFailover.StartResponseWindow(c.Request.Context(), service.APIKeyGroupFailoverResponseWindow)
	}
	if !prepareGroupFailover {
		groupFailover.Close()
		if decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, reqModel, body); decision != nil && !decision.AllowNextStage {
			h.openAISecurityAuditError(c, decision)
			return
		}
	}

	// 使用 IsExplicitImageGenerationIntentValidated 排除被动 image_gen namespace 声明。
	// Codex 在所有请求中被动声明 image_gen namespace，宽泛检测会导致禁了生图的
	// 分组中所有 Codex 请求被 403（#4447），并误占生图并发槽位。
	imageIntent := service.IsExplicitImageGenerationIntentValidated("/v1/responses", reqModel, body)
	if imageIntent {
		c.Request = c.Request.WithContext(service.WithOpenAIImageGenerationRequest(c.Request.Context(), reqModel, body))
	}
	if imageIntent && !service.GroupAllowsImageGeneration(apiKey.Group) {
		h.errorResponse(c, http.StatusForbidden, "permission_error", service.ImageGenerationPermissionMessage())
		return
	}
	var imageReleaseFunc func()
	if imageIntent {
		requireAPIKeyQueueCapability(c, service.APIKeyQueueCapabilityImageGeneration)
		var imageAcquired bool
		imageReleaseFunc, imageAcquired = h.acquireImageGenerationSlot(c, streamStarted)
		if !imageAcquired {
			return
		}
		if imageReleaseFunc != nil {
			defer imageReleaseFunc()
		}
	}

	// Audit the original input and preserve its reservation floor. All later
	// account attempts share one image projection and one recovery digest.
	historyReservationFloor := 0
	if h.cfg != nil && !imageIntent && !videoRead && !legacyCompact && !nativeV2 &&
		h.cfg.Gateway.ResponsesHistoryImages.AppliesToAPIKey(apiKey.ID) && isBareOpenAIResponsesPath(c) &&
		apiKey.Group != nil && (apiKey.Group.Platform == service.PlatformOpenAI ||
		(apiKey.Group.Platform == service.PlatformDeepseek && h.cfg.Gateway.ResponsesHistoryImages.EnableDeepSeek)) &&
		openAICompatibleRequestPlatform(c.Request.Context(), apiKey) == apiKey.Group.Platform &&
		!compositePoolAttemptPolicyApplies(c, apiKey) {
		originalBytes := len(body)
		var proceed bool
		body, proceed = h.prepareResponsesHistoryImages(c, reqLog, apiKey, body)
		if !proceed {
			return
		}
		if len(body) < originalBytes {
			historyReservationFloor = originalBytes
		}
	}

	// Normalize the finite replay metadata before either immutable body copy or
	// the recovery digest is frozen. Each attempt derives from these same bytes.
	if prepared, err := h.gatewayService.PrepareOpenAIAgentReplayBody(c.Request.Context(), body); err != nil {
		h.handleOpenAIAgentRecoveryError(c, err, streamStarted)
		return
	} else {
		body = prepared
	}

	// 解析渠道级模型映射
	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, reqModel)
	// composite 账号池请求：composite 作用域的渠道查找会跨平台行匹配（无 resolved
	// 平台），映射/限制不可靠。canonical body 保持公开模型、选号也用公开模型；
	// 真正的平台作用域映射/限制在账号选定后按选中平台解析
	//（evaluateCompositePoolAttemptPolicy），非池请求保持原映射语义。
	if compositePoolAttemptPolicyApplies(c, apiKey) {
		channelMapping = service.ChannelMappingResult{MappedModel: reqModel}
	}
	forwardBody := openAIModelMappedBody(body, channelMapping.Mapped, channelMapping.MappedModel, h.gatewayService.ReplaceModelInBody)
	seedOpenAIForwardImageIntentHint(c, channelMapping.Mapped, imageIntent)
	forwardModel := openAIChannelForwardModel(channelMapping, reqModel)
	c.Request = c.Request.WithContext(service.WithGatewayOpenAISelection(c.Request.Context(), reqModel, reqModel))
	c.Request = c.Request.WithContext(service.WithOpenAIForwardModel(
		c.Request.Context(),
		forwardModel,
		legacyCompact,
	))

	// 提前校验 function_call_output 是否具备可关联上下文，避免上游 400。
	if !h.validateFunctionCallOutputRequest(c, body, reqLog) {
		return
	}

	// 绑定错误透传服务，允许 service 层在非 failover 错误场景复用规则。
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}

	// Get subscription info (may be nil)
	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	requestPlatform := openAICompatibleRequestPlatform(c.Request.Context(), apiKey)

	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())
	routingStart := time.Now()

	// Charge the prepared body once across all account attempts. Do this after
	// optional history reduction and before entering user/account queues.
	releaseForward, admitted := h.admitResponsesForward(c, len(forwardBody))
	if !admitted {
		groupFailover.Close()
		return
	}
	if releaseForward != nil {
		defer releaseForward()
	}

	userReleaseFunc, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, apiKey.ID, apiKey.ConcurrencyLimit, reqStream, &streamStarted, reqLog)
	if !acquired {
		return
	}
	// 确保请求取消时也会释放槽位，避免长连接被动中断造成泄漏
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	var pricingAt time.Time
	var inflightRelease func()
	defer func() {
		if inflightRelease != nil {
			inflightRelease()
		}
	}()
	installPricing := func() {
		if pricingAt.IsZero() {
			pricingCtx, at := h.gatewayService.WithOpenAIRequestPricingContext(c.Request.Context(), apiKey.GroupID)
			pricingAt = at
			c.Request = c.Request.WithContext(pricingCtx)
		}
	}
	// Defer admission until a real account selection. Each target rechecks its
	// own group policy; global user RPM is counted once by request-local state.
	// Key/user slots still precede account slots; reservations unwind before
	// a new HTTP/Gin attempt. No auth, audit or funding rejection is replayed.
	finishAdmission := func() bool {
		if prepareGroupFailover {
			if decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, reqModel, body); decision != nil && !decision.AllowNextStage {
				groupFailover.Close()
				h.openAISecurityAuditError(c, decision)
				return false
			}
		}
		if err := h.checkRegionalBillingEligibility(c.Request.Context(), apiKey, subscription); err != nil {
			groupFailover.Close()
			reqLog.Info("openai.billing_eligibility_check_failed", zap.Error(err))
			status, code, message, retryAfter := billingErrorDetails(err)
			if retryAfter > 0 {
				c.Header("Retry-After", strconv.Itoa(retryAfter))
			}
			h.handleStreamingAwareError(c, status, code, message, streamStarted)
			return false
		}
		installPricing()
		var inflightEstimate service.InflightEstimateRequest
		if (videoRead && apiKey.TeamID != nil) || (h.billingCacheService != nil && h.billingCacheService.InflightReservationEnabled()) {
			if videoRead {
				inflightEstimate = videoReadInflightEstimate(reqModel, body)
			} else {
				inflightEstimate = tokenInflightEstimate(reqModel, body)
				inflightEstimate.BodyBytes = max(inflightEstimate.BodyBytes, historyReservationFloor)
			}
		}
		var reserveErr error
		inflightRelease, reserveErr = reserveInflightBalance(c, h.billingCacheService, h.gatewayService, apiKey, subscription, inflightEstimate)
		if reserveErr != nil {
			groupFailover.Close()
			reqLog.Info("openai.inflight_reservation_rejected", zap.Error(reserveErr))
			status, code, message, retryAfter := billingErrorDetails(reserveErr)
			if retryAfter > 0 {
				c.Header("Retry-After", strconv.Itoa(retryAfter))
			}
			h.handleStreamingAwareError(c, status, code, message, streamStarted)
			return false
		}
		return true
	}
	if prepareGroupFailover {
		installPricing() // profit/model selection uses the final billing scope
	} else if !finishAdmission() {
		return
	}

	// Generate session hash (header first; fallback to prompt_cache_key)
	sessionHash := h.gatewayService.GenerateSessionHash(c, sessionHashBody)
	if h.rejectIfCyberSessionBlocked(c, apiKey, sessionHashBody, reqModel, cyberBlockFormatResponses) {
		return
	}
	c.Request = c.Request.WithContext(service.WithOpenAIGuardianParentAffinity(
		c.Request.Context(), c, sessionHashBody, reqModel,
	))
	requireCompact := legacyCompact

	maxAccountSwitches := h.maxAccountSwitches
	switchCount := 0
	startRequestFailover(c, h.gatewayService, maxAccountSwitches, reqStream, SSEPingFormatComment)
	headerTimeoutRetries := 0
	// A Forward failure only arms this callback. The legacy account loop
	// decides when the group is exhausted; never certify while it can retry.
	certifyGroupExhausted := func() {}
	var forbiddenBudget grokForbiddenFailoverBudget
	videoCompatSkipCount := 0
	const maxVideoCompatSkips = 64
	firstOutputTimeoutSwitchCount := 0
	profitVetoCount := 0
	failedAccountIDs := make(map[int64]struct{})
	sameAccountRetryCount := make(map[int64]int)
	var lastFailoverErr *service.UpstreamFailoverError
	var lastAdmissionErr error
	var rpmAdmission openAIRPMAdmission
	var oauth429FailoverState service.OpenAIOAuth429FailoverState
	var passthroughFailoverState openAIPassthroughFailoverState
	omittedEncryptedHistory := false
	upstreamAttempted := false
	var filteredSource string
	filteredSelections := 0
	filteredEnabled := h.cfg != nil && len(h.cfg.Gateway.OpenAIRequestFilteredHosts) > 0 &&
		c.Request.URL.Path == EndpointResponses && !imageIntent && !nativeV2 && !legacyCompact &&
		requestPlatform == service.PlatformOpenAI && apiKey.GroupID != nil && apiKey.Group != nil &&
		apiKey.Group.Platform == service.PlatformOpenAI && apiKey.Group.ID == *apiKey.GroupID

	// 生图意图的 /v1/responses 请求必须调度到确实支持 Responses API 的账号，否则
	// 会在 forward 阶段被静默降级为无法生图的 Chat Completions 直转（#4417）。
	// 仅对 OpenAI 平台生效：Grok 生图走独立的 forwardGrokResponses 路径，不应被过滤。
	// 复用前置权限与并发阶段在未修改 body 上确认的显式生图意图，避免大 tools 请求重复扫描。
	// 该判断已排除 Codex 被动 image_gen namespace，避免 CC-only 账号被误过滤（#4476）。
	needsResponses := nativeV2 || legacyCompact
	requiredCapability := openAIResponsesRequiredCapabilityForRequest(imageIntent, needsResponses, requestPlatform)
	// Codex native remote compaction v2 允许由 chat 桥承接：这类账号没有原生
	// Responses 能力，但压缩回合会被改写并在回程合成 compaction item。仅放宽
	// native v2，legacy /responses/compact 与生图意图维持原有 Responses 判定。
	if nativeV2 && !legacyCompact && !imageIntent && requestPlatform == service.PlatformOpenAI {
		requiredCapability = service.OpenAIEndpointCapabilityResponsesCompact
	}
	requiredTransport := service.OpenAIUpstreamTransportAny
	if videoRead {
		requiredCapability = service.OpenAIEndpointCapabilityCodexVideoRead
		requiredTransport = service.OpenAIUpstreamTransportHTTPSSE
	}
	videoSkippedIncompatible := false
	imageSizeRouted := imageIntent && requestPlatform == service.PlatformOpenAI
	imageSize := ""
	if imageSizeRouted {
		imageSize = service.OpenAIResponsesImageRequestSize(body)
		c.Request = c.Request.WithContext(service.WithOpenAIImageSizeRouting(c.Request.Context(), imageSize))
	}

	c.Request = c.Request.WithContext(service.WithOpenAIEncryptedReasoningAffinity(c.Request.Context(), body))
	c.Request = c.Request.WithContext(h.gatewayService.WithOpenAIAgentMessageRecovery(c.Request.Context(), c, body, sessionHash, forwardModel))
	applyReadableRebuild := func(next context.Context, clean []byte) error {
		// Keep the channel model mapping, but detach provider state atomically
		// from both body copies, the selection argument and recovery context.
		mapped, err := sjson.SetRawBytes(forwardBody, "input", []byte(gjson.GetBytes(clean, "input").Raw))
		if err != nil {
			return err
		}
		for _, field := range []string{"previous_response_id", "conversation"} {
			mapped, err = sjson.DeleteBytes(mapped, field)
			if err != nil {
				return err
			}
		}
		body, forwardBody = clean, mapped
		previousResponseID = ""
		omittedEncryptedHistory = true
		c.Request = c.Request.WithContext(next)
		reqLog.Info("openai.encrypted_history_409_omitted", zap.Bool("context_loss", true))
		return nil
	}
	if requestPlatform == service.PlatformOpenAI {
		next, clean, changed, rebuildErr := h.gatewayService.PrepareOpenAI409ReadableContinuation(c.Request.Context(), c, body, sessionHash, forwardModel)
		if rebuildErr != nil {
			h.handleOpenAIAgentRecoveryError(c, rebuildErr, streamStarted)
			return
		}
		if changed {
			if err := applyReadableRebuild(next, clean); err != nil {
				h.handleStreamingAwareError(c, http.StatusInternalServerError, "api_error", "Unable to prepare readable continuation", streamStarted)
				return
			}
		}
	}
	if mustDiscardUnownedPointer && (!omittedEncryptedHistory || previousResponseID != "" ||
		gjson.GetBytes(body, "previous_response_id").Exists() || gjson.GetBytes(forwardBody, "previous_response_id").Exists()) {
		// Permission to discard never grants permission to consume provider
		// state. A changed/failed setting or unsupported rebuild must deny.
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "previous_response_id could not be safely detached for this user")
		return
	}

	// composite 账号池 per-attempt 平台策略状态：被配额/渠道限制拒绝的平台记入
	// deniedPlatforms，重选时以 filtered candidate ctx 传 selector 做整平台 mask；
	// 原请求 ctx 的候选池 immutable，不把选中账号写回。非池请求恒不生效。
	poolDenials := newCompositePoolPlatformDenials()
	var lastPolicyFailure compositePoolAttemptPolicyFailure
	var (
		requestPayloadHashComputed bool
		requestPayloadHashValue    string
	)
	getRequestPayloadHash := func() string {
		if !requestPayloadHashComputed {
			requestPayloadHashValue = service.HashUsageRequestPayload(body)
			requestPayloadHashComputed = true
		}
		return requestPayloadHashValue
	}

	for {
		// Streaming Forward intentionally detaches the upstream request so usage can
		// be drained after a disconnect. Re-check the client context before every
		// account attempt so a canceled request never starts a failover replay.
		if !openAIRequestAllowsFailoverReplay(c) {
			return
		}
		// Select account supporting the requested model
		if filteredSource != "" {
			// Cap snapshot misses, busy candidates and admission vetoes together.
			if filteredSelections >= maxProfitVetoAttempts {
				h.handleFailoverExhausted(c, lastFailoverErr, streamStarted)
				return
			}
			filteredSelections++
		}
		reqLog.Debug("openai.account_selecting", zap.Int("excluded_account_count", len(failedAccountIDs)))
		// Managed authorization connections are filtered by the connection
		// capability this route requires at send time, not by the abstract
		// scheduler capability above.
		selectionCtx, _ := compositePoolSelectionRetryContext(c.Request.Context(), poolDenials)
		selection, scheduleDecision, err := h.gatewayService.SelectAccountWithSchedulerForCapability(
			service.WithOpenAIConnectionCapabilityForRequest(selectionCtx, c),
			apiKey.GroupID,
			previousResponseID,
			sessionHash,
			forwardModel,
			failedAccountIDs,
			requiredTransport,
			requiredCapability,
			requireCompact,
			false,
			!imageIntent,
			requestPlatform,
		)
		if prepareGroupFailover && selection != nil && selection.ReleaseFunc != nil {
			// Selection precedes audit/billing only in this opt-in phase. Cover
			// every early return/panic while retaining the normal loop release.
			selection.ReleaseFunc = sync.OnceFunc(selection.ReleaseFunc)
			defer selection.ReleaseFunc()
		}
		if err != nil {
			if prepareGroupFailover {
				if errors.Is(err, service.ErrNoAvailableAccounts) && selection == nil && !upstreamAttempted && !streamStarted && !c.Writer.Written() && groupFailover.CapacityMiss(c.Request.Context()) {
					markOpsRoutingCapacityLimited(c)
					reqLog.Info("openai.group_failover_predispatch", zap.Int64("group_id", *apiKey.GroupID))
					h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error", "No available accounts", false)
					return
				}
				if !finishAdmission() {
					if selection != nil && selection.ReleaseFunc != nil {
						selection.ReleaseFunc()
					}
					return
				}
				prepareGroupFailover = false
			}
			if !omittedEncryptedHistory && !upstreamAttempted && !streamStarted && !c.Writer.Written() && requestPlatform == service.PlatformOpenAI {
				if next, clean, changed, rebuildErr := h.gatewayService.TryRebuildOpenAI409History(c.Request.Context(), c, body, sessionHash, forwardModel, err); rebuildErr != nil {
					err = rebuildErr
				} else if changed {
					if mapErr := applyReadableRebuild(next, clean); mapErr == nil {
						continue
					}
				}
			}
			if h.handleOpenAIAgentRecoveryError(c, err, streamStarted) {
				return
			}
			if errors.Is(err, service.ErrPriorityLatencyUnavailable) {
				h.handleTurnAdmissionError(c, err, streamStarted)
				return
			}

			if failoverClientGone(c) {
				reqLog.Info("openai.account_select_aborted_client_disconnected", zap.Error(err))
				return
			}
			err = rpmAdmission.selectionError(err)
			if isOpenAIRPMError(err) {
				rpmAdmission.retryAfter(c, err)
				cls := classifySelectionFailureError(err, noAccountErrorClassification{Status: http.StatusServiceUnavailable, ErrType: "api_error", Message: "OpenAI OAuth RPM protection is temporarily unavailable. Please retry later."})
				h.handleStreamingAwareErrorWithCode(c, cls.Status, cls.ErrType, cls.Code, cls.Message, streamStarted, false)
				return
			}
			reqLog.Warn("openai.account_select_failed",
				zap.Error(openAICompatibleSelectionErrorForLog(err, requestPlatform)),
				zap.Int("excluded_account_count", len(failedAccountIDs)),
			)
			if videoRead && lastFailoverErr == nil && videoSkippedIncompatible {
				h.handleStreamingAwareError(c, http.StatusUnprocessableEntity, "invalid_request_error", openaivideo.ErrUnsupported.Error(), streamStarted)
				return
			}
			if len(failedAccountIDs) == 0 {
				if legacyCompact && errors.Is(err, service.ErrNoAvailableCompactAccounts) {
					markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
					h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "compact_not_supported", "No available accounts support /responses/compact", streamStarted)
					return
				}
				if videoRead {
					if sparkModel, unsupported := h.gatewayService.OpenAIVideoReadSparkModelUnsupported(selectionCtx, apiKey, forwardModel); unsupported {
						service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
						h.handleStreamingAwareError(c, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("model %s does not support video_read", sparkModel), streamStarted)
						return
					}
					if planMsg, unsupported := h.gatewayService.OpenAIVideoReadPlanToolUnsupported(selectionCtx, apiKey, forwardModel); unsupported {
						service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
						service.SetOpsUpstreamError(c, http.StatusUnprocessableEntity, planMsg, "")
						h.handleStreamingAwareError(c, http.StatusUnprocessableEntity, "invalid_request_error", planMsg, streamStarted)
						return
					}
					if h.gatewayService.OpenAIVideoReadLacksCompatibleCredential(selectionCtx, apiKey) {
						service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
						h.handleStreamingAwareError(c, http.StatusUnprocessableEntity, "invalid_request_error", openaivideo.ErrUnsupported.Error(), streamStarted)
						return
					}
				}
				if imageSizeRouted {
					if tier, unsupported := h.gatewayService.OpenAIImageSizeTierUnsupported(c.Request.Context(), apiKey.GroupID, forwardModel, imageSize, requiredCapability, ""); unsupported {
						service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
						h.handleStreamingAwareError(c, http.StatusBadRequest, "invalid_request_error", service.OpenAIImageSizeTierUnsupportedMessage(imageSize, tier), streamStarted)
						return
					}
				}
				cls := classifyNoAccountErrorFromGin(c, h.gatewayService, apiKey, forwardModel, reqModel, requestPlatform)
				cls = classifySelectionFailureError(err, cls)
				cls = customizeCompositeNoAccountResponse(c, apiKey, err, cls)
				if !cls.ModelNotFound {
					markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
				}
				h.handleStreamingAwareErrorWithCode(c, cls.Status, cls.ErrType, cls.Code, cls.Message, streamStarted, false)
				return
			}
			if lastAdmissionErr != nil && lastFailoverErr == nil {
				h.handleTurnAdmissionError(c, lastAdmissionErr, streamStarted)
			} else if lastFailoverErr != nil {
				if selection == nil && errors.Is(err, service.ErrNoAvailableAccounts) {
					certifyGroupExhausted()
				}
				h.handleFailoverExhausted(c, lastFailoverErr, streamStarted)
			} else if lastPolicyFailure.denied() {
				respondCompositePoolAttemptPolicyFailure(c, lastPolicyFailure, func(cc *gin.Context, status int, code, message string) {
					h.handleStreamingAwareError(cc, status, code, message, streamStarted)
				})
			} else {
				h.handleFailoverExhaustedSimple(c, 502, streamStarted)
			}
			return
		}
		if prepareGroupFailover {
			if !finishAdmission() {
				if selection != nil && selection.ReleaseFunc != nil {
					selection.ReleaseFunc()
				}
				return
			}
			prepareGroupFailover = false
		}
		if filteredSource != "" {
			// Hydration can change the account since the exclusion snapshot.
			if selection == nil || selection.Account == nil || !selection.Acquired ||
				!validFilteredAlternate(h.gatewayService, selection.Account, filteredSource, failedAccountIDs) {
				releaseCompositePoolSelection(selection)
				// Skip an ineligible hydrated candidate without waiting for
				// a slot or consuming an upstream attempt.
				if selection != nil && selection.Account != nil {
					id := selection.Account.ID
					if _, skipped := failedAccountIDs[id]; !skipped {
						failedAccountIDs[id] = struct{}{}
						continue
					}
				}
				h.handleFailoverExhausted(c, lastFailoverErr, streamStarted)
				return
			}
		}
		if selection == nil || selection.Account == nil {
			cls := classifyNoAccountErrorFromGin(c, h.gatewayService, apiKey, forwardModel, reqModel, requestPlatform)
			cls = customizeCompositeNoAccountResponse(c, apiKey, nil, cls)
			if !cls.ModelNotFound {
				markOpsRoutingCapacityLimited(c)
			}
			h.handleStreamingAwareErrorWithCode(c, cls.Status, cls.ErrType, cls.Code, cls.Message, streamStarted, false)
			return
		}
		if previousResponseID != "" && selection != nil && selection.Account != nil {
			reqLog.Debug("openai.account_selected_with_previous_response_id", zap.Int64("account_id", selection.Account.ID))
		}
		reqLog.Debug("openai.account_schedule_decision",
			zap.String("layer", scheduleDecision.Layer),
			zap.Any("upstream_cost", scheduleDecision.UpstreamCost),
			zap.Any("upstream_cost_trace", scheduleDecision.UpstreamCostTrace),
			zap.Bool("sticky_previous_hit", scheduleDecision.StickyPreviousHit),
			zap.Bool("sticky_session_hit", scheduleDecision.StickySessionHit),
			zap.Int("candidate_count", scheduleDecision.CandidateCount),
			zap.Int("top_k", scheduleDecision.TopK),
			zap.Int64("latency_ms", scheduleDecision.LatencyMs),
			zap.Float64("load_skew", scheduleDecision.LoadSkew),
		)
		account := selection.Account
		certifyGroupExhausted = func() {} // selecting a new account starts a new local-admission boundary
		// The selection snapshot may have changed since image preflight. Never
		// switch the frozen body back to the original or send it via passthrough.
		if historyReservationFloor > 0 && !account.AllowsResponsesHistoryImageRewrite(requestPlatform) {
			releaseCompositePoolSelection(selection)
			h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error",
				"Request route changed during preparation. Please try again later.", streamStarted)
			return
		}
		if scheduleDecision.UpstreamCost != nil || scheduleDecision.UpstreamCostTrace != nil {
			reqLog.Info("openai.upstream_cost_decision", zap.String("layer", scheduleDecision.Layer), zap.Int64("account_id", account.ID))
		}
		if videoRead && (!h.gatewayService.IsCodexVideoReadBridgeEnabled(selectionCtx, account, apiKey) || h.gatewayService.IsOpenAIOAuthRoutedToPlugin(account)) {
			failedAccountIDs[account.ID] = struct{}{}
			if selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
				selection.ReleaseFunc = nil
			}
			videoSkippedIncompatible = true
			continue
		}
		// composite 账号池状态归属守卫：携带 previous_response_id 的池请求必须
		// 命中状态归属账号（StickyPreviousHit），否则在任何转发之前明确拒绝——
		// 不区分候选平台（CN A→CN B / CN→OpenCode / CN→openai 的未 hit 转移
		// 一律拒绝），不静默剥离 prevID、不把会话状态跨账号携带。pin 账号首跳
		// 失败被排除后再选到其他账号时同样由此拦下。早退须先释放 selector 已
		// 持有的槽位（Acquired=true 时 ReleaseFunc 非空，恰一次）。
		if previousResponseID != "" && compositePoolResponseStateGuardApplies(c, apiKey) && !scheduleDecision.StickyPreviousHit {
			releaseCompositePoolSelection(selection)
			// 归属账号本次已失败被排除（如 429）：返回其可重试错误，不能变成永久性的 400。
			if lastFailoverErr != nil {
				h.handleFailoverExhausted(c, lastFailoverErr, streamStarted)
				return
			}
			// 绑定仍在但归属账号暂时不可用（限流、过载、临时不可调度等）：可重试。
			if h.gatewayService.HasPreviousResponseBinding(c.Request.Context(), apiKey.GroupID, previousResponseID) {
				markOpsRoutingCapacityLimited(c)
				h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error",
					"the account that owns previous_response_id is temporarily unavailable; retry later", streamStarted)
				return
			}
			h.handleStreamingAwareError(c, http.StatusBadRequest, "invalid_request_error",
				"previous_response_id belongs to a response owned by a different account; continue on the account that owns this response state or start a new response", streamStarted)
			return
		}
		// 仅实际 openai 平台账号要求 API-key 才支持 HTTP continuation；
		// pool 请求的 requestPlatform 归一化恒为 openai，不得作为判据
		// （否则 sticky 命中的 CN/OpenCode 账号会被误排除）。
		if previousResponseID != "" && account.Platform == service.PlatformOpenAI && !account.IsOpenAIApiKey() {
			// The public Responses HTTP API supports previous_response_id on API-key
			// accounts. OAuth/SetupToken upstreams do not, so keep searching instead
			// of silently deleting continuation state from a mixed account pool.
			failedAccountIDs[account.ID] = struct{}{}
			if selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
				selection.ReleaseFunc = nil
			}
			lastFailoverErr = &service.UpstreamFailoverError{
				StatusCode:       http.StatusBadRequest,
				Stage:            service.GatewayFailureStageInference,
				Scope:            service.GatewayFailureScopeRequest,
				Reason:           service.OpenAIHTTPContinuationUnsupportedReason,
				ClientStatusCode: http.StatusBadRequest,
				ClientMessage:    "previous_response_id requires an OpenAI API-key account for HTTP requests",
			}
			reqLog.Debug("openai.account_skipped_http_continuation_unsupported",
				zap.Int64("account_id", account.ID),
				zap.String("account_type", account.Type),
			)
			continue
		}
		if rejectSelectedAccountIfModerated(c, account.ID, selectionReleaseFunc(selection), h.openAISecurityAuditError) {
			return
		}
		if filteredSource == "" {
			sessionHash = ensureOpenAIPoolModeSessionHash(sessionHash, account)
		}
		reqLog.Debug("openai.account_selected", zap.Int64("account_id", account.ID), zap.String("account_name", account.Name))
		setOpsSelectedAccount(c, account.ID, account.Platform)

		// composite 账号池请求的组 effort 策略在账号选定后按账号平台补齐；
		// 放在槽位获取前，deny/over-limit 可直接终止而不占槽。canonical
		// forwardBody 保持不可变，策略结果只用于本次尝试的派生。
		poolPolicyBody := forwardBody
		if cappedBody, changed, err := applyCompositePoolReasoningEffortPolicyForSelectedAccount(c, apiKey, account, forwardBody); err != nil {
			releaseCompositePoolSelection(selection)
			respondOpenAIReasoningEffortPolicyError(c, err, func(cc *gin.Context, status int, code, message string) {
				h.handleStreamingAwareError(cc, status, code, message, streamStarted)
			})
			return
		} else if changed {
			poolPolicyBody = cappedBody
		}

		// composite 账号池 per-attempt 平台策略：对实际选中平台补做 user×platform
		// 配额预检与渠道映射/限制（准入 CheckBillingEligibility 时池没有 resolved
		// 平台、这两个维度被跳过；不得只后扣不预检）。检查为纯读，不写 RPM/计数，
		// 不得以重复调用 CheckBillingEligibility 代替。deny 不占并发槽：
		//   - pinned（prevID 状态归属）请求：直接回原 policy 错误（配额 429+重试
		//     头 / 渠道 503），不换账号、不删 previousID、不改绑定；
		//   - 无状态请求：记 deniedPlatforms 后按 masked 候选池整平台重选，
		//     候选全部被业务限制时按原语义终止，不误报 model unsupported。
		attemptPolicy := compositePoolAttemptPolicy{AttemptCtx: c.Request.Context(), Mapping: channelMapping}
		isPoolAttempt := false
		if compositePoolAttemptPolicyApplies(c, apiKey) {
			attemptPolicy = evaluateCompositePoolAttemptPolicy(
				c.Request.Context(), h.billingCacheService, h.gatewayService, apiKey, subscription, account, reqModel, requireCompact)
			isPoolAttempt = true
			if attemptPolicy.Failure.denied() {
				releaseCompositePoolSelection(selection)
				// streaming-aware writer：并发排队心跳可能已开始流，终止时不能拼 JSON。
				streamAwareWrite := func(cc *gin.Context, status int, code, message string) {
					h.handleStreamingAwareError(cc, status, code, message, streamStarted)
				}
				if previousResponseID != "" && compositePoolResponseStateGuardApplies(c, apiKey) {
					respondCompositePoolAttemptPolicyFailure(c, attemptPolicy.Failure, streamAwareWrite)
					return
				}
				if attemptPolicy.Failure.deniesPlatform() {
					poolDenials.deny(account.Platform)
				}
				lastPolicyFailure = attemptPolicy.Failure
				// 同时排除该账号：下一轮 masked ctx 下 sticky 层对 excluded 账号
				// 提前返回（不 clear），不会把原 sticky 账号当 platform mismatch
				// 清掉粘性绑定；其它平台成功后按用户目标正常改绑。
				failedAccountIDs[account.ID] = struct{}{}
				_, ok := compositePoolSelectionRetryContext(c.Request.Context(), poolDenials)
				if !ok {
					respondCompositePoolAttemptPolicyFailure(c, attemptPolicy.Failure, streamAwareWrite)
					return
				}
				continue
			}
		}

		capabilityModel := reqModel
		if channelMapping.Mapped {
			capabilityModel = channelMapping.MappedModel
		}
		if isPoolAttempt && attemptPolicy.Mapping.Mapped {
			capabilityModel = attemptPolicy.Mapping.MappedModel
		}
		if service.UpstreamCapabilityBlockedForBody(account, apiKey.GroupID, capabilityModel, "responses", poolPolicyBody) {
			releaseCompositePoolSelection(selection)
			if previousResponseID != "" {
				h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "upstream_unavailable", "Upstream capability unavailable", streamStarted)
				return
			}
			failedAccountIDs[account.ID] = struct{}{}
			continue
		}
		accountReleaseFunc, slotResult := h.acquireResponsesAccountSlot(c, apiKey.GroupID, sessionHash, selection, reqStream, &streamStarted, reqLog)
		if slotResult == openAISlotAcquireProfitVetoed {
			// 利润终检否决：排除该账号重新选号，全池耗尽由下一轮选号报错；
			// 否决次数达上限则直接终止，避免排队抢槽后才终检的延迟放大。
			if !recordOpenAIProfitVeto(failedAccountIDs, account.ID, &profitVetoCount) {
				if filteredSource != "" {
					h.handleFailoverExhausted(c, lastFailoverErr, streamStarted)
					return
				}
				h.handleOpenAIProfitVetoExhausted(c, streamStarted, reqLog, profitVetoCount)
				return
			}
			continue
		}
		if slotResult != openAISlotAcquireOK {
			return
		}
		retryRPM, rpmErr := rpmAdmission.acquire(c.Request.Context(), h.gatewayService, account, accountReleaseFunc, failedAccountIDs)
		if retryRPM {
			continue
		}
		if rpmErr != nil {
			cls := classifySelectionFailureError(rpmErr, noAccountErrorClassification{})
			h.handleStreamingAwareErrorWithCode(c, cls.Status, cls.ErrType, cls.Code, cls.Message, streamStarted, false)
			return
		}

		// Omission is only allowed before this request has attempted any forward.
		upstreamAttempted = true
		// Forward request
		service.SetOpsLatencyMs(c, service.OpsRoutingLatencyMsKey, time.Since(routingStart).Milliseconds())
		forwardStart := time.Now()
		// 用扣除非语义心跳字节的口径快照：心跳注释不构成语义响应，
		// 不能因心跳字节变化而放弃 failover 换号（#3887）。
		writerSizeBeforeForward := service.OpenAICompactKeepaliveAdjustedWrittenSize(c)
		// 跨 passthrough 边界的 failover：从 Kiro 等透传账号切到 Bedrock 等非透传账号前，
		// 从不可变的 canonical forwardBody 派生本次尝试 body 并整块剔除上游私有的加密
		// reasoning item（含耦合的 id/summary），避免非透传上游 400 拒绝 Kiro reasoning 形态。
		// 池请求先按选中平台的渠道映射从 poolPolicyBody 派生本次 attempt 的
		// channel-mapped body，再交给账号级 model_mapping（derive 内应用一次）。
		attemptChannelBody := poolPolicyBody
		if isPoolAttempt {
			attemptChannelBody = openAIModelMappedBody(poolPolicyBody, attemptPolicy.Mapping.Mapped, attemptPolicy.Mapping.MappedModel, h.gatewayService.ReplaceModelInBody)
		}
		attemptBody := h.deriveOpenAIForwardAttemptBody(reqLog, attemptChannelBody, account, &passthroughFailoverState)
		if h.cfg != nil && h.cfg.Gateway.DisableEncryptedAgentOwnerBinding {
			// Account-specific builders/retries never own the frozen source slice.
			attemptBody = append([]byte(nil), attemptBody...)
		}
		certifyGroupExhausted = func() {} // no earlier account error can certify this attempt
		var videoSlotErr error
		var groupErrorWriter *openAIGroupFailoverWriter
		originalWriter := c.Writer
		forwardReturned := false
		if groupFailover.Active() && !account.IsCopilotSDKEnabled() && !streamStarted && !originalWriter.Written() {
			groupErrorWriter = newOpenAIGroupFailoverWriter(originalWriter, groupFailover)
			c.Writer = groupErrorWriter
		}
		result, err := func() (*service.OpenAIForwardResult, error) {
			defer func() {
				c.Writer = originalWriter
				if groupErrorWriter != nil {
					if !forwardReturned {
						groupFailover.Close() // panic/aborted Forward never certifies replay
						groupErrorWriter.commit()
					}
					groupErrorWriter.copyHeaders()
				}
			}()
			defer func() {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
			}()
			// 池请求的 attempt 局部 ctx 携带选中平台：forward 内的渠道定价作用域
			// 与计费 QuotaPlatform 都跟随实际平台，不写回 c.Request。
			forwardCtx := c.Request.Context()
			if isPoolAttempt {
				forwardCtx = attemptPolicy.AttemptCtx
			}
			forwardCtx = compositePoolReasoningEffortContext(forwardCtx, c, apiKey, account, poolPolicyBody, false)
			forwardCtx = service.WithUpstreamEffectiveEffort(forwardCtx, poolPolicyBody)
			// A profit refresh can replace the admitted snapshot without
			// rechecking group, privacy or model authorization. Fail closed.
			if filteredSource != "" {
				if streamStarted || c.Writer.Written() || service.IsResponseCommitted(c) || forwardCtx.Err() != nil ||
					!h.gatewayService.CanForwardOpenAIRequestFilteredRetry(forwardCtx, apiKey.Group, account, selection.Account, forwardModel, requiredCapability) {
					return nil, lastFailoverErr
				}
				account = selection.Account
			}
			if filteredEnabled && !streamStarted {
				forwardCtx = service.WithOpenAIRequestFilteredFailover(forwardCtx, filteredSource != "")
			}
			if videoRead {
				workingLease, leaseErr := h.gatewayService.VideoStore().AcquireWorkingLease()
				if leaseErr != nil {
					videoSlotErr = leaseErr
					return nil, leaseErr
				}
				defer workingLease.ReleaseAll()
				forwardCtx = openaivideo.WithWorkingLease(forwardCtx, workingLease)
			}
			res, forwardErr := h.gatewayService.Forward(rpmAdmission.forwardContext(forwardCtx, account), c, account, attemptBody)
			forwardReturned = true
			return res, forwardErr
		}()
		if groupErrorWriter != nil {
			if canOpenAIGroupForwardFailover(c, result, err, groupErrorWriter) {
				certifyGroupExhausted = func() {
					// Recheck after retries/selection: cancellation, output and
					// policy/funding changes must invalidate the saved candidate.
					if !streamStarted && !c.Writer.Written() && canOpenAIGroupForwardFailover(c, result, err, groupErrorWriter) && groupFailover.ForwardFailure(c.Request.Context()) {
						groupFailover.AddHeaderTimeoutRetries(headerTimeoutRetries)
						reqLog.Info("openai.group_failover_exhausted", zap.Int64("group_id", *apiKey.GroupID), zap.Int("account_switches", switchCount), zap.Error(err))
					}
				}
			} else {
				if err != nil || result == nil {
					groupFailover.Close()
				}
				groupErrorWriter.commit()
			}
		}
		if videoSlotErr != nil {
			h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "server_error", videoSlotErr.Error(), streamStarted)
			return
		}
		if service.IsUpstreamModerationDenied(err) {
			return
		}
		if result != nil {
			result.HeaderTimeoutRetries = headerTimeoutRetries + groupFailover.HeaderTimeoutRetries()
		}
		if retryOpenAIInitialAdmission(c, err, result, forwardBody, account.ID, failedAccountIDs, &switchCount, maxAccountSwitches) {
			lastAdmissionErr = err
			reqLog.Info("openai.admission_reselecting", zap.Int64("account_id", account.ID), zap.Int("switch_count", switchCount))
			continue
		}
		if service.GetOpsCyberPolicy(c) != nil {
			h.recordCyberPolicyIfMarked(c, apiKey, account, subscription, reqModel, err != nil && result == nil, sessionHashBody, clientRequestedUsageFields(c, attemptPolicy.Mapping, reqModel, ""), getRequestPayloadHash())
		} else if service.GetOpsOpenAISafety(c) != nil {
			if isUpstreamFailoverError(err) {
				service.ClearOpsOpenAISafety(c)
			} else {
				h.recordOpenAISafetyIfMarked(c, apiKey, account, reqModel, sessionHashBody)
			}
		}
		forwardDurationMs := time.Since(forwardStart).Milliseconds()
		upstreamLatencyMs, _ := getContextInt64(c, service.OpsUpstreamLatencyMsKey)
		responseLatencyMs := forwardDurationMs
		if upstreamLatencyMs > 0 && forwardDurationMs > upstreamLatencyMs {
			responseLatencyMs = forwardDurationMs - upstreamLatencyMs
		}
		service.SetOpsLatencyMs(c, service.OpsResponseLatencyMsKey, responseLatencyMs)
		if err == nil && result != nil && result.FirstTokenMs != nil {
			service.SetOpsLatencyMs(c, service.OpsTimeToFirstTokenMsKey, int64(*result.FirstTokenMs))
		}
		// #5148 对齐：错误返回携带的部分 result（流中断前上游已计量的 usage）照常
		// 入账；额度拒绝换号时也保留被拒账号已明确返回的部分 usage。
		submitResponsesUsage := func(res *service.OpenAIForwardResult) {
			if res == nil {
				return
			}
			if err == nil && openAIForwardSucceededForScheduling(res) {
				service.ConfirmGroupRouteServed(c.Request.Context(), apiKey)
			}
			stampOpenAIRequestedReasoningEffort(res, c)
			userAgent := c.GetHeader("User-Agent")
			clientIP := ip.GetClientIP(c)
			requestPayloadHash := getRequestPayloadHash()
			inboundEndpoint := GetInboundEndpoint(c)
			upstreamEndpoint := resolveOpenAIUpstreamEndpoint(c, account, res)
			// 池请求按选中平台计量 user×platform 配额（尝试 ctx 携带 resolved 平台）；
			// 非池保持准入语义不变。
			quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
			if isPoolAttempt {
				quotaPlatform = service.QuotaPlatform(attemptPolicy.AttemptCtx, apiKey)
			}
			sessionID := service.ExtractOpenAIClientSessionID(c, sessionHashBody)
			cyberBlocked := service.GetOpsCyberPolicy(c) != nil
			sentModel := firstNonEmpty(res.UpstreamModel, res.Model)
			usageFields := clientRequestedUsageFields(c, attemptPolicy.Mapping, reqModel, sentModel)
			h.submitOpenAIUsageRecordTask(c.Request.Context(), res, func(ctx context.Context) {
				if err := h.gatewayService.RecordUsage(ctx, &service.OpenAIRecordUsageInput{
					Result:             res,
					APIKey:             apiKey,
					User:               apiKey.User,
					Account:            account,
					Subscription:       subscription,
					InboundEndpoint:    inboundEndpoint,
					UpstreamEndpoint:   upstreamEndpoint,
					UserAgent:          userAgent,
					IPAddress:          clientIP,
					RequestPayloadHash: requestPayloadHash,
					APIKeyService:      h.apiKeyService,
					QuotaPlatform:      quotaPlatform,
					SessionID:          sessionID,
					ChannelUsageFields: usageFields,
					PricingAt:          pricingAt,
					CyberBlocked:       cyberBlocked,
					NativeCompactionV2: nativeV2,
				}); err != nil {
					logger.L().With(
						zap.String("component", "handler.openai_gateway.responses"),
						zap.Int64("user_id", subject.UserID),
						zap.Int64("api_key_id", apiKey.ID),
						zap.Any("group_id", apiKey.GroupID),
						zap.String("model", reqModel),
						zap.Int64("account_id", account.ID),
					).Error("openai.record_usage_failed", zap.Error(err))
				}
			})
		}
		if err != nil {
			if h.handleOpenAIRPMForwardError(c, err, streamStarted, false) {
				submitResponsesUsage(result)
				return
			}
			if h.handleOpenAIAgentRecoveryError(c, err, streamStarted) {
				submitResponsesUsage(result)
				return
			}
			if service.IsOpenAITurnAdmissionError(err) {
				h.handleTurnAdmissionError(c, err, streamStarted)
				return
			}
			if result != nil && result.ClientDisconnect {
				reqLog.Info("openai.client_disconnected",
					zap.Int64("account_id", account.ID),
					zap.Error(err),
				)
				submitResponsesUsage(result)
				return
			}
			if failoverClientGone(c) {
				reqLog.Info("openai.client_disconnected",
					zap.Int64("account_id", account.ID),
					zap.Error(err),
				)
				submitResponsesUsage(result)
				return
			}
			if result != nil && groupErrorWriter != nil {
				// Collected usage must settle even when the stream never became visible.
				submitResponsesUsage(result)
				if !openAIForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err) {
					h.ensureForwardErrorResponse(c, streamStarted)
				}
				return
			}
			if result != nil && result.ImageCount > 0 {
				reqLog.Warn("openai.forward_partial_error_with_image_result",
					zap.Int64("account_id", account.ID),
					zap.Int("image_count", result.ImageCount),
					zap.Error(err),
				)
			} else {
				var failoverErr *service.UpstreamFailoverError
				if errors.As(err, &failoverErr) {
					if failoverErr.Reason == service.OpenAIWSSSEQuotaRejectedReason {
						submitResponsesUsage(result)
					}
					if failoverErr.HeaderTimeoutSubmitted {
						headerTimeoutRetries++
						reqLog.Warn("openai.header_timeout_failover",
							zap.Int64("account_id", account.ID),
							zap.Int("header_timeout_retries", headerTimeoutRetries),
						)
					}
					if failoverClientGone(c) {
						reqLog.Info("openai.failover_aborted_client_disconnected",
							zap.Int64("account_id", account.ID),
							zap.Int("upstream_status", failoverErr.StatusCode),
						)
						return
					}
					if groupErrorWriter != nil && groupErrorWriter.held {
						// A terminal response written by Forward also ended the
						// legacy account loop. Do not manufacture an account retry.
						h.gatewayService.ObserveOpenAIAccountHealthFailure(c.Request.Context(), account, err)
						certifyGroupExhausted()
						groupErrorWriter.commit()
						return
					}
					if !openAIForwardMayFailover(c, writerSizeBeforeForward, failoverErr) {
						if failoverErr.Reason != service.OpenAIRequestFilteredReason {
							h.gatewayService.ObserveOpenAIAccountHealthFailure(c.Request.Context(), account, err)
						}
						h.handleFailoverExhausted(c, failoverErr, true)
						return
					}
					// openAIForwardMayFailover 已确认写出的字节不含语义输出，
					// 但重试耗尽时仍须按已提交的 SSE 响应返回流内错误。
					if c.Writer.Written() {
						streamStarted = true
					}
					if failoverErr.ShouldReportAccountScheduleFailure() {
						h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, forwardModel, requireCompact, nil), false, nil, err)
					}
					if service.OpenAIAgentRecoveryNoReplay(c.Request.Context()) && !failoverErr.QuotaRejectedBeforeExecution &&
						failoverErr.Reason != service.OpenAIToolResultPoolRejected {
						reqLog.Warn("openai.failover_replay_blocked",
							zap.Int64("account_id", account.ID),
							zap.Int("upstream_status", failoverErr.StatusCode),
							zap.Bool("tool_result", service.OpenAIAgentToolResultContinuation(c.Request.Context())),
							zap.String("reason", string(failoverErr.Reason)))
						h.handleFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					if filteredSource != "" {
						// No same-account retry or further rotation, even for a
						// different retryable failure on the alternate.
						h.handleFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					if failoverErr.Reason == service.OpenAIRequestFilteredReason {
						filteredSource = h.gatewayService.OpenAIRequestFilteredHost(account)
						if !failoverErr.ShouldRetryNextAccount() || switchCount >= maxAccountSwitches || filteredSource == "" || streamStarted ||
							!service.OpenAIRequestFilteredReplaySafe(c, sessionHashBody) ||
							!h.gatewayService.PrepareOpenAIRequestFilteredRetry(selectionCtx, apiKey.GroupID, filteredSource, failedAccountIDs) {
							h.handleFailoverExhausted(c, failoverErr, streamStarted)
							return
						}
					}
					if !forbiddenBudget.canRetry(failoverErr, switchCount) {
						h.handleFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					if !failoverErr.ShouldRetryNextAccount() {
						h.handleFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					if groupFailover.GroupRetryDue() || openAIFirstOutputFailoverExhausted(h.cfg, failoverErr, &firstOutputTimeoutSwitchCount) {
						certifyGroupExhausted()
						h.handleFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					// 池模式：同账号重试
					if failoverErr.RetryableOnSameAccount {
						retryLimit := effectiveSameAccountRetryLimit(failoverErr, account)
						if requestSameAccountRetryAllowed(c.Request.Context(), failoverErr, sameAccountRetryCount[account.ID], retryLimit) {
							c.Request = c.Request.WithContext(service.WithOpenAISameAccountRetry(c.Request.Context(), account.ID, failoverErr))
							service.RequestFailoverFromContext(c.Request.Context()).RecordFailure(account.ID, failoverErr, true)
							sameAccountRetryCount[account.ID]++
							retryDelay := sameAccountRetryDelayFor(failoverErr, sameAccountRetryCount[account.ID])
							retryFields := appendUpstreamRetryAfterField([]zap.Field{
								zap.Int64("account_id", account.ID),
								zap.Int("upstream_status", failoverErr.StatusCode),
								zap.Int("retry_limit", sameAccountRetryLogLimit(failoverErr, retryLimit)),
								zap.Int("retry_count", sameAccountRetryCount[account.ID]),
								zap.Duration("retry_delay", retryDelay),
								zap.Duration("retry_budget_remaining", sameAccountRetryBudgetRemaining(failoverErr)),
							}, failoverErr)
							reqLog.Warn("openai.pool_mode_same_account_retry", retryFields...)
							select {
							case <-c.Request.Context().Done():
								return
							case <-time.After(retryDelay):
							}
							continue
						}
					}
					if failoverErr.SameAccountRetryOnly() {
						h.handleFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					c.Request = c.Request.WithContext(service.WithOpenAISameAccountRetry(c.Request.Context(), 0, nil))
					service.RequestFailoverFromContext(c.Request.Context()).RecordFailure(account.ID, failoverErr, false)
					h.gatewayService.RecordOpenAIAccountSwitch()
					failedAccountIDs[account.ID] = struct{}{}
					if lastFailoverErr == nil ||
						lastFailoverErr.Stage == service.GatewayFailureStageRequestCompatibility ||
						failoverErr.Stage != service.GatewayFailureStageRequestCompatibility {
						lastFailoverErr = failoverErr
					}
					if failoverErr.Reason == service.OpenAIVideoReadToolUnsupportedReason {
						videoCompatSkipCount++
						if videoCompatSkipCount > maxVideoCompatSkips {
							h.handleFailoverExhausted(c, lastFailoverErr, streamStarted)
							return
						}
						reqLog.Debug("openai.account_skipped_video_tool_unsupported",
							zap.Int64("account_id", account.ID),
							zap.Int("compat_skip_count", videoCompatSkipCount),
						)
						continue
					}
					if switchCount >= maxAccountSwitches {
						certifyGroupExhausted()
						h.handleFailoverExhausted(c, lastFailoverErr, streamStarted)
						return
					}
					switchCount++
					if filteredSource != "" {
						// Never read, refresh or replace the caller's sticky binding
						// during alternate selection or post-slot admission.
						sessionHash = ""
						continue
					}
					if h.gatewayService.ShouldStopOpenAIOAuth429Failover(account, failoverErr, switchCount, &oauth429FailoverState) {
						h.handleFailoverExhausted(c, lastFailoverErr, streamStarted)
						return
					}
					failoverSwitchFields := []zap.Field{
						zap.Int64("account_id", account.ID),
						zap.Int("upstream_status", failoverErr.StatusCode),
						zap.Int("switch_count", switchCount),
						zap.Int("max_switches", maxAccountSwitches),
					}
					if account.Proxy != nil {
						failoverSwitchFields = append(failoverSwitchFields,
							zap.Int64("proxy_id", account.Proxy.ID),
							zap.String("proxy_name", account.Proxy.Name),
							zap.String("proxy_host", account.Proxy.Host),
							zap.Int("proxy_port", account.Proxy.Port),
						)
					} else if account.ProxyID != nil {
						failoverSwitchFields = append(failoverSwitchFields, zap.Int64p("proxy_id", account.ProxyID))
					}
					failoverSwitchFields = appendUpstreamRetryAfterField(failoverSwitchFields, failoverErr)
					reqLog.Warn("openai.upstream_failover_switching", failoverSwitchFields...)
					continue
				}
				if shouldReportOpenAIHTTPAccountFailure(c, err) {
					h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, forwardModel, requireCompact, result), false, nil, err)
				}
				// Non-failover errors are terminal in the legacy account loop.
				// Only now may the outer coordinator try a different group.
				certifyGroupExhausted()
				if groupErrorWriter != nil {
					groupErrorWriter.commit()
				}
				upstreamErrorAlreadyCommunicated := openAIForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err)
				wroteFallback := false
				if !upstreamErrorAlreadyCommunicated {
					wroteFallback = h.ensureForwardErrorResponse(c, streamStarted)
				}
				fields := []zap.Field{
					zap.Int64("account_id", account.ID),
					zap.Bool("fallback_error_response_written", wroteFallback),
					zap.Bool("upstream_error_response_already_written", upstreamErrorAlreadyCommunicated),
					zap.Error(err),
				}
				submitResponsesUsage(result)
				if shouldLogOpenAIForwardFailureAsWarn(c, wroteFallback) {
					reqLog.Warn("openai.forward_failed", fields...)
					return
				}
				reqLog.Error("openai.forward_failed", fields...)
				return
			}
		}
		if groupErrorWriter != nil && groupErrorWriter.held {
			certifyGroupExhausted()
			groupErrorWriter.commit()
			return
		}
		if result != nil {
			// 排除 spark 影子:其 codex_* 仅由 QueryUsage(/wham/usage bengalfox)更新(外审第7轮 P1)。
			if account.Type == service.AccountTypeOAuth && !account.IsShadow() {
				h.gatewayService.UpdateCodexUsageSnapshotFromHeaders(c.Request.Context(), account.ID, result.ResponseHeaders)
			}
			h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, forwardModel, requireCompact, result), openAIForwardSucceededForScheduling(result), result.FirstTokenMs)
		} else {
			h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, forwardModel, requireCompact, result), openAIForwardSucceededForScheduling(result), nil)
		}

		if result != nil && openAIForwardSucceededForScheduling(result) && !result.ClientDisconnect && service.GroupFailoverResponseCompleted(c, account.ID, result.Stream) && !service.HasOpsClientBusinessLimited(c) && !service.IsOpsRequestScopedError(c) {
			service.ConfirmGroupFailoverServed(c.Request.Context(), apiKey, account)
		}
		h.gatewayService.ObserveGroupAntiDistillationUsage(c.Request.Context(), apiKey, account, result, time.Time{}, sessionHashBody)

		// 使用量记录通过有界 worker 池提交，避免请求热路径创建无界 goroutine。
		submitResponsesUsage(result)
		reqLog.Debug("openai.request_completed",
			zap.Int64("account_id", account.ID),
			zap.Int("switch_count", switchCount),
		)
		return
	}
}

func shouldSkipOpenAIAccountFailureReport(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	if service.IsOpsRequestScopedError(c) || service.HasOpsClientBusinessLimited(c) || openaivideo.IsAccountNeutralError(err) || service.IsReasoningEffortPolicyDenied(err) {
		return true
	}
	var fastBlocked *service.OpenAIFastBlockedError
	return errors.As(err, &fastBlocked)
}

func isOpenAILegacyCompactPath(c *gin.Context) bool {
	return service.IsOpenAIResponsesCompactPath(c)
}

func validFilteredAlternate(s *service.OpenAIGatewayService, account *service.Account, source string, excluded map[int64]struct{}) bool {
	if account == nil {
		return false
	}
	_, failed := excluded[account.ID]
	host := s.OpenAIRequestFilteredHost(account)
	return !failed && host != "" && host != source
}

// isBareOpenAIResponsesPath 仅匹配裸 /responses 端点（无 /compact 等子路径），
// body-signal 提升只允许发生在这里，避免误伤 /responses/{id}/... 形态的请求。
func isBareOpenAIResponsesPath(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	normalizedPath := strings.TrimRight(strings.TrimSpace(c.Request.URL.Path), "/")
	switch normalizedPath {
	case EndpointResponses, "/openai/v1/responses", "/responses", "/backend-api/codex/responses":
		return true
	default:
		return false
	}
}

func isOpenAIRemoteCompactionV2Request(body []byte) bool {
	stream, valid := parseOpenAICompatibleStream(body)
	return valid && stream && service.HasCompactionTriggerInInput(body)
}

// normalizeOpenAIResponsesCompactRequest keeps Codex remote compaction v2 on
// its native streaming /responses wire and preserves the legacy body-signal
// promotion for non-streaming requests.
// 返回归一化后的 body；ok=false 表示错误响应已写出，调用方应直接 return。
func (h *OpenAIGatewayHandler) normalizeOpenAIResponsesCompactRequest(c *gin.Context, reqLog *zap.Logger, body []byte) ([]byte, bool) {
	isCompactRequest := isOpenAILegacyCompactPath(c)
	if !isCompactRequest && isBareOpenAIResponsesPath(c) && service.HasCompactionTriggerInInput(body) {
		if normalized, changed, err := service.NormalizeCompactionTriggerInputOrder(body); err != nil {
			reqLog.Warn("codex.remote_compact.trigger_order_normalization_failed", zap.Error(err))
		} else if changed {
			body = normalized
		}
		if isOpenAIRemoteCompactionV2Request(body) {
			return body, true
		}
		c.Request.URL.Path = strings.TrimRight(c.Request.URL.Path, "/") + "/compact"
		isCompactRequest = true
		clientStream := gjson.GetBytes(body, "stream").Bool()
		if clientStream {
			service.MarkOpenAICompactClientStream(c)
		}
		reqLog.Info("codex.remote_compact.detected_body_signal", zap.Bool("client_stream", clientStream))
	}
	if !isCompactRequest {
		return body, true
	}
	if compactSeed := strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String()); compactSeed != "" {
		c.Set(service.OpenAICompactSessionSeedKeyForTest(), compactSeed)
	}
	normalizedCompactBody, normalizedCompact, compactErr := service.NormalizeOpenAICompactRequestBodyForTest(body)
	if compactErr != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to normalize compact request body")
		return nil, false
	}
	if normalizedCompact {
		body = normalizedCompactBody
	}
	return body, true
}

func (h *OpenAIGatewayHandler) logOpenAIRemoteCompactOutcome(c *gin.Context, startedAt time.Time) {
	if !isOpenAILegacyCompactPath(c) {
		return
	}

	var (
		ctx    = context.Background()
		path   string
		status int
	)
	if c != nil {
		if c.Request != nil {
			ctx = c.Request.Context()
			if c.Request.URL != nil {
				path = strings.TrimSpace(c.Request.URL.Path)
			}
		}
		if c.Writer != nil {
			status = c.Writer.Status()
		}
	}

	outcome := "failed"
	if status >= 200 && status < 300 {
		outcome = "succeeded"
	}
	// compact 心跳提交后失败的 wire 状态码固化为 200，真实结局以流内错误
	// 标记为准（response.failed 降级路径会 MarkOpsStreamError）。
	if outcome == "succeeded" && c != nil {
		if _, hasStreamErr := service.GetOpsStreamError(c); hasStreamErr {
			outcome = "failed"
		}
	}
	latencyMs := time.Since(startedAt).Milliseconds()
	if latencyMs < 0 {
		latencyMs = 0
	}

	fields := []zap.Field{
		zap.String("component", "handler.openai_gateway.responses"),
		zap.Bool("remote_compact", true),
		zap.String("compact_outcome", outcome),
		zap.Int("status_code", status),
		zap.Int64("latency_ms", latencyMs),
		zap.String("path", path),
		zap.Bool("force_codex_cli", h != nil && h.cfg != nil && h.cfg.Gateway.ForceCodexCLI),
	}

	if c != nil {
		if userAgent := strings.TrimSpace(c.GetHeader("User-Agent")); userAgent != "" {
			fields = append(fields, zap.String("request_user_agent", userAgent))
		}
		if v, ok := c.Get(opsModelKey); ok {
			if model, ok := v.(string); ok && strings.TrimSpace(model) != "" {
				fields = append(fields, zap.String("request_model", strings.TrimSpace(model)))
			}
		}
		if v, ok := c.Get(opsAccountIDKey); ok {
			if accountID, ok := v.(int64); ok && accountID > 0 {
				fields = append(fields, zap.Int64("account_id", accountID))
			}
		}
		if c.Writer != nil {
			if upstreamRequestID := strings.TrimSpace(c.Writer.Header().Get("x-request-id")); upstreamRequestID != "" {
				fields = append(fields, zap.String("upstream_request_id", upstreamRequestID))
			} else if upstreamRequestID := strings.TrimSpace(c.Writer.Header().Get("X-Request-Id")); upstreamRequestID != "" {
				fields = append(fields, zap.String("upstream_request_id", upstreamRequestID))
			}
		}
	}

	log := logger.FromContext(ctx).With(fields...)
	if outcome == "succeeded" {
		log.Info("codex.remote_compact.succeeded")
		return
	}
	log.Warn("codex.remote_compact.failed")
}

// Messages handles Anthropic Messages API requests routed to OpenAI platform.
// POST /v1/messages (when group platform is OpenAI)
func (h *OpenAIGatewayHandler) Messages(c *gin.Context) {
	streamStarted := false
	defer h.recoverAnthropicMessagesPanic(c, &streamStarted)

	requestStart := time.Now()
	requesttiming.Mark(c.Request.Context(), "handler_start")
	defer requesttiming.Observe(c.Request.Context(), "handler")()

	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		h.anthropicErrorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}

	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.anthropicErrorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.openai_gateway.messages",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)

	// 检查分组是否允许 /v1/messages 调度
	if !allowOpenAICompatibleMessagesDispatch(c, apiKey) {
		h.anthropicErrorResponse(c, http.StatusForbidden, "permission_error",
			"This group does not allow /v1/messages dispatch")
		return
	}
	requireMessagesDispatchQueueCapability(c, apiKey)

	if !h.ensureResponsesDependencies(c, reqLog) {
		return
	}

	bodyReadDone := requesttiming.Observe(c.Request.Context(), "handler_body_read")
	body, err := readLenientJSONRequestBodyWithPrealloc(c.Request, h.cfg)
	bodyReadDone()
	if err != nil {
		if middleware2.RejectRequestBodyReadError(c, err) {
			return
		}
		if maxErr, ok := extractMaxBytesError(err); ok {
			h.anthropicErrorResponse(c, http.StatusRequestEntityTooLarge, "invalid_request_error", buildBodyTooLargeMessage(maxErr.Limit))
			return
		}
		h.anthropicErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to read request body")
		return
	}
	if len(body) == 0 {
		h.anthropicErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body is empty")
		return
	}

	if !gjson.ValidBytes(body) {
		logRequestBodyParseFailure(reqLog, body, nil)
		h.anthropicErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to parse request body")
		return
	}

	modelResult := gjson.GetBytes(body, "model")
	if !modelResult.Exists() || modelResult.Type != gjson.String || modelResult.String() == "" {
		h.anthropicErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	reqModel := modelResult.String()
	ensureCompositeTargetPlatform(c, apiKey, reqModel)
	if !openAICompatibleTextTargetAllowed(c, apiKey, reqModel) {
		h.anthropicErrorResponse(c, http.StatusBadRequest, "invalid_request_error", "Model is not supported by this OpenAI-compatible endpoint for composite groups")
		return
	}
	if !h.bindDeepseekFileReferences(c, apiKey, service.APIProtocolAnthropic, &body, h.anthropicErrorResponse) {
		return
	}
	if policyBody, err := prepareOpenAIReasoningEffortPolicyForMessagesRequest(c, apiKey, body); err != nil {
		respondOpenAIReasoningEffortPolicyError(c, err, h.anthropicErrorResponse)
		return
	} else {
		body = policyBody
	}
	preferredMappedModel := resolveOpenAIMessagesDispatchMappedModel(c, apiKey, reqModel)
	reqStream := gjson.GetBytes(body, "stream").Bool()

	reqLog = reqLog.With(zap.String("model", reqModel), zap.Bool("stream", reqStream))

	setOpsRequestContext(c, reqModel, reqStream)
	bindOpenAIPriorityObservation(c, apiKey.GroupID, reqModel, body)
	setOpsEndpointContext(c, "", int16(service.RequestTypeFromLegacy(reqStream, false)))

	if decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolAnthropicMessages, reqModel, body); decision != nil && !decision.AllowNextStage {
		h.anthropicSecurityAuditError(c, decision)
		return
	}

	// 解析渠道级模型映射
	channelMappingMsg, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, reqModel)
	// composite 账号池请求：composite 作用域的渠道查找会跨平台行匹配（无 resolved
	// 平台），映射/限制不可靠。平台作用域映射/限制在账号选定后按选中平台解析，
	// 非池请求保持原语义。
	if compositePoolAttemptPolicyApplies(c, apiKey) {
		channelMappingMsg = service.ChannelMappingResult{MappedModel: reqModel}
	}
	mappedBodyForMessages := newOpenAIModelMappedBodyCache(body, h.gatewayService.ReplaceModelInBody)
	// Schedule by the channel-mapped model, as the Responses and Chat Completions
	// paths do: the forwarded body carries that model, so account model filters
	// must judge it rather than the client's alias.
	routingModel := service.NormalizeOpenAICompatRequestedModel(openAIChannelForwardModel(channelMappingMsg, reqModel))

	// 绑定错误透传服务，允许 service 层在非 failover 错误场景复用规则。
	if h.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.errorPassthroughService)
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	requestPlatform := openAICompatibleRequestPlatform(c.Request.Context(), apiKey)

	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())
	routingStart := time.Now()

	userReleaseFunc, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, apiKey.ID, apiKey.ConcurrencyLimit, reqStream, &streamStarted, reqLog)
	if !acquired {
		return
	}
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	if err := h.checkRegionalBillingEligibility(c.Request.Context(), apiKey, subscription); err != nil {
		reqLog.Info("openai_messages.billing_eligibility_check_failed", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.anthropicStreamingAwareError(c, status, code, message, streamStarted)
		return
	}

	// 余额模式在途预留（与计费同口径估算；计费任务扣减余额缓存后才释放）。
	inflightDone, inflightErr := reserveInflightBalance(c, h.billingCacheService, h.gatewayService, apiKey, subscription, tokenInflightEstimate(reqModel, body))
	if inflightErr != nil {
		status, code, message, retryAfter := billingErrorDetails(inflightErr)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.anthropicStreamingAwareError(c, status, code, message, streamStarted)
		return
	}
	defer inflightDone()

	sessionHash := h.gatewayService.GenerateSessionHash(c, body)
	promptCacheKey := h.gatewayService.ExtractSessionID(c, body)
	sessionHash, promptCacheKey = resolveOpenAIMessagesMetadataSession(c, sessionHash, promptCacheKey, reqModel, body)
	if h.rejectIfCyberSessionBlocked(c, apiKey, body, reqModel, cyberBlockFormatAnthropic) {
		return
	}

	maxAccountSwitches := h.maxAccountSwitches
	switchCount := 0
	startRequestFailover(c, h.gatewayService, maxAccountSwitches, reqStream, SSEPingFormatClaude)
	headerTimeoutRetries := 0
	var forbiddenBudget grokForbiddenFailoverBudget
	profitVetoCount := 0
	failedAccountIDs := make(map[int64]struct{})
	sameAccountRetryCount := make(map[int64]int)
	var lastFailoverErr *service.UpstreamFailoverError
	var rpmAdmission openAIRPMAdmission
	var oauth429FailoverState service.OpenAIOAuth429FailoverState
	effectiveMappedModel := preferredMappedModel

	// 分组利润控制：Messages 文本入口同样请求级装门并固定 pricingAt。
	msgPricingCtx, pricingAt := h.gatewayService.WithOpenAIRequestPricingContext(c.Request.Context(), apiKey.GroupID)
	c.Request = c.Request.WithContext(msgPricingCtx)

	// composite 账号池 per-attempt 平台策略状态：被配额/渠道限制拒绝的平台记入
	// deniedPlatforms，重选时以 filtered candidate ctx 传 selector 做整平台 mask；
	// 原请求 ctx 的候选池 immutable，不把选中账号写回。非池请求恒不生效。
	poolDenials := newCompositePoolPlatformDenials()
	var lastPolicyFailure compositePoolAttemptPolicyFailure

	for {
		if failoverClientGone(c) {
			return
		}
		currentRoutingModel := routingModel
		if effectiveMappedModel != "" {
			currentRoutingModel = effectiveMappedModel
		}
		reqLog.Debug("openai_messages.account_selecting", zap.Int("excluded_account_count", len(failedAccountIDs)))
		c.Request = c.Request.WithContext(service.WithGatewayOpenAISelection(c.Request.Context(), reqModel, currentRoutingModel))
		c.Request = c.Request.WithContext(service.WithOpenAIForwardModel(c.Request.Context(), currentRoutingModel, false))
		selectionCtx, _ := compositePoolSelectionRetryContext(c.Request.Context(), poolDenials)
		selection, scheduleDecision, err := h.gatewayService.SelectAccountWithSchedulerForCapability(
			selectionCtx,
			apiKey.GroupID,
			"", // no previous_response_id
			sessionHash,
			currentRoutingModel,
			failedAccountIDs,
			service.OpenAIUpstreamTransportAny,
			service.OpenAIEndpointCapabilityChatCompletions,
			false,
			false,
			true,
			requestPlatform,
		)
		if err != nil {
			if errors.Is(err, service.ErrPriorityLatencyUnavailable) {
				h.handleTurnAdmissionError(c, err, streamStarted)
				return
			}

			if failoverClientGone(c) {
				reqLog.Info("openai_messages.account_select_aborted_client_disconnected", zap.Error(err))
				return
			}
			err = rpmAdmission.selectionError(err)
			if isOpenAIRPMError(err) {
				rpmAdmission.retryAfter(c, err)
				cls := classifySelectionFailureError(err, noAccountErrorClassification{Status: http.StatusServiceUnavailable, ErrType: "api_error", Message: "OpenAI OAuth RPM protection is temporarily unavailable. Please retry later."})
				h.anthropicStreamingAwareError(c, cls.Status, cls.ErrType, cls.Message, streamStarted)
				return
			}
			reqLog.Warn("openai_messages.account_select_failed",
				zap.Error(openAICompatibleSelectionErrorForLog(err, requestPlatform)),
				zap.Int("excluded_account_count", len(failedAccountIDs)),
			)
			if len(failedAccountIDs) == 0 {
				if err != nil {
					cls := classifyOpenAICompatibleNoAccountErrorFromGin(c, h.gatewayService, apiKey, currentRoutingModel, reqModel)
					cls = customizeCompositeNoAccountResponse(c, apiKey, err, cls)
					if !cls.ModelNotFound {
						markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
					}
					h.anthropicStreamingAwareError(c, cls.Status, cls.ErrType, cls.Message, streamStarted)
					return
				}
			} else {
				if lastFailoverErr != nil {
					h.handleAnthropicFailoverExhausted(c, lastFailoverErr, streamStarted)
				} else if lastPolicyFailure.denied() {
					respondCompositePoolAttemptPolicyFailure(c, lastPolicyFailure, func(cc *gin.Context, status int, code, message string) {
						h.anthropicStreamingAwareError(cc, status, code, message, streamStarted)
					})
				} else {
					h.anthropicStreamingAwareError(c, http.StatusBadGateway, "api_error", "Upstream request failed", streamStarted)
				}
				return
			}
		}
		if selection == nil || selection.Account == nil {
			cls := classifyOpenAICompatibleNoAccountErrorFromGin(c, h.gatewayService, apiKey, currentRoutingModel, reqModel)
			cls = customizeCompositeNoAccountResponse(c, apiKey, nil, cls)
			if !cls.ModelNotFound {
				markOpsRoutingCapacityLimited(c)
			}
			h.anthropicStreamingAwareError(c, cls.Status, cls.ErrType, cls.Message, streamStarted)
			return
		}
		account := selection.Account
		if rejectSelectedAccountIfModerated(c, account.ID, selectionReleaseFunc(selection), h.anthropicSecurityAuditError) {
			return
		}
		sessionHash = ensureOpenAIPoolModeSessionHash(sessionHash, account)
		reqLog.Debug("openai_messages.account_selected", zap.Int64("account_id", account.ID), zap.String("account_name", account.Name))
		_ = scheduleDecision
		setOpsSelectedAccount(c, account.ID, account.Platform)

		// composite 账号池 per-attempt 平台策略：对实际选中平台补做 user×platform
		// 配额预检与渠道映射/限制（准入 CheckBillingEligibility 时池没有 resolved
		// 平台、这两个维度被跳过；不得只后扣不预检）。检查为纯读，不写 RPM/计数。
		// deny 不占并发槽：无状态请求记 deniedPlatforms 后按 masked 候选池整平台
		// 重选；候选全部被业务限制时按原语义终止，不误报 model unsupported。
		// （messages 循环无 previous_response_id，无 pinned 分支。）
		attemptPolicyMsg := compositePoolAttemptPolicy{AttemptCtx: c.Request.Context(), Mapping: channelMappingMsg}
		poolMessagesBody := body
		isPoolAttemptMsg := false
		if compositePoolAttemptPolicyApplies(c, apiKey) {
			attemptPolicyMsg = evaluateCompositePoolAttemptPolicy(
				c.Request.Context(), h.billingCacheService, h.gatewayService, apiKey, subscription, account, reqModel, false)
			isPoolAttemptMsg = true
			if attemptPolicyMsg.Failure.denied() {
				releaseCompositePoolSelection(selection)
				if attemptPolicyMsg.Failure.deniesPlatform() {
					poolDenials.deny(account.Platform)
				}
				lastPolicyFailure = attemptPolicyMsg.Failure
				// 同时排除该账号：下一轮 masked ctx 下 sticky 层对 excluded 账号
				// 提前返回（不 clear），不清掉原 sticky 粘性绑定。
				failedAccountIDs[account.ID] = struct{}{}
				_, ok := compositePoolSelectionRetryContext(c.Request.Context(), poolDenials)
				if !ok {
					respondCompositePoolAttemptPolicyFailure(c, attemptPolicyMsg.Failure, func(cc *gin.Context, status int, code, message string) {
						h.anthropicStreamingAwareError(cc, status, code, message, streamStarted)
					})
					return
				}
				continue
			}
			policyBody, _, policyErr := applyCompositePoolMessagesReasoningEffortPolicy(c, apiKey, account, body)
			if policyErr != nil {
				releaseCompositePoolSelection(selection)
				respondOpenAIReasoningEffortPolicyError(c, policyErr, func(cc *gin.Context, status int, code, message string) {
					h.anthropicStreamingAwareError(cc, status, code, message, streamStarted)
				})
				return
			}
			poolMessagesBody = policyBody
		}

		accountReleaseFunc, slotResult := h.acquireResponsesAccountSlot(c, apiKey.GroupID, sessionHash, selection, reqStream, &streamStarted, reqLog)
		if slotResult == openAISlotAcquireProfitVetoed {
			// 利润终检否决：排除该账号重新选号，全池耗尽由下一轮选号报错；
			// 否决次数达上限则直接终止，避免排队抢槽后才终检的延迟放大。
			if !recordOpenAIProfitVeto(failedAccountIDs, account.ID, &profitVetoCount) {
				h.handleOpenAIProfitVetoExhausted(c, streamStarted, reqLog, profitVetoCount)
				return
			}
			continue
		}
		if slotResult != openAISlotAcquireOK {
			return
		}
		retryRPM, rpmErr := rpmAdmission.acquire(c.Request.Context(), h.gatewayService, account, accountReleaseFunc, failedAccountIDs)
		if retryRPM {
			continue
		}
		if rpmErr != nil {
			cls := classifySelectionFailureError(rpmErr, noAccountErrorClassification{})
			h.anthropicStreamingAwareError(c, cls.Status, cls.ErrType, cls.Message, streamStarted)
			return
		}

		service.SetOpsLatencyMs(c, service.OpsRoutingLatencyMsKey, time.Since(routingStart).Milliseconds())
		forwardStart := time.Now()

		defaultMappedModel := strings.TrimSpace(effectiveMappedModel)
		// 应用渠道模型映射到请求体；池请求按选中平台的渠道映射从 canonical body
		// 派生本次 attempt 的 body：公开模型 → 选中平台渠道映射 → 账号 model_mapping。
		var forwardBody []byte
		if isPoolAttemptMsg {
			forwardBody = openAIModelMappedBody(poolMessagesBody, attemptPolicyMsg.Mapping.Mapped, attemptPolicyMsg.Mapping.MappedModel, h.gatewayService.ReplaceModelInBody)
		} else {
			forwardBody = mappedBodyForMessages(attemptPolicyMsg.Mapping.Mapped, attemptPolicyMsg.Mapping.MappedModel)
		}
		writerSizeBeforeForward := service.OpenAICompactKeepaliveAdjustedWrittenSize(c)
		result, err := func() (*service.OpenAIForwardResult, error) {
			defer func() {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
			}()
			// 池请求的 attempt 局部 ctx 携带选中平台：forward 内渠道定价作用域与
			// 计费 QuotaPlatform 跟随实际平台，不写回 c.Request。
			forwardCtx := c.Request.Context()
			if isPoolAttemptMsg {
				forwardCtx = attemptPolicyMsg.AttemptCtx
			}
			forwardCtx = compositePoolReasoningEffortContext(forwardCtx, c, apiKey, account, body, true)
			return h.gatewayService.ForwardAsAnthropic(rpmAdmission.forwardContext(forwardCtx, account), c, account, forwardBody, promptCacheKey, defaultMappedModel)
		}()
		if service.IsUpstreamModerationDenied(err) {
			return
		}
		if result != nil {
			result.HeaderTimeoutRetries = headerTimeoutRetries
		}
		if h.handleOpenAIRPMForwardError(c, err, streamStarted, true) {
			return
		}
		var cyberBlockBodyMsg []byte
		if service.GetOpsCyberPolicy(c) != nil {
			cyberBlockBodyMsg = body
		}
		h.recordCyberPolicyIfMarked(c, apiKey, account, subscription, reqModel, err != nil && result == nil, cyberBlockBodyMsg, clientRequestedUsageFields(c, attemptPolicyMsg.Mapping, reqModel, ""), service.HashUsageRequestPayload(body))
		if service.GetOpsCyberPolicy(c) == nil && service.GetOpsOpenAISafety(c) != nil {
			if isUpstreamFailoverError(err) {
				service.ClearOpsOpenAISafety(c)
			} else {
				h.recordOpenAISafetyIfMarked(c, apiKey, account, reqModel, body)
			}
		}
		forwardDurationMs := time.Since(forwardStart).Milliseconds()
		upstreamLatencyMs, _ := getContextInt64(c, service.OpsUpstreamLatencyMsKey)
		responseLatencyMs := forwardDurationMs
		if upstreamLatencyMs > 0 && forwardDurationMs > upstreamLatencyMs {
			responseLatencyMs = forwardDurationMs - upstreamLatencyMs
		}
		service.SetOpsLatencyMs(c, service.OpsResponseLatencyMsKey, responseLatencyMs)
		if err == nil && result != nil && result.FirstTokenMs != nil {
			service.SetOpsLatencyMs(c, service.OpsTimeToFirstTokenMsKey, int64(*result.FirstTokenMs))
		}
		// Forward 与错误一起返回的部分结果：流中断/客户端断开排水前上游已计量的
		// usage 照常入账，避免上游已产生消耗的请求完全漏记（#5148，对齐 anthropic
		// 网关同名修复）。failover 错误恒定 result=nil，不会重复计费。
		submitMessagesUsage := func(res *service.OpenAIForwardResult) {
			if res == nil {
				return
			}
			if err == nil && openAIForwardSucceededForScheduling(res) {
				service.ConfirmGroupRouteServed(c.Request.Context(), apiKey)
			}
			stampOpenAIRequestedReasoningEffort(res, c)
			userAgent := c.GetHeader("User-Agent")
			clientIP := ip.GetClientIP(c)
			requestPayloadHash := service.HashUsageRequestPayload(body)
			inboundEndpoint := GetInboundEndpoint(c)
			upstreamEndpoint := resolveOpenAIUpstreamEndpoint(c, account, res)
			// 池请求按选中平台计量 user×platform 配额（尝试 ctx 携带 resolved 平台）；
			// 非池保持准入语义不变。
			quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
			if isPoolAttemptMsg {
				quotaPlatform = service.QuotaPlatform(attemptPolicyMsg.AttemptCtx, apiKey)
			}
			sessionID := service.ExtractOpenAIClientSessionID(c, body)
			cyberBlocked := service.GetOpsCyberPolicy(c) != nil
			h.submitOpenAIUsageRecordTask(c.Request.Context(), res, func(ctx context.Context) {
				if err := h.gatewayService.RecordUsage(ctx, &service.OpenAIRecordUsageInput{
					Result:             res,
					APIKey:             apiKey,
					User:               apiKey.User,
					Account:            account,
					Subscription:       subscription,
					InboundEndpoint:    inboundEndpoint,
					UpstreamEndpoint:   upstreamEndpoint,
					UserAgent:          userAgent,
					IPAddress:          clientIP,
					RequestPayloadHash: requestPayloadHash,
					APIKeyService:      h.apiKeyService,
					QuotaPlatform:      quotaPlatform,
					SessionID:          sessionID,
					ChannelUsageFields: clientRequestedUsageFields(c, attemptPolicyMsg.Mapping, reqModel, res.UpstreamModel),
					PricingAt:          pricingAt,
					CyberBlocked:       cyberBlocked,
				}); err != nil {
					logger.L().With(
						zap.String("component", "handler.openai_gateway.messages"),
						zap.Int64("user_id", subject.UserID),
						zap.Int64("api_key_id", apiKey.ID),
						zap.Any("group_id", apiKey.GroupID),
						zap.String("model", reqModel),
						zap.Int64("account_id", account.ID),
					).Error("openai_messages.record_usage_failed", zap.Error(err))
				}
			})
		}
		if err != nil {
			if h.handleAnthropicAPIKeyLongContextError(c, err, streamStarted) {
				return
			}
			if result != nil && result.ImageCount > 0 {
				reqLog.Warn("openai_messages.forward_partial_error_with_image_result",
					zap.Int64("account_id", account.ID),
					zap.Int("image_count", result.ImageCount),
					zap.Error(err),
				)
			} else {
				var failoverErr *service.UpstreamFailoverError
				if errors.As(err, &failoverErr) {
					if failoverErr.HeaderTimeoutSubmitted {
						headerTimeoutRetries++
						reqLog.Warn("openai.header_timeout_failover",
							zap.Int64("account_id", account.ID),
							zap.Int("header_timeout_retries", headerTimeoutRetries),
						)
					}
					if failoverClientGone(c) {
						reqLog.Info("openai_messages.failover_aborted_client_disconnected",
							zap.Int64("account_id", account.ID),
							zap.Int("upstream_status", failoverErr.StatusCode),
						)
						return
					}
					if !openAIForwardMayFailover(c, writerSizeBeforeForward, failoverErr) {
						h.gatewayService.ObserveOpenAIAccountHealthFailure(c.Request.Context(), account, err)
						h.handleAnthropicFailoverExhausted(c, failoverErr, true)
						return
					}
					// Only keepalive bytes were written, so failover may continue, but
					// every later error must be written as an SSE event.
					if c.Writer.Written() {
						streamStarted = true
					}
					if failoverErr.ShouldReportAccountScheduleFailure() {
						h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, currentRoutingModel, false, nil), false, nil, err)
					}
					if !forbiddenBudget.canRetry(failoverErr, switchCount) {
						h.handleAnthropicFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					// 池模式：同账号重试
					if failoverErr.RetryableOnSameAccount {
						retryLimit := effectiveSameAccountRetryLimit(failoverErr, account)
						if requestSameAccountRetryAllowed(c.Request.Context(), failoverErr, sameAccountRetryCount[account.ID], retryLimit) {
							c.Request = c.Request.WithContext(service.WithOpenAISameAccountRetry(c.Request.Context(), account.ID, failoverErr))
							service.RequestFailoverFromContext(c.Request.Context()).RecordFailure(account.ID, failoverErr, true)
							sameAccountRetryCount[account.ID]++
							retryDelay := sameAccountRetryDelayFor(failoverErr, sameAccountRetryCount[account.ID])
							retryFields := appendUpstreamRetryAfterField([]zap.Field{
								zap.Int64("account_id", account.ID),
								zap.Int("upstream_status", failoverErr.StatusCode),
								zap.Int("retry_limit", sameAccountRetryLogLimit(failoverErr, retryLimit)),
								zap.Int("retry_count", sameAccountRetryCount[account.ID]),
								zap.Duration("retry_delay", retryDelay),
								zap.Duration("retry_budget_remaining", sameAccountRetryBudgetRemaining(failoverErr)),
							}, failoverErr)
							reqLog.Warn("openai_messages.pool_mode_same_account_retry", retryFields...)
							select {
							case <-c.Request.Context().Done():
								return
							case <-time.After(retryDelay):
							}
							continue
						}
					}
					if failoverErr.SameAccountRetryOnly() {
						h.handleAnthropicFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					c.Request = c.Request.WithContext(service.WithOpenAISameAccountRetry(c.Request.Context(), 0, nil))
					service.RequestFailoverFromContext(c.Request.Context()).RecordFailure(account.ID, failoverErr, false)
					h.gatewayService.RecordOpenAIAccountSwitch()
					failedAccountIDs[account.ID] = struct{}{}
					lastFailoverErr = failoverErr
					if switchCount >= maxAccountSwitches {
						h.handleAnthropicFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					switchCount++
					if h.gatewayService.ShouldStopOpenAIOAuth429Failover(account, failoverErr, switchCount, &oauth429FailoverState) {
						h.handleAnthropicFailoverExhausted(c, failoverErr, streamStarted)
						return
					}
					switchFields := appendUpstreamRetryAfterField([]zap.Field{
						zap.Int64("account_id", account.ID),
						zap.Int("upstream_status", failoverErr.StatusCode),
						zap.Int("switch_count", switchCount),
						zap.Int("max_switches", maxAccountSwitches),
					}, failoverErr)
					reqLog.Warn("openai_messages.upstream_failover_switching", switchFields...)
					continue
				}
				if result != nil && result.ClientDisconnect {
					reqLog.Info("openai_messages.client_disconnected",
						zap.Int64("account_id", account.ID),
						zap.Error(err),
					)
					// 断开排水期间上游已计量的 usage 必须入账（此前直接 return 丢弃，
					// payg 上游照常计费而平台漏记）。
					submitMessagesUsage(result)
					return
				}
				if shouldReportOpenAIHTTPAccountFailure(c, err) {
					h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, currentRoutingModel, false, result), false, nil, err)
				}
				wroteFallback := h.ensureAnthropicErrorResponse(c, streamStarted)
				reqLog.Warn("openai_messages.forward_failed",
					zap.Int64("account_id", account.ID),
					zap.Bool("fallback_error_response_written", wroteFallback),
					zap.Error(err),
				)
				submitMessagesUsage(result)
				return
			}
		}
		if result != nil {
			h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, currentRoutingModel, false, result), true, result.FirstTokenMs)
		} else {
			h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, currentRoutingModel, false, result), true, nil)
		}

		h.gatewayService.ObserveGroupAntiDistillationUsage(c.Request.Context(), apiKey, account, result, time.Time{}, body)
		submitMessagesUsage(result)
		reqLog.Debug("openai_messages.request_completed",
			zap.Int64("account_id", account.ID),
			zap.Int("switch_count", switchCount),
		)
		return
	}
}

func resolveOpenAIMessagesMetadataSession(c *gin.Context, sessionHash, promptCacheKey, reqModel string, body []byte) (string, string) {
	// Anthropic metadata.user_id 只作为账号粘性信号。上游 GPT/Codex 缓存键
	// 交给 ForwardAsAnthropic 从 cache_control 或完整消息 digest 派生，避免
	// 固定 metadata key 压住后续 turn 的缓存滚动。
	//
	// Claude Code 的 X-Claude-Code-Session-Id 是比 body content fallback 更稳定的
	// 会话边界，但它只用于本地账号粘性；不要把它提升为 prompt_cache_key 或上游
	// session_id，否则会改变现有 Messages→Codex 缓存滚动语义。
	if promptCacheKey == "" {
		if claudeSessionID := service.ClaudeCodeSessionIDFromHeader(c); claudeSessionID != "" {
			return service.DeriveSessionHashFromSeed(claudeSessionID), promptCacheKey
		}
	}
	if sessionHash != "" {
		return sessionHash, promptCacheKey
	}
	if userID := strings.TrimSpace(gjson.GetBytes(body, "metadata.user_id").String()); userID != "" {
		seed := reqModel + "-" + userID
		sessionHash = service.DeriveSessionHashFromSeed(seed)
	}
	return sessionHash, promptCacheKey
}

// anthropicErrorResponse writes an error in Anthropic Messages API format.
func (h *OpenAIGatewayHandler) anthropicErrorResponse(c *gin.Context, status int, errType, message string) {
	c.JSON(status, gin.H{
		"type": "error",
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
}

// anthropicStreamingAwareError handles errors that may occur during streaming,
// using Anthropic SSE error format.
func (h *OpenAIGatewayHandler) anthropicStreamingAwareError(c *gin.Context, status int, errType, message string, streamStarted bool) {
	if streamStarted {
		flusher, ok := c.Writer.(http.Flusher)
		if ok {
			errPayload, _ := json.Marshal(gin.H{
				"type": "error",
				"error": gin.H{
					"type":    errType,
					"message": message,
				},
			})
			fmt.Fprintf(c.Writer, "event: error\ndata: %s\n\n", errPayload) //nolint:errcheck
			flusher.Flush()
		}
		return
	}
	h.anthropicErrorResponse(c, status, errType, message)
}

// handleAnthropicFailoverExhausted maps upstream failover errors to Anthropic format.
func (h *OpenAIGatewayHandler) handleAnthropicFailoverExhausted(c *gin.Context, failoverErr *service.UpstreamFailoverError, streamStarted bool) {
	if failoverErr != nil {
		applyRateLimitRetryAfter(c, failoverErr, h.cfg)
	}
	if failoverErr != nil && failoverErr.IsCredentialFailure() {
		status, message := credentialFailoverClientResponse(failoverErr)
		h.anthropicStreamingAwareError(c, status, "api_error", message, streamStarted)
		return
	}
	if failoverErr != nil && failoverErr.IsOpenAICapacityShed() && strings.TrimSpace(failoverErr.ClientMessage) != "" {
		status := failoverErr.ClientStatusCode
		if status <= 0 {
			status = http.StatusServiceUnavailable
		}
		h.anthropicStreamingAwareError(c, status, "api_error", failoverErr.ClientMessage, streamStarted)
		return
	}
	// A failed or error frame that triggered the failover no longer reaches the
	// client in-band, so its error passthrough rule is applied here instead.
	if status, errType, msg, ok := service.ApplyOpenAIStreamFailedFrameRule(c, failoverErr); ok {
		h.anthropicStreamingAwareError(c, status, errType, msg, streamStarted)
		return
	}
	status, errType, errMsg := h.mapUpstreamError(failoverErr.StatusCode)
	h.anthropicStreamingAwareError(c, status, errType, errMsg, streamStarted)
}

// ensureAnthropicErrorResponse writes a fallback Anthropic error if no response was written.
func (h *OpenAIGatewayHandler) ensureAnthropicErrorResponse(c *gin.Context, streamStarted bool) bool {
	// Keepalive pings alone do not count as a written response, but they do
	// commit the response as SSE, so the fallback must then be an SSE event.
	if c == nil || c.Writer == nil || service.OpenAICompactKeepaliveAdjustedWrittenSize(c) >= 0 {
		return false
	}
	h.anthropicStreamingAwareError(c, http.StatusBadGateway, "api_error", "Upstream request failed", streamStarted || c.Writer.Written())
	return true
}

func (h *OpenAIGatewayHandler) validateFunctionCallOutputRequest(c *gin.Context, body []byte, reqLog *zap.Logger) bool {
	if !bytes.Contains(body, []byte("function_call_output")) && !service.JSONMayEscapePlainASCII(body) {
		return true
	}
	if !gjson.GetBytes(body, `input.#(type=="function_call_output")`).Exists() {
		return true
	}

	validation := service.ValidateFunctionCallOutputContextBytes(body)
	if !validation.HasFunctionCallOutput {
		return true
	}

	previousResponseID := gjson.GetBytes(body, "previous_response_id").String()
	if strings.TrimSpace(previousResponseID) != "" || validation.HasToolCallContext {
		return true
	}

	if validation.HasFunctionCallOutputMissingCallID {
		reqLog.Warn("openai.request_validation_failed",
			zap.String("reason", "function_call_output_missing_call_id"),
		)
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "function_call_output requires call_id on HTTP requests; continuation via previous_response_id is only supported on Responses WebSocket v2")
		return false
	}
	if validation.HasItemReferenceForAllCallIDs {
		return true
	}

	reqLog.Warn("openai.request_validation_failed",
		zap.String("reason", "function_call_output_missing_item_reference"),
	)
	h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "function_call_output requires item_reference ids matching each call_id on HTTP requests; continuation via previous_response_id is only supported on Responses WebSocket v2")
	return false
}

func normalizeCodexDelegationBootstrap(body []byte) ([]byte, bool) {
	if !mayContainCodexCallOutputCandidate(body, "create_thread", "send_message_to_thread") {
		return body, false
	}
	// 已有任务通过 send_message_to_thread 唤醒时会携带 previous_response_id；
	// 完整历史回放还会带有已配对的调用项。delegation 仍是客户端注入的用户输入，
	// 不属于这些历史调用的结果，因此允许它与可明确配对的历史上下文共存。
	return normalizeCodexCallOutputBootstrap(body, isCodexDelegationCandidate, true)
}

func normalizeCodexAutomationBootstrap(body []byte) ([]byte, bool) {
	if !mayContainCodexCallOutputCandidate(body, "automation_update") {
		return body, false
	}
	// 定时任务复用已有长对话时，会在历史调用上下文之后追加 automation_update heartbeat，
	// 也可能携带 previous_response_id；它仍是客户端注入的触发消息而非历史工具调用的结果，
	// 因此允许它与可明确配对的历史上下文共存。
	return normalizeCodexCallOutputBootstrap(body, isCodexAutomationCandidate, true)
}

func normalizeCodexCallOutputBootstrap(body []byte, isCandidate func(map[string]any) bool, allowHistoricalContext bool) ([]byte, bool) {
	if !hasUniqueJSONMembers(body) {
		return body, false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var request map[string]any
	if err := decoder.Decode(&request); err != nil {
		return body, false
	}
	if previousResponseID, exists := request["previous_response_id"]; exists {
		value, ok := previousResponseID.(string)
		if !ok || (!allowHistoricalContext && strings.TrimSpace(value) != "") {
			return body, false
		}
	}
	input, ok := request["input"].([]any)
	if !ok {
		return body, false
	}

	// Responses built-ins follow the *_call / *_call_output naming convention,
	// so classify by the wire type shape instead of maintaining an incomplete
	// allowlist. Delegation and automation may coexist with historical anchors
	// only when their IDs make them unambiguous.
	for _, raw := range input {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ := stringField(item, "type")
		if isCandidate(item) {
			if !hasMissingOrBlankCallID(item) {
				return body, false
			}
			continue
		}
		if allowHistoricalContext && isCodexCoexistingStandaloneOutput(item) {
			continue
		}
		if typ == "item_reference" {
			if allowHistoricalContext && strings.TrimSpace(stringField(item, "id")) != "" {
				continue
			}
			return body, false
		}
		if isResponsesServerSideCallType(typ) {
			if allowHistoricalContext {
				continue
			}
			return body, false
		}
		if typ == "tool_search_call" {
			if allowHistoricalContext && (strings.TrimSpace(stringField(item, "call_id")) != "" || strings.TrimSpace(stringField(item, "id")) != "") {
				continue
			}
			return body, false
		}
		if strings.HasSuffix(typ, "_call") || isResponsesCallOutputType(typ) {
			if allowHistoricalContext && strings.TrimSpace(stringField(item, "call_id")) != "" {
				continue
			}
			return body, false
		}
	}

	changed := false
	for i, raw := range input {
		item, ok := raw.(map[string]any)
		if !ok || !isCandidate(item) {
			continue
		}
		output, ok := item["output"].(string)
		if !ok {
			continue
		}
		input[i] = map[string]any{
			"type": "message",
			"role": "user",
			"content": []any{map[string]any{
				"type": "input_text",
				"text": output,
			}},
		}
		changed = true
	}
	if !changed {
		return body, false
	}
	normalized, err := json.Marshal(request)
	if err != nil {
		return body, false
	}
	return normalized, true
}

func hasUniqueJSONMembers(body []byte) bool {
	return apicompat.HasUniqueJSONMembers(body)
}

func isResponsesCallOutputType(typ string) bool {
	return strings.HasSuffix(typ, "_call_output") || typ == "tool_search_output"
}

// isResponsesServerSideCallType 识别服务端托管的 Responses *_call 历史项。
// 这类项不与客户端 *_call_output 配对，协议上不带 call_id（且 store=false 回放可能无 id）。
func isResponsesServerSideCallType(typ string) bool {
	switch typ {
	case "web_search_call", "x_search_call", "file_search_call", "code_interpreter_call", "image_generation_call", "mcp_call":
		return true
	default:
		return false
	}
}

func hasMissingOrBlankCallID(item map[string]any) bool {
	callIDValue, exists := item["call_id"]
	if !exists {
		return true
	}
	callID, isString := callIDValue.(string)
	return isString && strings.TrimSpace(callID) == ""
}

// isCodexCoexistingStandaloneOutput 允许同一请求中的合法兄弟 Codex ExternalMessage 共存：
//  1. automation_update 与 delegation（create_thread/send_message_to_thread）可共存，避免两步归一化互相死锁；
//  2. namespace=="agent" 的 standalone 环境上下文（如 browser_tabs/terminal_info）与 codex_app 任务触发独立，
//     不应阻断 automation/delegation 归一化。
//
// 注意：不放行 codex_app/codex_tui 下畸形的非候选输出，保留原有拒绝语义。
func isCodexCoexistingStandaloneOutput(item map[string]any) bool {
	if !hasMissingOrBlankCallID(item) {
		return false
	}
	if isCodexAutomationCandidate(item) || isCodexDelegationCandidate(item) {
		return true
	}
	if stringField(item, "type") != "function_call_output" ||
		stringField(item, "namespace") != "agent" ||
		strings.TrimSpace(stringField(item, "name")) == "" {
		return false
	}
	_, ok := item["output"].(string)
	return ok
}

func isCodexDelegationCandidate(item map[string]any) bool {
	if stringField(item, "type") != "function_call_output" ||
		!isCodexDelegationTool(stringField(item, "namespace"), stringField(item, "name")) {
		return false
	}
	output, ok := item["output"].(string)
	return ok && validCodexDelegationEnvelope(output)
}

func isCodexAutomationCandidate(item map[string]any) bool {
	if stringField(item, "type") != "function_call_output" ||
		stringField(item, "namespace") != "codex_app" ||
		stringField(item, "name") != "automation_update" {
		return false
	}
	output, ok := item["output"].(string)
	return ok && (validCodexAutomationBootstrap(output) || validCodexAutomationHeartbeat(output))
}

func stringField(item map[string]any, key string) string {
	value, _ := item[key].(string)
	return value
}

func isCodexDelegationTool(namespace, name string) bool {
	return (namespace == "codex_app" || namespace == "codex_tui") &&
		(name == "create_thread" || name == "send_message_to_thread")
}

func validCodexAutomationBootstrap(value string) bool {
	normalized := strings.ReplaceAll(value, "\r\n", "\n")
	if strings.ContainsRune(normalized, '\r') {
		return false
	}
	lines := strings.Split(normalized, "\n")
	if len(lines) < 6 {
		return false
	}
	if _, ok := codexAutomationHeaderValue(lines[0], "Automation: "); !ok {
		return false
	}
	automationID, ok := codexAutomationHeaderValue(lines[1], "Automation ID: ")
	if !ok || !validCodexAutomationID(automationID) {
		return false
	}
	expectedMemory := "Automation memory: $CODEX_HOME/automations/" + automationID + "/memory.md"
	if lines[2] != expectedMemory {
		return false
	}
	lastRun, ok := codexAutomationHeaderValue(lines[3], "Last run: ")
	if !ok || !validCodexAutomationLastRun(lastRun) || lines[4] != "" {
		return false
	}
	return strings.TrimSpace(strings.Join(lines[5:], "\n")) != ""
}

func codexAutomationHeaderValue(line, prefix string) (string, bool) {
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	value := strings.TrimPrefix(line, prefix)
	return value, value != "" && strings.TrimSpace(value) == value
}

func validCodexAutomationID(value string) bool {
	if len(value) == 0 || len(value) > 128 || value == "." || value == ".." {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func validCodexAutomationLastRun(value string) bool {
	if value == "never" {
		return true
	}
	separator := strings.LastIndex(value, " (")
	if separator <= 0 || !strings.HasSuffix(value, ")") {
		return false
	}
	runAt, err := time.Parse(time.RFC3339Nano, value[:separator])
	if err != nil {
		return false
	}
	epochMillis, err := strconv.ParseInt(value[separator+2:len(value)-1], 10, 64)
	return err == nil && runAt.UnixMilli() == epochMillis
}

// validCodexAutomationHeartbeat 校验 Codex Desktop 生成的 <heartbeat> 触发信封。
// Codex Desktop 通过字符串拼接写入 <instructions> 正文，不会对用户 prompt 中的
// `&`、`<OrderNo>` 等字符做 XML 转义，因此外层标签仍按精确字面量严格校验，
// 而 <instructions>...</instructions> 内部作为原始文本提取。
func validCodexAutomationHeartbeat(value string) bool {
	rest := strings.TrimSpace(value)
	if !strings.HasPrefix(rest, "<heartbeat>") || !strings.HasSuffix(rest, "</heartbeat>") {
		return false
	}
	inner := rest[len("<heartbeat>") : len(rest)-len("</heartbeat>")]

	fields := make(map[string]string, 3)
	for {
		inner = strings.TrimSpace(inner)
		if inner == "" {
			break
		}
		var tagName, closeTag string
		switch {
		case strings.HasPrefix(inner, "<automation_id>"):
			tagName, closeTag = "automation_id", "</automation_id>"
		case strings.HasPrefix(inner, "<current_time_iso>"):
			tagName, closeTag = "current_time_iso", "</current_time_iso>"
		case strings.HasPrefix(inner, "<instructions>"):
			tagName, closeTag = "instructions", "</instructions>"
		default:
			return false
		}
		if _, duplicate := fields[tagName]; duplicate {
			return false
		}
		inner = inner[len("<")+len(tagName)+len(">"):]
		var end int
		if tagName == "instructions" {
			end = findHeartbeatInstructionsEnd(inner, fields)
		} else {
			end = strings.Index(inner, closeTag)
		}
		if end < 0 {
			return false
		}
		fields[tagName] = inner[:end]
		inner = inner[end+len(closeTag):]
	}

	id, hasID := fields["automation_id"]
	if !hasID || strings.TrimSpace(id) != id || !validCodexAutomationID(id) {
		return false
	}
	timestamp, hasTime := fields["current_time_iso"]
	instructions, hasInstructions := fields["instructions"]
	if hasTime != hasInstructions {
		return false
	}
	if hasTime {
		if strings.TrimSpace(timestamp) != timestamp {
			return false
		}
		if _, err := time.Parse(time.RFC3339Nano, timestamp); err != nil {
			return false
		}
		if strings.TrimSpace(instructions) == "" || strings.Contains(instructions, "</heartbeat>") {
			return false
		}
	}
	return true
}

// findHeartbeatInstructionsEnd 寻找与当前 <instructions> 配对的结束标签偏移。
// 允许正文内包含字面量 `</instructions>`，仅当其后（跳过空白）紧跟信封结尾或尚未出现的
// 合法兄弟标签（`<automation_id>` / `<current_time_iso>`）时才视为结束边界；
// 若其后紧跟重复标签，直接返回 -1 拒绝。
func findHeartbeatInstructionsEnd(inner string, fields map[string]string) int {
	const closeTag = "</instructions>"
	offset := 0
	for {
		rel := strings.Index(inner[offset:], closeTag)
		if rel < 0 {
			return -1
		}
		end := offset + rel
		after := strings.TrimSpace(inner[end+len(closeTag):])
		if after == "" {
			return end
		}
		if strings.HasPrefix(after, "<instructions>") {
			return -1
		}
		if strings.HasPrefix(after, "<automation_id>") {
			if _, seen := fields["automation_id"]; !seen {
				return end
			}
			return -1
		}
		if strings.HasPrefix(after, "<current_time_iso>") {
			if _, seen := fields["current_time_iso"]; !seen {
				return end
			}
			return -1
		}
		offset = end + len(closeTag)
	}
}

func validCodexDelegationEnvelope(value string) bool {
	decoder := xml.NewDecoder(strings.NewReader(value))
	var rootSeen, sourceSeen, inputSeen bool
	var childName string
	var childText bytes.Buffer
	depth := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return rootSeen && depth == 0 && sourceSeen && inputSeen
		}
		if err != nil {
			return false
		}
		switch current := token.(type) {
		case xml.StartElement:
			depth++
			if current.Name.Space != "" || len(current.Attr) != 0 || (depth == 1 && current.Name.Local != "codex_delegation") || depth > 2 {
				return false
			}
			if depth == 1 {
				if rootSeen {
					return false
				}
				rootSeen = true
				continue
			}
			if current.Name.Local != "source_thread_id" && current.Name.Local != "input" {
				return false
			}
			childName = current.Name.Local
			childText.Reset()
		case xml.EndElement:
			if current.Name.Space != "" {
				return false
			}
			if depth == 2 {
				if current.Name.Local != childName || strings.TrimSpace(childText.String()) == "" {
					return false
				}
				if childName == "source_thread_id" {
					if sourceSeen {
						return false
					}
					sourceSeen = true
				} else {
					if inputSeen {
						return false
					}
					inputSeen = true
				}
				childName = ""
			}
			depth--
			if depth < 0 {
				return false
			}
		case xml.CharData:
			if depth == 2 {
				_, _ = childText.Write(current)
			} else if len(bytes.TrimSpace(current)) != 0 {
				return false
			}
		case xml.Comment:
			return false
		case xml.ProcInst, xml.Directive:
			return false
		}
	}
}

func (h *OpenAIGatewayHandler) acquireResponsesUserSlot(
	c *gin.Context,
	userID int64,
	userConcurrency int,
	apiKeyID int64,
	keyLimit int,
	reqStream bool,
	streamStarted *bool,
	reqLog *zap.Logger,
) (func(), bool) {
	defer requesttiming.Observe(c.Request.Context(), "user_queue")()
	ctx := c.Request.Context()
	userReleaseFunc, err := h.concurrencyHelper.AcquireUserSlotWithWait(c, userID, userConcurrency, apiKeyID, keyLimit, reqStream, streamStarted)
	if err != nil {
		reqLog.Warn("openai.user_slot_acquire_failed", zap.Error(err))
		h.handleConcurrencyError(c, err, "user", *streamStarted)
		return nil, false
	}
	return wrapReleaseOnDone(ctx, userReleaseFunc), true
}

// openAISlotAcquireResult 是账号槽位获取的三态结果。
type openAISlotAcquireResult int

const (
	openAISlotAcquireOK openAISlotAcquireResult = iota
	// openAISlotAcquireFailed：错误响应已写出，调用方直接 return。
	openAISlotAcquireFailed
	// openAISlotAcquireProfitVetoed：槽位获取成功后利润终检否决。槽位已释放、
	// 未写任何响应；调用方应经 recordOpenAIProfitVeto 把该账号加入本请求排除集
	// 后重新选号，全池耗尽由下一轮选号返回标准 no available accounts。
	openAISlotAcquireProfitVetoed
)

// openAIWSTurnPricing 持有 WebSocket 连接内「当前 turn」的计费定价时刻。
// 由 BeforeTurn 在每个 turn 开始时冻结，AfterTurn 的用量提交读取它；turn 在
// 连接内串行推进，互斥锁只为跨用量提交 goroutine 的读取安全。
//
// 零值语义（重要）：首轮准入由握手路径完成，不调用 BeforeTurn，因此首轮保持
// 零值并回退到 TurnStarted 记录的首轮开始时刻。后续 turn 在 response.create
// 写入上游前调用 BeforeTurn，按当时的利润门复核并冻结定价。绝不能用建连时刻
// 初始化，否则会把长连接的所有 turn 钉死在建连时的峰谷因子。
type openAIWSTurnPricing struct {
	mu sync.Mutex
	at time.Time
}

func (p *openAIWSTurnPricing) freeze(at time.Time) {
	p.mu.Lock()
	p.at = at
	p.mu.Unlock()
}

func (p *openAIWSTurnPricing) currentOr(fallback time.Time) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.at.IsZero() {
		return p.at
	}
	return fallback
}

// openAIWSTurnAPIKeyLookup 是后续 turn 重取 API Key 认证快照的入口
// （APIKeyService.GetByKey：经 L1/L2 认证缓存，未命中才回源）。
type openAIWSTurnAPIKeyLookup interface {
	GetByKey(ctx context.Context, key string) (*service.APIKey, error)
}

// openAIWSTurnBillingAPIKeys 按 turn 号保存每个 turn 计费用的 API Key 快照。
//
// API Key 认证快照只在建连时取一次。若连接内所有 turn 共用它，分组定价（倍率、
// 高峰、图片定价、利润门参数）会停留在建连时刻：管理员调价后，已打开的长连接
// 在客户端重连前一直按旧价计费、按旧售价过利润门，而 HTTP 请求每次都经认证缓存
// 取快照，缓存失效后即生效。
//
// 因此后续 turn 在 BeforeTurn（与 HTTP 请求进入认证中间件同位）经同一认证缓存
// 重取快照，只采用其中的分组，作为该 turn 利润门准入与用量计费共同的分组；用户、
// Key 限额、订阅仍沿用建连快照。只在同一把 Key、同一分组且平台与订阅类型未变时
// 采用：Key 换组或分组改平台/订阅类型不是调价，该连接按建连分组调度，继续按建连
// 快照计费；重取失败同样保留建连快照，不断连。
//
// 首轮沿用刚经认证中间件取得的建连快照；没有经过 BeforeTurn 的 turn 回退建连
// 快照。只保留当前与上一个 turn：下一 turn 的 BeforeTurn 先于上一 turn 的
// AfterTurn 执行时，上一 turn 仍取到自己的快照。
type openAIWSTurnBillingAPIKeys struct {
	mu   sync.Mutex
	keys map[int]*service.APIKey
}

// begin 在 BeforeTurn 重装利润门前调用：后续 turn 重取计费分组并按 turn 记下，
// 返回换入该分组的上下文供本 turn 的利润门使用。
func (k *openAIWSTurnBillingAPIKeys) begin(ctx context.Context, apiKeyService *service.APIKeyService, turn int, conn *service.APIKey) (context.Context, error) {
	turnKey := conn
	if turn > 1 && apiKeyService != nil {
		turnKey = refreshOpenAIWSTurnBillingAPIKey(ctx, apiKeyService, conn)
	}
	if turn > 1 && apiKeyService != nil && turnKey != nil && turnKey.GroupID != nil {
		terms, err := apiKeyService.CaptureAgentBillingTerms(ctx, turnKey.UserID, *turnKey.GroupID)
		if err != nil {
			return ctx, err
		}
		copyKey := *turnKey
		copyKey.AgentPricing = terms
		turnKey = &copyKey
	}
	k.set(turn, turnKey)
	if turnKey != nil {
		ctx = service.WithAgentBillingTerms(ctx, turnKey.AgentPricing)
	}
	return withOpenAIWSTurnBillingGroup(ctx, turnKey), nil
}

func (k *openAIWSTurnBillingAPIKeys) set(turn int, key *service.APIKey) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.keys == nil {
		k.keys = make(map[int]*service.APIKey, 2)
	}
	for t := range k.keys {
		if t < turn-1 {
			delete(k.keys, t)
		}
	}
	k.keys[turn] = key
}

func (k *openAIWSTurnBillingAPIKeys) forTurn(turn int, conn *service.APIKey) *service.APIKey {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key := k.keys[turn]; key != nil {
		return key
	}
	return conn
}

// refreshOpenAIWSTurnBillingAPIKey 返回本 turn 计费用的 API Key：分组取当前认证
// 快照，其余字段与建连快照共享。不满足采用条件时原样返回建连快照。
func refreshOpenAIWSTurnBillingAPIKey(ctx context.Context, lookup openAIWSTurnAPIKeyLookup, conn *service.APIKey) *service.APIKey {
	if lookup == nil || conn == nil || conn.Key == "" || conn.GroupID == nil || conn.Group == nil {
		return conn
	}
	latest, err := lookup.GetByKey(ctx, conn.Key)
	if err != nil || latest == nil || latest.ID != conn.ID || latest.GroupID == nil || *latest.GroupID != *conn.GroupID {
		return conn
	}
	group := latest.Group
	if group == nil || group.ID != conn.Group.ID ||
		group.Platform != conn.Group.Platform ||
		group.SubscriptionType != conn.Group.SubscriptionType {
		return conn
	}
	turnKey := *conn
	turnKey.Group = group
	return &turnKey
}

// withOpenAIWSTurnBillingGroup 把本 turn 的计费分组换进认证分组上下文，使利润门
// 的售价与本 turn 计费同源。上下文里没有同 ID 的认证分组时不改动。
func withOpenAIWSTurnBillingGroup(ctx context.Context, turnKey *service.APIKey) context.Context {
	if turnKey == nil || turnKey.Group == nil {
		return ctx
	}
	current, ok := ctx.Value(ctxkey.Group).(*service.Group)
	if !ok || current == nil || current == turnKey.Group || current.ID != turnKey.Group.ID {
		return ctx
	}
	return context.WithValue(ctx, ctxkey.Group, turnKey.Group)
}

// recordOpenAIProfitVeto 记录 OpenAI 侧选号循环的一次利润门终检否决：把账号
// 加入本请求排除集并递增否决计数。返回 false 表示否决次数已达
// maxProfitVetoAttempts，调用方必须停止重选并按「无可用账号」终止。
//
// OpenAI 路径用的是各自的 failedAccountIDs map + for 循环（不是 FailoverState），
// 这里用一个独立计数器复用同一上限语义。上限是必需的：WaitPlan 分支先阻塞
// 排队（sticky 45s / fallback 30s）拿到槽位才终检，无上限重选会把单次请求的
// 延迟放大到 N × WaitPlan.Timeout。
func recordOpenAIProfitVeto(failedAccountIDs map[int64]struct{}, accountID int64, vetoCount *int) bool {
	failedAccountIDs[accountID] = struct{}{}
	*vetoCount++
	return *vetoCount < maxProfitVetoAttempts
}

// handleOpenAIProfitVetoExhausted 在利润否决预算耗尽时写出错误响应。
// 与 acquireResponsesAccountSlot 内部的 no-available-accounts 失败分支同形，
// 保证同一调用方在两条路径上拿到一致的响应格式。
func (h *OpenAIGatewayHandler) handleOpenAIProfitVetoExhausted(
	c *gin.Context,
	streamStarted bool,
	reqLog *zap.Logger,
	vetoCount int,
) {
	reqLog.Warn("openai.profit_veto_attempts_exhausted", zap.Int("profit_veto_count", vetoCount))
	markOpsRoutingCapacityLimited(c)
	h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error", profitVetoExhaustedMessage, streamStarted)
}

func (h *OpenAIGatewayHandler) acquireResponsesAccountSlot(
	c *gin.Context,
	groupID *int64,
	sessionHash string,
	selection *service.AccountSelectionResult,
	reqStream bool,
	streamStarted *bool,
	reqLog *zap.Logger,
) (func(), openAISlotAcquireResult) {
	return h.acquireOpenAIAccountSlot(c, groupID, sessionHash, selection, reqStream, streamStarted, reqLog, nil)
}

type openAISlotErrorWriter func(status int, errType, code, message string)

// acquireOpenAIAccountSlot centralizes scheduler selection admission. The
// optional error writer lets non-Responses endpoints retain their wire format
// while sharing the same WaitPlan, cancellation, and release semantics.
func (h *OpenAIGatewayHandler) acquireOpenAIAccountSlot(
	c *gin.Context,
	groupID *int64,
	sessionHash string,
	selection *service.AccountSelectionResult,
	reqStream bool,
	streamStarted *bool,
	reqLog *zap.Logger,
	writeError openAISlotErrorWriter,
) (func(), openAISlotAcquireResult) {
	defer requesttiming.Observe(c.Request.Context(), "account_queue")()
	if writeError == nil {
		writeError = func(status int, errType, code, message string) {
			h.handleStreamingAwareErrorWithCode(c, status, errType, code, message, *streamStarted, false)
		}
	}
	if selection == nil || selection.Account == nil {
		markOpsRoutingCapacityLimited(c)
		writeError(http.StatusServiceUnavailable, "api_error", "", "No available accounts")
		return nil, openAISlotAcquireFailed
	}

	// 终检与准入后绑定使用选号结果携带的门：composite 等跨分组调度解析出的
	// 门只存在于调度栈的局部 ctx，必须经选号结果重放到本函数的 ctx 上。
	ctx := service.ContextWithSelectionProfitGate(c.Request.Context(), selection)
	ctx = service.ContextWithSelectionPriorityRequest(ctx, selection)
	c.Request = c.Request.WithContext(service.ContextWithSelectionPriorityRequest(c.Request.Context(), selection))
	checkLatency := func(release func()) bool {
		if !service.OpenAISameAccountRetryAdmissible(ctx, selection.Account.ID) {
			if release != nil {
				release()
			}
			writeError(http.StatusServiceUnavailable, "api_error", "", "Same-account retry is no longer available")
			return false
		}
		if denied := h.gatewayService.CheckPriorityLatencySelection(ctx, selection); denied != nil {
			if release != nil {
				release()
			}
			c.Header("Retry-After", "5")
			writeError(http.StatusServiceUnavailable, "temporarily_unavailable", "latency_penalty", "Latency scheduling is temporarily unavailable; retry after 5 seconds")
			return false
		}
		return true
	}
	if !checkLatency(selection.ReleaseFunc) {
		return nil, openAISlotAcquireFailed
	}
	account := selection.Account
	if selection.Acquired {
		latest, vetoed, reason := h.gatewayService.ProfitControlVetoLatest(ctx, account)
		if vetoed {
			if selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			reqLog.Debug("openai.account_slot_profit_vetoed", zap.Int64("account_id", account.ID), zap.String("reason", reason))
			return nil, openAISlotAcquireProfitVetoed
		}
		account = latest
		selection.Account = latest
		if !checkLatency(selection.ReleaseFunc) {
			return nil, openAISlotAcquireFailed
		}
		// 调度器已抢槽路径无门时由选号内部完成 eager 绑定；门下选号内部
		// 推迟绑定，这里在终检通过后补准入后绑定。
		if selection.ProfitGateActive() {
			if err := h.gatewayService.BindStickySessionAfterProfitAdmission(ctx, groupID, sessionHash, account.ID); err != nil {
				reqLog.Warn("openai.bind_sticky_session_after_profit_admission_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			}
		}
		return wrapReleaseOnDone(ctx, selection.ReleaseFunc), openAISlotAcquireOK
	}
	if selection.WaitPlan == nil {
		markOpsRoutingCapacityLimited(c)
		writeError(http.StatusServiceUnavailable, "api_error", "", "No available accounts")
		return nil, openAISlotAcquireFailed
	}

	fastReleaseFunc, fastAcquired, err := h.concurrencyHelper.TryAcquireAccountSlot(
		ctx,
		account.ID,
		selection.WaitPlan.MaxConcurrency,
	)
	if err != nil {
		reqLog.Warn("openai.account_slot_quick_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		status, errType, code, message := concurrencyErrorResponse(err, "account")
		writeError(status, errType, code, message)
		return nil, openAISlotAcquireFailed
	}
	if fastAcquired {
		// 分组利润控制：快速抢槽成功后终检。选号与抢槽之间账号
		// 倍率可能刷新，越线则释放槽位交由调用方排除重选，不绑定粘连。
		latest, vetoed, reason := h.gatewayService.ProfitControlVetoLatest(ctx, account)
		if vetoed {
			if fastReleaseFunc != nil {
				fastReleaseFunc()
			}
			reqLog.Debug("openai.account_slot_profit_vetoed", zap.Int64("account_id", account.ID), zap.String("reason", reason))
			return nil, openAISlotAcquireProfitVetoed
		}
		account = latest
		selection.Account = latest
		if !checkLatency(fastReleaseFunc) {
			return nil, openAISlotAcquireFailed
		}
		if err := h.gatewayService.BindStickySessionAfterProfitAdmission(ctx, groupID, sessionHash, account.ID); err != nil {
			reqLog.Warn("openai.bind_sticky_session_after_profit_admission_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		}
		return wrapReleaseOnDone(ctx, fastReleaseFunc), openAISlotAcquireOK
	}

	canWait, waitErr := h.concurrencyHelper.IncrementAccountWaitCount(ctx, account.ID, selection.WaitPlan.MaxWaiting)
	if waitErr != nil {
		reqLog.Warn("openai.account_wait_counter_increment_failed", zap.Int64("account_id", account.ID), zap.Error(waitErr))
	} else if !canWait {
		reqLog.Info("openai.account_wait_queue_full",
			zap.Int64("account_id", account.ID),
			zap.Int("max_waiting", selection.WaitPlan.MaxWaiting),
		)
		writeError(http.StatusTooManyRequests, "rate_limit_error", gatewayQueueFullCode, "Too many pending requests, please retry later")
		return nil, openAISlotAcquireFailed
	}

	accountWaitCounted := waitErr == nil && canWait
	releaseWait := func() {
		if accountWaitCounted {
			h.concurrencyHelper.DecrementAccountWaitCount(ctx, account.ID)
			accountWaitCounted = false
		}
	}
	defer releaseWait()

	accountReleaseFunc, err := h.concurrencyHelper.AcquireAccountSlotWithWaitTimeout(
		c,
		account.ID,
		selection.WaitPlan.MaxConcurrency,
		selection.WaitPlan.Timeout,
		reqStream,
		streamStarted,
	)
	if err != nil {
		groupFailover := service.APIKeyGroupFailoverFromContext(c.Request.Context())
		var capacityErr *ConcurrencyError
		if errors.As(err, &capacityErr) && capacityErr.IsTimeout && groupFailover.GroupRetryDue() && groupFailover.CapacityMiss(c.Request.Context()) {
			reqLog.Info("openai.group_failover_queue_timeout", zap.Int64("account_id", account.ID))
			return nil, openAISlotAcquireFailed
		}
		reqLog.Warn("openai.account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		status, errType, code, message := concurrencyErrorResponse(err, "account")
		writeError(status, errType, code, message)
		return nil, openAISlotAcquireFailed
	}

	// Slot acquired: no longer waiting in queue.
	releaseWait()
	// 分组利润控制：WaitPlan 排队成功后终检。排队期间账号倍率
	// 可能上调，越线则释放槽位交由调用方排除重选，不绑定粘连。
	latest, vetoed, reason := h.gatewayService.ProfitControlVetoLatest(ctx, account)
	if vetoed {
		if accountReleaseFunc != nil {
			accountReleaseFunc()
		}
		reqLog.Debug("openai.account_slot_profit_vetoed", zap.Int64("account_id", account.ID), zap.String("reason", reason))
		return nil, openAISlotAcquireProfitVetoed
	}
	account = latest
	selection.Account = latest
	if !checkLatency(accountReleaseFunc) {
		return nil, openAISlotAcquireFailed
	}
	if err := h.gatewayService.BindStickySessionAfterProfitAdmission(ctx, groupID, sessionHash, account.ID); err != nil {
		reqLog.Warn("openai.bind_sticky_session_after_profit_admission_failed", zap.Int64("account_id", account.ID), zap.Error(err))
	}
	return wrapReleaseOnDone(ctx, accountReleaseFunc), openAISlotAcquireOK
}

// ResponsesWebSocket handles OpenAI Responses API WebSocket ingress endpoint
// GET /openai/v1/responses (Upgrade: websocket)
func (h *OpenAIGatewayHandler) ResponsesWebSocket(c *gin.Context) {
	if c.GetHeader("X-Image-Usage") != "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "X-Image-Usage is supported only by /v1/images/generations and /v1/images/edits")
		return
	}

	if !isOpenAIWSUpgradeRequest(c.Request) {
		h.errorResponse(c, http.StatusUpgradeRequired, "invalid_request_error", "WebSocket upgrade required (Upgrade: websocket)")
		return
	}
	setOpenAIClientTransportWS(c)

	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}

	reqLog := requestLogger(
		c,
		"handler.openai_gateway.responses_ws",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
		zap.Bool("openai_ws_mode", true),
	)
	if !h.ensureResponsesDependencies(c, reqLog) {
		return
	}
	reqLog.Info("openai.websocket_ingress_started")
	clientIP := ip.GetClientIP(c)
	userAgent := strings.TrimSpace(c.GetHeader("User-Agent"))
	clientLifecycleCtx := c.Request.Context()
	ctx := clientLifecycleCtx
	maxIngressConnections := 0
	if h.cfg != nil {
		maxIngressConnections = h.cfg.Gateway.OpenAIWS.MaxIngressConnectionsPerAPIKey
	}
	ingressLease, ingressLeaseAcquired, ingressLeaseErr := h.concurrencyHelper.AcquireOpenAIWSIngressLease(ctx, apiKey.ID, maxIngressConnections)
	if ingressLeaseErr != nil {
		reqLog.Error("openai.websocket_ingress_lease_acquire_failed", zap.Error(ingressLeaseErr))
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "WebSocket ingress capacity is temporarily unavailable")
		return
	}
	if !ingressLeaseAcquired {
		reqLog.Info("openai.websocket_ingress_capacity_rejected", zap.Int("max_ingress_connections_per_api_key", maxIngressConnections))
		c.Header("Retry-After", "5")
		h.errorResponse(c, http.StatusTooManyRequests, "rate_limit_error", "Too many open WebSocket connections, please retry later")
		return
	}
	if ingressLease != nil {
		defer ingressLease.Release()
		ctx = ingressLease.Context()
	}
	userLease, userAcquired, userLeaseErr := h.concurrencyHelper.AcquireOpenAIWSUserIngressLease(ctx, subject.UserID, maxIngressConnections)
	if userLeaseErr != nil {
		if ingressLease != nil {
			ingressLease.Release()
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "WebSocket ingress capacity is temporarily unavailable")
		return
	}
	if !userAcquired {
		if ingressLease != nil {
			ingressLease.Release()
		}
		c.Header("Retry-After", "5")
		h.errorResponse(c, http.StatusTooManyRequests, "rate_limit_error", "Too many open WebSocket connections for user")
		return
	}
	if userLease != nil {
		defer userLease.Release()
		ctx = userLease.Context()
	}
	c.Request = c.Request.WithContext(ctx)

	clientReadLimit := service.ResolveOpenAIWSClientReadLimitBytes(h.cfg)
	service.SetOpenAIWSClientMaxMessageBytesHeader(c.Writer.Header(), clientReadLimit)
	wsConn, err := coderws.Accept(c.Writer, c.Request, &coderws.AcceptOptions{
		CompressionMode: coderws.CompressionContextTakeover,
	})
	if err != nil {
		reqLog.Warn("openai.websocket_accept_failed",
			zap.Error(err),
			zap.String("client_ip", clientIP),
			zap.String("request_user_agent", userAgent),
			zap.String("upgrade_header", strings.TrimSpace(c.GetHeader("Upgrade"))),
			zap.String("connection_header", strings.TrimSpace(c.GetHeader("Connection"))),
			zap.String("sec_websocket_version", strings.TrimSpace(c.GetHeader("Sec-WebSocket-Version"))),
			zap.Bool("has_sec_websocket_key", strings.TrimSpace(c.GetHeader("Sec-WebSocket-Key")) != ""),
		)
		return
	}
	defer func() {
		_ = wsConn.CloseNow()
	}()
	wsConn.SetReadLimit(clientReadLimit)
	ctx = service.WithOpenAIWSAudio(ctx, clientReadLimit)
	audioCtx := ctx
	c.Request = c.Request.WithContext(ctx)

	firstMessageTimeout := service.ResolveOpenAIWSClientFirstMessageTimeout(h.cfg)
	msgType, firstMessage, firstFrameArrivedAt, err := service.ReadOpenAIWSClientMessageWithArrival(
		ctx,
		wsConn,
		firstMessageTimeout,
		coderws.StatusPolicyViolation,
		"missing first response.create message",
	)
	if err != nil {
		if errors.Is(context.Cause(ctx), service.ErrOpenAIWSIngressLeaseLost) {
			reqLog.Warn("openai.websocket_ingress_lease_lost_before_first_message", zap.Error(err))
			closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "websocket ingress capacity lease lost; please reconnect")
			return
		}
		closeStatus, closeReason := summarizeWSCloseErrorForLog(err)
		var localClose *service.OpenAIWSClientCloseError
		closedByServer := errors.As(err, &localClose)
		if closedByServer {
			closeStatus = fmt.Sprintf("%d(%s)", int(localClose.StatusCode()), localClose.StatusCode().String())
			closeReason = localClose.Reason()
		}
		reason := "read_error"
		peerCloseStatus := coderws.CloseStatus(err)
		peerDisconnected := errors.Is(err, io.EOF) || peerCloseStatus == coderws.StatusNormalClosure || peerCloseStatus == coderws.StatusGoingAway
		switch {
		case closedByServer && localClose.StatusCode() == coderws.StatusPolicyViolation && errors.Is(err, context.DeadlineExceeded):
			reason = "first_message_timeout"
		case peerDisconnected:
			reason = "peer_disconnected"
		case errors.Is(err, context.Canceled):
			reason = "request_canceled"
		}
		fields := []zap.Field{
			zap.Error(err),
			zap.String("client_ip", clientIP),
			zap.String("close_status", closeStatus),
			zap.String("close_reason", closeReason),
			zap.Duration("read_timeout", firstMessageTimeout),
			zap.String("reason", reason),
		}
		if reason == "peer_disconnected" || reason == "request_canceled" {
			reqLog.Info("openai.websocket_read_first_message_failed", fields...)
		} else {
			reqLog.Warn("openai.websocket_read_first_message_failed", fields...)
		}
		if !closedByServer && peerCloseStatus == -1 && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
			closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "missing first response.create message")
		}
		return
	}
	if msgType != coderws.MessageText && msgType != coderws.MessageBinary {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "unsupported websocket message type")
		return
	}
	session := openAIWSDispatch{deadline: time.Now().Add(time.Hour), identity: &openAIWSCyberIdentityBinding{}}
	for {
		c.Request = c.Request.WithContext(audioCtx)
		h.dispatchResponsesWS(c, wsConn, apiKey, subject, reqLog, clientLifecycleCtx, clientIP, userAgent, firstMessage, firstFrameArrivedAt, &session)
		if session.next == nil {
			return
		}
		firstMessage, firstFrameArrivedAt = session.next, session.arrived
		session.next = nil
		session.offset++
		apiKey = refreshOpenAIWSTurnBillingAPIKey(audioCtx, h.apiKeyService, apiKey)
	}
}

type openAIWSDispatch struct {
	next              []byte
	arrived, deadline time.Time
	offset            int
	identity          *openAIWSCyberIdentityBinding
}

// Native ingress owns the entire connection. A portable HTTP bridge frame
// returns here after settlement, so all attempt-scoped defers run before reuse.
func (h *OpenAIGatewayHandler) dispatchResponsesWS(c *gin.Context, wsConn *coderws.Conn, apiKey *service.APIKey, subject middleware2.AuthSubject, reqLog *zap.Logger, clientLifecycleCtx context.Context, clientIP, userAgent string, firstMessage []byte, firstFrameArrivedAt time.Time, session *openAIWSDispatch) {
	ctx := c.Request.Context()
	audioCtx := ctx
	var err error
	firstTurnStartedAt := requesttiming.Now(ctx)
	if !gjson.ValidBytes(firstMessage) {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "invalid JSON payload")
		return
	}
	if openaivideo.HasBridgeFileReference(firstMessage) {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "Staged video requires non-streaming POST /v1/responses")
		return
	}
	if middleware2.CheckGroupSubagentFrame(c, firstMessage) {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, middleware2.GroupSubagentsBlockedMessage)
		return
	}
	if result := middleware2.CheckGroupCodexClientFrame(c, firstMessage); result.Enabled && !result.Matched {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, middleware2.GroupCodexClientMessage(result))
		return
	}
	reqModel := strings.TrimSpace(gjson.GetBytes(firstMessage, "model").String())
	if reqModel == "" {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "model is required in first response.create payload")
		return
	}
	service.SetOpenAIWSRecoveryPrincipal(c, subject.UserID, apiKey.ID)
	shadowSession := h.gatewayService.GenerateSessionHashWithFallback(c, firstMessage,
		openAIWSIngressFallbackSessionSeed(subject.UserID, apiKey.ID, apiKey.GroupID))
	ctx, firstMessage = h.gatewayService.RestoreOpenAIReadableShadow(ctx, c, firstMessage, shadowSession)
	ctx = h.gatewayService.WithOpenAIMediaRequest(ctx, firstMessage)
	ctx, err = h.gatewayService.BindOpenAIMediaFiles(ctx, apiKey.UserID, firstMessage)
	if err != nil {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "Referenced media file unavailable")
		return
	}
	c.Request = c.Request.WithContext(ctx)
	if err := h.gatewayService.CheckAPIKeyLongContext(c.Request.Context(), apiKey, firstMessage, reqModel, service.MapAPIKeyModel(apiKey, reqModel)); err != nil {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		rejectAPIKeyLongContextWS(wsConn, err)
		return
	}
	// Start the connection's single frame reader after the temporary
	// first-message reader has joined and before the first key queue wait, so a
	// client that leaves during admission is observed instead of blocking the
	// wait until its timeout. The ingress service reuses this same reader.
	service.EnsureOpenAIWSIngressReader(c, wsConn)
	// 分组级模型白名单：首帧校验客户端模型，不通过则关闭连接并标记运维原因。
	// 必须在合成路由解析和上游模型映射之前执行。
	// 与 HTTP 准入一致：帧内重复 model 键/大小写变体可能被上游按末值绑定，
	// 全部候选值逐一校验，任一未命中即拒绝。同一快照同时作为本轮队列复核的
	// 不可变权限，等待 worker 不读取 Gin 上下文。
	firstTurnQueuePermissions := openAIWSQueueTurnPermissions(reqModel, firstMessage)
	firstTurnQueuePermissions.Models = service.APIKeyModelCandidates(apiKey, firstTurnQueuePermissions.Models)
	firstFrameModels := firstTurnQueuePermissions.Models
	if blocked := blockedModelAllowlistCandidate(apiKey.Group, firstTurnQueuePermissions.Models); blocked != "" {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
		middleware2.MarkIngressRejected(c, middleware2.IngressRejectModelNotAllowed)
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, fmt.Sprintf("Model %q is not available for this group", blocked))
		return
	}
	// 用户在分组内的禁用模型：与 HTTP 准入同一口径，首帧命中即关闭连接。
	if denied := service.FirstUserGroupDeniedModel(apiKey.DeniedModelsInGroup(), firstFrameModels); denied != "" {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
		middleware2.MarkIngressRejected(c, middleware2.IngressRejectModelNotAllowed)
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, fmt.Sprintf("Model %q is not available for your account in this group", denied))
		return
	}
	// 帧内重复字段（model、service_tier、reasoning.effort 等，含大小写变体与
	// 嵌套对象）会让计费/策略读到的首个值与上游实际绑定的值分叉；取值相同也不
	// 放行，因为网关的 sjson 改写只动首个（GHSA-p3r4-jcm3-2hph）。与 HTTP 入口
	// （RejectConflictingRequestFields）同一规则，对所有分组生效。放在白名单
	// 之后，白名单的拒绝原因保持不变。
	if field, conflict := requestmodel.ConflictingField("application/json", firstMessage); conflict {
		middleware2.MarkIngressRejected(c, middleware2.IngressRejectConflictingRequestFields)
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, fmt.Sprintf("response.create payload declares field %.64q more than once", field))
		return
	}
	// Keep the client model in the frame for admission, response identity and usage.
	// Apply the resolved upstream model through MapRequestModel on every turn.
	wsRouteModel := service.MapAPIKeyModel(apiKey, reqModel)
	if wsRouteModel != reqModel {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.RequestedPublicModel, reqModel))
	}
	if apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite {
		decision, resolveErr := h.compositeResolver.Resolve(c.Request.Context(), apiKey.Group.ID, wsRouteModel, service.CompositeRouteEndpointResponses)
		if resolveErr != nil {
			reqLog.Error("openai.websocket_composite_route_failed", zap.Error(resolveErr))
			closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "Failed to resolve composite model route")
			return
		}
		if decision.OAuthAmbiguous() {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
			closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, decision.AmbiguousMessage())
			return
		}
		if decision.Matched {
			if strings.TrimSpace(decision.TargetPlatform) == "" && len(decision.CandidatePlatforms) > 0 {
				wsCandidates := make([]string, 0, len(decision.CandidatePlatforms))
				for _, candidate := range decision.CandidatePlatforms {
					if isResponsesWebSocketCompositePlatform(candidate) {
						wsCandidates = append(wsCandidates, candidate)
					}
				}
				if len(wsCandidates) == 0 {
					closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "Responses WebSocket API only supports OpenAI-compatible models for composite groups")
					return
				}
				if len(wsCandidates) == 1 {
					decision.Source = service.CompositeRouteSourceAccount
					decision.TargetPlatform = wsCandidates[0]
					decision.CandidatePlatforms = nil
					if strings.TrimSpace(decision.UpstreamModel) == "" {
						decision.UpstreamModel = decision.PublicModel
					}
				} else {
					decision.CandidatePlatforms = wsCandidates
				}
			}
			c.Request = c.Request.WithContext(service.WithCompositeRouteDecision(c.Request.Context(), decision))
			if upstreamModel := strings.TrimSpace(decision.UpstreamModel); upstreamModel != "" {
				wsRouteModel = upstreamModel
			}
		}
	}
	ctx = c.Request.Context()
	if apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite {
		if _, isPool := compositeAccountPoolCandidates(c); !isPool {
			if platform, ok := service.ResolvedTargetPlatformFromContext(ctx); !ok || !isResponsesWebSocketCompositePlatform(platform) {
				closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "Responses WebSocket API only supports OpenAI-compatible models for composite groups")
				return
			}
		}
	}
	previousResponseID := strings.TrimSpace(gjson.GetBytes(firstMessage, "previous_response_id").String())
	previousResponseIDKind := service.ClassifyOpenAIPreviousResponseIDKind(previousResponseID)
	if previousResponseID != "" && previousResponseIDKind == service.OpenAIPreviousResponseIDKindMessageID {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "previous_response_id must be a response.id (resp_*), not a message id")
		return
	}
	firstMessageToolCoverage := service.AnalyzeToolCallOutputContextCoverageBytes(firstMessage)
	previousResponseCanMove := !firstMessageToolCoverage.HasFunctionCallOutput || firstMessageToolCoverage.ContextCoversAllCallIDs
	reqLog = reqLog.With(
		zap.Bool("ws_ingress", true),
		zap.String("session_initial_model", reqModel),
		zap.Bool("has_previous_response_id", previousResponseID != ""),
		zap.String("previous_response_id_kind", previousResponseIDKind),
	)
	setOpsRequestContext(c, reqModel, true)
	bindOpenAIPriorityObservation(c, apiKey.GroupID, reqModel, firstMessage)
	c.Request = c.Request.WithContext(service.WithUpstreamEffectiveEffort(c.Request.Context(), firstMessage))
	ctx = c.Request.Context()
	setOpsEndpointContext(c, "", int16(service.RequestTypeWSV2))
	service.BeginOpsStreamTurn(c, session.offset+1)

	// Connection-wide audit identity survives proxy restarts/failover, whose
	// transport-local turn counters restart at 1. Replays keep the current
	// state; only newly received follow-up frames advance this counter.
	moderationLogicalTurn := session.offset + 1
	c.Set(securityAuditWSTurnContextKey, moderationLogicalTurn)
	if decision := h.checkSecurityAuditStage(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, reqModel, firstMessage, "first_turn"); decision != nil && !decision.AllowNextStage {
		writeSecurityAuditWSError(ctx, wsConn, decision)
		closeOpenAIClientWS(wsConn, securityAuditWSCloseStatus(decision), securityAuditWSCloseReason(decision))
		return
	}

	imageIntent := firstTurnQueuePermissions.Capabilities&service.APIKeyQueueCapabilityImageGeneration != 0
	if imageIntent {
		ctx = service.WithOpenAIImageGenerationRequest(ctx, reqModel, firstMessage)
		c.Request = c.Request.WithContext(ctx)
	}
	if imageIntent && !service.GroupAllowsImageGeneration(apiKey.Group) {
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, service.ImageGenerationPermissionMessage())
		return
	}

	cyberSessionBlockEnabled, _ := h.gatewayService.CyberSessionBlockRuntime(c.Request.Context())
	cyberSessionIdentityStrict := cyberSessionBlockEnabled && h.gatewayService.CyberSessionIdentityStrictEnabled(c.Request.Context())
	cyberIdentityBinding := session.identity
	firstIdentityDecision := cyberIdentityBinding.resolve(apiKey.ID, c, firstMessage, cyberSessionBlockEnabled, cyberSessionIdentityStrict)
	observeOpenAICyberSessionIdentity(firstIdentityDecision.observed, firstIdentityDecision.reject, firstIdentityDecision.identitySwap)
	if firstIdentityDecision.reject {
		metadata := cyberIdentityRejectionMetadata(firstIdentityDecision)
		writeCyberSessionIdentityRejectedWSError(c.Request.Context(), wsConn, metadata)
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "invalid or conflicting session identity")
		h.enqueueCyberSessionIdentityRejectedOpsEntry(c, apiKey, reqModel, metadata)
		return
	}
	if cyberBlockKey := h.findBlockedCyberSessionForRequest(c, apiKey, firstIdentityDecision.effective, firstMessage); cyberBlockKey != "" {
		writeCyberSessionBlockedWSError(c.Request.Context(), wsConn)
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "session blocked by cyber-security policy")
		h.enqueueCyberSessionBlockedOpsEntry(c, apiKey, reqModel, cyberBlockKey)
		return
	}
	cyberBlockedThisConn := false
	cyberBlockPendingAfterFailover := false
	var cyberTurnBodiesMu sync.Mutex
	cyberTurnBodies := make(map[int]openAIWSCyberTurnContext)
	resetCyberTurnBodies := func(payload []byte, identity service.CyberSessionIdentityResolution) {
		cyberTurnBodiesMu.Lock()
		clear(cyberTurnBodies)
		cyberTurnBodies[1] = openAIWSCyberTurnContext{body: append([]byte(nil), payload...), identity: identity}
		cyberTurnBodiesMu.Unlock()
	}
	setCyberTurnBody := func(turn int, payload []byte, identity service.CyberSessionIdentityResolution) {
		cyberTurnBodiesMu.Lock()
		cyberTurnBodies[turn] = openAIWSCyberTurnContext{
			body:     append([]byte(nil), payload...),
			identity: identity,
		}
		cyberTurnBodiesMu.Unlock()
	}
	takeCyberTurnBody := func(turn int) openAIWSCyberTurnContext {
		cyberTurnBodiesMu.Lock()
		turnContext := cyberTurnBodies[turn]
		delete(cyberTurnBodies, turn)
		cyberTurnBodiesMu.Unlock()
		return turnContext
	}

	// 解析渠道级模型映射
	channelMappingWS, _ := h.gatewayService.ResolveChannelMappingAndRestrict(ctx, apiKey.GroupID, wsRouteModel)
	if compositePoolAttemptPolicyApplies(c, apiKey) {
		channelMappingWS = service.ChannelMappingResult{MappedModel: wsRouteModel}
	}
	wsForwardModel := openAIChannelForwardModel(channelMappingWS, wsRouteModel)
	if err := h.gatewayService.CheckAPIKeyLongContext(ctx, apiKey, firstMessage, reqModel, wsRouteModel, wsForwardModel); err != nil {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		rejectAPIKeyLongContextWS(wsConn, err)
		return
	}

	var currentUserRelease func()
	var currentAccountRelease func()
	releaseAccountSlot := func() {
		if currentAccountRelease != nil {
			currentAccountRelease()
			currentAccountRelease = nil
		}
	}
	releaseTurnSlots := func() {
		releaseAccountSlot()
		if currentUserRelease != nil {
			currentUserRelease()
			currentUserRelease = nil
		}
	}
	// 必须尽早注册，确保任何 early return 都能释放已获取的并发槽位。
	defer releaseTurnSlots()

	// 首轮准入携带本轮的不可变权限快照；failover 重入复用同一 ctx 链条。
	ctx = service.WithAPIKeyQueueRequestPermissions(ctx, firstTurnQueuePermissions)
	userReleaseFunc, userAcquired, err := admitOpenAIWSTurn(h.concurrencyHelper, ctx, c, subject.UserID, subject.Concurrency, apiKey.ID, apiKey.ConcurrencyLimit)
	if err != nil {
		closeOpenAIWSAdmissionError(wsConn, reqLog, "openai.websocket_user_slot_acquire_failed", err)
		return
	}
	if !userAcquired {
		closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "too many concurrent requests, please retry later")
		return
	}
	// WS forwarding owns cancellation and joins upstream cleanup before
	// AfterTurn releases slots. Releasing on ctx.Done would undercount drains.
	currentUserRelease = userReleaseFunc
	ensureUserSlotHeld := func() bool {
		if currentUserRelease != nil {
			return true
		}
		userReleaseFunc, userAcquired, err := admitOpenAIWSTurn(h.concurrencyHelper, ctx, c, subject.UserID, subject.Concurrency, apiKey.ID, apiKey.ConcurrencyLimit)
		if err != nil {
			closeOpenAIWSAdmissionError(wsConn, reqLog, "openai.websocket_user_slot_reacquire_failed", err)
			return false
		}
		if !userAcquired {
			closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "too many concurrent requests, please retry later")
			return false
		}
		currentUserRelease = userReleaseFunc
		return true
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	requestPlatform := openAICompatibleRequestPlatform(ctx, apiKey)
	requiredTransport := service.OpenAIUpstreamTransportResponsesWebsocketV2Ingress
	if session.offset > 0 {
		requiredTransport = service.OpenAIUpstreamTransportResponsesWebsocketV2HTTPBridgeFallback
	}
	if requestPlatform == service.PlatformGrok {
		requiredTransport = service.OpenAIUpstreamTransportHTTPSSE
	}
	if err := h.checkRegionalBillingEligibility(ctx, apiKey, subscription); err != nil {
		reqLog.Info("openai.websocket_billing_eligibility_check_failed", zap.Error(err))
		writeWSBillingError(ctx, wsConn, err)
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, openAIBillingCloseReason(err))
		return
	}

	// 余额模式在途预留（会话级）：按首帧估算一次，会话期间续期；每轮计费任务接管引用，
	// 会话结束且所有轮次扣减落地后释放。
	inflightCtx, inflightDone, inflightErr := reserveInflightBalanceCtx(ctx, h.billingCacheService, h.gatewayService, apiKey, subscription, tokenInflightEstimate(reqModel, firstMessage))
	if inflightErr != nil {
		reqLog.Info("openai.websocket_inflight_reservation_rejected", zap.Error(inflightErr))
		writeWSBillingError(ctx, wsConn, inflightErr)
		closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "billing check failed")
		return
	}
	defer inflightDone()
	ctx = inflightCtx

	// The Redis estimate above is connection-scoped. Each personal debit
	// consumes its own SQL lease, including overlapping billing callbacks.
	personalTurns := service.NewPersonalBillingTurns(ctx)
	defer personalTurns.Close()

	// A WebSocket may outlive a key's remaining spending window. Recheck
	// after acquiring turn slots, including the first account-selection wait.
	// Restrict this extra check to the opt-in mode so standard-mode RPM checks
	// are not charged a second time for the same request.
	checkSimpleModeTurnBilling := func(turnBillingCtx context.Context) error {
		if h.gatewayService.RegionalFundsReadiness() == nil && (h.cfg == nil || h.cfg.RunMode != config.RunModeSimple || !h.cfg.SimpleModeKeyRateLimitEnabled) {
			return nil
		}
		if err := h.checkRegionalBillingEligibility(turnBillingCtx, apiKey, subscription); err != nil {
			return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, openAIBillingCloseReason(err), err)
		}
		return nil
	}

	sessionHash := h.gatewayService.GenerateSessionHashWithFallback(
		c,
		firstMessage,
		openAIWSIngressFallbackSessionSeed(subject.UserID, apiKey.ID, apiKey.GroupID),
	)
	ctx = h.gatewayService.WithOpenAIWSAgentRecovery(ctx, c, firstMessage, sessionHash, wsForwardModel)
	ctx = service.WithOpenAIGuardianParentAffinity(ctx, c, firstMessage, reqModel)
	if next, clean, changed, rebuildErr := h.gatewayService.PrepareOpenAI409ReadableContinuation(ctx, c, firstMessage, sessionHash, wsForwardModel); rebuildErr != nil {
		h.handleOpenAIWSAgentRecoveryError(ctx, wsConn, rebuildErr, c)
		return
	} else if changed {
		ctx, firstMessage, previousResponseID = next, clean, ""
		ctx = service.ResetOpenAIWSReadableProviderSession(ctx, c)
		c.Request = c.Request.WithContext(ctx)
	}
	maxAccountSwitches := h.maxAccountSwitches
	switchCount := 0
	opsTurnOffset := session.offset
	var forbiddenBudget grokForbiddenFailoverBudget
	profitVetoCount := 0
	failedAccountIDs := make(map[int64]struct{})
	sameAccountRetryCount := make(map[int64]int)
	var lastFailoverErr *service.UpstreamFailoverError
	var rpmAdmission openAIRPMAdmission
	var oauth429FailoverState service.OpenAIOAuth429FailoverState
	wsAttemptMessage := append([]byte(nil), firstMessage...)
	initialDispatchStarted := false
	wsSameAccountRetryExpired := false
	waitForWSSameAccountRetry := func(account *service.Account, failoverErr *service.UpstreamFailoverError) bool {
		wsSameAccountRetryExpired = false
		if !service.OpenAIWSAgentRecoveryCanRetry(ctx) {
			return false
		}
		if !service.OpenAIWSIngressCanFailover(ctx, c) {
			return false
		}
		if account == nil || failoverErr == nil {
			return false
		}
		if (failoverErr.StatusCode != http.StatusTooManyRequests || failoverErr.SameAccountRetryDeadline.IsZero()) && !failoverErr.RequestScopedTransient {
			return false
		}
		retryLimit := effectiveSameAccountRetryLimit(failoverErr, account)
		if !sameAccountRetryAllowed(failoverErr, sameAccountRetryCount[account.ID], retryLimit) {
			return false
		}
		ctx = service.WithOpenAISameAccountRetry(ctx, account.ID, failoverErr)
		c.Request = c.Request.WithContext(ctx)
		sameAccountRetryCount[account.ID]++
		retryDelay := sameAccountRetryDelayFor(failoverErr, sameAccountRetryCount[account.ID])
		reqLog.Warn("openai.websocket.same_account_retry",
			zap.Int64("account_id", account.ID),
			zap.Int("upstream_status", failoverErr.StatusCode),
			zap.Int("retry_count", sameAccountRetryCount[account.ID]),
			zap.Duration("retry_delay", retryDelay),
		)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(retryDelay):
			admissible := service.OpenAISameAccountRetryAdmissible(ctx, account.ID)
			wsSameAccountRetryExpired = !admissible
			return admissible && service.OpenAIWSIngressCanFailover(ctx, c)
		}
	}
	handleWSFailover := func(account *service.Account, failoverErr *service.UpstreamFailoverError) bool {
		if !service.OpenAIWSAgentRecoveryCanRetry(ctx) {
			closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "agent task was not replayed; original context was preserved")
			return false
		}
		if ctx.Err() != nil {
			return false
		}
		if failoverErr.ShouldReportAccountScheduleFailure() {
			h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, wsForwardModel, false, nil), false, nil, failoverErr)
		}
		releaseAccountSlot()
		if !service.OpenAIWSIngressCanFailover(ctx, c) {
			return false
		}
		if !forbiddenBudget.canRetry(failoverErr, switchCount) {
			closeOpenAIWSFailoverExhausted(c, wsConn, failoverErr)
			return false
		}
		if ctx.Err() != nil {
			return false
		}
		if failoverErr.SameAccountRetryOnly() {
			closeOpenAIWSFailoverExhausted(c, wsConn, failoverErr)
			return false
		}
		ctx = service.WithOpenAISameAccountRetry(ctx, 0, nil)
		c.Request = c.Request.WithContext(ctx)
		h.gatewayService.RecordOpenAIAccountSwitch()
		failedAccountIDs[account.ID] = struct{}{}
		lastFailoverErr = failoverErr
		if switchCount >= maxAccountSwitches {
			closeOpenAIWSFailoverExhausted(c, wsConn, failoverErr)
			return false
		}
		switchCount++
		if h.gatewayService.ShouldStopOpenAIOAuth429Failover(account, failoverErr, switchCount, &oauth429FailoverState) {
			closeOpenAIWSFailoverExhausted(c, wsConn, failoverErr)
			return false
		}
		wsSwitchFields := appendUpstreamRetryAfterField([]zap.Field{
			zap.Int64("account_id", account.ID),
			zap.Int("upstream_status", failoverErr.StatusCode),
			zap.Int("switch_count", switchCount),
			zap.Int("max_switches", maxAccountSwitches),
		}, failoverErr)
		reqLog.Warn("openai.websocket_upstream_failover_switching", wsSwitchFields...)
		if !service.OpenAIWSIngressCanFailover(ctx, c) {
			return false
		}
		return ensureUserSlotHeld()
	}

	// 与 HTTP Responses 路径保持一致：生图意图请求要求账号支持 Responses API（#4417）。
	// WSv2 传输本身已隐含 Responses 支持，此处为防御性对齐。
	// 使用 IsExplicitImageGenerationIntent 排除被动 namespace 声明（#4476）。
	requiredCapability := service.OpenAIEndpointCapabilityChatCompletions
	if service.IsExplicitImageGenerationIntent("/v1/responses", reqModel, firstMessage) && requestPlatform == service.PlatformOpenAI {
		requiredCapability = service.OpenAIEndpointCapabilityResponses
	}

	// 分组利润控制：WS 桥按连接装配定价上下文并装门（选号与抢槽共用该
	// ctx）。连接内不重选号，但每个 turn 开始经 BeforeTurn 重新冻结 pricingAt
	// 并按最新门复核当前账号（准入与计费同源），峰前建连保活不能让后续 turn
	// 继续按建连时刻的谷价计费。生图意图只影响能力路由与图片计费，不关门。
	// 建连时刻只用于选号/准入，不作为任何 turn 的计费定价时刻。
	wsPricingCtx, _ := h.gatewayService.WithOpenAIRequestPricingContext(ctx, apiKey.GroupID)
	ctx = service.WithOpenAIEncryptedReasoningAffinity(wsPricingCtx, firstMessage)
	wsPoolDenials := newCompositePoolPlatformDenials()

	for {
		if !service.OpenAIWSIngressCanFailover(ctx, c) {
			return
		}
		// Re-evaluated on every selection: a current-turn failover replay clears
		// previousResponseID because the retry payload already carries the full
		// input, so it must not be held to the original continuation chain.
		strictPreviousResponseAffinity := previousResponseID != "" && requestPlatform == service.PlatformOpenAI
		schedulePreviousResponseCanMove := previousResponseCanMove && !strictPreviousResponseAffinity
		reqLog.Debug("openai.websocket_account_selecting", zap.Int("excluded_account_count", len(failedAccountIDs)))
		wsSelectionCtx, _ := compositePoolSelectionRetryContext(ctx, wsPoolDenials)
		bridgeSelected := session.offset > 0
		if bridgeSelected {
			requiredCapability = service.OpenAIEndpointCapabilityResponses
		}
		selection, scheduleDecision, err := h.gatewayService.SelectAccountWithSchedulerForCapability(
			wsSelectionCtx,
			apiKey.GroupID,
			previousResponseID,
			sessionHash,
			wsForwardModel,
			failedAccountIDs,
			requiredTransport,
			requiredCapability,
			false,
			schedulePreviousResponseCanMove,
			!imageIntent,
			requestPlatform,
		)
		if err != nil && errors.Is(err, service.ErrNoAvailableAccounts) && requestPlatform == service.PlatformOpenAI && session.offset == 0 {
			bridgeSelected = true
			selection, scheduleDecision, err = h.gatewayService.SelectAccountWithSchedulerForCapability(
				wsSelectionCtx, apiKey.GroupID, previousResponseID, sessionHash, wsForwardModel, failedAccountIDs,
				service.OpenAIUpstreamTransportResponsesWebsocketV2HTTPBridgeFallback, service.OpenAIEndpointCapabilityResponses, false,
				schedulePreviousResponseCanMove, !imageIntent, requestPlatform,
			)
		}
		if err != nil {
			if !initialDispatchStarted && requestPlatform == service.PlatformOpenAI &&
				switchCount < maxAccountSwitches && service.OpenAIWSInitialOwnerCanRebuild(err) {
				next, clean, changed, rebuildErr := h.gatewayService.RebuildOpenAIWSUnsentTurn(ctx, c, wsAttemptMessage, sessionHash, wsForwardModel)
				if rebuildErr != nil {
					h.handleOpenAIWSAgentRecoveryError(ctx, wsConn, rebuildErr, c)
					return
				}
				if changed {
					c.Request = c.Request.WithContext(next)
					permissions := openAIWSQueueTurnPermissions(reqModel, clean)
					permissions.Models = service.APIKeyModelCandidates(apiKey, permissions.Models)
					next = service.WithAPIKeyQueueRequestPermissions(next, permissions)
					if authErr := h.concurrencyHelper.RevalidateTurnAuth(next); authErr != nil {
						closeOpenAIWSAdmissionError(wsConn, reqLog, "openai.websocket_rebuild_auth_rejected", authErr)
						return
					}
					if billingErr := h.checkRegionalBillingEligibility(next, apiKey, subscription); billingErr != nil {
						closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, openAIBillingCloseReason(billingErr))
						return
					}
					if contextErr := h.gatewayService.CheckAPIKeyLongContext(next, apiKey, clean, reqModel, wsRouteModel, wsForwardModel); contextErr != nil {
						rejectAPIKeyLongContextWS(wsConn, contextErr)
						return
					}
					if decision := h.checkSecurityAuditStage(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, reqModel, clean, "first_turn"); decision != nil && !decision.AllowNextStage {
						writeSecurityAuditWSError(next, wsConn, decision)
						closeOpenAIClientWS(wsConn, securityAuditWSCloseStatus(decision), securityAuditWSCloseReason(decision))
						return
					}
					// Existing first-turn hooks still enforce client identity, selected
					// account moderation, permissions, slots and final payload checks.
					setCyberTurnBody(1, clean, firstIdentityDecision.effective)
					ctx = service.ResetOpenAIWSReadableProviderSession(next, c)
					c.Request = c.Request.WithContext(ctx)
					wsAttemptMessage, previousResponseID, previousResponseCanMove = clean, "", true
					firstTurnQueuePermissions = permissions
					switchCount++
					continue
				}
			}
			if h.handleOpenAIWSAgentRecoveryError(ctx, wsConn, err, c) {
				return
			}
			if errors.Is(err, service.ErrPriorityLatencyUnavailable) {
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "latency scheduling temporarily unavailable; retry after 5 seconds")
				return
			}

			err = rpmAdmission.selectionError(err)
			if errors.Is(err, service.ErrOpenAIRPMExhausted) {
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "All eligible OpenAI OAuth accounts are at their per-minute request limit; retry after the current minute resets")
				return
			}
			if errors.Is(err, service.ErrOpenAIRPMUnavailable) {
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "OpenAI OAuth RPM protection is temporarily unavailable; retry later")
				return
			}
			reqLog.Warn("openai.websocket_account_select_failed",
				zap.Error(openAICompatibleSelectionErrorForLog(err, requestPlatform)),
				zap.Int("excluded_account_count", len(failedAccountIDs)),
			)
			if lastFailoverErr != nil {
				closeOpenAIWSFailoverExhausted(c, wsConn, lastFailoverErr)
			} else {
				closeOpenAIWSNoAccount(c, wsConn, err)
			}
			return
		}
		if selection == nil || selection.Account == nil {
			if lastFailoverErr != nil {
				closeOpenAIWSFailoverExhausted(c, wsConn, lastFailoverErr)
			} else {
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "no available account")
			}
			return
		}

		account := selection.Account
		wsAttemptCtx := ctx
		if compositePoolAttemptPolicyApplies(c, apiKey) {
			attemptPolicyWS := evaluateCompositePoolAttemptPolicy(
				ctx, h.billingCacheService, h.gatewayService, apiKey, subscription, account, wsRouteModel, false)
			wsAttemptCtx = attemptPolicyWS.AttemptCtx
			if attemptPolicyWS.Failure.denied() {
				releaseCompositePoolSelection(selection)
				if attemptPolicyWS.Failure.deniesPlatform() {
					wsPoolDenials.deny(account.Platform)
				}
				failedAccountIDs[account.ID] = struct{}{}
				_, ok := compositePoolSelectionRetryContext(ctx, wsPoolDenials)
				if !ok {
					if attemptPolicyWS.Failure.QuotaErr != nil {
						closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "billing check failed")
					} else {
						closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "no available account")
					}
					return
				}
				continue
			}
		}
		if strictPreviousResponseAffinity && !scheduleDecision.StickyPreviousHit {
			if selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
				selection.ReleaseFunc = nil
			}
			reqLog.Warn("openai.websocket_previous_response_not_found",
				zap.Int64("account_id", account.ID),
				zap.String("schedule_layer", scheduleDecision.Layer),
			)
			writePreviousResponseNotFoundWSError(ctx, wsConn)
			closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "previous_response_not_found")
			return
		}
		accountMaxConcurrency := account.Concurrency
		if selection.WaitPlan != nil && selection.WaitPlan.MaxConcurrency > 0 {
			accountMaxConcurrency = selection.WaitPlan.MaxConcurrency
		}
		// 终检、准入后绑定与后续 turn 级复核都使用选号结果携带的门（composite
		// 等跨分组调度的门只存在于调度栈局部 ctx）；准入成功后并入连接 ctx。
		admissionCtx := service.ContextWithSelectionProfitGate(ctx, selection)
		admissionCtx = service.ContextWithSelectionPriorityRequest(admissionCtx, selection)
		accountReleaseFunc := selection.ReleaseFunc
		if selection.Acquired {
			// 调度器已抢槽路径同样终检：选号与抢槽之间账号倍率可能刷新。
			latest, vetoed, reason := h.gatewayService.ProfitControlVetoLatest(admissionCtx, account)
			if vetoed {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
				reqLog.Debug("openai.websocket_account_slot_profit_vetoed", zap.Int64("account_id", account.ID), zap.String("reason", reason))
				if !recordOpenAIProfitVeto(failedAccountIDs, account.ID, &profitVetoCount) {
					reqLog.Warn("openai.websocket_profit_veto_attempts_exhausted", zap.Int("profit_veto_count", profitVetoCount))
					closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "no available account")
					return
				}
				continue
			}
			account = latest
			selection.Account = latest
		}
		if !selection.Acquired {
			if selection.WaitPlan == nil {
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "account is busy, please retry later")
				return
			}
			fastReleaseFunc, fastAcquired, err := h.concurrencyHelper.TryAcquireAccountSlot(
				ctx,
				account.ID,
				selection.WaitPlan.MaxConcurrency,
			)
			if err != nil {
				reqLog.Warn("openai.websocket_account_slot_acquire_failed", zap.Int64("account_id", account.ID), zap.Error(err))
				closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "failed to acquire account concurrency slot")
				return
			}
			if !fastAcquired {
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "account is busy, please retry later")
				return
			}
			// 分组利润控制：WS 快速抢槽成功后终检，越线则释放
			// 槽位、排除该账号重新选号，全池耗尽由下一轮选号关闭连接。
			latest, vetoed, reason := h.gatewayService.ProfitControlVetoLatest(admissionCtx, account)
			if vetoed {
				if fastReleaseFunc != nil {
					fastReleaseFunc()
				}
				reqLog.Debug("openai.websocket_account_slot_profit_vetoed", zap.Int64("account_id", account.ID), zap.String("reason", reason))
				if !recordOpenAIProfitVeto(failedAccountIDs, account.ID, &profitVetoCount) {
					reqLog.Warn("openai.websocket_profit_veto_attempts_exhausted", zap.Int("profit_veto_count", profitVetoCount))
					closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "no available account")
					return
				}
				continue
			}
			account = latest
			selection.Account = latest
			accountReleaseFunc = fastReleaseFunc
		}
		if denied := h.gatewayService.CheckPriorityLatencySelection(admissionCtx, selection); denied != nil {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "latency scheduling temporarily unavailable; retry after 5 seconds")
			return
		}
		// 准入完成：门并入连接 ctx，turn 级复核与 failover 重选共用。
		ctx = admissionCtx
		c.Request = c.Request.WithContext(service.ContextWithSelectionPriorityRequest(c.Request.Context(), selection))
		// Local moderation rejects before reserving an outbound RPM request.
		if wsDecision := checkSelectedAccountModeration(c, account.ID); wsDecision != nil && !wsDecision.AllowNextStage {
			if accountReleaseFunc != nil {
				accountReleaseFunc()
			}
			writeSecurityAuditWSError(ctx, wsConn, wsDecision)
			closeOpenAIClientWS(wsConn, securityAuditWSCloseStatus(wsDecision), securityAuditWSCloseReason(wsDecision))
			return
		}
		retryRPM, rpmErr := rpmAdmission.acquire(ctx, h.gatewayService, account, accountReleaseFunc, failedAccountIDs)
		if retryRPM {
			continue
		}
		if rpmErr != nil {
			closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "OpenAI OAuth RPM protection is temporarily unavailable; retry later")
			return
		}
		ctx = rpmAdmission.forwardContext(ctx, account)
		wsAttemptCtx = ctx
		if compositePoolAttemptPolicyApplies(c, apiKey) {
			wsAttemptCtx = compositePoolAttemptContext(ctx, account)
		}
		// Account selection starts a fresh upstream attempt. Clear any model
		// captured by the previous failover account before credential lookup.
		setOpsSelectedAccount(c, account.ID, account.Platform)
		currentAccountRelease = accountReleaseFunc
		if err := h.gatewayService.BindStickySessionAfterProfitAdmission(ctx, apiKey.GroupID, sessionHash, account.ID); err != nil {
			reqLog.Warn("openai.websocket_bind_sticky_session_after_profit_admission_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		}

		token, _, err := h.gatewayService.GetRequestCredential(ctx, c, account)
		if err != nil {
			reqLog.Warn("openai.websocket_get_access_token_failed", zap.Int64("account_id", account.ID), zap.Error(err))
			if ctx.Err() != nil {
				return
			}
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				if handleWSFailover(account, failoverErr) {
					continue
				}
				return
			}
			closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "failed to get access token")
			return
		}

		if scheduleDecision.UpstreamCost != nil || scheduleDecision.UpstreamCostTrace != nil {
			reqLog.Info("openai.websocket_upstream_cost_decision", zap.String("layer", scheduleDecision.Layer), zap.Int64("account_id", account.ID))
		}
		reqLog.Debug("openai.websocket_account_selected",
			zap.Int64("account_id", account.ID),
			zap.String("account_name", account.Name),
			zap.String("schedule_layer", scheduleDecision.Layer),
			zap.Any("upstream_cost", scheduleDecision.UpstreamCost),
			zap.Any("upstream_cost_trace", scheduleDecision.UpstreamCostTrace),
			zap.Int("candidate_count", scheduleDecision.CandidateCount),
		)

		maxReasoningEffort, reasoningEffortMappings, maxReasoningEffortOverLimit, _ := openAIWSReasoningEffortPolicyForAccount(c, apiKey, account)
		forcedReasoningEffort := ""
		if effectiveAPIKeyPlatform(c, apiKey) == service.PlatformOpenAI {
			forcedReasoningEffort = apiKey.ReasoningEffort
		}
		var requestPayloadHash string
		var upstreamTurnEfforts sync.Map
		var turnStartsMu sync.Mutex
		turnStarts := make(map[int]time.Time, 4)
		recordTurnStart := func(turn int, startedAt time.Time) {
			if turn <= 0 || startedAt.IsZero() {
				return
			}
			turnStartsMu.Lock()
			turnStarts[turn] = startedAt
			turnStartsMu.Unlock()
		}
		getTurnStart := func(turn int) time.Time {
			turnStartsMu.Lock()
			startedAt := turnStarts[turn]
			delete(turnStarts, turn)
			turnStartsMu.Unlock()
			return startedAt
		}
		// Passthrough rejects overlapping response.create frames, so one immutable
		// turn-tagged slot preserves the exact mapping used for the in-flight request.
		var turnChannelMapping atomic.Pointer[openAIWSTurnChannelMappingSnapshot]
		turnChannelMapping.Store(&openAIWSTurnChannelMappingSnapshot{turn: 1, mapping: channelMappingWS})
		// turn 级定价：首轮回退到 TurnStarted 的所属 turn 时刻；后续 turn 由
		// BeforeTurn 重新冻结 pricingAt 并按最新门复核当前账号。
		var turnPricing openAIWSTurnPricing
		var turnBillingAPIKeys openAIWSTurnBillingAPIKeys
		// turnQueuePermissions 由 BeforeRequest 按当前 turn 覆写，BeforeTurn 在
		// 同一连接循环内读取并复制为不可变 ctx 值，等待 worker 不再读取它。
		var turnQueuePermissions service.APIKeyQueueRequestPermissions
		var permissionsPreflightTurn int
		// Passthrough ingress does not invoke BeforeTurn for the first frame.
		// Recheck after account selection/credential lookup as the key may have
		// been revoked since the first admission (also on a failover attempt).
		if err := h.concurrencyHelper.RevalidateTurnAuth(ctx); err != nil {
			closeOpenAIWSAdmissionError(wsConn, reqLog, "openai.websocket_key_auth_rejected", err)
			return
		}
		if err := checkSimpleModeTurnBilling(wsAttemptCtx); err != nil {
			closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, openAIBillingCloseReason(err))
			return
		}
		if decision := checkSelectedUpstreamAudit(c, ctx, account); decision != nil && !decision.AllowNextStage {
			writeSecurityAuditWSError(ctx, wsConn, decision)
			closeOpenAIClientWS(wsConn, securityAuditWSCloseStatus(decision), securityAuditWSCloseReason(decision))
			return
		}
		// Only the explicit unsent-rebuild recheck supplies restored audit text.
		// Client identity continues to resolve from the immutable original frame.
		var rebuiltAuditBody []byte
		hooks := &service.OpenAIWSIngressHooks{
			ForceHTTPBridge:             bridgeSelected,
			BridgeDeadline:              session.deadline,
			DispatchBridgeTurn:          func(frame []byte, arrived time.Time) { session.next, session.arrived = frame, arrived },
			ClientLifecycleContext:      clientLifecycleCtx,
			InitialRequestModel:         reqModel,
			InitialTurnStartedAt:        firstTurnStartedAt,
			InitialFrameArrivedAt:       firstFrameArrivedAt,
			MaxReasoningEffort:          maxReasoningEffort,
			MaxReasoningEffortOverLimit: maxReasoningEffortOverLimit,
			ReasoningEffortMappings:     reasoningEffortMappings,
			ForcedReasoningEffort:       forcedReasoningEffort,
			APIKeyModelMapping:          len(apiKey.ModelMapping) > 0,
			TurnStarted:                 recordTurnStart,
			BeforePayloadParse: func(turn int, raw []byte, effectiveModel string) error {
				if err := h.gatewayService.CheckOpenAIMediaFiles(c.Request.Context(), apiKey, account, raw); err != nil {
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "Referenced media file unavailable", err)
				}
				if middleware2.CheckGroupSubagentFrame(c, raw) {
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, middleware2.GroupSubagentsBlockedMessage, nil)
				}
				if result := middleware2.CheckGroupCodexClientFrame(c, raw); result.Enabled && !result.Matched {
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, middleware2.GroupCodexClientMessage(result), nil)
				}
				if turn <= 1 {
					return nil
				}
				if err := h.gatewayService.CheckAPIKeyLongContext(c.Request.Context(), apiKey, raw, effectiveModel, service.MapAPIKeyModel(apiKey, effectiveModel)); err != nil {
					service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, apiKeyLongContextWSCloseReason(err), err)
				}
				// One bounded fresh auth BEFORE the parser applies
				// permission-dependent rejection/transformation. The current
				// frame's permissions reach the revalidator here and refresh
				// the value the parser trusts. No moderation, slot, or
				// pricing work happens in this preflight.
				if !gjson.ValidBytes(raw) {
					return nil // the parser itself rejects the malformed frame
				}
				model := strings.TrimSpace(effectiveModel)
				if model == "" {
					model = reqModel
				}
				turnQueuePermissions = openAIWSQueueTurnPermissions(model, raw)
				turnQueuePermissions.Models = service.APIKeyModelCandidates(apiKey, turnQueuePermissions.Models)
				permissionsPreflightTurn = turn
				turnCtx := service.WithAPIKeyQueueRequestPermissions(c.Request.Context(), turnQueuePermissions)
				if err := h.concurrencyHelper.RevalidateTurnAuth(turnCtx); err != nil {
					return mapOpenAIWSTurnAdmissionError(err)
				}
				service.SetOpenAIWSRecoveryClientModel(c, model)
				return nil
			},
			BeforeRequestWithClientPayload: func(turn int, payload, clientPayload []byte, originalModel string) error {
				if turn > 1 {
					moderationLogicalTurn++
				}
				c.Set(securityAuditWSTurnContextKey, moderationLogicalTurn)
				service.BeginOpsStreamTurn(c, opsTurnOffset+turn)
				// 连接级 cyber session gate 也在 BeforeRequest 先执行，使 native 与
				// passthrough ingress 都能在 BeforeTurn 及上游写入前无副作用地拒绝。
				// BeforeTurn 中保留同一检查作为防御式兜底。
				if cyberBlockedThisConn && !h.cyberPolicyLogOnly(c, apiKey) {
					return newOpenAIWSLocalAdmissionCloseError(cyberSessionBlockedClientMsg)
				}
				if turn == 1 {
					setCyberTurnBody(turn, payload, firstIdentityDecision.effective)
					return nil
				}
				if !gjson.ValidBytes(payload) {
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "invalid websocket request payload", errors.New("invalid json"))
				}
				model := strings.TrimSpace(originalModel)
				if model == "" {
					model = strings.TrimSpace(gjson.GetBytes(payload, "model").String())
				}
				if model == "" {
					model = reqModel
				}
				if service.IsUpstreamPoolAccount(account) {
					effectivePayload, _, policyErr := service.ApplyAPIKeyOpenAIReasoningEffortPolicy(payload, forcedReasoningEffort, maxReasoningEffort, reasoningEffortMappings, maxReasoningEffortOverLimit, model)
					if policyErr != nil {
						return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "reasoning policy rejected request", policyErr)
					}
					routeModel := service.MapAPIKeyModel(apiKey, model)
					if apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite {
						routeModel = wsRouteModel
					}
					mapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(wsAttemptCtx, apiKey.GroupID, routeModel)
					if mapping.Mapped {
						routeModel = mapping.MappedModel
					}
					if err := h.gatewayService.CheckUpstreamWSTurnCapability(c.Request.Context(), account, apiKey.GroupID, routeModel, effectivePayload); err != nil {
						return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, "upstream capability unavailable", err)
					}
					upstreamTurnEfforts.Store(turn, service.UpstreamEffectiveEffort(effectivePayload))
				}
				cyberEnabled, _ := h.gatewayService.CyberSessionBlockRuntime(c.Request.Context())
				cyberStrict := cyberEnabled && h.gatewayService.CyberSessionIdentityStrictEnabled(c.Request.Context())
				identityDecision := cyberIdentityBinding.resolve(apiKey.ID, c, clientPayload, cyberEnabled, cyberStrict)
				observeOpenAICyberSessionIdentity(identityDecision.observed, identityDecision.reject, identityDecision.identitySwap)
				if identityDecision.reject {
					metadata := cyberIdentityRejectionMetadata(identityDecision)
					writeCyberSessionIdentityRejectedWSError(c.Request.Context(), wsConn, metadata)
					h.enqueueCyberSessionIdentityRejectedOpsEntry(c, apiKey, model, metadata)
					return newOpenAIWSLocalAdmissionCloseError("invalid or conflicting session identity")
				}
				if cyberBlockKey := h.findBlockedCyberSessionForRequest(c, apiKey, identityDecision.effective, payload); cyberBlockKey != "" {
					writeCyberSessionBlockedWSError(c.Request.Context(), wsConn)
					h.enqueueCyberSessionBlockedOpsEntry(c, apiKey, model, cyberBlockKey)
					return newOpenAIWSLocalAdmissionCloseError(cyberSessionBlockedClientMsg)
				}
				setCyberTurnBody(turn, payload, identityDecision.effective)
				// 分组级模型白名单：后续 turn 不再用建连时的快照终审——最新权限由
				// 本轮准入的 revalidator 对下面捕获的当前模型候选集判定，白名单
				// 放宽与收紧都在同一处生效。pre-parse 阶段已从原始帧捕获了实际
				// 生效模型与全部候选；此处只合并解析后的能力（如解析器为客户端
				// 注入的生图工具），不再重写候选集；无 pre-parse 的入口则保留
				// 原解析载荷捕获语义。与 HTTP 一致：实际生效模型始终参与复核。
				parsedQueuePermissions := openAIWSQueueTurnPermissions(model, payload)
				parsedQueuePermissions.Models = service.APIKeyModelCandidates(apiKey, parsedQueuePermissions.Models)
				if permissionsPreflightTurn != turn {
					turnQueuePermissions = parsedQueuePermissions
				} else {
					turnQueuePermissions.Capabilities |= parsedQueuePermissions.Capabilities
				}
				// 真实 WS 链路必装 per-turn revalidator，本轮权限由它在准入时对
				// 最新分组判定。仅在缺失（直接调用 handler 的嵌入场景）时保留
				// 建连快照兜底，移除旧守卫不能留下无新校验的放行路径。
				if !service.HasAPIKeyQueueAuthRevalidator(c.Request.Context()) {
					if blocked := blockedModelAllowlistCandidate(apiKey.Group, turnQueuePermissions.Models); blocked != "" {
						service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
						middleware2.MarkIngressRejected(c, middleware2.IngressRejectModelNotAllowed)
						return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, fmt.Sprintf("Model %q is not available for this group", blocked), nil)
					}
				}
				if denied := service.FirstUserGroupDeniedModel(apiKey.DeniedModelsInGroup(), turnQueuePermissions.Models); denied != "" {
					service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
					middleware2.MarkIngressRejected(c, middleware2.IngressRejectModelNotAllowed)
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, fmt.Sprintf("Model %q is not available for your account in this group", denied), nil)
				}
				// 后续 turn 同首帧：帧内有重复字段即关闭连接，避免计费/策略读到的
				// 值与上游实际绑定的值分叉。
				if field, conflict := requestmodel.ConflictingField("application/json", clientPayload); conflict {
					middleware2.MarkIngressRejected(c, middleware2.IngressRejectConflictingRequestFields)
					return service.NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, fmt.Sprintf("websocket request payload declares field %.64q more than once", field), nil)
				}
				auditBody := clientPayload
				if rebuiltAuditBody != nil {
					auditBody = rebuiltAuditBody
				}
				if decision := h.checkSecurityAuditStage(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, model, auditBody, "subsequent_turn"); decision != nil && !decision.AllowNextStage {
					writeSecurityAuditWSError(ctx, wsConn, decision)
					return service.NewOpenAIWSClientCloseError(securityAuditWSCloseStatus(decision), securityAuditWSCloseReason(decision), errOpenAIWSLocalAdmissionRejected)
				}
				if decision := checkSelectedUpstreamAudit(c, c.Request.Context(), account); decision != nil && !decision.AllowNextStage {
					writeSecurityAuditWSError(ctx, wsConn, decision)
					return service.NewOpenAIWSClientCloseError(securityAuditWSCloseStatus(decision), securityAuditWSCloseReason(decision), errOpenAIWSLocalAdmissionRejected)
				}
				return nil
			},
			MapRequestModel: func(turn int, originalModel string) (string, error) {
				model := strings.TrimSpace(originalModel)
				if model == "" {
					model = reqModel
				}
				setOpsRequestContext(c, model, true)
				bindOpenAIPriorityObservation(c, apiKey.GroupID, model)
				routeModel := service.MapAPIKeyModel(apiKey, model)
				if apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite {
					// The account, target platform and route context are connection-scoped.
					// A different public model needs a new connection and fresh resolution.
					if model != reqModel {
						return "", newOpenAIWSUnsupportedModelSwitchError(model)
					}
					routeModel = wsRouteModel
				}
				mapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(wsAttemptCtx, apiKey.GroupID, routeModel)
				mappedModelUnchanged := false
				if previous := turnChannelMapping.Load(); previous != nil && previous.turn < turn {
					mappedModelUnchanged = strings.TrimSpace(previous.mapping.MappedModel) == strings.TrimSpace(mapping.MappedModel)
				}
				if turn > 1 && !mappedModelUnchanged && !account.IsModelSupportedInGroup(apiKey.GroupID, model) && !account.IsModelSupportedInGroup(apiKey.GroupID, mapping.MappedModel) {
					return "", newOpenAIWSUnsupportedModelSwitchError(mapping.MappedModel)
				}
				c.Request = c.Request.WithContext(service.WithOpenAIForwardModel(c.Request.Context(), mapping.MappedModel, false))
				turnChannelMapping.Store(&openAIWSTurnChannelMappingSnapshot{turn: turn, mapping: mapping})
				return mapping.MappedModel, nil
			},
			BeforeTurn: func(turn int) error {
				if turn > 1 {
					if err := personalTurns.Begin(wsAttemptCtx, turn); err != nil {
						return newOpenAIWSLocalAdmissionCloseError("Could not confirm request funding")
					}
				}
				// turn==1 的会话屏蔽已由握手层检查覆盖；连接内 flag 只拦截后续 turn。
				if cyberBlockedThisConn && !h.cyberPolicyLogOnly(c, apiKey) {
					return newOpenAIWSLocalAdmissionCloseError(cyberSessionBlockedClientMsg)
				}
				turnBillingCtx, agentPriceErr := turnBillingAPIKeys.begin(wsAttemptCtx, h.apiKeyService, turn, apiKey)
				if agentPriceErr != nil {
					return newOpenAIWSLocalAdmissionCloseError("Could not confirm request pricing")
				}
				// MapRequestModel 已在当前 turn 的 payload 解析阶段完成。这里
				// 再用最终出站模型做一次权威资格终检，确保账号被禁用、移组、
				// 到期或该模型票据失效后，不会先抢槽再把请求交给旧账号。
				// 底层 WS/bridge 发送前仍保留同一检查，防止检查与网络写入之间
				// 出现竞态；本处只是把失败尽量提前到 turn 边界。
				if turn > 1 {
					outboundModel := ""
					if snapshot := turnChannelMapping.Load(); snapshot != nil && snapshot.turn == turn {
						outboundModel = strings.TrimSpace(snapshot.mapping.MappedModel)
					}
					if outboundModel == "" {
						outboundModel = strings.TrimSpace(wsForwardModel)
					}
					if _, admissionErr := h.gatewayService.AdmitOpenAITurn(ctx, c, account, outboundModel); admissionErr != nil {
						reqLog.Info("openai.websocket_turn_admission_rejected",
							zap.Int("turn", turn),
							zap.Int64("account_id", account.ID),
							zap.String("outbound_model", outboundModel),
							zap.Error(admissionErr),
						)
						return service.NewOpenAIWSClientCloseError(
							coderws.StatusTryAgainLater,
							"account eligibility changed; reconnect with complete context",
							admissionErr,
						)
					}
				}
				if turn == 1 {
					// 首轮准入（Key/用户/账号）已由握手路径完成，这里按当前时刻
					// 复核门并冻结首轮定价。
					turnCtx, turnAt := h.gatewayService.WithOpenAITurnPricingContext(turnBillingCtx, apiKey.GroupID)
					if _, vetoed, reason := h.gatewayService.ProfitControlVetoLatest(turnCtx, account); vetoed {
						reqLog.Info("openai.websocket_turn_profit_vetoed",
							zap.Int("turn", turn),
							zap.Int64("account_id", account.ID),
							zap.String("reason", reason))
						return service.NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "account is no longer eligible for this connection, please reconnect", nil)
					}
					turnPricing.freeze(turnAt)
					return nil
				}
				// 防御式清理：避免异常路径下旧槽位覆盖导致泄漏。
				releaseTurnSlots()
				// 非首轮 turn 重新抢占槽位，并只在全部准入完成后冻结本轮定价：
				// Key 排队等待期间不得使用排队前时刻计价（计划 6.2.1）。等待期间
				// 由连接唯一 reader 消费：首轮模式未定时识别 pending 取消；已建立
				// 的 passthrough 还会拒绝重叠 response.create。等待 worker 只看到
				// 本轮 BeforeRequest 生成的不可变权限。
				turnQueueCtx := service.WithAPIKeyQueueRequestPermissions(turnBillingCtx, turnQueuePermissions)
				userReleaseFunc, accountReleaseFunc, err := h.admitOpenAIWSTurnForPricing(turnQueueCtx, c, subject.UserID, subject.Concurrency, apiKey, account, accountMaxConcurrency, turn, reqLog, &turnPricing)
				if err != nil {
					return err
				}
				currentUserRelease = userReleaseFunc
				currentAccountRelease = accountReleaseFunc
				// Admission may wait: authorize again after the slots are held,
				// before sending this turn upstream. Existing cleanup owns them.
				if err := h.concurrencyHelper.RevalidateTurnAuth(turnQueueCtx); err != nil {
					return mapOpenAIWSTurnAdmissionError(err)
				}
				return checkSimpleModeTurnBilling(wsAttemptCtx)
			},
			AfterTurn: func(turn int, result *service.OpenAIForwardResult, turnErr error) {
				value, _ := upstreamTurnEfforts.LoadAndDelete(turn)
				if effort, ok := value.(string); ok {
					h.gatewayService.ObserveUpstreamWSTurn(account, apiKey.GroupID, result, turnErr, effort)
				}
				chargeCtx, done := personalTurns.Take(ctx, turn)
				defer done()
				service.FinishOpenAIWSAudioTurn(audioCtx)
				turnStart := getTurnStart(turn)
				// Each ingress samples its own forward boundary. Callback cleanup is
				// never queue time. Preserve the current frame across account failover.
				if turnErr != nil && turn > 1 && !turnStart.IsZero() {
					firstTurnStartedAt = turnStart
					firstFrameArrivedAt = turnStart
				}
				cyberTurnContext := takeCyberTurnBody(turn)
				cyberBlockBody := cyberTurnContext.body
				// 每次 attempt 都清 cyber mark；failover 链结束前保留 recorded guard，
				// 避免同一逻辑 turn 换号后重复落风控。CyberBlocked 必须在 submit 前
				// 同步预捕获（task 闭包由 worker 池异步执行，届时 mark 已清除）。
				defer func() {
					clearCyberPolicyAttemptState(c, !cyberBlockPendingAfterFailover)
				}()
				releaseTurnSlots()
				turnRequestedModel := reqModel
				turnUpstreamModel := ""
				if result != nil && turn > 1 {
					if model := strings.TrimSpace(result.Model); model != "" {
						turnRequestedModel = model
					}
				}
				if result != nil {
					turnUpstreamModel = strings.TrimSpace(result.UpstreamModel)
				}
				var turnMapping service.ChannelMappingResult
				if snapshot := turnChannelMapping.Load(); snapshot != nil && snapshot.turn == turn {
					turnMapping = snapshot.mapping
				} else {
					turnMapping, _ = h.gatewayService.ResolveChannelMappingAndRestrict(ctx, apiKey.GroupID, service.MapAPIKeyModel(apiKey, turnRequestedModel))
				}
				if turnUpstreamModel == "" {
					turnUpstreamModel = turnRequestedModel
				}
				turnUsageFields := turnMapping.ToUsageFields(turnRequestedModel, turnUpstreamModel)
				if mapped := service.MapAPIKeyModel(apiKey, turnRequestedModel); mapped != turnRequestedModel {
					turnUsageFields.APIKeyMappedModel = mapped
				}
				cyberMarked := service.GetOpsCyberPolicy(c) != nil
				var cyberIdentityOverride *service.CyberSessionIdentityResolution
				if cyberTurnContext.identity.Metadata.Status != "" {
					cyberIdentityOverride = &cyberTurnContext.identity
				}
				h.recordCyberPolicyIfMarkedWithIdentity(c, apiKey, account, subscription, turnRequestedModel, turnErr != nil, cyberBlockBody, turnUsageFields, requestPayloadHash, cyberIdentityOverride)
				if !cyberMarked && service.GetOpsOpenAISafety(c) != nil {
					if isUpstreamFailoverError(turnErr) {
						service.ClearOpsOpenAISafety(c)
					} else {
						h.recordOpenAISafetyIfMarked(c, apiKey, account, turnRequestedModel, cyberBlockBody)
					}
				}
				cyberBlockedThisConn, cyberBlockPendingAfterFailover = advanceOpenAIWSCyberBlockState(
					cyberBlockedThisConn,
					cyberBlockPendingAfterFailover,
					cyberMarked && !h.cyberPolicyLogOnly(c, apiKey),
					turnErr,
				)
				if turnErr != nil {
					if result == nil || (result.ImageCount <= 0 && !result.ObservedUsageOnError) {
						return
					}
					// cyber 命中时该 turn 的用量已由 recordCyberPolicyIfMarked(forwardErrored=true)
					// 按真实 token 记录，这里不再走下方 RecordUsage，避免对同一 turn 双写/双扣费。
					if service.GetOpsCyberPolicy(c) != nil {
						return
					}
					reqLog.Warn("openai.websocket_partial_error_with_observed_result",
						zap.Int64("account_id", account.ID),
						zap.Int("image_count", result.ImageCount),
						zap.Bool("observed_usage", result.ObservedUsageOnError),
					)
				}
				if result == nil {
					return
				}
				result.BillingModel = openAIWSTurnBillingModel(result, turnMapping, service.MapAPIKeyModel(apiKey, turnRequestedModel), turnUpstreamModel)
				reqLog.Debug("openai.websocket_turn_billing",
					zap.Int("turn", turn),
					zap.String("turn_requested_model", turnRequestedModel),
					zap.String("turn_upstream_model", turnUpstreamModel),
					zap.String("billing_model", result.BillingModel),
				)
				// 排除 spark 影子:其 codex_* 仅由 QueryUsage(/wham/usage bengalfox)更新(外审第7轮 P1)。
				if account.Type == service.AccountTypeOAuth && !account.IsShadow() {
					h.gatewayService.UpdateCodexUsageSnapshotFromHeaders(ctx, account.ID, result.ResponseHeaders)
				}
				scheduleModel := turnUpstreamModel
				if scheduleModel == "" {
					scheduleModel = turnRequestedModel
				}
				h.gatewayService.ReportOpenAIAccountScheduleResult(account, scheduleModel, openAIForwardSucceededForScheduling(result), result.FirstTokenMs, turnErr)
				inboundEndpoint := GetInboundEndpoint(c)
				upstreamEndpoint := resolveOpenAIUpstreamEndpoint(c, account, result)
				quotaPlatform := service.QuotaPlatform(wsAttemptCtx, apiKey)
				sessionID := service.ExtractOpenAIClientSessionID(c, cyberBlockBody)
				turnRecordPricingAt := turnPricing.currentOr(turnStart)
				turnBillingAPIKey := turnBillingAPIKeys.forTurn(turn, apiKey)
				cyberBlocked := service.GetOpsCyberPolicy(c) != nil
				if turnErr == nil && !cyberBlocked {
					if openAIForwardSucceededForScheduling(result) {
						service.ConfirmGroupRouteServed(ctx, turnBillingAPIKey, turnRequestedModel)
					}
					h.gatewayService.ObserveGroupAntiDistillationUsage(ctx, turnBillingAPIKey, account, result, turnStart, cyberBlockBody)
				}
				nativeV2 := service.HasCompactionTriggerInInput(cyberBlockBody)
				if turn > 1 {
					chargeCtx = transporttrace.StartTurn(chargeCtx, turnStart)
				}
				chargeCtx = h.gatewayService.WithPricingRequest(chargeCtx, c.Request.Header, cyberBlockBody)
				h.submitOpenAIUsageRecordTask(chargeCtx, result, func(taskCtx context.Context) {
					if err := h.gatewayService.RecordUsage(taskCtx, &service.OpenAIRecordUsageInput{
						Result:             result,
						APIKey:             turnBillingAPIKey,
						User:               apiKey.User,
						Account:            account,
						Subscription:       subscription,
						InboundEndpoint:    inboundEndpoint,
						UpstreamEndpoint:   upstreamEndpoint,
						UserAgent:          userAgent,
						IPAddress:          clientIP,
						RequestPayloadHash: requestPayloadHash,
						APIKeyService:      h.apiKeyService,
						QuotaPlatform:      quotaPlatform,
						SessionID:          sessionID,
						ChannelUsageFields: turnUsageFields,
						NativeCompactionV2: nativeV2,
						PricingAt:          turnRecordPricingAt,
						CyberBlocked:       cyberBlocked,
					}); err != nil {
						reqLog.Error("openai.websocket_record_usage_failed",
							zap.Int64("account_id", account.ID),
							zap.String("request_id", result.RequestID),
							zap.Error(err),
						)
					}
				})
			},
		}

		wsFirstMessage := wsAttemptMessage
		if service.IsUpstreamPoolAccount(account) {
			effectiveFirst, _, policyErr := service.ApplyAPIKeyOpenAIReasoningEffortPolicy(wsFirstMessage, forcedReasoningEffort, maxReasoningEffort, reasoningEffortMappings, maxReasoningEffortOverLimit, wsForwardModel)
			if policyErr != nil || service.UpstreamCapabilityBlockedForBody(account, apiKey.GroupID, wsForwardModel, "responses", effectiveFirst) {
				releaseTurnSlots()
				closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "upstream capability unavailable")
				return
			}
			upstreamTurnEfforts.Store(1, service.UpstreamEffectiveEffort(effectiveFirst))
		}

		// WebSocket 首包可能很大，hash 必须在 hooks 外算成字符串，避免 AfterTurn 闭包保活请求体。
		requestPayloadHash = service.HashUsageRequestPayload(wsFirstMessage)
		if preemptCtx, cleanupPreempt, armed := h.gatewayService.BeginOpenAIWSIngressSessionPreemptionWithClient(wsAttemptCtx, c, account, wsFirstMessage, wsConn); armed {
			wsAttemptCtx = preemptCtx
			ctx = preemptCtx
			defer cleanupPreempt()
		}

		for {
			if !service.OpenAIWSIngressCanFailover(ctx, c) {
				return
			}
			// A later turn can retry on this same account without rebuilding hooks.
			// Carry that frame's timestamps into the new ingress attempt too.
			hooks.InitialTurnStartedAt = firstTurnStartedAt
			hooks.InitialFrameArrivedAt = firstFrameArrivedAt
			// Passthrough may send the first frame without calling BeforeTurn.
			if err := personalTurns.Begin(wsAttemptCtx, 1); err != nil {
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "Could not confirm request funding")
				return
			}
			initialDispatchStarted = true
			resetCyberTurnBodies(wsFirstMessage, firstIdentityDecision.effective)
			err := h.gatewayService.ProxyResponsesWebSocketFromClient(wsAttemptCtx, c, wsConn, account, token, wsFirstMessage, hooks)
			personalTurns.Close()
			if err == nil {
				if session.next != nil {
					return
				}
				reqLog.Info("openai.websocket_ingress_closed", zap.Int64("account_id", account.ID))
				return
			}
			if raw, currentModel, turn, unsent := service.OpenAIWSUnsentTurnPayload(err); unsent && requestPlatform == service.PlatformOpenAI {
				// This is an explicitly unsent CURRENT frame returned by the
				// transport, never the connection's warmup or a failed generation.
				releaseTurnSlots()
				if switchCount >= maxAccountSwitches || !service.OpenAIWSIngressCanFailover(ctx, c) {
					if h.handleOpenAIWSAgentRecoveryError(ctx, wsConn, err, c) {
						return
					}
					closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "account eligibility changed; continuation budget exhausted")
					return
				}
				if currentModel = strings.TrimSpace(currentModel); currentModel == "" {
					currentModel = reqModel
				}
				if apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite && currentModel != reqModel {
					closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "model route changed during continuation")
					return
				}
				if err := hooks.BeforePayloadParse(turn, raw, currentModel); err != nil {
					closeOpenAIWSAdmissionError(wsConn, reqLog, "openai.websocket_rebuild_auth_rejected", err)
					return
				}
				currentRouteModel := service.MapAPIKeyModel(apiKey, currentModel)
				if apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite {
					currentRouteModel = wsRouteModel
				}
				mapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(ctx, apiKey.GroupID, currentRouteModel)
				currentForwardModel := openAIChannelForwardModel(mapping, currentRouteModel)
				if gjson.GetBytes(raw, "model").String() == "" {
					var modelErr error
					raw, modelErr = sjson.SetBytes(raw, "model", currentModel)
					if modelErr != nil {
						closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "invalid current request model")
						return
					}
				}
				next, clean, changed, rebuildErr := h.gatewayService.RebuildOpenAIWSUnsentTurn(service.WithOpenAIWSUnsentOwnerProof(ctx, err), c, raw, sessionHash, currentForwardModel)
				if rebuildErr != nil {
					h.handleOpenAIWSAgentRecoveryError(ctx, wsConn, rebuildErr, c)
					return
				}
				if !changed {
					if h.handleOpenAIWSAgentRecoveryError(ctx, wsConn, err, c) {
						return
					}
					closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "account eligibility changed; reconnect with complete context")
					return
				}
				c.Request = c.Request.WithContext(next)
				if err := h.gatewayService.CheckAPIKeyLongContext(next, apiKey, clean, currentModel, currentRouteModel, currentForwardModel); err != nil {
					rejectAPIKeyLongContextWS(wsConn, err)
					return
				}
				// Re-run current-frame identity/model/moderation checks on restored
				// readable text, carrying its no-retention provenance.
				rebuiltAuditBody = clean
				auditErr := hooks.BeforeRequestWithClientPayload(turn, clean, raw, currentModel)
				rebuiltAuditBody = nil
				if auditErr != nil {
					closeOpenAIWSAdmissionError(wsConn, reqLog, "openai.websocket_rebuild_policy_rejected", auditErr)
					return
				}
				cyberTurn := takeCyberTurnBody(turn)
				firstIdentityDecision.effective = cyberTurn.identity
				setCyberTurnBody(1, clean, cyberTurn.identity)
				permissions := openAIWSQueueTurnPermissions(currentModel, clean)
				permissions.Models = service.APIKeyModelCandidates(apiKey, permissions.Models)
				ctx = service.WithAPIKeyQueueRequestPermissions(next, permissions)
				ctx, _ = h.gatewayService.WithOpenAIRequestPricingContext(ctx, apiKey.GroupID)
				ctx = service.WithOpenAIForwardModel(ctx, currentForwardModel, false)
				ctx = h.gatewayService.WithOpenAIMediaRequest(ctx, clean)
				ctx = service.ResetOpenAIWSReadableProviderSession(ctx, c)
				c.Request = c.Request.WithContext(ctx)
				if err := h.concurrencyHelper.RevalidateTurnAuth(ctx); err != nil {
					closeOpenAIWSAdmissionError(wsConn, reqLog, "openai.websocket_rebuild_auth_rejected", err)
					return
				}
				if err := h.checkRegionalBillingEligibility(ctx, apiKey, subscription); err != nil {
					closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, openAIBillingCloseReason(err))
					return
				}
				imageIntent = permissions.Capabilities&service.APIKeyQueueCapabilityImageGeneration != 0
				if imageIntent && !service.GroupAllowsImageGeneration(apiKey.Group) {
					closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, service.ImageGenerationPermissionMessage())
					return
				}
				requiredCapability = service.OpenAIEndpointCapabilityChatCompletions
				if imageIntent {
					requiredCapability = service.OpenAIEndpointCapabilityResponses
					ctx = service.WithOpenAIImageGenerationRequest(ctx, currentModel, clean)
				}
				if started := getTurnStart(turn); !started.IsZero() {
					firstTurnStartedAt, firstFrameArrivedAt = started, started
				}
				reqModel, wsRouteModel, wsForwardModel = currentModel, currentRouteModel, currentForwardModel
				channelMappingWS = mapping
				opsTurnOffset += turn - 1
				wsAttemptMessage, previousResponseID, previousResponseCanMove = clean, "", true
				if !service.OpenAIWSUnsentTurnKeepsAccount(err) {
					failedAccountIDs[account.ID] = struct{}{}
				}
				switchCount++
				h.gatewayService.RecordOpenAIAccountSwitch()
				if !ensureUserSlotHeld() {
					return
				}
				reqLog.Info("openai.websocket_readable_continuation", zap.Bool("context_loss", true), zap.Int("switch_count", switchCount))
				break
			}
			if h.handleOpenAIWSAgentRecoveryError(ctx, wsConn, err, c) {
				releaseTurnSlots()
				return
			}
			if isOpenAIRPMError(err) {
				releaseTurnSlots()
				reason := "OpenAI OAuth RPM protection is temporarily unavailable; retry later"
				if errors.Is(err, service.ErrOpenAIRPMExhausted) {
					reason = "OpenAI OAuth RPM limit reached; reconnect after the current minute resets"
				}
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, reason)
				return
			}
			var contextErr *service.APIKeyLongContextError
			if errors.As(err, &contextErr) {
				releaseTurnSlots()
				rejectAPIKeyLongContextWS(wsConn, err)
				return
			}
			if service.IsOpenAIWSSessionPreemptedError(err) {
				// 关闭帧已由抢占登记在取消前发给本连接，这里只记录并释放。
				reqLog.Info("openai.websocket_ingress_preempted", zap.Int64("account_id", account.ID))
				return
			}
			if service.IsOpenAITurnAdmissionError(err) {
				releaseTurnSlots()
				reason := "account eligibility changed; reconnect with complete context"
				if errors.Is(err, service.ErrPriorityLatencyUnavailable) {
					reason = "latency scheduling temporarily unavailable; retry after 5 seconds"
				}
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, reason)
				return
			}
			if errors.Is(err, service.ErrOpenAIWSNodeOwner) {
				releaseTurnSlots()
				closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "continuation requires its original live node and connection; automatic replay is disabled")
				return
			}
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				// The client may leave after the service's retry gate. Avoid
				// copying its history or writing a terminal to a closed client.
				if !service.OpenAIWSIngressCanFailover(ctx, c) {
					return
				}
				retryPayload, retryCurrentTurn := service.OpenAIWSCurrentTurnRetryPayload(err)
				nextAttemptMessage, retrySafe := openAIWSNextAttemptMessage(wsAttemptMessage, retryPayload, retryCurrentTurn)
				if !retrySafe {
					closeOpenAIWSFailoverExhausted(c, wsConn, failoverErr)
					return
				}
				wsAttemptMessage = nextAttemptMessage
				if retryCurrentTurn {
					previousResponseID = ""
					retryModPayload := retryPayload
					if len(retryModPayload) == 0 {
						retryModPayload = wsAttemptMessage
					}
					retryModModel := strings.TrimSpace(gjson.GetBytes(retryModPayload, "model").String())
					if retryModModel == "" {
						retryModModel = reqModel
					}
					if retryDecision := resetWSRetryAccountModeration(
						c,
						reqLog,
						h.contentModerationService,
						apiKey,
						subject,
						service.ContentModerationProtocolOpenAIResponses,
						retryModModel,
						retryModPayload,
					); retryDecision != nil && !retryDecision.AllowNextStage {
						writeSecurityAuditWSError(ctx, wsConn, retryDecision)
						closeOpenAIClientWS(wsConn, securityAuditWSCloseStatus(retryDecision), securityAuditWSCloseReason(retryDecision))
						return
					}
					reqLog.Warn("openai.websocket_current_turn_failover_retry",
						zap.Int64("account_id", account.ID),
						zap.Int("upstream_status", failoverErr.StatusCode),
						zap.Int("retry_payload_bytes", len(retryPayload)),
					)
				}
				if waitForWSSameAccountRetry(account, failoverErr) {
					wsAttemptCtx = service.WithOpenAISameAccountRetry(wsAttemptCtx, account.ID, failoverErr)
					if failoverErr.ShouldReportAccountScheduleFailure() {
						h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, wsForwardModel, false, nil), false, nil, err)
					}
					if !ensureUserSlotHeld() {
						return
					}
					if currentAccountRelease == nil {
						accountRelease, acquired, acquireErr := h.concurrencyHelper.TryAcquireAccountSlot(ctx, account.ID, accountMaxConcurrency)
						if acquireErr != nil || !acquired {
							reqLog.Warn("openai.websocket_same_account_retry_slot_unavailable",
								zap.Int64("account_id", account.ID),
								zap.Error(acquireErr),
							)
							closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "account is busy, please retry later")
							return
						}
						currentAccountRelease = accountRelease
					}
					if sameAccDecision := checkSelectedAccountModeration(c, account.ID); sameAccDecision != nil && !sameAccDecision.AllowNextStage {
						writeSecurityAuditWSError(ctx, wsConn, sameAccDecision)
						closeOpenAIClientWS(wsConn, securityAuditWSCloseStatus(sameAccDecision), securityAuditWSCloseReason(sameAccDecision))
						return
					}
					setOpsSelectedAccount(c, account.ID, account.Platform)
					wsFirstMessage = wsAttemptMessage
					if !service.OpenAISameAccountRetryAdmissible(ctx, account.ID) {
						releaseTurnSlots()
						closeOpenAIWSFailoverExhausted(c, wsConn, failoverErr)
						return
					}
					continue
				}
				if wsSameAccountRetryExpired {
					// This retry was admitted before D and expired during backoff.
					// Switching accounts would discard its deadline and send after D.
					releaseTurnSlots()
					closeOpenAIWSFailoverExhausted(c, wsConn, failoverErr)
					return
				}
				if handleWSFailover(account, failoverErr) {
					break
				}
				return
			}

			if errors.Is(context.Cause(ctx), service.ErrOpenAIWSIngressLeaseLost) {
				reqLog.Warn("openai.websocket_ingress_lease_lost",
					zap.Int64("account_id", account.ID),
					zap.Error(err),
				)
				closeOpenAIClientWS(wsConn, coderws.StatusTryAgainLater, "websocket ingress capacity lease lost; please reconnect")
				return
			}

			if service.IsOpenAIWSClientGoneError(err) {
				// The peer left while admission was still running. The socket is
				// already gone; never charge this to the upstream account.
				reqLog.Info("openai.websocket_client_gone_while_admitting",
					zap.Int64("account_id", account.ID),
					zap.Error(err),
				)
				return
			}

			var closeErr *service.OpenAIWSClientCloseError
			hasClientCloseErr := errors.As(err, &closeErr)
			if openAIWSIngressEndedByClient(err) {
				closedFields := []zap.Field{zap.Int64("account_id", account.ID)}
				if hasClientCloseErr {
					closedFields = append(closedFields, zap.String("reason", closeErr.Reason()))
				} else {
					closedFields = append(closedFields, zap.String("error", openaiwsv2.ErrorStringForLog(err)))
				}
				reqLog.Info("openai.websocket_ingress_closed_normally", closedFields...)
				// A bare coderws.CloseError or a plain cancellation carries no
				// gateway-chosen close frame; mirror the client's clean 1000
				// rather than the 1011 the proxy-failure tail would have sent.
				if hasClientCloseErr {
					closeOpenAIClientWS(wsConn, closeErr.StatusCode(), closeErr.Reason())
				} else {
					closeOpenAIClientWS(wsConn, coderws.StatusNormalClosure, "")
				}
				return
			}

			if errors.Is(err, errOpenAIWSLocalAdmissionRejected) {
				fields := []zap.Field{zap.Int64("account_id", account.ID)}
				if hasClientCloseErr {
					fields = append(fields, zap.String("reason", closeErr.Reason()))
					closeOpenAIClientWS(wsConn, closeErr.StatusCode(), closeErr.Reason())
				} else {
					fields = append(fields, zap.Error(err))
					closeOpenAIClientWS(wsConn, coderws.StatusPolicyViolation, "request rejected by local admission policy")
				}
				reqLog.Info("openai.websocket_local_admission_rejected", fields...)
				return
			}

			if shouldReportOpenAIWSProxyAccountFailure(err) {
				h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, wsForwardModel, false, nil), false, nil, err)
			}
			closeStatus, closeReason := summarizeWSCloseErrorForLog(err)
			var upstreamClose coderws.CloseError
			if errors.As(err, &upstreamClose) {
				closeReason = openaiwsv2.CloseReasonForLog(upstreamClose.Reason)
			}
			proxyFailedFields := []zap.Field{
				zap.Int64("account_id", account.ID),
				zap.String("error", openaiwsv2.ErrorStringForLog(err)),
				zap.String("close_status", closeStatus),
				zap.String("close_reason", closeReason),
			}
			if account.Proxy != nil {
				proxyFailedFields = append(proxyFailedFields,
					zap.Int64("proxy_id", account.Proxy.ID),
					zap.String("proxy_name", account.Proxy.Name),
					zap.String("proxy_host", account.Proxy.Host),
					zap.Int("proxy_port", account.Proxy.Port),
				)
			} else if account.ProxyID != nil {
				proxyFailedFields = append(proxyFailedFields, zap.Int64p("proxy_id", account.ProxyID))
			}
			reqLog.Warn("openai.websocket_proxy_failed", proxyFailedFields...)
			if hasClientCloseErr {
				closeOpenAIClientWS(wsConn, closeErr.StatusCode(), closeErr.Reason())
				return
			}
			closeOpenAIClientWS(wsConn, coderws.StatusInternalError, "upstream websocket proxy failed")
			return
		}
	}

}

func (h *OpenAIGatewayHandler) recoverResponsesPanic(c *gin.Context, streamStarted *bool) {
	recovered := recover()
	if recovered == nil {
		return
	}
	if c != nil && c.Request != nil {
		service.APIKeyGroupFailoverFromContext(c.Request.Context()).Close()
	}

	started := false
	if streamStarted != nil {
		started = *streamStarted
	}
	wroteFallback := h.ensureForwardErrorResponse(c, started)
	requestLogger(c, "handler.openai_gateway.responses").Error(
		"openai.responses_panic_recovered",
		zap.Bool("fallback_error_response_written", wroteFallback),
		zap.Any("panic", recovered),
		zap.ByteString("stack", debug.Stack()),
	)
}

// recoverAnthropicMessagesPanic recovers from panics in the Anthropic Messages
// handler and returns an Anthropic-formatted error response.
func (h *OpenAIGatewayHandler) recoverAnthropicMessagesPanic(c *gin.Context, streamStarted *bool) {
	recovered := recover()
	if recovered == nil {
		return
	}

	started := streamStarted != nil && *streamStarted
	requestLogger(c, "handler.openai_gateway.messages").Error(
		"openai.messages_panic_recovered",
		zap.Bool("stream_started", started),
		zap.Any("panic", recovered),
		zap.ByteString("stack", debug.Stack()),
	)
	if !started {
		h.anthropicErrorResponse(c, http.StatusInternalServerError, "api_error", "Internal server error")
	}
}

func (h *OpenAIGatewayHandler) ensureResponsesDependencies(c *gin.Context, reqLog *zap.Logger) bool {
	missing := h.missingResponsesDependencies()
	if len(missing) == 0 {
		return true
	}

	if reqLog == nil {
		reqLog = requestLogger(c, "handler.openai_gateway.responses")
	}
	reqLog.Error("openai.handler_dependencies_missing", zap.Strings("missing_dependencies", missing))

	if c != nil && c.Writer != nil && !c.Writer.Written() {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": gin.H{
				"type":    "api_error",
				"message": "Service temporarily unavailable",
			},
		})
	}
	return false
}

func (h *OpenAIGatewayHandler) missingResponsesDependencies() []string {
	missing := make([]string, 0, 5)
	if h == nil {
		return append(missing, "handler")
	}
	if h.gatewayService == nil {
		missing = append(missing, "gatewayService")
	}
	if h.billingCacheService == nil {
		missing = append(missing, "billingCacheService")
	}
	if h.apiKeyService == nil {
		missing = append(missing, "apiKeyService")
	}
	if h.concurrencyHelper == nil || h.concurrencyHelper.concurrencyService == nil {
		missing = append(missing, "concurrencyHelper")
	}
	return missing
}

func getContextInt64(c *gin.Context, key string) (int64, bool) {
	if c == nil || key == "" {
		return 0, false
	}
	v, ok := c.Get(key)
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case int64:
		return t, true
	case int:
		return int64(t), true
	case int32:
		return int64(t), true
	case float64:
		return int64(t), true
	default:
		return 0, false
	}
}

func (h *OpenAIGatewayHandler) submitUsageRecordTask(parent context.Context, task service.UsageRecordTask) {
	if service.TeamRequestFromContext(parent).Personal() {
		h.submitMandatoryUsageRecordTask(parent, task)
		return
	}
	if task == nil {
		return
	}
	task, abandon := wrapUsageRecordTaskContext(parent, task)
	if h.usageRecordWorkerPool != nil && !h.gatewayService.DurableUsageBillingEnabled() {
		if mode := h.usageRecordWorkerPool.Submit(task); mode != service.UsageRecordSubmitModeDroppedStopped {
			if mode.Dropped() {
				abandon()
			}
			return
		}
		// 池已停止（进程关停窗口）：计费任务不能静默丢失，降级为内联同步执行。
		// 显式配置的 drop/sample 溢出丢弃仍按配置语义保留。
		logger.L().With(
			zap.String("component", "handler.openai_gateway.responses"),
		).Warn("openai.usage_record_task_stopped_sync_fallback")
	}
	// 回退路径：worker 池未注入或已停止时同步执行，避免退回到无界 goroutine 模式。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.L().With(
				zap.String("component", "handler.openai_gateway.responses"),
				zap.Any("panic", recovered),
			).Error("openai.usage_record_task_panic_recovered")
		}
	}()
	task(ctx)
}

func (h *OpenAIGatewayHandler) submitOpenAIUsageRecordTask(parent context.Context, result *service.OpenAIForwardResult, task service.UsageRecordTask) {
	// Money-critical bills never drop on pool overflow: media, search surcharge, voice.
	if result != nil && (result.ImageCount > 0 || result.VideoCount > 0 ||
		result.SearchCount > 0 || result.WebSearchCalls > 0 || result.AudioUsage != nil) {
		h.submitMandatoryUsageRecordTask(parent, task)
		return
	}
	h.submitUsageRecordTask(parent, task)
}

func (h *OpenAIGatewayHandler) submitMandatoryUsageRecordTask(parent context.Context, task service.UsageRecordTask) {
	if task == nil {
		return
	}
	task, _ = wrapUsageRecordTaskContext(parent, task)
	if h.usageRecordWorkerPool != nil && !h.gatewayService.DurableUsageBillingEnabled() {
		if mode := h.usageRecordWorkerPool.Submit(task); !mode.Dropped() {
			return
		}
		logger.L().With(
			zap.String("component", "handler.openai_gateway.usage"),
		).Warn("openai.usage_record_task_mandatory_sync_fallback")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.L().With(
				zap.String("component", "handler.openai_gateway.usage"),
				zap.Any("panic", recovered),
			).Error("openai.usage_record_task_panic_recovered")
		}
	}()
	task(ctx)
}

func (h *OpenAIGatewayHandler) acquireImageGenerationSlot(c *gin.Context, streamStarted bool) (func(), bool) {
	if h == nil || h.cfg == nil || h.imageLimiter == nil {
		return nil, true
	}
	imageConcurrency := h.cfg.Gateway.ImageConcurrency
	wait := strings.TrimSpace(imageConcurrency.OverflowMode) == config.ImageConcurrencyOverflowModeWait
	release, acquired := h.imageLimiter.Acquire(
		c.Request.Context(),
		imageConcurrency.Enabled,
		imageConcurrency.MaxConcurrentRequests,
		wait,
		time.Duration(imageConcurrency.WaitTimeoutSeconds)*time.Second,
		imageConcurrency.MaxWaitingRequests,
	)
	if acquired {
		return release, true
	}
	h.handleStreamingAwareErrorWithCode(c, http.StatusTooManyRequests, "rate_limit_error", gatewayConcurrencyLimitCode, "Image generation concurrency limit exceeded, please retry later", streamStarted, false)
	return nil, false
}

// handleConcurrencyError handles concurrency-related acquire errors.
func (h *OpenAIGatewayHandler) handleConcurrencyError(c *gin.Context, err error, slotType string, streamStarted bool) {
	status, errType, code, message := concurrencyErrorResponse(err, slotType)
	h.handleStreamingAwareErrorWithCode(c, status, errType, code, message, streamStarted, false)
}

func (h *OpenAIGatewayHandler) handleFailoverExhausted(c *gin.Context, failoverErr *service.UpstreamFailoverError, streamStarted bool) {
	if failoverErr == nil {
		h.handleFailoverExhaustedSimple(c, http.StatusBadGateway, streamStarted)
		return
	}
	if failoverErr.Reason == service.OpenAIRequestFilteredReason {
		if !service.IsResponseCommitted(c) && !c.Writer.Written() {
			service.MarkResponseCommitted(c)
			h.handleStreamingAwareErrorWithCode(c, http.StatusBadRequest, "invalid_request_error",
				"request_filtered", "Request filtered by the upstream gateway", streamStarted, false)
		}
		return
	}
	if failoverErr.Reason == service.OpenAIAlphaSearchRejectedReason && !streamStarted {
		h.gatewayService.WriteAlphaSearchResponse(c, failoverErr.StatusCode, failoverErr.ResponseHeaders, failoverErr.ResponseBody)
		return
	}
	if failoverErr.Reason == service.OpenAIMediaUnsupportedReason {
		service.SetOpsUpstreamError(c, failoverErr.StatusCode, failoverErr.ClientMessage, "")
		h.handleStreamingAwareErrorWithCode(c, failoverErr.ClientStatusCode, "invalid_request_error", string(failoverErr.Reason), failoverErr.ClientMessage, streamStarted, false)
		return
	}
	if failoverErr.Reason == service.OpenAIResponsesToolsUnsupportedReason || failoverErr.Reason == service.OpenAIAudioInputDisabledReason {
		// No upstream request was sent for this local capability mismatch. Keep
		// the original client error without attributing it to upstream health.
		h.handleStreamingAwareError(c, failoverErr.ClientStatusCode, "invalid_request_error", failoverErr.ClientMessage, streamStarted)
		return
	}
	switch {
	case failoverErr.IsExcelBPSImageAdmissionRejection():
		copyForkRetryAfter(c, failoverErr.ResponseHeaders)
	case failoverErr.IsOpenAICapacityShed():
		// Preserve bounded capacity hints across fork relays, but omit long
		// provider overload windows instead of turning them into a cooldown.
		copyForkCapacityRetryAfter(c, failoverErr.ResponseHeaders, service.DownstreamRetryAfterMaxSeconds(h.cfg))
	case failoverErr.RequestScopedTransient:
		copyForkRetryAfter(c, failoverErr.ResponseHeaders)
	}
	// Local BPS image admission rejection: nothing reached the upstream, so
	// keep the fixed code and message of the image relay limit.
	if failoverErr.IsExcelBPSImageAdmissionRejection() {
		errType := "server_error"
		if failoverErr.ClientStatusCode == http.StatusRequestEntityTooLarge {
			errType = "invalid_request_error"
		}
		h.handleStreamingAwareErrorWithCode(c, failoverErr.ClientStatusCode, errType, string(failoverErr.Reason), failoverErr.ClientMessage, streamStarted, false)
		return
	}
	if failoverErr.Reason == service.OpenAIVideoReadToolUnsupportedReason {
		status := failoverErr.ClientStatusCode
		if status <= 0 {
			status = http.StatusUnprocessableEntity
		}
		message := strings.TrimSpace(failoverErr.ClientMessage)
		if message == "" {
			message = service.OpenAIVideoReadToolUnsupportedMessage
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
		service.SetOpsUpstreamError(c, status, message, "")
		h.handleStreamingAwareError(c, status, "invalid_request_error", message, streamStarted)
		return
	}
	applyRateLimitRetryAfter(c, failoverErr, h.cfg)
	if failoverErr.IsOpenAIRequestBodyTooLarge() {
		// An operator-configured passthrough rule wins over the built-in body
		// limit mapping below. Failover on 413 exists because different
		// accounts can front proxies with different body limits, so the
		// switching itself is left intact; what the rule controls is the
		// client-facing response once failover is exhausted. Without this
		// check a 413 rule can never match on the native /responses path,
		// because the body-limit branch returns before the generic rule
		// lookup further down.
		if h.applyOpenAIFailoverPassthroughRule(c, failoverErr.StatusCode, failoverErr.ResponseBody, streamStarted) {
			return
		}
		service.SetOpsUpstreamError(c, http.StatusRequestEntityTooLarge, service.OpenAIRequestBodyTooLargeClientMessage, "")
		h.handleStreamingAwareError(
			c,
			http.StatusRequestEntityTooLarge,
			"invalid_request_error",
			service.OpenAIRequestBodyTooLargeClientMessage,
			streamStarted,
		)
		return
	}
	if failoverErr.Reason == service.OpenAIHTTPContinuationUnsupportedReason {
		message := strings.TrimSpace(failoverErr.ClientMessage)
		if message == "" {
			message = "previous_response_id requires an OpenAI API-key account for HTTP requests"
		}
		h.handleStreamingAwareError(c, http.StatusBadRequest, "invalid_request_error", message, streamStarted)
		return
	}
	// Keep pool details and identifiers out of client-visible errors and
	// passthrough rules. Ops retains the original rejection and status.
	if failoverErr.Reason == service.OpenAIToolResultPoolRejected {
		service.SetOpsUpstreamError(c, failoverErr.StatusCode, string(failoverErr.Reason), "")
		h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error", "Service temporarily unavailable", streamStarted)
		return
	}
	if failoverErr.Reason == service.OpenAIToolResultDeliveryUnknown || failoverErr.Reason == service.OpenAIToolResultRouteBound {
		service.SetOpsUpstreamError(c, failoverErr.StatusCode, string(failoverErr.Reason), "")
		message := "Tool result delivery could not be confirmed. Check the task state before continuing."
		if failoverErr.Reason == service.OpenAIToolResultRouteBound {
			message = "This tool result needs its original session. Keep the current history and try again later."
		}
		if !streamStarted && !c.Writer.Written() {
			c.Header("X-Should-Retry", "false")
		}
		h.handleStreamingAwareErrorWithCode(c, http.StatusConflict, "conflict_error", string(failoverErr.Reason), message, streamStarted, true)
		return
	}

	if failoverErr.Reason == service.OpenAIWalletExhaustedReason {
		// A relay's wallet belongs to the operator, not the downstream user.
		h.handleStreamingAwareError(c, http.StatusBadGateway, "upstream_error", "Upstream request failed", streamStarted)
		return
	}
	if failoverErr.Reason == service.OpenAIImagesInsufficientBalanceReason {
		status := failoverErr.ClientStatusCode
		if status <= 0 {
			status = http.StatusPaymentRequired
		}
		message := strings.TrimSpace(failoverErr.ClientMessage)
		if message == "" {
			message = service.OpenAIImagesInsufficientBalanceMessage
		}
		service.SetOpsUpstreamError(c, failoverErr.StatusCode, message, "")
		h.handleStreamingAwareErrorWithCode(c, status, "upstream_error", service.OpenAIImagesInsufficientBalanceCode, message, streamStarted, false)
		return
	}
	if failoverErr.IsCredentialFailure() {
		status, message := credentialFailoverClientResponse(failoverErr)
		h.handleStreamingAwareError(c, status, "upstream_error", message, streamStarted)
		return
	}
	if failoverErr.IsOpenAICapacityShed() && strings.TrimSpace(failoverErr.ClientMessage) != "" {
		status := failoverErr.ClientStatusCode
		if status <= 0 {
			status = http.StatusServiceUnavailable
		}
		h.handleStreamingAwareErrorWithCode(c, status, "server_error", service.OpenAIUpstreamCapacityCode, failoverErr.ClientMessage, streamStarted, false)
		return
	}
	// BPS rejections may echo request data: keep the fixed code and message
	// instead of passthrough rules or the upstream body.
	if failoverErr.Reason == service.ExcelBPSRateLimitedReason {
		service.SetOpsUpstreamError(c, failoverErr.StatusCode, failoverErr.ClientMessage, "")
		h.handleStreamingAwareErrorWithCode(c, failoverErr.ClientStatusCode, "rate_limit_error", string(failoverErr.Reason), failoverErr.ClientMessage, streamStarted, false)
		return
	}
	statusCode := failoverErr.StatusCode
	responseBody := failoverErr.ResponseBody
	if statusCode == http.StatusBadRequest && service.IsOpenAICompatibleModelNotFound400(responseBody) && !streamStarted {
		upstreamMsg := service.SanitizeUpstreamErrorMessage(service.ExtractUpstreamErrorMessage(responseBody))
		service.SetOpsUpstreamError(c, statusCode, upstreamMsg, "")
		service.WriteOpenAIUpstreamClientError(c, statusCode, responseBody, upstreamMsg)
		return
	}
	if service.IsOpenAISilentRefusalErrorBody(responseBody) {
		service.SetOpsUpstreamError(c, statusCode, service.OpenAISilentRefusalClientMessage(), "")
		h.handleStreamingAwareError(c, http.StatusBadGateway, "upstream_error", service.OpenAISilentRefusalClientMessage(), streamStarted)
		return
	}

	if statusCode == http.StatusBadRequest && service.IsNoAvailableAccountsBody(responseBody) {
		service.SetOpsUpstreamError(c, statusCode, service.ExtractUpstreamErrorMessage(responseBody), "")
		h.handleStreamingAwareError(c, http.StatusServiceUnavailable, "api_error", "No available accounts", streamStarted)
		return
	}
	// 先检查透传规则
	if h.applyOpenAIFailoverPassthroughRule(c, statusCode, responseBody, streamStarted) {
		return
	}

	// 记录原始上游状态码，以便 ops 错误日志捕获真实的上游错误
	upstreamMsg := service.ExtractUpstreamErrorMessage(responseBody)
	service.SetOpsUpstreamError(c, statusCode, upstreamMsg, "")

	// Same client error as ensureOpenAIStreamReadErrorResponse.
	if failoverErr.StreamReadErrorCode != "" {
		h.handleStreamingAwareErrorWithCode(
			c, http.StatusBadGateway, "upstream_error", failoverErr.StreamReadErrorCode, failoverErr.ClientMessage, streamStarted, true,
		)
		return
	}

	if code, message, ok := service.OpenAIUpstreamRecoveryRateLimit(statusCode, responseBody); ok {
		service.SetOpsUpstreamError(c, statusCode, message, "")
		h.handleStreamingAwareErrorWithCode(c, statusCode, "rate_limit_error", code, message, streamStarted, false)
		return
	}
	// 使用默认的错误映射
	status, errType, errMsg := h.mapUpstreamError(statusCode)
	h.handleStreamingAwareError(c, status, errType, errMsg, streamStarted)
}

// applyOpenAIFailoverPassthroughRule applies a configured error passthrough
// rule to an exhausted OpenAI failover. It reports whether a rule matched and
// the client response has been written; callers must return when it does.
//
// Rules are operator opt-in overrides, so they take precedence over the
// gateway's built-in mapping for the same upstream status, including the
// body-too-large branch that otherwise returns a fixed 413.
func (h *OpenAIGatewayHandler) applyOpenAIFailoverPassthroughRule(
	c *gin.Context,
	statusCode int,
	responseBody []byte,
	streamStarted bool,
) bool {
	if h.errorPassthroughService == nil || statusCode <= 0 || len(responseBody) == 0 {
		return false
	}
	rule := h.errorPassthroughService.MatchRule("openai", statusCode, responseBody)
	if rule == nil {
		return false
	}

	respCode := statusCode
	if !rule.PassthroughCode && rule.ResponseCode != nil {
		respCode = *rule.ResponseCode
	}

	msg := service.ExtractUpstreamErrorMessage(responseBody)
	if !rule.PassthroughBody && rule.CustomMessage != nil {
		msg = *rule.CustomMessage
	}

	if rule.SkipMonitoring {
		c.Set(service.OpsSkipPassthroughKey, true)
	}

	h.handleStreamingAwareError(c, respCode, "upstream_error", msg, streamStarted)
	return true
}

func credentialFailoverClientResponse(failoverErr *service.UpstreamFailoverError) (int, string) {
	if failoverErr != nil && failoverErr.Reason == service.OpenAIUpstreamAccessStateReason && strings.TrimSpace(failoverErr.ClientMessage) != "" {
		status := failoverErr.ClientStatusCode
		if status <= 0 {
			status = http.StatusServiceUnavailable
		}
		return status, failoverErr.ClientMessage
	}
	if failoverErr != nil && failoverErr.Reason == service.AntigravityCredentialRejectedReason {
		return http.StatusBadGateway, service.AntigravityCredentialRejectedClientMessage
	}
	return http.StatusServiceUnavailable, service.GrokCredentialUnavailableClientMessage
}

func (h *OpenAIGatewayHandler) handleFailoverExhaustedSimple(c *gin.Context, statusCode int, streamStarted bool) {
	status, errType, errMsg := h.mapUpstreamError(statusCode)
	service.SetOpsUpstreamError(c, statusCode, errMsg, "")
	h.handleStreamingAwareError(c, status, errType, errMsg, streamStarted)
}

func (h *OpenAIGatewayHandler) mapUpstreamError(statusCode int) (int, string, string) {
	switch statusCode {
	case 401:
		return http.StatusBadGateway, "upstream_error", "Upstream authentication failed, please contact administrator"
	case 403:
		return http.StatusBadGateway, "upstream_error", "Upstream access forbidden, please contact administrator"
	case 429:
		return http.StatusTooManyRequests, "rate_limit_error", "Upstream rate limit exceeded, please retry later"
	case 529:
		return http.StatusServiceUnavailable, "upstream_error", "Upstream service overloaded, please retry later"
	case 500, 502, 503, 504:
		return http.StatusBadGateway, "upstream_error", "Upstream service temporarily unavailable"
	default:
		return http.StatusBadGateway, "upstream_error", "Upstream request failed"
	}
}

// handleStreamingAwareError handles errors that may occur after streaming has started
func (h *OpenAIGatewayHandler) handleStreamingAwareError(c *gin.Context, status int, errType, message string, streamStarted bool) {
	h.handleStreamingAwareErrorWithCode(c, status, errType, "", message, streamStarted, false)
}

func (h *OpenAIGatewayHandler) handleStreamingAwareErrorWithCode(
	c *gin.Context,
	status int,
	errType string,
	code string,
	message string,
	streamStarted bool,
	countTowardsSLA bool,
) {
	// body-signal compact 心跳可能已把响应头提交为 200：先停心跳（建立
	// happens-before，接管 ResponseWriter），并升级为流内错误处理。
	if service.StopOpenAICompactSSEKeepaliveCommitted(c) {
		streamStarted = true
	}
	if streamStarted {
		if countTowardsSLA {
			service.MarkOpsStreamFailure(c, errType, code, message, status)
		} else {
			service.MarkOpsStreamError(c, errType, message, status)
		}
		// /v1/responses 的严格 SDK（Codex CLI）要求终止事件必须属于
		// response.completed/failed/incomplete/cancelled 集合。
		// 通用 `event: error` 帧不被识别为终止事件，会导致
		// "stream closed before response.completed"。
		if inboundIsResponses(c) {
			if writeResponsesFailedSSE(c, errType, code, message) {
				return
			}
		}
		// Stream already started, send error as SSE event then close
		flusher, ok := c.Writer.(http.Flusher)
		if ok {
			errorObject := gin.H{"type": errType, "message": message}
			if code != "" {
				errorObject["code"] = code
			}
			payload, err := json.Marshal(gin.H{"error": errorObject})
			if err != nil {
				payload = []byte(`{"error":{"type":"upstream_error","message":"Upstream request failed"}}`)
			}
			errorEvent := "event: error\ndata: " + string(payload) + "\n\n"
			if _, err := fmt.Fprint(c.Writer, errorEvent); err != nil {
				_ = c.Error(err)
			}
			flusher.Flush()
		}
		return
	}

	// Normal case: return JSON response with proper status code
	if code == "" {
		h.errorResponse(c, status, errType, message)
		return
	}
	c.JSON(status, gin.H{"error": gin.H{
		"type": errType, "code": code, "message": message,
	}})
}

func (h *OpenAIGatewayHandler) ensureOpenAIStreamReadErrorResponse(c *gin.Context, err error, streamStarted bool) bool {
	code, message, ok := service.OpenAIUpstreamStreamReadErrorDetails(err)
	if !ok || c == nil || c.Writer == nil || service.IsResponseCommitted(c) {
		return false
	}
	if c.Writer.Written() {
		streamStarted = true
	}
	h.handleStreamingAwareErrorWithCode(
		c, http.StatusBadGateway, "upstream_error", code, message, streamStarted, true,
	)
	return true
}

// ensureForwardErrorResponse 在 Forward 返回错误但尚未写响应时补写统一错误响应。
func (h *OpenAIGatewayHandler) ensureForwardErrorResponse(c *gin.Context, streamStarted bool) bool {
	if c == nil || c.Writer == nil {
		return false
	}
	if c.Request != nil && errors.Is(c.Request.Context().Err(), context.Canceled) {
		failoverClientGone(c)
		return false
	}
	// 先停 compact 心跳再读 Writer 状态，避免与心跳 goroutine 竞争。
	compactKeepaliveCommitted := service.StopOpenAICompactSSEKeepaliveCommitted(c)
	if compactKeepaliveCommitted {
		streamStarted = true
	}
	imageKeepalivePresent := service.OpenAIImagesJSONKeepalivePresent(c)
	service.StopOpenAIImagesJSONKeepaliveCommitted(c)
	imageKeepalivePaddingOnly := false
	imageKeepaliveResponseWritten := false
	if imageKeepalivePresent {
		adjustedSize := service.OpenAIImagesJSONKeepaliveAdjustedWrittenSize(c)
		imageKeepalivePaddingOnly = adjustedSize < 0
		imageKeepaliveResponseWritten = adjustedSize >= 0
	}
	compactKeepaliveHasMeaningfulOutput := compactKeepaliveCommitted && service.OpenAICompactKeepaliveAdjustedWrittenSize(c) > 0
	// Compact keepalive may have committed 200 headers without writing a
	// semantic SSE event. In that case the Responses stream still needs its
	// protocol-correct terminal response.failed event.
	if (service.IsResponseCommitted(c) && (!compactKeepaliveCommitted || compactKeepaliveHasMeaningfulOutput)) || (!compactKeepaliveCommitted && imageKeepaliveResponseWritten) {
		return false
	}
	if c.Writer.Written() && !imageKeepalivePaddingOnly {
		streamStarted = true
	}
	h.handleStreamingAwareError(c, http.StatusBadGateway, "upstream_error", "Upstream request failed", streamStarted)
	return true
}

func shouldLogOpenAIForwardFailureAsWarn(c *gin.Context, wroteFallback bool) bool {
	if wroteFallback {
		return false
	}
	if c == nil || c.Writer == nil {
		return false
	}
	return c.Writer.Written()
}

// openAIForwardErrorAlreadyCommunicated reports whether Forward returned an
// error after it had already written the upstream terminal error response to
// the client.
//
// This matters for Responses streams: upstream may return HTTP 200 with a
// non-retryable `response.failed` event (for example a policy/safety rejection).
// The service layer forwards that terminal event verbatim, then returns an
// error so the caller can log/account for the failed upstream response. The
// handler must not append its generic fallback `response.failed`, otherwise
// strict clients may see the useful upstream message replaced by "Upstream
// request failed" or receive duplicate terminal events.
func openAIForwardErrorAlreadyCommunicated(c *gin.Context, writerSizeBeforeForward int, err error) bool {
	if err == nil || c == nil || c.Writer == nil {
		return false
	}
	// 与快照同口径：排除 compact 心跳字节，避免"仅心跳写出"被误判为
	// 响应已写出（#3887）。
	if service.OpenAICompactKeepaliveAdjustedWrittenSize(c) == writerSizeBeforeForward ||
		service.OpenAIImagesJSONKeepaliveAdjustedWrittenSize(c) == writerSizeBeforeForward {
		return false
	}
	var incomplete *service.OpenAIWSSSEIncompleteError
	if errors.As(err, &incomplete) && incomplete.ResponseWritten {
		return true
	}

	// cyber_policy 命中时上游原始错误体已透传给客户端（非流式 c.Data 写出 400 body，
	// 流式写出 response.failed 事件），不能再让 ensureForwardErrorResponse 追加
	// fallback —— 否则在已写出的完整响应尾部追加 SSE（responses 端点尾随
	// response.failed、chat 端点尾随 event:error），污染响应体。Size 已变化证明响应确已写出。
	if service.GetOpsCyberPolicy(c) != nil {
		return true
	}

	msg := strings.TrimSpace(err.Error())
	for _, prefix := range []string{
		"upstream response failed:",
		"non-streaming openai protocol error:",
	} {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	return false
}

func openAIForwardMayFailover(c *gin.Context, writerSizeBeforeForward int, failoverErr *service.UpstreamFailoverError) bool {
	if c == nil || c.Writer == nil {
		return false
	}
	if service.OpenAICompactKeepaliveAdjustedWrittenSize(c) == writerSizeBeforeForward {
		return true
	}
	return failoverErr != nil && failoverErr.SafeToFailoverAfterWrite
}

func openAIRequestAllowsFailoverReplay(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	return !failoverClientGone(c)
}

func openAIFirstOutputFailoverExhausted(cfg *config.Config, failoverErr *service.UpstreamFailoverError, switchCount *int) bool {
	if failoverErr == nil || !failoverErr.SafeToFailoverAfterWrite || switchCount == nil {
		return false
	}
	maxSwitches := defaultOpenAIFirstOutputTimeoutMaxSwitches
	if cfg != nil && cfg.Gateway.OpenAIFirstOutputTimeoutMaxSwitches > 0 {
		maxSwitches = cfg.Gateway.OpenAIFirstOutputTimeoutMaxSwitches
	}
	if *switchCount >= maxSwitches {
		return true
	}
	*switchCount = *switchCount + 1
	return false
}

// errorResponse returns OpenAI API format error response
func (h *OpenAIGatewayHandler) errorResponse(c *gin.Context, status int, errType, message string) {
	// body-signal compact 心跳可能已把响应头提交为 200：JSON 错误体会与已
	// 提交的 SSE 流交错，必须降级为 response.failed 终止事件（#3887）。
	if service.StopOpenAICompactSSEKeepaliveCommitted(c) {
		service.MarkOpsStreamError(c, errType, message, status)
		if writeResponsesFailedSSE(c, errType, "", message) {
			return
		}
	}
	c.JSON(status, gin.H{
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
}

// openAICompactKeepaliveInterval 复用流式 keepalive 配置作为 compact 下游
// 心跳间隔；0 表示禁用（与流式路径语义一致）。
func (h *OpenAIGatewayHandler) openAICompactKeepaliveInterval() time.Duration {
	if h.cfg == nil || h.cfg.Gateway.StreamKeepaliveInterval <= 0 {
		return 0
	}
	return time.Duration(h.cfg.Gateway.StreamKeepaliveInterval) * time.Second
}

func setOpenAIClientTransportHTTP(c *gin.Context) {
	service.SetOpenAIClientTransport(c, service.OpenAIClientTransportHTTP)
}

func setOpenAIClientTransportWS(c *gin.Context) {
	service.SetOpenAIClientTransport(c, service.OpenAIClientTransportWS)
}

func ensureOpenAIPoolModeSessionHash(sessionHash string, account *service.Account) string {
	if sessionHash != "" || account == nil || !account.IsPoolMode() {
		return sessionHash
	}
	// 为当前请求生成一次性粘性会话键，确保同账号重试不会重新负载均衡到其他账号。
	return "openai-pool-retry-" + uuid.NewString()
}

func openAIWSIngressFallbackSessionSeed(userID, apiKeyID int64, groupID *int64) string {
	gid := int64(0)
	if groupID != nil {
		gid = *groupID
	}
	return fmt.Sprintf("openai_ws_ingress:%d:%d:%d", gid, userID, apiKeyID)
}

func isOpenAIWSUpgradeRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return false
	}
	return strings.Contains(strings.ToLower(strings.TrimSpace(r.Header.Get("Connection"))), "upgrade")
}

// blockedModelAllowlistCandidate 对全部候选模型逐一校验分组白名单，返回第一个
// 未命中的值（全部命中或白名单未开启返回空串）。WS 帧与 HTTP 请求体共用该
// 规则：重复 model 键/大小写变体可能被上游按末值绑定，任一未命中即拒绝。
func blockedModelAllowlistCandidate(group *service.Group, candidates []string) string {
	if group == nil || !group.ModelAllowlistEnabled() {
		return ""
	}
	for _, candidate := range candidates {
		if !group.ModelAllowlist.Allows(candidate) {
			return candidate
		}
	}
	return ""
}

// openAIWSUserSlotWait bounds how long a WebSocket turn waits for a user
// concurrency slot. It is longer than the HTTP wait because a rejected
// WebSocket turn costs more: the client has already uploaded the full request,
// and repeated rejections move the whole session to HTTP. It stays well below
// the default Codex stream idle timeout of five minutes.

// acquireOpenAIWSUserSlot waits for a user concurrency slot for a WebSocket
// turn instead of rejecting it at once. By the time a turn needs a slot, the
// client has already uploaded the full request, and clients such as Codex
// switch the session to HTTP after repeated rejections, which then resends the
// whole context on every turn.
//
// acquired is false without an error when the wait timed out, the wait queue
// is full or the connection context ended; callers close the connection with
// StatusTryAgainLater as before.

func closeOpenAIClientWS(conn *coderws.Conn, status coderws.StatusCode, reason string) {
	if conn == nil {
		return
	}
	reason = strings.TrimSpace(reason)
	if len(reason) > 120 {
		reason = reason[:120]
	}
	_ = conn.Close(status, reason)
	_ = conn.CloseNow()
}

func openAIWSNextAttemptMessage(current, retryPayload []byte, retryCurrentTurn bool) ([]byte, bool) {
	if !retryCurrentTurn {
		return append([]byte(nil), current...), true
	}
	if len(retryPayload) == 0 {
		return nil, false
	}
	return append([]byte(nil), retryPayload...), true
}

func writeWSBillingError(ctx context.Context, conn *coderws.Conn, err error) {
	status, code, message, _ := billingErrorDetails(err)
	payload, _ := json.Marshal(gin.H{"type": "error", "status": status, "error": gin.H{"type": code, "code": code, "message": message}})
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = service.WriteCapturedWSClient(writeCtx, conn, coderws.MessageText, payload)
}

func closeOpenAIWSFailoverExhausted(c *gin.Context, conn *coderws.Conn, failoverErr *service.UpstreamFailoverError) {
	intendedStatus := http.StatusBadGateway
	errorType := "upstream_error"
	errorCode := "upstream_ws_failover_exhausted"
	message := "upstream websocket proxy failed"
	closeStatus := coderws.StatusInternalError
	writeErrorFrame := false

	if failoverErr != nil {
		if reason := strings.TrimSpace(string(failoverErr.Reason)); reason != "" {
			errorCode = reason
		}
		if failoverErr.Reason == service.OpenAIMediaUnsupportedReason {
			intendedStatus = failoverErr.ClientStatusCode
			errorType = "invalid_request_error"
			message = failoverErr.ClientMessage
			closeStatus = coderws.StatusPolicyViolation
			writeErrorFrame = true
		} else if failoverErr.Reason == service.OpenAIWSModelUnavailableReason {
			intendedStatus = failoverErr.StatusCode
			errorType, errorCode = "invalid_request_error", "model_not_found"
			message = "requested model is unavailable on eligible upstream accounts; reconnect with complete context"
			closeStatus = coderws.StatusTryAgainLater
			writeErrorFrame = true
		} else if failoverErr.Stage == service.GatewayFailureStageAccountAuth {
			intendedStatus = http.StatusServiceUnavailable
			errorType = "api_error"
			message = service.GrokCredentialUnavailableClientMessage
			closeStatus = coderws.StatusTryAgainLater
		} else {
			switch failoverErr.StatusCode {
			case http.StatusTooManyRequests:
				intendedStatus = http.StatusTooManyRequests
				errorType = "rate_limit_error"
				message = "upstream rate limit exceeded, please retry later"
				closeStatus = coderws.StatusTryAgainLater
			case 529, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
				intendedStatus = failoverErr.StatusCode
				message = "upstream service temporarily unavailable"
				closeStatus = coderws.StatusTryAgainLater
			case http.StatusUnauthorized, http.StatusForbidden:
				intendedStatus = failoverErr.StatusCode
				errorType = "authentication_error"
				message = "upstream websocket authentication failed"
				closeStatus = coderws.StatusPolicyViolation
			}
		}
	}

	if failoverErr != nil {
		switch gjson.GetBytes(failoverErr.ResponseBody, "error.code").String() {
		case "insufficient_quota":
			intendedStatus, errorType, errorCode, message, writeErrorFrame = 429, "insufficient_quota", "insufficient_quota", "Upstream quota exhausted", true
		case "model_not_found":
			if !writeErrorFrame {
				intendedStatus, errorType, errorCode, message, writeErrorFrame = failoverErr.StatusCode, "invalid_request_error", "model_not_found", "Requested model is unavailable", true
			}
		}
		if code, safeMessage, ok := service.OpenAIUpstreamRecoveryRateLimit(failoverErr.StatusCode, failoverErr.ResponseBody); ok {
			errorCode, message = code, safeMessage
			writeErrorFrame = true
		}
	}
	if writeErrorFrame {
		payload, _ := json.Marshal(gin.H{"type": "error", "status": intendedStatus,
			"error": gin.H{"type": errorType, "code": errorCode, "message": message}})
		writeCtx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		_ = service.WriteCapturedWSClient(writeCtx, conn, coderws.MessageText, payload)
		cancel()
	}
	service.MarkOpsStreamFailure(c, errorType, errorCode, message, intendedStatus)
	closeOpenAIClientWS(conn, closeStatus, message)
}

func writeContentModerationWSError(ctx context.Context, conn *coderws.Conn, decision *service.ContentModerationDecision) {
	if conn == nil || decision == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	message := strings.TrimSpace(decision.Message)
	if message == "" {
		message = "content moderation blocked this request"
	}
	payload, err := json.Marshal(gin.H{
		"event_id": "evt_content_moderation_blocked",
		"type":     "error",
		"error": gin.H{
			"type":    "invalid_request_error",
			"code":    contentModerationErrorCode(decision),
			"message": message,
		},
	})
	if err != nil {
		payload = []byte(`{"event_id":"evt_content_moderation_blocked","type":"error","error":{"type":"invalid_request_error","code":"content_policy_violation","message":"content moderation blocked this request"}}`)
	}
	writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = service.WriteCapturedWSClient(writeCtx, conn, coderws.MessageText, payload)
}

// writePreviousResponseNotFoundWSError sends an error frame telling the client
// that previous_response_id could not be resolved to its owning upstream chain.
func writePreviousResponseNotFoundWSError(ctx context.Context, conn *coderws.Conn) {
	if conn == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	payload, err := json.Marshal(gin.H{
		"event_id": "evt_previous_response_not_found",
		"type":     "error",
		"status":   http.StatusBadRequest,
		"error": gin.H{
			"type":    "invalid_request_error",
			"code":    "previous_response_not_found",
			"message": "Previous response not found; reconnect with full input history.",
		},
	})
	if err != nil {
		payload = []byte(`{"event_id":"evt_previous_response_not_found","type":"error","status":400,"error":{"type":"invalid_request_error","code":"previous_response_not_found","message":"Previous response not found; reconnect with full input history."}}`)
	}
	writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = conn.Write(writeCtx, coderws.MessageText, payload)
}

// writeCyberSessionBlockedWSError sends an error frame telling the client this
// session is blocked by the cyber session block (F5a) before closing.
func writeCyberSessionBlockedWSError(ctx context.Context, conn *coderws.Conn) {
	if conn == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	payload, err := json.Marshal(gin.H{
		"event_id": "evt_cyber_session_blocked",
		"type":     "error",
		"error": gin.H{
			"type":    "permission_error",
			"code":    "session_blocked_by_cyber_policy",
			"message": cyberSessionBlockedClientMsg,
		},
	})
	if err != nil {
		payload = []byte(`{"event_id":"evt_cyber_session_blocked","type":"error","error":{"type":"permission_error","code":"session_blocked_by_cyber_policy","message":"This session is blocked by cyber-security policy, please start a new session"}}`)
	}
	writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = service.WriteCapturedWSClient(writeCtx, conn, coderws.MessageText, payload)
}

func writeCyberSessionIdentityRejectedWSError(ctx context.Context, conn *coderws.Conn, metadata service.OpenAIClientSessionIdentityMetadata) {
	if conn == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	code, message := cyberSessionIdentityError(metadata)
	payload, err := json.Marshal(gin.H{
		"event_id": "evt_cyber_session_identity_rejected",
		"type":     "error",
		"error": gin.H{
			"type":    "invalid_request_error",
			"code":    code,
			"message": message,
		},
	})
	if err != nil {
		payload = []byte(`{"event_id":"evt_cyber_session_identity_rejected","type":"error","error":{"type":"invalid_request_error","code":"cyber_session_identity_required","message":"A stable thread_id or session_id is required"}}`)
	}
	writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = service.WriteCapturedWSClient(writeCtx, conn, coderws.MessageText, payload)
}

// cyberPolicyRecordedKey guards against double-firing recordCyberPolicyIfMarked
// within one request (e.g. in a retry/failover loop).
const (
	cyberPolicyRecordedKey  = "ops_cyber_recorded"
	openAISafetyRecordedKey = "ops_openai_safety_recorded"
)

// cyberPolicyOpsErrorMeta carries request-scoped fields captured outside the
// async goroutine for building the cyber ops_error_logs entry.
type cyberPolicyOpsErrorMeta struct {
	RequestID         string
	ClientRequestID   string
	Platform          string
	Model             string
	RequestPath       string
	Stream            bool
	InboundEndpoint   string
	UserAgent         string
	APIKeyPrefix      string
	UserID            int64
	APIKeyID          int64
	AccountID         int64
	GroupID           *int64
	ClientIP          string
	CreatedAt         time.Time
	SessionBlockKey   string
	IdentityStatus    string
	IdentityKind      string
	IdentitySource    string
	IdentityInherited bool
	WSTurnAdmission   bool
}

// buildCyberPolicyOpsErrorEntry builds the ops_error_logs entry for an upstream
// cyber_policy hit. StatusCode mirrors what the codex client actually received
// (400 non-stream / 200 stream), per F6.
func buildCyberPolicyOpsErrorEntry(meta cyberPolicyOpsErrorMeta, mark *service.CyberPolicyMark) *service.OpsInsertErrorLogInput {
	rt := int16(service.RequestTypeCyberBlocked)
	errType := mark.EffectiveOpsErrorType()
	entry := &service.OpsInsertErrorLogInput{
		RequestID:         meta.RequestID,
		ClientRequestID:   meta.ClientRequestID,
		Platform:          meta.Platform,
		Model:             meta.Model,
		RequestPath:       meta.RequestPath,
		Stream:            meta.Stream,
		InboundEndpoint:   meta.InboundEndpoint,
		RequestType:       &rt,
		UserAgent:         meta.UserAgent,
		APIKeyPrefix:      meta.APIKeyPrefix,
		ErrorPhase:        "request",
		ErrorType:         errType,
		Severity:          "P3",
		StatusCode:        mark.UpstreamStatus,
		IsBusinessLimited: true,
		ErrorMessage:      appendCyberIdentityMetadata(errType+": "+mark.Message, meta),
		// 原始 body 直接入队；ops service 落库前统一走 sanitizeErrorBodyForStorage 脱敏与截断。
		ErrorBody:   mark.Body,
		ErrorSource: "upstream_http",
		ErrorOwner:  "provider",
		CreatedAt:   meta.CreatedAt,
	}
	if meta.UserID > 0 {
		entry.UserID = &meta.UserID
	}
	if meta.APIKeyID > 0 {
		entry.APIKeyID = &meta.APIKeyID
	}
	if meta.AccountID > 0 {
		entry.AccountID = &meta.AccountID
	}
	entry.GroupID = meta.GroupID
	if meta.ClientIP != "" {
		entry.ClientIP = &meta.ClientIP
	}
	return entry
}

// 双语单串：网关客户端面向中英用户，且本错误无 i18n 协商通道。
const cyberSessionBlockedClientMsg = "该会话已被网络安全策略屏蔽，请开启新会话 / This session is blocked by cyber-security policy, please start a new session"

// buildCyberSessionBlockedOpsEntry builds the ops_error_logs entry for a request
// rejected locally by the cyber session block (F5a). Distinct error_type from
// upstream `cyber_policy`; never feeds moderation logs / violation counting
// (the request never reached upstream — see spec).
func buildCyberSessionBlockedOpsEntry(meta cyberPolicyOpsErrorMeta) *service.OpsInsertErrorLogInput {
	rt := int16(service.RequestTypeCyberBlocked)
	entry := &service.OpsInsertErrorLogInput{
		RequestID:         meta.RequestID,
		ClientRequestID:   meta.ClientRequestID,
		Platform:          meta.Platform,
		Model:             meta.Model,
		RequestPath:       meta.RequestPath,
		Stream:            meta.Stream,
		InboundEndpoint:   meta.InboundEndpoint,
		RequestType:       &rt,
		UserAgent:         meta.UserAgent,
		APIKeyPrefix:      meta.APIKeyPrefix,
		ErrorPhase:        "request",
		ErrorType:         "cyber_policy_session_blocked",
		Severity:          "P3",
		StatusCode:        http.StatusForbidden,
		IsBusinessLimited: true,
		ErrorMessage:      "cyber_policy_session_blocked: request rejected locally by session block",
		ErrorSource:       "gateway_local",
		ErrorOwner:        "platform",
		CreatedAt:         meta.CreatedAt,
		// AccountID 有意不设：请求在账号选择前即被拒绝。
	}
	if meta.SessionBlockKey != "" {
		entry.ErrorBody = "session_block_key=" + meta.SessionBlockKey
	}
	if meta.UserID > 0 {
		entry.UserID = &meta.UserID
	}
	if meta.APIKeyID > 0 {
		entry.APIKeyID = &meta.APIKeyID
	}
	entry.GroupID = meta.GroupID
	if meta.ClientIP != "" {
		entry.ClientIP = &meta.ClientIP
	}
	return entry
}

func buildCyberSessionIdentityRejectedOpsEntry(meta cyberPolicyOpsErrorMeta) *service.OpsInsertErrorLogInput {
	message := "cyber_session_identity_rejected: request rejected before account selection"
	if meta.WSTurnAdmission {
		message = "cyber_session_identity_rejected: websocket turn rejected during session identity admission"
	}
	rt := int16(service.RequestTypeCyberBlocked)
	entry := &service.OpsInsertErrorLogInput{
		RequestID:         meta.RequestID,
		ClientRequestID:   meta.ClientRequestID,
		Platform:          meta.Platform,
		Model:             meta.Model,
		RequestPath:       meta.RequestPath,
		Stream:            meta.Stream,
		InboundEndpoint:   meta.InboundEndpoint,
		RequestType:       &rt,
		UserAgent:         meta.UserAgent,
		APIKeyPrefix:      meta.APIKeyPrefix,
		ErrorPhase:        "request",
		ErrorType:         "cyber_session_identity_rejected",
		Severity:          "P3",
		StatusCode:        http.StatusBadRequest,
		IsBusinessLimited: true,
		ErrorMessage:      appendCyberIdentityMetadata(message, meta),
		ErrorSource:       "gateway_local",
		ErrorOwner:        "client",
		CreatedAt:         meta.CreatedAt,
	}
	if meta.UserID > 0 {
		entry.UserID = &meta.UserID
	}
	if meta.APIKeyID > 0 {
		entry.APIKeyID = &meta.APIKeyID
	}
	entry.GroupID = meta.GroupID
	if meta.ClientIP != "" {
		entry.ClientIP = &meta.ClientIP
	}
	return entry
}

func appendCyberIdentityMetadata(message string, meta cyberPolicyOpsErrorMeta) string {
	status := strings.TrimSpace(meta.IdentityStatus)
	if status == "" {
		return message
	}
	message += "; session_identity_status=" + status
	if kind := strings.TrimSpace(meta.IdentityKind); kind != "" {
		message += "; session_identity_kind=" + kind
	}
	if source := strings.TrimSpace(meta.IdentitySource); source != "" {
		message += "; session_identity_source=" + source
	}
	if meta.IdentityInherited {
		message += "; session_identity_inherited=true"
	}
	return message
}

// cyberSessionBlockFormat selects the per-endpoint error envelope for a locally
// blocked session (用户决策：兼容路径各自格式).
type cyberSessionBlockFormat int

const (
	cyberBlockFormatResponses cyberSessionBlockFormat = iota
	cyberBlockFormatChat
	cyberBlockFormatAnthropic
)

// rejectIfCyberSessionBlocked resolves and observes the request identity before
// account selection. When the default-off strict gate is enabled, untrusted
// identities are rejected before routing. Exact session blocks are then checked
// only while the main cyber session block switch is enabled.

func writeCyberSessionBlockedResponse(c *gin.Context, format cyberSessionBlockFormat) {
	// body-signal compact 心跳可能已把响应头提交为 200（cyber 检查在用户槽位
	// 长等待之后执行）：以 response.failed 终止事件回传；未提交时停拍后照常
	// 写 JSON（#3887）。
	if service.StopOpenAICompactSSEKeepaliveCommitted(c) {
		service.MarkOpsStreamError(c, "permission_error", cyberSessionBlockedClientMsg, http.StatusForbidden)
		service.MarkResponseCommitted(c)
		if writeResponsesFailedSSE(c, "permission_error", "", cyberSessionBlockedClientMsg) {
			return
		}
	}
	if c != nil && c.Writer != nil && c.Writer.Written() &&
		strings.HasPrefix(strings.ToLower(c.Writer.Header().Get("Content-Type")), "text/event-stream") {
		service.MarkOpsStreamError(c, "permission_error", cyberSessionBlockedClientMsg, http.StatusForbidden)
		service.MarkResponseCommitted(c)
		switch {
		case format == cyberBlockFormatResponses || inboundIsResponses(c):
			_ = writeResponsesFailedSSE(c, "permission_error", "session_blocked_by_cyber_policy", cyberSessionBlockedClientMsg)
		case format == cyberBlockFormatAnthropic:
			c.SSEvent("error", gin.H{
				"type": "error",
				"error": gin.H{
					"type":    "permission_error",
					"message": cyberSessionBlockedClientMsg,
				},
			})
			c.Writer.Flush()
		default:
			if flusher, ok := c.Writer.(http.Flusher); ok {
				payload, err := json.Marshal(gin.H{
					"error": gin.H{
						"type":    "permission_error",
						"code":    "session_blocked_by_cyber_policy",
						"message": cyberSessionBlockedClientMsg,
					},
				})
				if err == nil {
					_, _ = fmt.Fprintf(c.Writer, "data: %s\n\n", payload)
					flusher.Flush()
				}
			}
		}
		return
	}
	switch format {
	case cyberBlockFormatAnthropic:
		c.JSON(http.StatusForbidden, gin.H{"type": "error", "error": gin.H{
			"type":    "permission_error",
			"message": cyberSessionBlockedClientMsg,
		}})
	default: // cyberBlockFormatResponses 与 cyberBlockFormatChat：同构的 OpenAI error envelope
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{
			"type":    "permission_error",
			"code":    "session_blocked_by_cyber_policy",
			"message": cyberSessionBlockedClientMsg,
		}})
	}
}

// rejectIfCyberSessionBlocked checks the session-block table before account
// selection and writes the endpoint-specific response when blocked.
func (h *OpenAIGatewayHandler) rejectIfCyberSessionBlocked(c *gin.Context, apiKey *service.APIKey, body []byte, model string, format cyberSessionBlockFormat) bool {
	if h == nil || h.gatewayService == nil || apiKey == nil {
		return false
	}
	identity := service.ResolveCyberSessionIdentity(apiKey.ID, c, body)
	enabled, _ := h.gatewayService.CyberSessionBlockRuntime(c.Request.Context())
	strictRejected := enabled && h.gatewayService.CyberSessionIdentityStrictEnabled(c.Request.Context()) && !identity.Resolved()
	observeOpenAICyberSessionIdentity(identity, strictRejected, false)
	if strictRejected {
		h.writeCyberSessionIdentityRejected(c, apiKey, model, format, identity.Metadata)
		return true
	}
	if !enabled {
		return false
	}
	key := h.findBlockedCyberSessionForRequest(c, apiKey, identity, body)
	if key == "" {
		return false
	}
	writeCyberSessionBlockedResponse(c, format)
	h.enqueueCyberSessionBlockedOpsEntry(c, apiKey, model, key)
	return true
}

func observeOpenAICyberSessionIdentity(identity service.CyberSessionIdentityResolution, strictRejected, wsIdentitySwap bool) {
	service.ObserveOpenAICyberSessionIdentity(identity.Metadata, identity.Inherited, strictRejected, wsIdentitySwap)
	if openAICyberIdentityMetricsLogCounter.Add(1)%openAICyberIdentityMetricsLogInterval != 0 {
		return
	}
	metrics := service.SnapshotOpenAICyberSessionIdentityMetrics()
	logger.L().Info("openai.cyber_session_identity_metrics",
		zap.Uint64("total", metrics.Total),
		zap.Uint64("resolved", metrics.Resolved),
		zap.Uint64("missing", metrics.Missing),
		zap.Uint64("conflict", metrics.Conflict),
		zap.Uint64("invalid", metrics.Invalid),
		zap.Uint64("inherited", metrics.Inherited),
		zap.Uint64("strict_rejected", metrics.StrictRejected),
		zap.Uint64("ws_identity_swap", metrics.WSIdentitySwap),
	)
}

func cyberSessionIdentityError(metadata service.OpenAIClientSessionIdentityMetadata) (string, string) {
	switch metadata.Status {
	case service.OpenAIClientSessionIdentityConflict:
		return "cyber_session_identity_conflict", "Conflicting session identities were provided; send one stable thread_id or session_id"
	case service.OpenAIClientSessionIdentityInvalid:
		return "cyber_session_identity_invalid", "The session identity is invalid; send a valid thread_id or session_id"
	default:
		return "cyber_session_identity_required", "A stable thread_id or session_id is required"
	}
}

func (h *OpenAIGatewayHandler) writeCyberSessionIdentityRejected(c *gin.Context, apiKey *service.APIKey, model string, format cyberSessionBlockFormat, metadata service.OpenAIClientSessionIdentityMetadata) {
	code, message := cyberSessionIdentityError(metadata)
	if format == cyberBlockFormatResponses && service.StopOpenAICompactSSEKeepaliveCommitted(c) {
		service.MarkOpsStreamError(c, "invalid_request_error", message, http.StatusBadRequest)
		if writeResponsesFailedSSE(c, "invalid_request_error", code, message) {
			h.enqueueCyberSessionIdentityRejectedOpsEntry(c, apiKey, model, metadata)
			return
		}
	}
	switch format {
	case cyberBlockFormatAnthropic:
		c.JSON(http.StatusBadRequest, gin.H{"type": "error", "error": gin.H{
			"type":    "invalid_request_error",
			"message": message,
		}})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{
			"type":    "invalid_request_error",
			"code":    code,
			"message": message,
		}})
	}
	h.enqueueCyberSessionIdentityRejectedOpsEntry(c, apiKey, model, metadata)
}

// enqueueCyberSessionBlockedOpsEntry captures request meta and enqueues the
// ops_error_logs entry for a locally blocked request.
func (h *OpenAIGatewayHandler) enqueueCyberSessionBlockedOpsEntry(c *gin.Context, apiKey *service.APIKey, model string, sessionBlockKey string) {
	if h.opsService == nil {
		return
	}
	// The dedicated cyber_session_blocked entry owns Ops semantics for this
	// request; suppress the generic middleware record of the same 403 response.
	c.Set(opsDedicatedErrorRecordedKey, true)
	meta := cyberPolicyOpsErrorMeta{Model: model, InboundEndpoint: GetInboundEndpoint(c), CreatedAt: time.Now(), SessionBlockKey: sessionBlockKey}
	meta.RequestID = c.Writer.Header().Get("X-Request-Id")
	if c.Request != nil && c.Request.URL != nil {
		meta.RequestPath = c.Request.URL.Path
	}
	if v, ok := c.Get(opsStreamKey); ok {
		if b, ok := v.(bool); ok {
			meta.Stream = b
		}
	}
	requestCtx := context.Background()
	if c.Request != nil {
		requestCtx = c.Request.Context()
	}
	meta.Platform = resolveOpsPlatform(requestCtx, apiKey, guessPlatformFromPath(meta.RequestPath))
	if c.Request != nil {
		meta.ClientRequestID, _ = c.Request.Context().Value(ctxkey.ClientRequestID).(string)
		meta.UserAgent = c.GetHeader("User-Agent")
		meta.ClientIP = strings.TrimSpace(ip.GetClientIP(c))
	}
	meta.APIKeyID = apiKey.ID
	meta.GroupID = apiKey.GroupID
	meta.APIKeyPrefix = keyPrefix(apiKey.Key, 8)
	if apiKey.User != nil {
		meta.UserID = apiKey.User.ID
	}
	enqueueOpsErrorLog(h.opsService, buildCyberSessionBlockedOpsEntry(meta))
}

func (h *OpenAIGatewayHandler) enqueueCyberSessionIdentityRejectedOpsEntry(c *gin.Context, apiKey *service.APIKey, model string, metadata service.OpenAIClientSessionIdentityMetadata) {
	if h.opsService == nil || c == nil || apiKey == nil {
		return
	}
	c.Set(opsDedicatedErrorRecordedKey, true)
	meta := cyberPolicyOpsErrorMeta{
		Model:           model,
		InboundEndpoint: GetInboundEndpoint(c),
		CreatedAt:       time.Now(),
		IdentityStatus:  string(metadata.Status),
		IdentityKind:    metadata.Kind,
		IdentitySource:  metadata.Source,
	}
	_, meta.WSTurnAdmission = c.Get(securityAuditWSTurnContextKey)
	meta.RequestID = c.Writer.Header().Get("X-Request-Id")
	if c.Request != nil && c.Request.URL != nil {
		meta.RequestPath = c.Request.URL.Path
	}
	if v, ok := c.Get(opsStreamKey); ok {
		meta.Stream, _ = v.(bool)
	}
	requestCtx := context.Background()
	if c.Request != nil {
		requestCtx = c.Request.Context()
		meta.ClientRequestID, _ = requestCtx.Value(ctxkey.ClientRequestID).(string)
		meta.UserAgent = c.GetHeader("User-Agent")
		meta.ClientIP = strings.TrimSpace(ip.GetClientIP(c))
	}
	meta.Platform = resolveOpsPlatform(requestCtx, apiKey, guessPlatformFromPath(meta.RequestPath))
	meta.APIKeyID = apiKey.ID
	meta.GroupID = apiKey.GroupID
	meta.APIKeyPrefix = keyPrefix(apiKey.Key, 8)
	if apiKey.User != nil {
		meta.UserID = apiKey.User.ID
	}
	enqueueOpsErrorLog(h.opsService, buildCyberSessionIdentityRejectedOpsEntry(meta))
}

// recordCyberPolicyIfMarked 在 gateway forward 返回后检查 cyber 标记，异步写风控日志/邮件，
// 并在 forward 返回错误时写一条 tokens=0 用量行。标记由 gateway 服务层在透传 cyber 后设置；
// 当前请求已发给用户，本方法只做事后记录，不影响响应。forwardErrored 为 true 时才写用量行，
// 避免与正常 RecordUsage(forward 成功路径)重复。每请求至多记录一次。
func (h *OpenAIGatewayHandler) recordCyberPolicyIfMarked(c *gin.Context, apiKey *service.APIKey, account *service.Account, subscription *service.UserSubscription, model string, forwardErrored bool, cyberBlockBody []byte, channelFields service.ChannelUsageFields, requestPayloadHash string) {
	h.recordCyberPolicyIfMarkedWithIdentity(c, apiKey, account, subscription, model, forwardErrored, cyberBlockBody, channelFields, requestPayloadHash, nil)
}

func (h *OpenAIGatewayHandler) recordCyberPolicyIfMarkedWithIdentity(c *gin.Context, apiKey *service.APIKey, account *service.Account, subscription *service.UserSubscription, model string, forwardErrored bool, cyberBlockBody []byte, channelFields service.ChannelUsageFields, requestPayloadHash string, identityOverride *service.CyberSessionIdentityResolution) {
	mark := service.GetOpsCyberPolicy(c)
	if mark == nil {
		return
	}
	if c.GetBool(cyberPolicyRecordedKey) {
		return
	}
	c.Set(cyberPolicyRecordedKey, true)
	model = clientRequestedModel(c, model)

	requestID := c.Writer.Header().Get("X-Request-Id")
	if requestID == "" && c.Request != nil {
		requestID = contentModerationRequestID(c.Request.Context())
	}
	var userID, apiKeyID int64
	var userEmail, apiKeyName, groupName string
	var groupID *int64
	if apiKey != nil {
		apiKeyID = apiKey.ID
		apiKeyName = apiKey.Name
		groupID = apiKey.GroupID
		if apiKey.User != nil {
			userID = apiKey.User.ID
			userEmail = apiKey.User.Email
		}
		if apiKey.Group != nil {
			groupName = apiKey.Group.Name
		}
	}
	inboundEndpoint := GetInboundEndpoint(c)
	if inboundEndpoint == "" && c.Request != nil && c.Request.URL != nil {
		inboundEndpoint = c.Request.URL.Path
	}
	upstreamEndpoint := ""
	accountPlatform := ""
	var accountID int64
	if account != nil {
		accountID = account.ID
		accountPlatform = account.Platform
		upstreamEndpoint = resolveOpenAIUpstreamEndpoint(c, account, nil)
	}
	stream := false
	if v, ok := c.Get(opsStreamKey); ok {
		if b, ok := v.(bool); ok {
			stream = b
		}
	}
	cmSvc := h.contentModerationService
	gwSvc := h.gatewayService
	opsSvc := h.opsService
	apiKeySvc := h.apiKeyService
	requestPath := ""
	if c.Request != nil && c.Request.URL != nil {
		requestPath = c.Request.URL.Path
	}
	requestCtx := context.Background()
	if c.Request != nil {
		requestCtx = c.Request.Context()
	}
	platform := resolveOpsPlatform(requestCtx, apiKey, guessPlatformFromPath(requestPath))
	var clientRequestID, userAgent, clientIPStr string
	if c.Request != nil {
		clientRequestID, _ = c.Request.Context().Value(ctxkey.ClientRequestID).(string)
		userAgent = c.GetHeader("User-Agent")
		clientIPStr = strings.TrimSpace(ip.GetClientIP(c))
	}
	// 提前拍成标量，避免在下方 goroutine 内访问 gin.Context。
	sessionID := service.ExtractOpenAIClientSessionID(c, cyberBlockBody)
	identity := service.ResolveCyberSessionIdentity(apiKeyID, c, cyberBlockBody)
	if identityOverride != nil {
		identity = *identityOverride
	}
	nativeCompactionV2 := service.IsOpenAINativeCompactionV2(c)
	upstreamModel := strings.TrimSpace(c.GetString(service.OpsUpstreamModelKey))
	pricingAt := service.RequestPricingAtFromContext(requestCtx)
	apiKeyPrefix := ""
	if apiKey != nil {
		apiKeyPrefix = keyPrefix(apiKey.Key, 8)
	}
	opsMeta := cyberPolicyOpsErrorMeta{
		RequestID:         requestID,
		ClientRequestID:   clientRequestID,
		Platform:          platform,
		Model:             model,
		RequestPath:       requestPath,
		Stream:            stream,
		InboundEndpoint:   inboundEndpoint,
		UserAgent:         userAgent,
		APIKeyPrefix:      apiKeyPrefix,
		UserID:            userID,
		APIKeyID:          apiKeyID,
		AccountID:         accountID,
		GroupID:           groupID,
		ClientIP:          clientIPStr,
		CreatedAt:         time.Now(),
		IdentityStatus:    string(identity.Metadata.Status),
		IdentityKind:      identity.Metadata.Kind,
		IdentitySource:    identity.Metadata.Source,
		IdentityInherited: identity.Inherited,
	}
	var moderationVersion *int64
	if value, ok := c.Get("content_moderation.user_version"); ok {
		moderationVersion, _ = value.(*int64)
	}
	cyberLogOnly := h.cyberPolicyLogOnly(c, apiKey)
	if gwSvc != nil && apiKey != nil && !cyberLogOnly {
		blockCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		gwSvc.MarkCyberSessionBlockedForRequest(blockCtx, apiKey.ID, identity, cyberBlockBody)
		cancel()
	}
	evidence := cyberevidence.Prepared{Status: "unavailable"}
	if cmSvc != nil && cmSvc.CyberEvidence() != nil {
		evidence = cmSvc.CyberEvidence().PrepareWithSession(cyberBlockBody, mark.Message, sessionID, mark.UpstreamStatus)
	}
	promptExcerpt := service.ExtractPostModerationAuditText(
		service.InferContentModerationProtocol(inboundEndpoint, cyberBlockBody),
		cyberBlockBody,
	)
	recordProvider := mark.EffectiveProvider(accountPlatform)
	recordAction := mark.EffectiveAction()
	recordCategory := mark.EffectiveCategory()
	go func() {
		defer evidence.Release()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if cmSvc != nil {
			cmSvc.RecordCyberPolicyEvent(ctx, service.CyberPolicyRecordInput{
				Evidence:          evidence,
				ModerationVersion: moderationVersion,
				LogOnly:           cyberLogOnly,
				RequestID:         requestID,
				UserID:            userID,
				UserEmail:         userEmail,
				APIKeyID:          apiKeyID,
				APIKeyName:        apiKeyName,
				GroupID:           groupID,
				GroupName:         groupName,
				Endpoint:          inboundEndpoint,
				Provider:          recordProvider,
				Action:            recordAction,
				Category:          recordCategory,
				Model:             model,
				Prompt:            promptExcerpt,
				UpstreamMessage:   mark.Message,
				UpstreamBody:      mark.Body,
				UpstreamStatus:    mark.UpstreamStatus,
				UpstreamInTok:     mark.UpstreamInTok,
				UpstreamOutTok:    mark.UpstreamOutTok,
			})
		}
		if forwardErrored && gwSvc != nil {
			gwSvc.RecordCyberPolicyUsageLog(ctx, service.CyberPolicyUsageInput{
				APIKey:             apiKey,
				Account:            account,
				Subscription:       subscription,
				RequestID:          requestID,
				Model:              model,
				UpstreamModel:      upstreamModel,
				PricingAt:          pricingAt,
				Stream:             stream,
				InputTokens:        mark.UpstreamInTok,
				OutputTokens:       mark.UpstreamOutTok,
				InboundEndpoint:    inboundEndpoint,
				UpstreamEndpoint:   upstreamEndpoint,
				UserAgent:          userAgent,
				IPAddress:          clientIPStr,
				SessionID:          sessionID,
				RequestPayloadHash: requestPayloadHash,
				APIKeyService:      apiKeySvc,
				NativeCompactionV2: nativeCompactionV2,
				ChannelUsageFields: channelFields,
			})
		}
		if opsSvc != nil {
			enqueueOpsErrorLog(opsSvc, buildCyberPolicyOpsErrorEntry(opsMeta, mark))
		}
	}()
}

func (h *OpenAIGatewayHandler) recordOpenAISafetyIfMarked(c *gin.Context, apiKey *service.APIKey, account *service.Account, model string, requestBody []byte) {
	if h == nil || c == nil || service.GetOpsCyberPolicy(c) != nil {
		return
	}
	mark := service.GetOpsOpenAISafety(c)
	if mark == nil {
		return
	}
	if c.GetBool(openAISafetyRecordedKey) {
		return
	}
	c.Set(openAISafetyRecordedKey, true)
	cmSvc := h.contentModerationService
	if cmSvc == nil {
		return
	}
	model = clientRequestedModel(c, model)
	requestID := ""
	if c.Request != nil {
		requestID = contentModerationRequestID(c.Request.Context())
	}
	if requestID == "" {
		requestID = c.Writer.Header().Get("X-Request-Id")
	}
	inboundEndpoint := GetInboundEndpoint(c)
	upstreamModel := strings.TrimSpace(c.GetString(service.OpsUpstreamModelKey))
	promptExcerpt := service.ExtractPostModerationAuditText(
		service.InferContentModerationProtocol(inboundEndpoint, requestBody),
		requestBody,
	)
	in := service.OpenAISafetyRecordInput{
		LogOnly:           h.cyberPolicyLogOnly(c, apiKey),
		IsImageModel:      service.IsImageGenerationSafetyModel(model) || service.IsImageGenerationSafetyModel(upstreamModel),
		IsImageGeneration: service.IsExplicitImageGenerationIntent(inboundEndpoint, model, requestBody),
		RequestID:         requestID,
		Endpoint:          inboundEndpoint,
		Model:             model,
		Prompt:            promptExcerpt,
		Category:          mark.Category,
		UpstreamStatus:    mark.UpstreamStatus,
		UpstreamType:      mark.ErrorType,
		UpstreamCode:      mark.Code,
		UpstreamMessage:   mark.Message,
		UpstreamBody:      mark.Body,
		UpstreamRequestID: mark.UpstreamRequestID,
	}
	if apiKey != nil {
		in.APIKeyID = apiKey.ID
		in.APIKeyName = apiKey.Name
		in.GroupID = apiKey.GroupID
		if apiKey.User != nil {
			in.UserID = apiKey.User.ID
			in.UserEmail = apiKey.User.Email
		}
		if apiKey.Group != nil {
			in.GroupName = apiKey.Group.Name
		}
	}
	if account != nil {
		in.Provider = account.Platform
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), imageSafetyRecordTimeout)
		defer cancel()
		cmSvc.RecordOpenAISafetyEvent(ctx, in)
	}()
}

// clearCyberPolicyTurnState resets the cyber mark and recorded guard after a
// logical WS turn has finished.
func clearCyberPolicyTurnState(c *gin.Context) {
	clearCyberPolicyAttemptState(c, true)
}

func clearCyberPolicyAttemptState(c *gin.Context, resetRecorded bool) {
	if c == nil {
		return
	}
	service.ClearOpsCyberPolicy(c)
	service.ClearOpsOpenAISafety(c)
	if resetRecorded {
		c.Set(cyberPolicyRecordedKey, false)
		c.Set(openAISafetyRecordedKey, false)
	}
}

func summarizeWSCloseErrorForLog(err error) (string, string) {
	if err == nil {
		return "-", "-"
	}
	statusCode := coderws.CloseStatus(err)
	if statusCode == -1 {
		return "-", "-"
	}
	closeStatus := fmt.Sprintf("%d(%s)", int(statusCode), statusCode.String())
	closeReason := "-"
	var closeErr coderws.CloseError
	if errors.As(err, &closeErr) {
		if reason := strings.TrimSpace(closeErr.Reason); reason != "" {
			closeReason = reason
		}
	}
	return closeStatus, closeReason
}

// WebSocket 升级后无法再发送 HTTP 429，保留原关闭码并提示日额度恢复时间。
func openAIBillingCloseReason(err error) string {
	if errors.Is(err, service.ErrAPIKeyRateLimit1dExceeded) {
		msg, _ := apiKeyDailyLimitDetails(time.Now())
		return msg
	}
	return "billing check failed"
}

func (h *OpenAIGatewayHandler) checkRegionalBillingEligibility(ctx context.Context, key *service.APIKey, subscription *service.UserSubscription) error {
	if funds := h.gatewayService.RegionalFundsReadiness(); funds != nil {
		return funds.Check(ctx)
	}
	if h.cfg != nil && h.cfg.Runtime.RegionalFundsFile != "" {
		return errors.New("coordinated funds unavailable")
	}
	return h.billingCacheService.CheckBillingEligibility(ctx, key.User, key, key.Group, subscription, service.QuotaPlatform(ctx, key))
}
