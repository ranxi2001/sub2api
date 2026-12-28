package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

type adminBalanceOperationKey struct{}

// Persist the operation identity with the adjustment so a process restart
// between balance commit and HTTP response cannot credit the same request twice.
func WithAdminBalanceOperation(ctx context.Context, actor, key string) context.Context {
	if key == "" {
		return ctx
	}
	hash := sha256.Sum256([]byte(actor + ":" + key))
	return context.WithValue(ctx, adminBalanceOperationKey{}, "ADM-"+base64.RawURLEncoding.EncodeToString(hash[:21]))
}

// Run only for the winning commit. Never report an already committed adjustment
// as failed because a downstream reward could not be processed.
func (s *adminServiceImpl) afterAdminBalance(ctx context.Context, uid int64, operation string, amount float64, record *RedeemCode) {
	if s.lottery != nil {
		s.lottery.invalidateAwardCaches(ctx, uid, &LotteryPrizeView{Kind: "balance"})
		if record.Value > 0 {
			if err := s.recordAdminLotteryRecharge(ctx, uid, record); err != nil {
				logger.LegacyPrintf("service.admin", "lottery recharge failed: adjustment_id=%d err=%v", record.ID, err)
			}
		}
	} else if record.Value != 0 {
		if s.authCacheInvalidator != nil {
			s.authCacheInvalidator.InvalidateAuthCacheByUserID(ctx, uid)
		}
		if s.billingCacheService != nil {
			_ = s.billingCacheService.InvalidateUserBalance(ctx, uid)
		}
	}
	if err := s.reverseAffiliateRebateForAdminRefund(ctx, uid, operation, amount); err != nil {
		logger.LegacyPrintf("service.admin", "affiliate reversal failed: adjustment_id=%d err=%v", record.ID, err)
	}
	s.tryAccrueAffiliateRebateForAdminRecharge(ctx, uid, operation, amount)
}

func (s *adminServiceImpl) recordAdminLotteryRecharge(ctx context.Context, uid int64, record *RedeemCode) error {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.lottery.RecordRechargeTx(dbent.NewTxContext(ctx, tx), uid, "admin", fmt.Sprint(record.ID), record.Value); err != nil {
		return err
	}
	return tx.Commit()
}
