package service

import (
	"context"
	"math"
)

// AffiliateReversibleAccrual 是一笔还没扣完的返利入账。Amount 为入账金额，
// Remaining 为减去历次扣回后的剩余金额，BaseAmount 为产生它的充值金额（历史流水未记录时为 0）。
type AffiliateReversibleAccrual struct {
	LedgerID   int64
	Amount     float64
	Remaining  float64
	BaseAmount float64
}

// AffiliateReversal 是对一笔返利入账的扣回：Amount 为扣回的返利，BaseAmount 为对应的退款金额。
type AffiliateReversal struct {
	LedgerID   int64
	Amount     float64
	BaseAmount float64
}

// AffiliateReversalPlanner 在邀请人返利档案已锁定时决定扣回明细，accruals 按入账时间倒序。
type AffiliateReversalPlanner func(inviter *AffiliateSummary, accruals []AffiliateReversibleAccrual) []AffiliateReversal

// ReverseInviteRebate 按退款金额扣回邀请人的返利，用于没有关联订单的管理员退款：
// 从最近一笔产生过返利的充值开始往前抵，每笔按当时的返利比例扣回，扣完为止。
// 不检查返利开关和有效期，它们只约束新增返利。
func (s *AffiliateService) ReverseInviteRebate(ctx context.Context, inviteeUserID int64, refundAmount float64) (float64, error) {
	if s == nil || s.repo == nil || inviteeUserID <= 0 || !isPositiveFinite(refundAmount) {
		return 0, nil
	}
	return s.repo.ReverseAccruals(ctx, inviteeUserID, nil, func(inviter *AffiliateSummary, accruals []AffiliateReversibleAccrual) []AffiliateReversal {
		return planRefundReversal(accruals, refundAmount, s.resolveRebateRatePercent(ctx, inviter))
	})
}

// ReverseInviteRebateForOrder 按 refundRatio（退款金额 / 订单金额）扣回指定订单产生的返利。
func (s *AffiliateService) ReverseInviteRebateForOrder(ctx context.Context, inviteeUserID, orderID int64, refundRatio float64) (float64, error) {
	if s == nil || s.repo == nil || inviteeUserID <= 0 || orderID <= 0 || !isPositiveFinite(refundRatio) {
		return 0, nil
	}
	return s.repo.ReverseAccruals(ctx, inviteeUserID, &orderID, func(_ *AffiliateSummary, accruals []AffiliateReversibleAccrual) []AffiliateReversal {
		return planOrderReversal(accruals, refundRatio)
	})
}

// planRefundReversal 把退款金额依次分摊到各笔返利对应的充值上。fallbackRatePercent
// 只用于没有记录充值金额的历史流水；比例为 0 时无法估算，跳过该笔。
func planRefundReversal(accruals []AffiliateReversibleAccrual, refundAmount, fallbackRatePercent float64) []AffiliateReversal {
	var plan []AffiliateReversal
	left := roundTo(refundAmount, 8)
	for _, accrual := range accruals {
		if left <= 0 {
			break
		}
		if accrual.Amount <= 0 || accrual.Remaining <= 0 {
			continue
		}
		base := accrual.BaseAmount
		if base <= 0 && fallbackRatePercent > 0 {
			base = accrual.Amount / (fallbackRatePercent / 100)
		}
		if base <= 0 {
			continue
		}
		remainingBase := roundTo(base*accrual.Remaining/accrual.Amount, 8)
		if left >= remainingBase {
			plan = append(plan, AffiliateReversal{LedgerID: accrual.LedgerID, Amount: accrual.Remaining, BaseAmount: remainingBase})
			left = roundTo(left-remainingBase, 8)
			continue
		}
		if amount := roundTo(math.Min(accrual.Amount*left/base, accrual.Remaining), 8); amount > 0 {
			plan = append(plan, AffiliateReversal{LedgerID: accrual.LedgerID, Amount: amount, BaseAmount: left})
		}
		left = 0
	}
	return plan
}

func planOrderReversal(accruals []AffiliateReversibleAccrual, refundRatio float64) []AffiliateReversal {
	ratio := math.Min(refundRatio, 1)
	var plan []AffiliateReversal
	for _, accrual := range accruals {
		amount := roundTo(math.Min(accrual.Amount*ratio, accrual.Remaining), 8)
		if amount <= 0 {
			continue
		}
		plan = append(plan, AffiliateReversal{LedgerID: accrual.LedgerID, Amount: amount, BaseAmount: roundTo(accrual.BaseAmount*ratio, 8)})
	}
	return plan
}

func isPositiveFinite(v float64) bool {
	return v > 0 && !math.IsInf(v, 0)
}
