package service

import (
	"context"
	"math"
	"time"

	"github.com/shopspring/decimal"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const AgentRateMultiplierMax = 100

type AgentGroupRate struct {
	GroupID            int64   `json:"group_id"`
	GroupName          string  `json:"group_name"`
	PurchaseMultiplier float64 `json:"purchase_multiplier"`
	SellMultiplier     float64 `json:"sell_multiplier"`
	Enabled            bool    `json:"enabled"`
}

type AgentBillingSnapshot struct {
	SubsiteID              *int64  `json:"subsite_id,omitempty"`
	AgentUserID            int64   `json:"agent_user_id"`
	GroupID                int64   `json:"group_id"`
	PurchaseMultiplier     float64 `json:"purchase_multiplier"`
	SellMultiplier         float64 `json:"sell_multiplier"`
	BaseCost               float64 `json:"base_cost"`
	CustomerCost           float64 `json:"customer_cost"`
	PurchaseAmount         float64 `json:"purchase_amount"`
	CommissionAmount       float64 `json:"commission_amount"`
	CustomerRateMultiplier float64 `json:"customer_rate_multiplier"`
}

type agentBillingTermsContextKey struct{}

func WithAgentBillingTerms(ctx context.Context, terms *AgentBillingSnapshot) context.Context {
	return context.WithValue(ctx, agentBillingTermsContextKey{}, terms)
}

func AgentBillingTermsFromContext(ctx context.Context) *AgentBillingSnapshot {
	if ctx == nil {
		return nil
	}
	terms, _ := ctx.Value(agentBillingTermsContextKey{}).(*AgentBillingSnapshot)
	return terms
}

type AgentUsageSettlement struct {
	Kind               string     `json:"kind"`
	OriginalID         *int64     `json:"original_id,omitempty"`
	SettlementBatchID  *int64     `json:"settlement_batch_id,omitempty"`
	ID                 int64      `json:"id"`
	RequestID          string     `json:"request_id"`
	UserID             int64      `json:"user_id"`
	UserEmail          string     `json:"user_email"`
	GroupID            int64      `json:"group_id"`
	GroupName          string     `json:"group_name"`
	ActualCost         float64    `json:"actual_cost"`
	PurchaseMultiplier float64    `json:"purchase_multiplier"`
	SellMultiplier     float64    `json:"sell_multiplier"`
	PurchaseAmount     float64    `json:"purchase_amount"`
	CommissionAmount   float64    `json:"commission_amount"`
	Status             string     `json:"settlement_status"`
	CreatedAt          time.Time  `json:"created_at"`
	SettledAt          *time.Time `json:"settled_at,omitempty"`
}

type AgentProfile struct {
	UserID   int64  `json:"user_id"`
	Email    string `json:"email"`
	Username string `json:"username"`
	IsAgent  bool   `json:"is_agent"`
	AffCode  string `json:"aff_code"`
}
type AgentSettlementBatch struct {
	ID          int64     `json:"id"`
	AgentUserID int64     `json:"agent_user_id"`
	Amount      float64   `json:"amount"`
	EntryCount  int       `json:"entry_count"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
	Replayed    bool      `json:"replayed"`
}
type AgentLedgerTotals struct {
	Commission float64 `json:"commission"`
	Pending    float64 `json:"pending"`
	Settled    float64 `json:"settled"`
}

type agentResellerRepository interface {
	IsAgent(ctx context.Context, userID int64) (bool, error)
	SetAgentEnabled(ctx context.Context, userID int64, enabled bool) error
	SetAgentPurchaseMultiplier(ctx context.Context, agentID, groupID int64, multiplier float64) error
	ListAgentGroupRates(ctx context.Context, agentID int64) ([]AgentGroupRate, error)
	SetAgentSellMultiplier(ctx context.Context, agentID, groupID int64, multiplier float64) error
	ListAgentSettlements(ctx context.Context, agentID int64, limit int, filters ...AgentLedgerFilter) ([]AgentUsageSettlement, error)
}

func (s *AffiliateService) agentResellerRepository() (agentResellerRepository, error) {
	if s == nil || s.repo == nil {
		return nil, infraerrors.ServiceUnavailable("SERVICE_UNAVAILABLE", "agent reseller service unavailable")
	}
	repo, ok := s.repo.(agentResellerRepository)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("SERVICE_UNAVAILABLE", "agent reseller repository unavailable")
	}
	return repo, nil
}

func validateAgentRateBounds(rate float64) error {
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 || rate > AgentRateMultiplierMax {
		return infraerrors.BadRequest("AGENT_RATE_INVALID", "rate multiplier must be between 0 and 100")
	}
	return nil
}

func validateAgentRateMultiplier(rate float64) error {
	if err := validateAgentRateBounds(rate); err != nil {
		return err
	}
	if !decimal.NewFromFloat(rate).Equal(decimal.NewFromFloat(rate).Round(6)) {
		return infraerrors.BadRequest("AGENT_RATE_PRECISION", "rate supports at most six decimal places")
	}
	return nil
}

func (s *AffiliateService) IsAgent(ctx context.Context, userID int64) (bool, error) {
	repo, err := s.agentResellerRepository()
	if err != nil {
		return false, nil
	}
	return repo.IsAgent(ctx, userID)
}

func (s *AffiliateService) AdminSetAgentEnabled(ctx context.Context, userID int64, enabled bool) error {
	repo, err := s.agentResellerRepository()
	if err != nil {
		return err
	}
	return repo.SetAgentEnabled(ctx, userID, enabled)
}

func (s *AffiliateService) AdminSetAgentPurchaseMultiplier(ctx context.Context, agentID, groupID int64, multiplier float64) error {
	if err := validateAgentRateMultiplier(multiplier); err != nil {
		return err
	}
	repo, err := s.agentResellerRepository()
	if err != nil {
		return err
	}
	return repo.SetAgentPurchaseMultiplier(ctx, agentID, groupID, multiplier)
}

func (s *AffiliateService) AdminListAgentGroupRates(ctx context.Context, agentID int64) ([]AgentGroupRate, error) {
	repo, err := s.agentResellerRepository()
	if err != nil {
		return nil, err
	}
	return repo.ListAgentGroupRates(ctx, agentID)
}

func (s *AffiliateService) GetMyAgentGroupRates(ctx context.Context, userID int64) ([]AgentGroupRate, error) {
	repo, err := s.agentResellerRepository()
	if err != nil {
		return nil, err
	}
	enabled, err := repo.IsAgent(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, infraerrors.Forbidden("AGENT_REQUIRED", "agent account required")
	}
	return repo.ListAgentGroupRates(ctx, userID)
}

func (s *AffiliateService) SetMyAgentSellMultiplier(ctx context.Context, userID, groupID int64, multiplier float64) error {
	if s.settingService == nil || !s.settingService.IsAgentResellerEnabled(ctx) {
		return infraerrors.Forbidden("AGENT_DISABLED", "agent consumption commissions are disabled")
	}
	if err := validateAgentRateMultiplier(multiplier); err != nil {
		return err
	}
	repo, err := s.agentResellerRepository()
	if err != nil {
		return err
	}
	return repo.SetAgentSellMultiplier(ctx, userID, groupID, multiplier)
}

func (s *AffiliateService) GetMyAgentSettlements(ctx context.Context, userID int64, limit int, filters ...AgentLedgerFilter) ([]AgentUsageSettlement, error) {
	repo, err := s.agentResellerRepository()
	if err != nil {
		return nil, err
	}
	enabled, err := repo.IsAgent(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, infraerrors.Forbidden("AGENT_REQUIRED", "agent account required")
	}
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := repo.ListAgentSettlements(ctx, userID, limit, filters...)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].UserEmail = maskEmail(rows[i].UserEmail)
	}
	return rows, nil
}

type agentAccountingRepository interface {
	ListAgentProfiles(context.Context, string) ([]AgentProfile, error)
	AgentLedgerTotals(context.Context, int64) (*AgentLedgerTotals, error)
	SettleAgentLedger(context.Context, int64, int64, string, time.Time, time.Time) (*AgentSettlementBatch, error)
	RefundAgentUsage(context.Context, int64, int64, string) (int64, float64, error)
	SetAgentGroupEnabled(context.Context, int64, int64, bool) error
}

func (s *AffiliateService) AdminAgentProfiles(ctx context.Context, search string) ([]AgentProfile, error) {
	repo, ok := s.repo.(agentAccountingRepository)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("AGENT_UNAVAILABLE", "agent repository unavailable")
	}
	return repo.ListAgentProfiles(ctx, search)
}
func (s *AffiliateService) AgentTotals(ctx context.Context, agentID int64) (*AgentLedgerTotals, error) {
	repo, ok := s.repo.(agentAccountingRepository)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("AGENT_UNAVAILABLE", "agent repository unavailable")
	}
	return repo.AgentLedgerTotals(ctx, agentID)
}
func (s *AffiliateService) AdminAgentLedger(ctx context.Context, agentID int64, filters ...AgentLedgerFilter) ([]AgentUsageSettlement, error) {
	repo, err := s.agentResellerRepository()
	if err != nil {
		return nil, err
	}
	return repo.ListAgentSettlements(ctx, agentID, 100, filters...)
}
func (s *AffiliateService) AdminSettleAgent(ctx context.Context, agentID, actorID int64, operation string, start, end time.Time) (*AgentSettlementBatch, error) {
	if agentID <= 0 || actorID <= 0 || len(operation) < 8 || len(operation) > 128 || start.IsZero() || !end.After(start) || end.Sub(start) > 366*24*time.Hour {
		return nil, infraerrors.BadRequest("AGENT_SETTLEMENT_INVALID", "choose a valid settlement period of at most 366 days and an operation ID")
	}
	repo, ok := s.repo.(agentAccountingRepository)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("AGENT_UNAVAILABLE", "agent repository unavailable")
	}
	return repo.SettleAgentLedger(ctx, agentID, actorID, operation, start.Truncate(time.Microsecond), end.Truncate(time.Microsecond))
}
func (s *AffiliateService) AdminRefundAgent(ctx context.Context, agentID, entryID int64, operation string) (int64, error) {
	if agentID <= 0 || entryID <= 0 || len(operation) < 8 || len(operation) > 128 {
		return 0, infraerrors.BadRequest("AGENT_REFUND_INVALID", "invalid refund")
	}
	repo, ok := s.repo.(agentAccountingRepository)
	if !ok {
		return 0, infraerrors.ServiceUnavailable("AGENT_UNAVAILABLE", "agent repository unavailable")
	}
	userID, _, err := repo.RefundAgentUsage(ctx, agentID, entryID, operation)
	if err != nil {
		return 0, err
	}
	return userID, nil
}
func (s *AffiliateService) AdminSetAgentGroupEnabled(ctx context.Context, agentID, groupID int64, enabled bool) error {
	repo, ok := s.repo.(agentAccountingRepository)
	if !ok {
		return infraerrors.ServiceUnavailable("AGENT_UNAVAILABLE", "agent repository unavailable")
	}
	return repo.SetAgentGroupEnabled(ctx, agentID, groupID, enabled)
}

// Cursor is independent of wall-clock precision and excludes later inserts.
type AgentLedgerFilter struct {
	BeforeID int64
	UserID   int64
	GroupID  int64
	StartAt  *time.Time
	EndAt    *time.Time
}
