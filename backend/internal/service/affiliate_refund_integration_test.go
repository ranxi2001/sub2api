//go:build integration

package service_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAffiliateRefundPostgres(t *testing.T) {
	dsn := os.Getenv("LOTTERY_TEST_DSN")
	if dsn == "" {
		t.Skip("set LOTTERY_TEST_DSN to an isolated test database")
	}
	require.Contains(t, dsn, "sub2api_lottery_test")
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(20)
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	require.NoError(t, repository.ApplyMigrations(ctx, db))
	c := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))

	repo := repository.NewAffiliateRepository(c, db)
	affiliate := service.NewAffiliateService(repo, nil, nil, nil)
	codes := repository.NewRedeemCodeRepository(c)
	setup := func(t *testing.T) (lotteryFixture, int64) {
		t.Helper()
		f := newLotteryFixture(t, c, db)
		inviter := f.newInvitee(t).uid
		bound, err := repo.BindInviter(ctx, f.uid, inviter)
		require.NoError(t, err)
		require.True(t, bound)
		_, err = f.users.AdjustBalance(ctx, f.uid, 200)
		require.NoError(t, err)
		return f, inviter
	}
	quota := func(t *testing.T, inviter int64) float64 {
		t.Helper()
		summary, err := repo.EnsureUserAffiliate(ctx, inviter)
		require.NoError(t, err)
		return summary.AffQuota
	}

	t.Run("manual refund reverses once per operation", func(t *testing.T) {
		f, inviter := setup(t)
		_, err := repo.AccrueQuota(ctx, inviter, f.uid, 6, 200, 0, nil)
		require.NoError(t, err)
		admin := service.ProvideAdminService(nil, f.users, nil, nil, nil, nil, codes, nil, nil, nil, nil, nil, nil, c, nil, f.subs, repository.NewUserSubscriptionRepository(c), nil, nil, affiliate, nil, nil, nil, f.s, nil, nil)

		opCtx := service.WithAdminBalanceOperation(ctx, "admin:test", fmt.Sprintf("refund-%d", f.uid))
		for range 2 {
			_, err = admin.UpdateUserBalance(opCtx, f.uid, 50, "subtract", "")
			require.NoError(t, err)
		}
		require.InDelta(t, 4.5, quota(t, inviter), 1e-8)

		_, err = admin.UpdateUserBalance(service.WithSkipAffiliateReversal(ctx), f.uid, 50, "subtract", "")
		require.NoError(t, err)
		require.InDelta(t, 4.5, quota(t, inviter), 1e-8)

		// 余额不足的退款整笔回滚，返利不动。
		_, err = admin.UpdateUserBalance(ctx, f.uid, 1000, "subtract", "")
		require.Error(t, err)
		require.InDelta(t, 4.5, quota(t, inviter), 1e-8)
	})

	// 冻结返利刚好到期时，解冻、转余额、扣回和新入账并发执行，额度与流水必须对得上。
	t.Run("concurrent thaw transfer accrual and reversal stay consistent", func(t *testing.T) {
		f, inviter := setup(t)
		const rounds = 10
		for range rounds {
			_, err := repo.AccrueQuota(ctx, inviter, f.uid, 3, 100, 1, nil)
			require.NoError(t, err)
		}
		_, err := db.ExecContext(ctx, "UPDATE user_affiliate_ledger SET frozen_until = NOW() - INTERVAL '1 second' WHERE user_id = $1", inviter)
		require.NoError(t, err)

		var wg sync.WaitGroup
		errs := make(chan error, rounds*4)
		run := func(fn func() error) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := fn(); err != nil && !errors.Is(err, service.ErrAffiliateQuotaEmpty) {
					errs <- err
				}
			}()
		}
		for range rounds {
			run(func() error { _, err := affiliate.ReverseInviteRebate(ctx, f.uid, 50); return err })
			run(func() error { _, err := repo.ThawFrozenQuota(ctx, inviter); return err })
			run(func() error { _, _, err := repo.TransferQuotaToBalance(ctx, inviter); return err })
			run(func() error { _, err := repo.AccrueQuota(ctx, inviter, f.uid, 3, 100, 0, nil); return err })
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}

		var available, frozen, history, transferred, net float64
		require.NoError(t, db.QueryRowContext(ctx, "SELECT aff_quota, aff_frozen_quota, aff_history_quota FROM user_affiliates WHERE user_id = $1", inviter).Scan(&available, &frozen, &history))
		require.NoError(t, db.QueryRowContext(ctx, "SELECT COALESCE(SUM(amount) FILTER (WHERE action = 'transfer'), 0), COALESCE(SUM(amount) FILTER (WHERE action IN ('accrue', 'reverse')), 0) FROM user_affiliate_ledger WHERE user_id = $1", inviter).Scan(&transferred, &net))
		require.InDelta(t, 45, net, 1e-8) // 入账 20×3，扣回 10×1.5
		require.InDelta(t, net, history, 1e-8)
		require.InDelta(t, 0, frozen, 1e-8)
		require.InDelta(t, net, available+transferred, 1e-8)
	})

	t.Run("order refund reverses only that order", func(t *testing.T) {
		f, inviter := setup(t)
		order, err := c.PaymentOrder.Create().SetUserID(f.uid).SetUserEmail("refund@test.invalid").SetUserName("Test").SetAmount(100).SetPayAmount(100).SetRechargeCode(fmt.Sprintf("aff-pay-%d", f.uid)).SetOutTradeNo(fmt.Sprintf("aff-order-%d", f.uid)).SetPaymentType("alipay").SetPaymentTradeNo("").SetStatus(service.OrderStatusCompleted).SetOrderType(payment.OrderTypeBalance).SetClientIP("127.0.0.1").SetSrcHost("localhost").SetExpiresAt(time.Now().Add(time.Hour)).Save(ctx)
		require.NoError(t, err)
		_, err = repo.AccrueQuota(ctx, inviter, f.uid, 3, 100, 0, &order.ID)
		require.NoError(t, err)
		_, err = repo.AccrueQuota(ctx, inviter, f.uid, 9, 300, 0, nil)
		require.NoError(t, err)

		redeem := service.ProvideRedeemService(codes, f.users, f.subs, nil, nil, c, nil, affiliate, f.s)
		payments := service.ProvidePaymentService(c, payment.NewRegistry(), nil, redeem, f.subs, nil, f.users, nil, affiliate, nil, f.s)
		result, err := payments.ExecuteRefund(ctx, &service.RefundPlan{OrderID: order.ID, Order: order, RefundAmount: 50, BalanceToDeduct: 50, DeductionType: payment.DeductionTypeBalance})
		require.NoError(t, err)
		require.True(t, result.Success)
		require.InDelta(t, 10.5, quota(t, inviter), 1e-8)

		logs, err := payments.GetOrderAuditLogs(ctx, order.ID)
		require.NoError(t, err)
		var reversed int
		for _, log := range logs {
			require.NotEqual(t, "AFFILIATE_REBATE_REVERSE_FAILED", log.Action)
			if log.Action == "AFFILIATE_REBATE_REVERSED" {
				reversed++
			}
		}
		require.Equal(t, 1, reversed)
	})
}
