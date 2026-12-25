//go:build integration

package repository

import (
	"context"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type affiliateReversalFixture struct {
	ctx              context.Context
	client           *dbent.Client
	repo             service.AffiliateRepository
	svc              *service.AffiliateService
	inviter, invitee int64
}

// newAffiliateReversalFixture 建立一对已绑定的邀请人与被邀请人，全部数据留在测试事务内。
func newAffiliateReversalFixture(t *testing.T) affiliateReversalFixture {
	t.Helper()
	tx := testEntTx(t)
	ctx := dbent.NewTxContext(context.Background(), tx)
	client := tx.Client()
	repo := NewAffiliateRepository(client, integrationDB)
	inviter := mustCreateAffiliateWithdrawUser(t, client, "reversal-inviter").ID
	invitee := mustCreateAffiliateWithdrawUser(t, client, "reversal-invitee").ID
	bound, err := repo.BindInviter(ctx, invitee, inviter)
	require.NoError(t, err)
	require.True(t, bound)
	rate := 3.0
	require.NoError(t, repo.SetUserRebateRate(ctx, inviter, &rate))
	return affiliateReversalFixture{ctx: ctx, client: client, repo: repo, svc: service.NewAffiliateService(repo, nil, nil, nil), inviter: inviter, invitee: invitee}
}

func (f affiliateReversalFixture) accrue(t *testing.T, amount, base float64, freezeHours int) {
	t.Helper()
	applied, err := f.repo.AccrueQuota(f.ctx, f.inviter, f.invitee, amount, base, freezeHours, nil)
	require.NoError(t, err)
	require.True(t, applied)
}

func (f affiliateReversalFixture) requireQuota(t *testing.T, available, frozen, history float64) {
	t.Helper()
	summary, err := f.repo.EnsureUserAffiliate(f.ctx, f.inviter)
	require.NoError(t, err)
	require.InDelta(t, available, summary.AffQuota, 1e-8, "available")
	require.InDelta(t, frozen, summary.AffFrozenQuota, 1e-8, "frozen")
	require.InDelta(t, history, summary.AffHistoryQuota, 1e-8, "history")
}

func TestAffiliateRepository_ReverseAccruals_AvailableQuota(t *testing.T) {
	f := newAffiliateReversalFixture(t)
	f.accrue(t, 3, 100, 0)

	reversed, err := f.svc.ReverseInviteRebate(f.ctx, f.invitee, 40)
	require.NoError(t, err)
	require.InDelta(t, 1.2, reversed, 1e-8)
	f.requireQuota(t, 1.8, 0, 1.8)

	// 再退 1000：只扣剩余的 1.8，不会超过实际入账。
	reversed, err = f.svc.ReverseInviteRebate(f.ctx, f.invitee, 1000)
	require.NoError(t, err)
	require.InDelta(t, 1.8, reversed, 1e-8)
	f.requireQuota(t, 0, 0, 0)

	reversed, err = f.svc.ReverseInviteRebate(f.ctx, f.invitee, 10)
	require.NoError(t, err)
	require.Zero(t, reversed)

	// 单人返利上限与邀请列表都按扣回后的净额统计。
	net, err := f.repo.GetAccruedRebateFromInvitee(f.ctx, f.inviter, f.invitee)
	require.NoError(t, err)
	require.InDelta(t, 0, net, 1e-8)
	invitees, err := f.repo.ListInvitees(f.ctx, f.inviter, 10)
	require.NoError(t, err)
	require.Len(t, invitees, 1)
	require.InDelta(t, 0, invitees[0].TotalRebate, 1e-8)

	records, total, err := f.repo.ListAffiliateRebateRecords(f.ctx, service.AffiliateRecordFilter{Page: 1, PageSize: 20, SortBy: "rebate_amount"})
	require.NoError(t, err)
	require.GreaterOrEqual(t, total, int64(3))
	var reversals int
	for _, record := range records {
		if record.InviterID == f.inviter && record.Action == "reverse" {
			require.Negative(t, record.RebateAmount)
			reversals++
		}
	}
	require.Equal(t, 2, reversals)
}

// 返利已转入余额时，可用额度记为负数并由后续返利抵扣，邀请人的账户余额不变。
func TestAffiliateRepository_ReverseAccruals_AfterTransferBecomesDebt(t *testing.T) {
	f := newAffiliateReversalFixture(t)
	f.accrue(t, 3, 100, 0)
	_, balance, err := f.repo.TransferQuotaToBalance(f.ctx, f.inviter)
	require.NoError(t, err)

	_, err = f.svc.ReverseInviteRebate(f.ctx, f.invitee, 100)
	require.NoError(t, err)
	f.requireQuota(t, -3, 0, 0)
	require.InDelta(t, balance, querySingleFloat(t, f.ctx, f.client, "SELECT balance::double precision FROM users WHERE id = $1", f.inviter), 1e-8)
	_, _, err = f.repo.TransferQuotaToBalance(f.ctx, f.inviter)
	require.ErrorIs(t, err, service.ErrAffiliateQuotaEmpty)

	f.accrue(t, 5, 100, 0)
	transferred, _, err := f.repo.TransferQuotaToBalance(f.ctx, f.inviter)
	require.NoError(t, err)
	require.InDelta(t, 2, transferred, 1e-8)
}

// 冻结期内的返利从冻结额度扣，到期解冻时只释放扣回后的净额。
func TestAffiliateRepository_ReverseAccruals_FrozenQuota(t *testing.T) {
	f := newAffiliateReversalFixture(t)
	f.accrue(t, 3, 100, 24)
	_, err := f.svc.ReverseInviteRebate(f.ctx, f.invitee, 40)
	require.NoError(t, err)
	f.requireQuota(t, 0, 1.8, 1.8)

	_, err = f.client.ExecContext(f.ctx, "UPDATE user_affiliate_ledger SET frozen_until = NOW() - INTERVAL '1 hour' WHERE user_id = $1", f.inviter)
	require.NoError(t, err)
	overview, err := f.repo.GetAffiliateUserOverview(f.ctx, f.inviter)
	require.NoError(t, err)
	require.InDelta(t, 1.8, overview.AvailableQuota, 1e-8)
	thawed, err := f.repo.ThawFrozenQuota(f.ctx, f.inviter)
	require.NoError(t, err)
	require.InDelta(t, 1.8, thawed, 1e-8)
	f.requireQuota(t, 1.8, 0, 1.8)
}

// 迁移前的流水没有充值金额，按邀请人当前比例估算。
func TestAffiliateRepository_ReverseAccruals_LegacyLedger(t *testing.T) {
	f := newAffiliateReversalFixture(t)
	f.accrue(t, 3, 0, 0)
	reversed, err := f.svc.ReverseInviteRebate(f.ctx, f.invitee, 50)
	require.NoError(t, err)
	require.InDelta(t, 1.5, reversed, 1e-8)
}

func TestAffiliateRepository_ReverseAccruals_WithoutInviter(t *testing.T) {
	f := newAffiliateReversalFixture(t)
	reversed, err := f.svc.ReverseInviteRebate(f.ctx, f.inviter, 50)
	require.NoError(t, err)
	require.Zero(t, reversed)
}
