//go:build integration

package repository

import (
	"fmt"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSubsiteCommissionLifecycle(t *testing.T) {
	ctx := t.Context()
	db, client := newBillingAuditDatabase(t)
	owner := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 20})
	buyer := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 100})
	group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI, RateMultiplier: 1})
	account := mustCreateAccount(t, client, &service.Account{Name: uuid.NewString(), Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: buyer.ID, GroupID: &group.ID, Key: "sk-" + uuid.NewString(), Name: "wallet", Quota: 100})
	var site int64
	require.NoError(t, db.QueryRow(`INSERT INTO subsites(owner_user_id,status,site_name) VALUES($1,'active','wallet') RETURNING id`, owner.ID).Scan(&site))
	_, err := db.Exec(`UPDATE users SET subsite_id=$1 WHERE id=$2`, site, buyer.ID)
	require.NoError(t, err)
	repo := &subsiteRepository{db: db}
	billing := &usageBillingRepository{db: db}
	accounting := &affiliateRepository{db: db}
	sale := func(image int) int64 {
		t.Helper()
		cmd := &service.UsageBillingCommand{RequestID: uuid.NewString(), UserID: buyer.ID, APIKeyID: key.ID, AccountID: account.ID, ImageCount: image, BalanceCost: 10, AgentPricing: &service.AgentBillingSnapshot{SubsiteID: &site, AgentUserID: owner.ID, GroupID: group.ID, CustomerCost: 10, BaseCost: 5, PurchaseAmount: 5, CommissionAmount: 5, PurchaseMultiplier: 1, SellMultiplier: 2}}
		for _, first := range []bool{true, false} {
			result, err := billing.Apply(ctx, cmd)
			require.NoError(t, err)
			require.Equal(t, first, result.Applied)
		}
		return settledEntryID(t, db, cmd.RequestID, key.ID)
	}
	check := func(frozen, available, lifetime, debt string) {
		t.Helper()
		wallet, err := repo.Wallet(ctx, service.CommissionFilter{Site: site, Page: 1})
		require.NoError(t, err)
		require.Equal(t, []string{frozen, available, lifetime, debt}, []string{wallet.Frozen.String(), wallet.Available.String(), wallet.Lifetime.String(), wallet.Debt.String()})
	}
	refund := func(entry int64) {
		t.Helper()
		operation := uuid.NewString()
		for range 2 {
			_, _, err := accounting.RefundAgentUsage(ctx, owner.ID, entry, operation)
			require.NoError(t, err)
		}
	}
	frozenSale := sale(1)
	check("5", "0", "5", "0")
	rows, err := repo.Wallet(ctx, service.CommissionFilter{Site: site, Page: 1, Frozen: true, Source: "image"})
	require.NoError(t, err)
	require.Len(t, rows.Entries, 1)
	require.NotNil(t, rows.Entries[0].Unlock)
	refund(frozenSale)
	check("0", "0", "0", "0")
	_, err = db.Exec(`UPDATE settings SET value='0' WHERE key='commission_freeze_days'`)
	require.NoError(t, err)
	released := sale(0)
	check("0", "5", "5", "0")
	check("0", "5", "5", "0")
	for _, source := range []string{"transfer_balance", "redeem_issue"} {
		_, err = repo.CommissionAction(ctx, site, owner.ID, service.CommissionAction{Source: source, Amount: "5.00000001", Operation: uuid.NewString()})
		require.Error(t, err)
	}
	transfer := service.CommissionAction{Source: "transfer_balance", Amount: "5", Operation: uuid.NewString()}
	for range 2 {
		_, err = repo.CommissionAction(ctx, site, owner.ID, transfer)
		require.NoError(t, err)
	}
	var balance string
	require.NoError(t, db.QueryRow(`SELECT balance::text FROM users WHERE id=$1`, owner.ID).Scan(&balance))
	require.Equal(t, "25.00000000", balance)
	refund(released)
	check("0", "0", "0", "5")
	sale(0)
	check("0", "0", "5", "0")
	sale(0)
	check("0", "5", "10", "0")
	issue := service.CommissionAction{Source: "redeem_issue", Amount: "5", Operation: uuid.NewString()}
	code, err := repo.CommissionAction(ctx, site, owner.ID, issue)
	require.NoError(t, err)
	require.NotEmpty(t, code)
	again, err := repo.CommissionAction(ctx, site, owner.ID, issue)
	require.NoError(t, err)
	require.Equal(t, code, again)
	sale(0)
	results := make(chan error, 12)
	start := make(chan struct{})
	for index := range 12 {
		go func() {
			<-start
			_, err := repo.CommissionAction(ctx, site, owner.ID, service.CommissionAction{Source: []string{"transfer_balance", "redeem_issue"}[index%2], Amount: "5", Operation: fmt.Sprintf("competing-%d", index)})
			results <- err
		}()
	}
	close(start)
	success := 0
	for range 12 {
		if err := <-results; err == nil {
			success++
		} else {
			require.ErrorContains(t, err, "Insufficient available commission")
		}
	}
	require.Equal(t, 1, success)
	check("0", "0", "15", "0")
	require.NoError(t, repo.ConfigureUpstream(ctx, site, "self", account.ID))
	require.Error(t, repo.CreateUpstreamGroup(ctx, site, buyer.ID, account.ID, "private"))
	require.NoError(t, repo.CreateUpstreamGroup(ctx, site, owner.ID, account.ID, "private"))
	require.NoError(t, db.QueryRow(`SELECT id FROM groups WHERE upstream_subsite_id=$1`, site).Scan(&group.ID))
	sale(0)
	check("0", "9.6", "24.6", "0")
	_, err = db.Exec(`UPDATE subsite_commission_ledger SET amount=42 WHERE subsite_id=$1`, site)
	require.Error(t, err)
	adjust := service.CommissionAction{Source: "admin_adjust", Operation: uuid.NewString(), Amount: "-0.6"}
	_, err = repo.CommissionAction(ctx, site, owner.ID, adjust)
	require.Error(t, err)
	adjust.Reason = "correct prior credit"
	for range 2 {
		_, err = repo.CommissionAction(ctx, site, owner.ID, adjust)
		require.NoError(t, err)
	}
	check("0", "9", "24", "0")
	_, err = db.Exec(`ALTER TABLE subsite_commission_ledger ADD CONSTRAINT simulate_failure CHECK(source<>'usage') NOT VALID`)
	require.NoError(t, err)
	var before, after string
	require.NoError(t, db.QueryRow(`SELECT balance::text FROM users WHERE id=$1`, buyer.ID).Scan(&before))
	_, err = billing.Apply(ctx, &service.UsageBillingCommand{RequestID: uuid.NewString(), UserID: buyer.ID, APIKeyID: key.ID, AccountID: account.ID, BalanceCost: 1, AgentPricing: &service.AgentBillingSnapshot{SubsiteID: &site, AgentUserID: owner.ID, GroupID: group.ID, CustomerCost: 1, PurchaseAmount: 1, PurchaseMultiplier: 1, SellMultiplier: 1}})
	require.ErrorContains(t, err, "simulate_failure")
	require.NoError(t, db.QueryRow(`SELECT balance::text FROM users WHERE id=$1`, buyer.ID).Scan(&after))
	require.Equal(t, before, after)
	_, err = db.Exec(`UPDATE users SET balance=0 WHERE id=$1`, buyer.ID)
	require.NoError(t, err)
	sale(0)
	check("0", "9", "24", "0")
}
