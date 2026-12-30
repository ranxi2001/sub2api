package service

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/google/uuid"
)

// CustomTaskHold is the funding intent for one attempt to submit a task. The
// upstream task ID is assigned later. No credential or request body is stored.
type CustomTaskHold struct {
	ID             string
	UserID         int64
	APIKeyID       int64
	GroupID        *int64
	TeamID         *int64
	SubscriptionID *int64
	Amount         float64
	FundingLeaseID string
	CacheVersion   int64
}

// CustomTaskHoldRepository owns the short interval between admission and task
// creation. The task repository binds an admitted hold atomically to Create,
// and releases it atomically on an unpaid terminal transition.
type CustomTaskHoldRepository interface {
	ReserveTaskHold(context.Context, *CustomTaskHold) error
	ReleaseTaskHold(context.Context, string) (*CustomTaskHold, error)
	ReapTaskHolds(context.Context, int) ([]CustomTaskHold, error)
	PendingTaskHoldCache(context.Context, int) ([]CustomTaskHold, error)
	AckTaskHoldCache(context.Context, string, int64) error
}

func (s *CustomUpstreamService) ReserveTaskHold(ctx context.Context, hold *CustomTaskHold) error {
	repo, ok := s.tasks.(CustomTaskHoldRepository)
	if !ok {
		return ErrBillingServiceUnavailable
	}
	return repo.ReserveTaskHold(ctx, hold)
}

func (s *CustomUpstreamService) ReleaseTaskHold(ctx context.Context, id string) (*CustomTaskHold, error) {
	repo, ok := s.tasks.(CustomTaskHoldRepository)
	if !ok {
		return nil, ErrBillingServiceUnavailable
	}
	return repo.ReleaseTaskHold(ctx, id)
}

func (s *CustomUpstreamService) ReapTaskHolds(ctx context.Context) ([]CustomTaskHold, error) {
	repo, ok := s.tasks.(CustomTaskHoldRepository)
	if !ok {
		return nil, nil
	}
	return repo.ReapTaskHolds(ctx, 16)
}

func (s *CustomUpstreamService) PendingTaskHoldCache(ctx context.Context) ([]CustomTaskHold, error) {
	repo, ok := s.tasks.(CustomTaskHoldRepository)
	if !ok {
		return nil, nil
	}
	return repo.PendingTaskHoldCache(ctx, 32)
}

func (s *CustomUpstreamService) AckTaskHoldCache(ctx context.Context, hold *CustomTaskHold) error {
	if hold == nil || hold.CacheVersion == 0 {
		return nil
	}
	repo, ok := s.tasks.(CustomTaskHoldRepository)
	if !ok {
		return ErrBillingServiceUnavailable
	}
	return repo.AckTaskHoldCache(ctx, hold.ID, hold.CacheVersion)
}

// QuoteCustomTaskHold prices the anticipated usage against the account's
// frozen price. Guesses for missing metrics apply only to admission. The final
// report still measures usage using the route configuration saved on submit.
func (s *OpenAIGatewayService) QuoteCustomTaskHold(ctx context.Context, task *CustomAPITask, key *APIKey, sub *UserSubscription, bodyBytes, maxOutputTokens int) (*CustomTaskHold, error) {
	if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple {
		return nil, nil
	}
	if !s.DurableUsageBillingEnabled() || key == nil || key.User == nil {
		return nil, ErrBillingServiceUnavailable
	}
	if _, ok := s.usageBillingRepo.(UsageSettlementRepository); !ok {
		return nil, ErrBillingServiceUnavailable
	}
	quote := *task
	meter := &quote.Data.Meter
	switch meter.Kind {
	case CustomAPIPerToken:
		if !meter.Measured() {
			meter.Input, meter.Output = tokenCounts(inflightReservationCfg(s.cfg), bodyBytes, maxOutputTokens)
		}
	case CustomAPIPerRequest, CustomAPIPerUnit:
		if !meter.Measured() {
			meter.Units = 1
		}
	}
	price, err := customAPITaskPriceFromData(&quote)
	if err != nil {
		return nil, err
	}
	if price == nil {
		return nil, ErrModelPricingUnavailable
	}
	result := CustomAPIResult(task.Model, task.UpstreamModel, *meter)
	result.PricingTask = &PricingTask{Request: task.Data.Request, CreatedAt: task.CreatedAt, customAPIPrice: price}
	cost, err := s.calculateOpenAIRecordUsageCost(ctx, result, key, nil, *price.Rate, 0, 0, 0, result.Usage.billingUsageTokens(), "", nil, false, task.CreatedAt)
	if err != nil {
		return nil, err
	}
	if cost == nil || !validFrozenCustomAmount(cost.ActualCost) || cost.ActualCost >= 1e12 {
		return nil, ErrModelPricingUnavailable
	}
	hold := &CustomTaskHold{
		ID: uuid.NewString(), UserID: task.UserID, APIKeyID: task.APIKeyID, GroupID: task.GroupID,
		TeamID: key.TeamID, Amount: QuantizeUsageBillingAmount(cost.ActualCost), FundingLeaseID: TeamRequestFromContext(ctx).LeaseID(),
	}
	if key.Group != nil && key.Group.IsSubscriptionType() {
		if sub == nil || hold.GroupID == nil || sub.GroupID != *hold.GroupID || sub.UserID != hold.UserID || hold.TeamID != nil {
			return nil, ErrSubscriptionNotFound
		}
		hold.SubscriptionID = &sub.ID
	}
	return hold, nil
}

type customTaskHoldContextKey struct{}

// WithCustomTaskHold ties the regular usage transaction to the saved hold.
// Observation requests carry their own identity, which is unrelated to it.
func WithCustomTaskHold(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, customTaskHoldContextKey{}, id)
}

func customTaskHoldID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(customTaskHoldContextKey{}).(string)
	return id
}

// InvalidateCustomTaskHoldFunding refreshes the payer's view after committed
// moves between available and held funds. A Redis delta would replay on retry.
func (s *BillingCacheService) InvalidateCustomTaskHoldFunding(ctx context.Context, hold *CustomTaskHold) error {
	if s == nil || hold == nil {
		return nil
	}
	if hold.SubscriptionID != nil && hold.GroupID != nil {
		return s.InvalidateSubscription(ctx, hold.UserID, *hold.GroupID)
	}
	owner := hold.UserID
	if hold.TeamID != nil {
		owner = -*hold.TeamID
	}
	return s.InvalidateUserBalance(ctx, owner)
}

// CustomTaskSubmitTimeout leaves room to bind an acknowledgement before the
// five-minute admission hold lease is eligible for cleanup.
const CustomTaskSubmitTimeout = 4 * time.Minute
