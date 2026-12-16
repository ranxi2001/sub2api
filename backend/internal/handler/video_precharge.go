package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (h *OpenAIGatewayHandler) loadPrechargedVideo(c *gin.Context, key *service.APIKey, taskID string) (*service.VideoPrecharge, error) {
	repo, ok := h.videoTasks.(service.VideoPrechargeRepository)
	if h.cfg != nil && h.cfg.RunMode == config.RunModeSimple && !ok {
		return nil, nil
	}
	if !ok {
		h.errorResponse(c, 503, "api_error", "Video billing unavailable")
		return nil, service.ErrBillingServiceUnavailable
	}
	v, err := repo.FindVideo(c.Request.Context(), key.UserID, key.ID, taskID)
	if err != nil {
		h.errorResponse(c, 503, "api_error", "Video billing unavailable")
		return nil, err
	}
	if v == nil {
		return nil, nil
	}
	if v.Task.UserID != key.UserID || v.Task.APIKeyID != key.ID || v.Task.TaskID != taskID || v.UpstreamID == "" || v.Task.Platform != service.PlatformOpenAI || !sameVideoGroup(key.GroupID, v.Task.GroupID) {
		h.errorResponse(c, 404, "not_found_error", "Video request not found")
		return nil, errVideoTaskRead
	}
	return v, nil
}

func videoRequestIdempotencyKey(c *gin.Context) string {
	raw := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if raw == "" {
		raw = strings.TrimSpace(c.GetHeader("X-Client-Request-ID"))
	}
	if raw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
func sameVideoGroup(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (h *OpenAIGatewayHandler) createPrechargedVideo(ctx context.Context, c *gin.Context, key *service.APIKey, account *service.Account, sub *service.UserSubscription, info service.GrokMediaRequestInfo, body []byte, contentType, startedAt, platform string, releaseAccount func()) {
	repo, ok := h.videoTasks.(service.VideoPrechargeRepository)
	if !ok || account.Platform != service.PlatformOpenAI {
		h.errorResponse(c, 503, "api_error", "Video precharge unavailable")
		return
	}
	task := buildVideoTask(c, service.OpenAIVideoEndpointCreate, key, account, "video_proxy_"+uuid.NewString(), clientRequestedModel(c, info.Model), startedAt, info)
	task.RequestedResolution = &info.Resolution
	v, err := h.gatewayService.QuoteVideo(ctx, task, key, account, sub, info.Model, platform, h.apiKeyService)
	if err != nil {
		if errors.Is(err, service.ErrModelPricingUnavailable) {
			h.errorResponse(c, 400, "video_price_missing", "Configure a video price for this model and resolution")
			return
		}
		h.errorResponse(c, 503, "api_error", "Could not confirm video price")
		return
	}
	var reservation *service.InflightReservation
	if key.TeamID == nil && h.billingCacheService != nil && h.billingCacheService.InflightReservationEnabled() {
		reservation, err = h.billingCacheService.ReserveFixedCharge(ctx, key.User, key, key.Group, sub, v.Amount)
		if err != nil {
			status, code, message, _ := billingErrorDetails(err)
			h.errorResponse(c, status, code, message)
			return
		}
		defer reservation.Release()
	}
	idem := videoRequestIdempotencyKey(c)
	reserveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	// Only the immutable precharge command has a guaranteed cost. The SQL
	// hold takes over this exact reservation before any upstream dispatch.
	err = service.TeamRequestFromContext(ctx).ReservePersonalCharge(reserveCtx, key.UserID, v.Event.Command.BalanceCost)
	if err == nil {
		err = repo.ReserveVideo(reserveCtx, v, idem)
	}
	cancel()
	if err != nil {
		switch {
		case errors.Is(err, service.ErrVideoDuplicate):
			h.errorResponse(c, 409, "duplicate_video", "Video submission already recorded; check the existing task")
		case errors.Is(err, service.ErrInsufficientBalance), errors.Is(err, service.ErrAPIKeyQuotaExhausted), errors.Is(err, service.ErrUserPlatformDailyQuotaExhausted), errors.Is(err, service.ErrUserPlatformWeeklyQuotaExhausted), errors.Is(err, service.ErrUserPlatformMonthlyQuotaExhausted):
			status, code, msg, _ := billingErrorDetails(err)
			h.errorResponse(c, status, code, msg)
		default:
			h.errorResponse(c, 503, "api_error", "Could not confirm video precharge; check task history before retrying")
		}
		return
	}
	if !h.invalidateVideoFunding(ctx, repo, v) {
		write, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		_ = h.recordVideoOutcome(write, repo, v, "rejected")
		h.errorResponse(c, 503, "video_billing_sync_pending", "Video was not sent; check the refund in task history")
		return
	}
	reservation.Release() // The SQL hold is now visible; do not count it twice in flight.
	dispatch := &service.VideoDispatch{TaskID: task.TaskID, BeforeSend: func() error {
		return repo.BeginVideoDispatch(ctx, task.ID)
	}}
	result, ack, forwardErr := h.gatewayService.ForwardOpenAIVideo(service.WithVideoDispatch(ctx, dispatch), c, account, service.OpenAIVideoEndpointCreate, "", "", body, contentType, info)
	releaseAccount()
	// Do not let cancellation erase evidence of a paid upstream submission.
	write, cancelWrite := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
	defer cancelWrite()
	if dispatch.UpstreamID != "" {
		err = repo.AcceptVideo(write, task.ID, dispatch.UpstreamID)
		if err != nil && write.Err() == nil {
			err = repo.AcceptVideo(write, task.ID, dispatch.UpstreamID)
		}
		if err == nil {
			v.UpstreamID, v.State = dispatch.UpstreamID, "submitted"
			h.observePrechargedResult(write, v, result, service.OpenAIVideoEndpointCreate)
		}
	} else {
		outcome := "unknown"
		if !dispatch.Sent || dispatch.Rejected {
			outcome = "rejected"
		}
		err = h.recordVideoOutcome(write, repo, v, outcome)
	}
	if err != nil {
		slog.Error("video submission needs reconciliation", "task_uuid", task.ID)
	}
	if forwardErr != nil || ack == nil || err != nil {
		if !service.IsUpstreamModerationDenied(forwardErr) && !c.Writer.Written() && !service.IsResponseCommitted(c) {
			h.errorResponse(c, http.StatusBadGateway, "video_submission_unconfirmed", "Check video task history before retrying")
		}
		return
	}
	h.gatewayService.ReportOpenAIAccountScheduleResult(account, result.UpstreamModel, true, nil, nil)
	ack.WriteResponse()
}

func (h *OpenAIGatewayHandler) observePrechargedResult(ctx context.Context, v *service.VideoPrecharge, result *service.OpenAIForwardResult, endpoint service.GrokMediaEndpoint) {
	if v.State != "submitted" || result == nil || result.ResponseID != v.Task.TaskID {
		return
	}
	repo, ok := h.videoTasks.(service.VideoPrechargeRepository)
	if !ok {
		return
	}
	if len(result.VideoTaskReceiptBody) > 0 {
		task := v.Task
		if receipt, err := service.ParseVideoTaskReceipt(&task, service.OpenAIVideoEndpointStatus, result.VideoTaskReceiptBody); err == nil {
			write, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			saveErr := repo.SaveVideoReceipt(write, v.Task.ID, receipt)
			cancel()
			if saveErr != nil {
				slog.Warn("video task receipt persistence pending", "task_uuid", v.Task.ID)
			}
		}
	}
	status := result.VideoTaskTerminalStatus
	if endpoint == service.OpenAIVideoEndpointContent && result.VideoCount == 1 {
		status = "completed"
	}
	if status == "" {
		return
	}
	write, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := h.recordVideoOutcome(write, repo, v, status); err != nil {
		slog.Warn("video settlement pending", "task_uuid", v.Task.ID)
	}
}

func (h *OpenAIGatewayHandler) recordVideoOutcome(ctx context.Context, repo service.VideoPrechargeRepository, v *service.VideoPrecharge, outcome string) error {
	if err := repo.ObserveVideo(ctx, v.Task.ID, outcome); err != nil {
		return err
	}
	if outcome == "unknown" {
		slog.Warn("video submission needs review", "task_uuid", v.Task.ID)
		return nil
	}
	if err := repo.FinalizeVideo(ctx, v.Task.ID); err != nil {
		return err
	}
	// A competing observer can win the decision. Never infer which cache version to acknowledge.
	v.State = map[string]string{"completed": "settled", "failed": "refunded", "rejected": "refunded"}[outcome]
	if !h.invalidateVideoFunding(ctx, repo, v) {
		return service.ErrBillingServiceUnavailable
	}
	return nil
}

func (h *OpenAIGatewayHandler) invalidateVideoFunding(ctx context.Context, repo service.VideoPrechargeRepository, v *service.VideoPrecharge) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	c := &v.Event.Command
	var err error
	if cache := h.billingCacheService; cache != nil {
		if c.BalanceCost > 0 {
			owner := c.UserID
			if c.TeamID != nil {
				owner = -*c.TeamID
			}
			err = errors.Join(err, cache.InvalidateUserBalance(ctx, owner))
		}
		if c.SubscriptionID != nil && v.Task.GroupID != nil {
			err = errors.Join(err, cache.InvalidateSubscription(ctx, c.UserID, *v.Task.GroupID))
		}
		if c.APIKeyRateLimitCost > 0 {
			err = errors.Join(err, cache.InvalidateAPIKeyRateLimit(ctx, c.APIKeyID))
		}
		if c.PlatformQuotaCost > 0 {
			err = errors.Join(err, cache.InvalidateDurablePlatformQuota(ctx, c.UserID, c.PlatformQuotaPlatform))
		}
	}
	if h.apiKeyService != nil {
		err = errors.Join(err, h.apiKeyService.InvalidateAuthCacheByUserIDChecked(ctx, c.UserID))
	}
	if err == nil {
		err = repo.AckVideoCache(ctx, v.Task.ID, v.State)
	}
	if err != nil {
		slog.Warn("video billing cache refresh pending", "task_uuid", v.Task.ID)
	}
	return err == nil
}
