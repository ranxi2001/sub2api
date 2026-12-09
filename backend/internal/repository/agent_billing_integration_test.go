//go:build integration

package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAgentConsumptionBillingIndependentOfRechargeRebateAndIdempotent(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	for _, setting := range []struct{ key, value string }{{service.SettingKeyAgentResellerEnabled, "true"}, {service.SettingKeyAffiliateEnabled, "false"}} {
		_, err := db.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES($1,$2,NOW()) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=NOW()`, setting.key, setting.value)
		require.NoError(t, err)
	}
	agent := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 20})
	customer := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 100})
	group := mustCreateGroup(t, client, &service.Group{Name: "agent-" + uuid.NewString(), Platform: service.PlatformOpenAI, RateMultiplier: 1.25})
	account := mustCreateAccount(t, client, &service.Account{Name: "agent-" + uuid.NewString(), Type: service.AccountTypeAPIKey})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: customer.ID, GroupID: &group.ID, Key: "sk-agent-" + uuid.NewString(), Name: "agent test", Quota: 100})

	profiles := NewAffiliateRepository(client, db)
	agentAff, err := profiles.EnsureUserAffiliate(ctx, agent.ID)
	require.NoError(t, err)
	affiliate := service.NewAffiliateService(profiles, service.NewSettingService(NewSettingRepository(client), nil), nil, nil)
	require.NoError(t, affiliate.AdminSetAgentEnabled(ctx, agent.ID, true))
	require.NoError(t, affiliate.BindInviterByCode(ctx, customer.ID, agentAff.AffCode))
	rebate, err := affiliate.AccrueInviteRebate(ctx, customer.ID, 100)
	require.NoError(t, err)
	require.Zero(t, rebate, "agent-only mode does not enable recharge rebates")
	_, err = db.ExecContext(ctx, `INSERT INTO agent_group_rates(agent_user_id,group_id,purchase_multiplier,sell_multiplier) VALUES($1,$2,0.6,0.9)`, agent.ID, group.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO user_group_rate_multipliers(user_id,group_id,rate_multiplier) VALUES($1,$2,0.8)`, customer.ID, group.ID)
	require.NoError(t, err)

	rates := NewUserGroupRateRepository(db)
	effective, err := rates.GetByUserAndGroup(ctx, customer.ID, group.ID)
	require.NoError(t, err)
	require.NotNil(t, effective)
	require.InDelta(t, 0.8, *effective, 1e-9, "raw personal pricing is unchanged by agent terms")
	terms, err := rates.(interface {
		GetAgentBillingTerms(context.Context, int64, int64) (*service.AgentBillingSnapshot, error)
	}).GetAgentBillingTerms(ctx, customer.ID, group.ID)
	require.NoError(t, err)
	require.Equal(t, agent.ID, terms.AgentUserID)
	require.InDelta(t, 0.8, terms.CustomerRateMultiplier, 1e-9)

	requestID := "agent-" + uuid.NewString()
	terms.BaseCost, terms.CustomerCost, terms.PurchaseAmount, terms.CommissionAmount = 8, 7.2, 4.8, 2.4
	usage := &service.UsageLog{UserID: customer.ID, APIKeyID: key.ID, AccountID: account.ID, GroupID: &group.ID, RequestID: requestID,
		Model: "integration-model", TotalCost: 10, ActualCost: 7.2, RateMultiplier: .72, CreatedAt: time.Now().UTC(),
		AgentPricing: terms}
	cmd := &service.UsageBillingCommand{UserID: customer.ID, APIKeyID: key.ID, AccountID: account.ID, RequestID: requestID,
		BalanceCost: 7.2, APIKeyQuotaCost: 7.2, QuotedActualCost: agentTestFloat(7.2), AgentPricing: usage.AgentPricing}
	repo := &usageBillingRepository{db: db}
	first, err := repo.ApplyUsage(ctx, cmd, usage)
	require.NoError(t, err)
	require.True(t, first.Result.Applied)
	replay, err := repo.ApplyUsage(ctx, cmd, usage)
	require.NoError(t, err)
	require.False(t, replay.Result.Applied)
	var balance float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance::double precision FROM users WHERE id=$1`, customer.ID).Scan(&balance))
	require.InDelta(t, 92.8, balance, 1e-8)
	var count int
	var charge, purchase, commission float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*),max(actual_cost),max(purchase_amount),max(commission_amount) FROM agent_usage_settlements WHERE request_id=$1 AND api_key_id=$2`, requestID, key.ID).Scan(&count, &charge, &purchase, &commission))
	require.Equal(t, 1, count, "billing replay cannot double-post the agent ledger")
	require.InDelta(t, 7.2, charge, 1e-8)
	require.InDelta(t, 4.8, purchase, 1e-8)
	require.InDelta(t, 2.4, commission, 1e-8)
	accounting := NewAffiliateRepository(client, db).(interface {
		SettleAgentLedger(context.Context, int64, int64, string, time.Time, time.Time) (*service.AgentSettlementBatch, error)
		RefundAgentUsage(context.Context, int64, int64, string) (int64, float64, error)
	})
	periodStart, periodEnd := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	settled, err := accounting.SettleAgentLedger(ctx, agent.ID, agent.ID, "agent-settlement-"+uuid.NewString(), periodStart, periodEnd)
	require.NoError(t, err)
	require.Equal(t, 1, settled.EntryCount)
	require.InDelta(t, 2.4, settled.Amount, 1e-8)
	_, reversal, err := accounting.RefundAgentUsage(ctx, agent.ID, settledEntryID(t, db, requestID, key.ID), "agent-reversal-"+uuid.NewString())
	require.NoError(t, err)
	require.InDelta(t, -2.4, reversal, 1e-8, "a settled charge is reversed as a negative future-settlement ledger entry")
	var rechargeSetting string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, service.SettingKeyAffiliateEnabled).Scan(&rechargeSetting))
	require.Equal(t, "false", rechargeSetting)
}

func agentTestFloat(v float64) *float64 { return &v }

func settledEntryID(t *testing.T, db *sql.DB, requestID string, keyID int64) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRowContext(context.Background(), `SELECT id FROM agent_usage_settlements WHERE request_id=$1 AND api_key_id=$2 AND kind='accrual'`, requestID, keyID).Scan(&id))
	return id
}
