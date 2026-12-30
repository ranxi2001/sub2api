package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// CustomAPI serves the interfaces that administrators describe themselves.
// A customer only replaces the vendor's address by /apis/<id>.
func (h *OpenAIGatewayHandler) CustomAPI(c *gin.Context) {
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)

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
	reqLog := requestLogger(c, "handler.custom_api", zap.Int64("user_id", subject.UserID), zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID), zap.String("custom_api", c.Param("api")))
	if h.customUpstream == nil || !h.ensureResponsesDependencies(c, reqLog) {
		return
	}
	ctx := c.Request.Context()
	// A switched-off interface still answers questions about its tasks.
	api := h.customUpstream.TaskCustomAPI(ctx, c.Param("api"))
	if api == nil {
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "Unknown custom interface")
		return
	}
	setActualUpstreamEndpoint(c, api.Submit.Path)
	var body []byte
	if c.Request.Body != nil && c.Request.Body != http.NoBody {
		var err error
		if body, err = pkghttputil.ReadRequestBodyWithPrealloc(c.Request); err != nil {
			if middleware2.RejectRequestBodyReadError(c, err) {
				return
			}
			if maxErr, tooLarge := extractMaxBytesError(err); tooLarge {
				h.errorResponse(c, http.StatusRequestEntityTooLarge, "invalid_request_error", buildBodyTooLargeMessage(maxErr.Limit))
				return
			}
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to read request body")
			return
		}
	}
	query := c.Request.URL.Query()
	match := api.Match(c.Request.Method, c.Param("path"), query, body)
	if match == nil {
		message := fmt.Sprintf("This interface accepts %s %s", api.Submit.Method, api.Submit.Path)
		if api.Query != nil {
			message += fmt.Sprintf(" and %s %s", api.Query.Method, api.Query.Path)
		}
		h.errorResponse(c, http.StatusNotFound, "not_found_error", message)
		return
	}
	if message := api.CheckBody(match, body); message != "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", message)
		return
	}
	call := service.CustomAPIRequest{
		Match: match, TaskID: match.TaskID, Query: withoutGatewayKey(query, apiKey.Key), Body: body,
		ContentType: c.GetHeader("Content-Type"), Accept: c.GetHeader("Accept"),
	}
	if !match.Submit {
		h.customTaskCall(c, reqLog, api, apiKey, call)
		return
	}
	if apiKey.Group == nil || apiKey.Group.Platform != service.PlatformOpenAI && apiKey.Group.Platform != service.PlatformComposite {
		h.errorResponse(c, http.StatusForbidden, "permission_error", "Custom interfaces require an OpenAI or composite group")
		return
	}
	if api.Disabled {
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "This custom interface is switched off")
		return
	}
	h.submitCustomAPI(c, reqLog, api, apiKey, subject, call, &streamStarted)
}

// WithRequestRewrites keeps the request fields that the rewriting rules read.
func (h *OpenAIGatewayHandler) WithRequestRewrites(ctx context.Context, header http.Header, body []byte) context.Context {
	if h == nil {
		return ctx
	}
	return h.customUpstream.WithRequestRewrites(ctx, header, body)
}

// withoutGatewayKey keeps a key that the customer put into the address from
// reaching the upstream.
func withoutGatewayKey(query url.Values, key string) url.Values {
	for name, values := range query {
		for _, value := range values {
			if value == key || strings.TrimPrefix(value, "Bearer ") == key {
				delete(query, name)
				break
			}
		}
	}
	return query
}

// customModelDenied applies the model rules of the group and the user. The
// middleware only knows requests that name the model at "model".
func customModelDenied(apiKey *service.APIKey, model string) string {
	candidates := service.APIKeyModelCandidates(apiKey, []string{model})
	if apiKey.Group.ModelAllowlistEnabled() {
		for _, candidate := range candidates {
			if !apiKey.Group.ModelAllowlist.Allows(candidate) {
				return fmt.Sprintf("Model %q is not available for this group", candidate)
			}
		}
	}
	if denied := service.FirstUserGroupDeniedModel(apiKey.DeniedModelsInGroup(), candidates); denied != "" {
		return fmt.Sprintf("Model %q is not available for your account in this group", denied)
	}
	return ""
}

func (h *OpenAIGatewayHandler) submitCustomAPI(c *gin.Context, reqLog *zap.Logger, api *service.CustomAPIRoute, apiKey *service.APIKey,
	subject middleware2.AuthSubject, call service.CustomAPIRequest, streamStarted *bool,
) {
	started := time.Now()
	clientBody := call.Body
	model := api.ModelOf(call.Match, call.Body)
	if model == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	if message := customModelDenied(apiKey, model); message != "" {
		h.errorResponse(c, http.StatusNotFound, "model_not_found", message)
		return
	}
	originalModel := model
	model = service.MapAPIKeyModel(apiKey, model)
	reqLog = reqLog.With(zap.String("model", model))
	setOpsRequestContext(c, model, false)
	setOpsEndpointContext(c, "", int16(service.RequestTypeSync))

	if mediaType, _, _ := mime.ParseMediaType(call.ContentType); len(clientBody) > 0 && (mediaType == "application/json" || mediaType == "") {
		decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIImages, model, clientBody)
		if decision != nil && !decision.AllowNextStage {
			h.openAISecurityAuditError(c, decision)
			return
		}
	}
	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(started).Milliseconds())
	userRelease, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, apiKey.ID, apiKey.ConcurrencyLimit, false, streamStarted, reqLog)
	if !acquired {
		return
	}
	if userRelease != nil {
		defer userRelease()
	}
	quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
	if quotaPlatform == "" {
		quotaPlatform = service.PlatformOpenAI
	}
	refuse := func(err error) {
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.errorResponse(c, status, code, message)
	}
	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, quotaPlatform); err != nil {
		refuse(err)
		return
	}
	usage := api.UsageForModel(model)
	api = api.WithUsage(usage)
	expected, err := h.gatewayService.ExpectCustomAPI(c.Request.Context(), api, model, clientBody)
	if err != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Missing or invalid task pricing parameters")
		return
	}
	ctx, submitDone, err := h.customSubmitContext(c, api.Async, apiKey, subscription, model, len(clientBody), expected)
	if err != nil {
		refuse(err)
		return
	}
	defer submitDone()
	settle := service.CustomAPITask{
		API: api.ID, UserID: subject.UserID, APIKeyID: apiKey.ID, GroupID: apiKey.GroupID,
		Model: model, State: service.CustomTaskRunning, CreatedAt: started,
		Data: service.CustomAPITaskData{
			Meter: expected, UsageSnapshot: &usage, OriginalModel: originalModel,
			Endpoint: GetInboundEndpoint(c), Upstream: api.Submit.Path, UserAgent: c.GetHeader("User-Agent"), IP: ip.GetClientIP(c),
			SessionID: service.ExtractClientSessionID(c), Request: service.PricingRequestFrom(ctx), AgentPricing: apiKey.AgentPricing,
			FundingLeaseID: service.TeamRequestFromContext(ctx).LeaseID(), QuotaPlatform: quotaPlatform,
		},
	}
	funding := customTaskSubmitFunding{handler: h, task: &settle, key: apiKey, subscription: subscription}
	defer funding.finish(ctx)
	account, resp, answer, sent, release := h.sendCustomSubmit(c, ctx, reqLog, api, apiKey, model, call, streamStarted, &funding, func(candidate *service.Account, upstreamModel string) bool {
		if !api.Async {
			return h.gatewayService.CustomAPIPriced(ctx, apiKey, originalModel, model, upstreamModel, expected)
		}
		if err := funding.admit(ctx, candidate, upstreamModel, c.Request.Header, clientBody); err != nil {
			reqLog.Warn("custom_api.task_admission_failed", zap.Error(err))
			if !errors.Is(err, service.ErrModelPricingUnavailable) {
				refuse(err)
			}
			return false
		}
		return true
	})
	defer release()
	if account == nil {
		return
	}
	upstreamModel := sent.UpstreamModel
	settle.AccountID, settle.UpstreamModel, settle.Data.Parts = account.ID, upstreamModel, sent.Parts
	if subscription != nil && (settle.Data.HoldID == "" || apiKey.Group.IsSubscriptionType()) {
		settle.Data.SubscriptionID = subscription.ID
	}
	if api.Async {
		funding.keep = h.acceptCustomTask(c, ctx, reqLog, api, &settle, resp, answer)
		return
	}
	var meter service.CustomAPIMeter
	if answer == nil {
		*streamStarted = true
		if meter, err = h.gatewayService.StreamCustomAPIResponse(c, api, expected, resp); err != nil {
			reqLog.Warn("custom_api.stream_interrupted", zap.Int64("account_id", account.ID), zap.Error(err))
		}
	} else {
		h.gatewayService.WriteCustomAPIResponse(c, resp, answer)
		if reading := api.Read(answer); reading.State != service.CustomTaskSucceeded {
			reqLog.Info("custom_api.not_successful", zap.Int64("account_id", account.ID), zap.String("status", reading.Status))
			return
		}
		meter = api.Measure(expected, answer)
	}
	if !meter.Measured() {
		reqLog.Error("custom_api.usage_missing", zap.Int64("account_id", account.ID))
		return
	}
	result := service.CustomAPIResult(model, upstreamModel, meter)
	result.Duration = time.Since(started)
	input := &service.OpenAIRecordUsageInput{
		Result: result, APIKey: apiKey, User: apiKey.User, Account: account, Subscription: subscription,
		InboundEndpoint: settle.Data.Endpoint, UpstreamEndpoint: settle.Data.Upstream, UserAgent: settle.Data.UserAgent,
		IPAddress: settle.Data.IP, SessionID: settle.Data.SessionID, RequestPayloadHash: service.HashUsageRequestPayload(clientBody),
		APIKeyService: h.apiKeyService, QuotaPlatform: quotaPlatform, PricingAt: started,
		ChannelUsageFields: service.ChannelUsageFields{OriginalModel: originalModel, ChannelMappedModel: model},
	}
	h.submitMandatoryUsageRecordTask(ctx, func(ctx context.Context) {
		if err := h.gatewayService.RecordUsage(ctx, input); err != nil {
			reqLog.Error("custom_api.record_usage_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		}
	})
}

// sendCustomSubmit picks an account and sends the request. It only tries
// another account when the upstream clearly refused this one. In any other
// case the upstream may have started a task that costs money. A nil account
// means that the customer has an answer already. The answer is nil for a
// response that has to be streamed.
func (h *OpenAIGatewayHandler) sendCustomSubmit(c *gin.Context, ctx context.Context, reqLog *zap.Logger, api *service.CustomAPIRoute,
	apiKey *service.APIKey, model string, call service.CustomAPIRequest, streamStarted *bool, funding *customTaskSubmitFunding, priced func(account *service.Account, upstreamModel string) bool,
) (account *service.Account, resp *http.Response, answer []byte, sent service.CustomAPIRequest, release func()) {
	release = func() {}
	// Accounts that the upstream refused a moment ago come last.
	paused := h.customUpstream.PausedAccounts(api.ID)
	failed := make(map[int64]struct{}, len(paused))
	for _, id := range paused {
		failed[id] = struct{}{}
	}
	refusals, attempts := 0, h.maxAccountSwitches
	if attempts <= 0 {
		attempts = 3
	}
	var refused *http.Response
	var refusal []byte
	profitVetoes := 0
	for {
		if failoverClientGone(c) {
			return nil, nil, nil, call, release
		}
		selection, _, err := h.gatewayService.SelectAccountWithSchedulerForCapability(ctx, apiKey.GroupID, "", "", model, failed,
			service.OpenAIUpstreamTransportHTTPSSE, service.CustomAPICapability(api.ID), false, false, false, service.PlatformOpenAI)
		if err != nil || selection == nil || selection.Account == nil {
			if failoverClientGone(c) {
				return nil, nil, nil, call, release
			}
			if len(paused) > 0 {
				for _, id := range paused {
					delete(failed, id)
				}
				paused = nil
				continue
			}
			if refused != nil {
				h.gatewayService.WriteCustomAPIResponse(c, refused, refusal)
				return nil, nil, nil, call, release
			}
			reqLog.Warn("custom_api.no_account", zap.Error(err))
			markOpsRoutingCapacityLimited(c)
			h.errorResponse(c, http.StatusServiceUnavailable, "custom_api_no_eligible_account", "No account of this group serves this custom interface and model")
			return nil, nil, nil, call, release
		}
		candidate := selection.Account
		if selection.Acquired {
			selection.ReleaseFunc = wrapReleaseOnDone(ctx, selection.ReleaseFunc)
		}
		if rejectSelectedAccountIfModerated(c, candidate.ID, selectionReleaseFunc(selection), h.openAISecurityAuditError) {
			return nil, nil, nil, call, release
		}
		setOpsSelectedAccount(c, candidate.ID, candidate.Platform)
		accountRelease, slot := h.acquireResponsesAccountSlot(c, apiKey.GroupID, "", selection, false, streamStarted, reqLog)
		if slot == openAISlotAcquireProfitVetoed && recordOpenAIProfitVeto(failed, candidate.ID, &profitVetoes) {
			continue
		}
		if slot != openAISlotAcquireOK {
			return nil, nil, nil, call, release
		}
		if accountRelease == nil {
			accountRelease = func() {}
		}
		if err := service.CheckUpstreamModeration(ctx, c, candidate); err != nil {
			accountRelease()
			return nil, nil, nil, call, release
		}
		sent = call
		upstreamModel := candidate.GetMappedModel(model)
		sent.Model, sent.UpstreamModel = model, upstreamModel
		if !priced(candidate, upstreamModel) {
			accountRelease()
			if !c.Writer.Written() {
				reqLog.Warn("custom_api.no_price", zap.String("model", model), zap.String("upstream_model", upstreamModel))
				h.errorResponse(c, http.StatusBadRequest, "model_price_missing", "This model has no price for this interface yet. Ask the administrator to set one")
			}
			return nil, nil, nil, call, release
		}
		if sent.Parts, sent.Body, err = api.WithModel(call.Match, call.Body, upstreamModel); err != nil {
			accountRelease()
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "The model name cannot be used here")
			return nil, nil, nil, call, release
		}
		sendStart := time.Now()
		callCtx, callDone := funding.dispatchContext(ctx)
		resp, err = h.gatewayService.SendCustomAPI(callCtx, api, candidate, sent)
		service.SetOpsLatencyMs(c, service.OpsUpstreamLatencyMsKey, time.Since(sendStart).Milliseconds())
		stream := err == nil && !api.Async && resp.StatusCode < 300 && !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "json")
		if err == nil && !stream {
			answer, err = h.gatewayService.ReadCustomAPIResponse(resp)
		}
		callDone()
		if api.Async {
			funding.sent(resp, err)
		}
		if err != nil {
			accountRelease()
			h.gatewayService.ReportOpenAIAccountScheduleResult(candidate, upstreamModel, false, nil, err)
			reqLog.Warn("custom_api.forward_failed", zap.Int64("account_id", candidate.ID), zap.Error(err))
			if !failoverClientGone(c) {
				h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Upstream request failed")
			}
			return nil, nil, nil, call, release
		}
		if resp.StatusCode < 300 {
			h.gatewayService.ReportOpenAIAccountScheduleResult(candidate, upstreamModel, true, nil)
			h.customUpstream.PauseAccount(api.ID, candidate.ID, resp)
			return candidate, resp, answer, sent, accountRelease
		}
		accountRelease()
		if resp.StatusCode < 500 && !service.CustomAPIRetryable(resp.StatusCode) {
			// The request itself is wrong. The upstream says why.
			h.gatewayService.WriteCustomAPIResponse(c, resp, answer)
			return nil, nil, nil, call, release
		}
		h.gatewayService.ReportOpenAIAccountScheduleResult(candidate, upstreamModel, false, nil, fmt.Errorf("custom interface upstream status %d", resp.StatusCode))
		reqLog.Warn("custom_api.upstream_refused", zap.Int64("account_id", candidate.ID), zap.Int("upstream_status", resp.StatusCode))
		h.customUpstream.PauseAccount(api.ID, candidate.ID, resp)
		failed[candidate.ID] = struct{}{}
		refusals++
		if refused, refusal = resp, answer; !service.CustomAPIRetryable(resp.StatusCode) || refusals > attempts {
			h.gatewayService.WriteCustomAPIResponse(c, resp, answer)
			return nil, nil, nil, call, release
		}
	}
}

// acceptCustomTask remembers a task before the customer hears of it. True
// means that the hold is bound or the outcome needs background recovery.
func (h *OpenAIGatewayHandler) acceptCustomTask(c *gin.Context, ctx context.Context, reqLog *zap.Logger, api *service.CustomAPIRoute,
	task *service.CustomAPITask, resp *http.Response, answer []byte,
) bool {
	task.TaskID = api.Read(answer).TaskID
	if task.TaskID == "" {
		// Many vendors answer 200 with an error in the body. No task, no charge.
		reqLog.Warn("custom_api.no_task_id", zap.Int64("account_id", task.AccountID), zap.String("field", api.Response.TaskID))
		h.gatewayService.WriteCustomAPIResponse(c, resp, answer)
		return false
	}
	// The task exists upstream, whatever happens to this connection now.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err := h.customUpstream.CreateTask(saveCtx, task)
	if err != nil && !errors.Is(err, service.ErrCustomAPITaskExists) {
		err = h.customUpstream.CreateTask(saveCtx, task)
	}
	if errors.Is(err, service.ErrCustomAPITaskExists) {
		reqLog.Info("custom_api.task_exists", zap.String("task_id", task.TaskID))
		h.gatewayService.WriteCustomAPIResponse(c, resp, answer)
		return false
	}
	if err != nil {
		reqLog.Error("custom_api.save_task_failed", zap.String("task_id", task.TaskID), zap.Int64("account_id", task.AccountID), zap.Error(err))
		h.errorResponse(c, http.StatusBadGateway, "api_error", "Could not save the task")
		return true
	}
	h.gatewayService.WriteCustomAPIResponse(c, resp, answer)
	// Some vendors finish small jobs at once.
	h.observeCustomTask(ctx, api, task, answer)
	return true
}

// customTaskCall passes on a call about a task to the account that has it.
func (h *OpenAIGatewayHandler) customTaskCall(c *gin.Context, reqLog *zap.Logger, api *service.CustomAPIRoute, apiKey *service.APIKey, call service.CustomAPIRequest) {
	ctx := c.Request.Context()
	if err := h.billingCacheService.CheckVideoReadRPM(ctx, apiKey.User, apiKey.Group); err != nil {
		status, code, message, _ := billingErrorDetails(err)
		h.errorResponse(c, status, code, message)
		return
	}
	task, err := h.customUpstream.FindTask(ctx, api.ID, call.TaskID, apiKey.ID)
	if err != nil {
		reqLog.Error("custom_api.find_task_failed", zap.Error(err))
		h.errorResponse(c, http.StatusInternalServerError, "api_error", "Could not load the task")
		return
	}
	if task == nil {
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "Task not found")
		return
	}
	setOpsRequestContext(c, task.Model, false)
	account, err := h.customUpstream.TaskAccount(ctx, task)
	if err != nil || account == nil {
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "The account of this task no longer exists")
		return
	}
	setOpsSelectedAccount(c, account.ID, account.Platform)
	call.Parts = task.Data.Parts
	resp, err := h.gatewayService.SendCustomAPI(ctx, api, account, call)
	if err != nil {
		reqLog.Warn("custom_api.task_call_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Upstream request failed")
		return
	}
	if !call.Match.Query {
		if _, err := h.gatewayService.StreamCustomAPIResponse(c, api, service.CustomAPIMeter{}, resp); err != nil {
			reqLog.Warn("custom_api.stream_interrupted", zap.Int64("account_id", account.ID), zap.Error(err))
		}
		return
	}
	answer, err := h.gatewayService.ReadCustomAPIResponse(resp)
	if err != nil {
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Upstream request failed")
		return
	}
	h.gatewayService.WriteCustomAPIResponse(c, resp, answer)
	if resp.StatusCode < 300 {
		h.observeCustomTask(ctx, api, task, answer)
	}
}

// observeCustomTask charges a task as soon as an answer says that it is done.
// The background check does the same for tasks that nobody asks about, and it
// repeats a charge that failed.
func (h *OpenAIGatewayHandler) observeCustomTask(ctx context.Context, api *service.CustomAPIRoute, task *service.CustomAPITask, answer []byte) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	done, err := h.customUpstream.ObserveTask(ctx, api, task, answer)
	if err != nil {
		slog.Warn("custom_api.observe_failed", "api", task.API, "task", task.ID, "error", err)
	}
	if !done {
		return
	}
	charge := func(ctx context.Context) {
		if err := h.settleCustomTask(ctx, task); err != nil {
			slog.Error("custom_api.charge_failed_will_retry", "api", task.API, "task", task.ID, "error", err)
		}
	}
	// The charge must not take over the identity of this call.
	h.submitMandatoryUsageRecordTask(context.Background(), charge)
}

func (h *OpenAIGatewayHandler) settleCustomTask(ctx context.Context, task *service.CustomAPITask) error {
	input, err := h.customUpstream.Settlement(ctx, task)
	if err != nil {
		return err
	}
	input.APIKeyService = h.apiKeyService
	ctx = service.WithCustomTaskHold(ctx, task.Data.HoldID)
	if err := h.gatewayService.RecordUsage(service.WithPricingTask(ctx, input.Result.PricingTask), input); err != nil {
		return err
	}
	return h.customUpstream.CloseTask(ctx, task)
}

// StartCustomTaskChecks runs on background nodes. It asks about tasks that
// customers do not ask about themselves, for instance because the vendor calls
// them back.
func (h *OpenAIGatewayHandler) StartCustomTaskChecks() func() {
	if h.customUpstream == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.checkCustomTasks(ctx)
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (h *OpenAIGatewayHandler) checkCustomTasks(ctx context.Context) {
	h.maintainCustomTaskFunding(ctx)
	tasks, err := h.customUpstream.DueTasks(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("custom_api.due_tasks_failed", "error", err)
		}
		return
	}
	slots := make(chan struct{}, 4)
	for i := range tasks {
		slots <- struct{}{}
		go func(task *service.CustomAPITask) {
			defer func() {
				if recovered := recover(); recovered != nil {
					slog.Error("custom_api.check_panicked", "task", task.ID, "panic", recovered)
				}
				<-slots
			}()
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if err := h.checkCustomTask(ctx, task); err != nil && ctx.Err() == nil {
				slog.Warn("custom_api.check_failed", "api", task.API, "task", task.ID, "error", err)
			}
		}(&tasks[i])
	}
	for range cap(slots) {
		slots <- struct{}{}
	}
}

func (h *OpenAIGatewayHandler) checkCustomTask(ctx context.Context, task *service.CustomAPITask) error {
	if task.State == service.CustomTaskSucceeded {
		if err := h.settleCustomTask(ctx, task); err != nil {
			return errors.Join(err, h.customUpstream.KeepWaiting(ctx, task, "The charge failed and will be repeated."))
		}
		return nil
	}
	answer, message, err := h.askAboutCustomTask(ctx, task)
	if err == nil && message == "" {
		api := h.customUpstream.TaskCustomAPI(ctx, task.API)
		var done bool
		if done, err = h.customUpstream.ObserveTask(ctx, api, task, answer); done {
			return h.settleCustomTask(ctx, task)
		}
		if err == nil && task.State != service.CustomTaskRunning {
			return nil
		}
	}
	if err != nil {
		message = "The upstream could not be asked about this task."
	}
	return errors.Join(err, h.customUpstream.KeepWaiting(ctx, task, message))
}

// askAboutCustomTask returns a message instead of an answer when the upstream
// refused or the interface is gone.
func (h *OpenAIGatewayHandler) askAboutCustomTask(ctx context.Context, task *service.CustomAPITask) ([]byte, string, error) {
	api := h.customUpstream.TaskCustomAPI(ctx, task.API)
	if api == nil || !api.Async {
		return nil, "The custom interface of this task was removed.", nil
	}
	account, err := h.customUpstream.TaskAccount(ctx, task)
	if err != nil {
		return nil, "", err
	}
	call, err := api.AboutTask(task.TaskID, task.Data.Parts)
	if err != nil {
		return nil, "", err
	}
	ctx = service.WithHeaderOverrideRequestScope(ctx, task.UserID, task.APIKeyID, task.GroupID)
	resp, err := h.gatewayService.SendCustomAPI(ctx, api, account, call)
	if err != nil {
		return nil, "", err
	}
	answer, err := h.gatewayService.ReadCustomAPIResponse(resp)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Sprintf("The upstream answered %d.", resp.StatusCode), nil
	}
	return answer, "", nil
}
