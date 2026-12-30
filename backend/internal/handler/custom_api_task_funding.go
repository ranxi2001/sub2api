package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	pkgerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// One submit request can try multiple accounts after explicit rejections.
// Each attempt carries its own quote and must hand over its hold before the
// next one can reserve the same money.
type customTaskSubmitFunding struct {
	handler      *OpenAIGatewayHandler
	task         *service.CustomAPITask
	key          *service.APIKey
	subscription *service.UserSubscription
	id           string
	keep         bool
}

func (h *OpenAIGatewayHandler) customSubmitContext(c *gin.Context, async bool, key *service.APIKey, sub *service.UserSubscription, model string, bodyBytes int, expected service.CustomAPIMeter) (context.Context, func(), error) {
	done := inflightNoop
	if !async {
		var err error
		done, err = reserveInflightBalance(c, h.billingCacheService, h.gatewayService, key, sub,
			service.InflightEstimateRequest{Model: model, BodyBytes: bodyBytes, Custom: &expected})
		if err != nil {
			return nil, nil, err
		}
	}
	// The custom route has its own prices, separate from the token profit gate.
	ctx := service.WithOpenAIProfitControlSuppressed(c.Request.Context())
	if key.Group.Platform == service.PlatformComposite {
		ctx = service.WithResolvedTargetPlatform(service.WithoutCompositeRouteContext(ctx), service.PlatformOpenAI)
	}
	return ctx, done, nil
}

func (f *customTaskSubmitFunding) admit(ctx context.Context, account *service.Account, upstreamModel string, header http.Header, body []byte) error {
	if err := f.release(ctx); err != nil {
		return service.ErrBillingServiceUnavailable.WithCause(err)
	}
	f.task.Data.HoldID = ""
	f.task.UpstreamModel = upstreamModel
	gateway := f.handler.gatewayService
	if err := gateway.CaptureCustomTaskPricing(ctx, f.task, f.key, account, header, body); err != nil {
		return errors.Join(service.ErrModelPricingUnavailable, err)
	}
	hold, err := gateway.QuoteCustomTaskHold(ctx, f.task, f.key, f.subscription, len(body), requestMaxOutputTokens(body))
	if err != nil || hold == nil {
		return err
	}
	h := f.handler
	// Keep short-lived in-flight requests visible until the committed SQL
	// hold has replaced this admission reservation in the balance cache.
	if cache := h.billingCacheService; f.key.TeamID == nil && cache != nil && cache.InflightReservationEnabled() {
		reservation, err := cache.ReserveFixedCharge(ctx, f.key.User, f.key, f.key.Group, f.subscription, hold.Amount)
		if err != nil {
			return err
		}
		defer reservation.Release()
	}
	// Save the ID before SQL, so cleanup can find the hold even if the commit
	// succeeded and the database connection dropped before confirming it.
	f.id, f.task.Data.HoldID = hold.ID, hold.ID
	write, stop := context.WithTimeout(ctx, 5*time.Second)
	err = h.customUpstream.ReserveTaskHold(write, hold)
	stop()
	if err != nil {
		var billingErr *pkgerrors.ApplicationError
		if errors.As(err, &billingErr) {
			return err
		}
		return service.ErrBillingServiceUnavailable.WithCause(err)
	}
	f.task.Data.FundingLeaseID = ""
	if err := h.refreshCustomTaskFunding(ctx, hold); err != nil {
		return service.ErrBillingServiceUnavailable.WithCause(err)
	}
	return nil
}

func (f *customTaskSubmitFunding) sent(resp *http.Response, err error) {
	// A timeout, unreadable response or 5xx can hide a started task. Keep
	// funds until the pending hold's lease expires if no task can be bound.
	f.keep = err != nil || (resp != nil && resp.StatusCode >= http.StatusInternalServerError)
}

func (f *customTaskSubmitFunding) dispatchContext(ctx context.Context) (context.Context, func()) {
	if f.id == "" {
		return ctx, inflightNoop
	}
	return context.WithTimeout(ctx, service.CustomTaskSubmitTimeout)
}

func (f *customTaskSubmitFunding) finish(ctx context.Context) {
	if f.keep {
		return
	}
	if err := f.release(ctx); err != nil {
		slog.Warn("custom_api.hold_release_pending", "hold", f.id, "error", err)
	}
}

func (f *customTaskSubmitFunding) release(ctx context.Context) error {
	id := f.id
	if id == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	hold, err := f.handler.customUpstream.ReleaseTaskHold(ctx, id)
	if err != nil {
		return err
	}
	f.id = ""
	return f.handler.refreshCustomTaskFunding(ctx, hold)
}

func (h *OpenAIGatewayHandler) refreshCustomTaskFunding(ctx context.Context, hold *service.CustomTaskHold) error {
	if hold == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	err := h.billingCacheService.InvalidateCustomTaskHoldFunding(ctx, hold)
	if h.apiKeyService != nil {
		err = errors.Join(err, h.apiKeyService.InvalidateAuthCacheByUserIDChecked(ctx, hold.UserID))
	}
	if err != nil {
		return err
	}
	// If acknowledging fails, the worker can safely repeat invalidation.
	if err := h.customUpstream.AckTaskHoldCache(ctx, hold); err != nil {
		slog.Warn("custom_api.hold_cache_ack_pending", "hold", hold.ID, "error", err)
	}
	return nil
}

func (h *OpenAIGatewayHandler) maintainCustomTaskFunding(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := h.customUpstream.ReapTaskHolds(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("custom_api.hold_reap_failed", "error", err)
	}
	holds, err := h.customUpstream.PendingTaskHoldCache(ctx)
	if err != nil && ctx.Err() == nil {
		slog.Warn("custom_api.hold_cache_load_failed", "error", err)
	}
	for i := range holds {
		if ctx.Err() != nil {
			return
		}
		if err := h.refreshCustomTaskFunding(ctx, &holds[i]); err != nil {
			slog.Warn("custom_api.hold_cache_refresh_failed", "hold", holds[i].ID, "error", err)
		}
	}
}
