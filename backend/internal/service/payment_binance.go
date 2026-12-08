package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/shopspring/decimal"
)

type BinancePaymentDetails struct {
	ReceiverID  string `json:"receiver_id"`
	ExactAmount string `json:"exact_amount"`
}

func PaymentOrderBinanceDetails(order *dbent.PaymentOrder) *BinancePaymentDetails {
	snapshot := psOrderProviderSnapshot(order)
	if snapshot == nil || snapshot.ProviderKey != payment.TypeBinancePay {
		return nil
	}
	return &BinancePaymentDetails{ReceiverID: snapshot.MerchantID, ExactAmount: payment.FormatAmountForCurrency(order.PayAmount, "USDT")}
}

func reserveBinancePaymentAmount(ctx context.Context, tx *dbent.Tx, order *dbent.PaymentOrder, cfg map[string]string) (*dbent.PaymentOrder, error) {
	receiverID := strings.TrimSpace(cfg["receiverId"])
	prefix, err := strconv.Atoi(cfg["amountPrefix"])
	if err != nil || prefix < 1 || prefix > 99 || receiverID == "" {
		return nil, fmt.Errorf("Binance Pay requires a receiver UID and unique environment prefix (1-99)")
	}
	baseAmount := decimal.NewFromFloat(order.PayAmount)
	if !baseAmount.Equal(baseAmount.Round(2)) {
		return nil, fmt.Errorf("Binance Pay base amount must have at most two decimal places")
	}
	base := baseAmount.Mul(decimal.NewFromInt(100000000))
	if !base.IsPositive() || base.GreaterThan(decimal.NewFromInt(100000000000000)) {
		return nil, fmt.Errorf("Binance Pay amount must be positive and at most 1000000 USDT")
	}
	// Reserve a per-environment sub-cent suffix. Prefixes must differ when the
	// same Binance account is connected to separate databases/sites.
	for attempt := 0; attempt < 32; attempt++ {
		random, err := rand.Int(rand.Reader, big.NewInt(9999))
		if err != nil {
			return nil, err
		}
		units := base.IntPart() + int64(prefix)*10000 + random.Int64() + 1
		result, err := tx.ExecContext(ctx, `INSERT INTO binance_payment_allocations(receiver_id,amount_units,order_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, receiverID, units, order.ID)
		if err != nil {
			return nil, fmt.Errorf("reserve Binance Pay amount: %w", err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n == 0 {
			continue
		}
		amount := decimal.NewFromInt(units).Div(decimal.NewFromInt(100000000)).InexactFloat64()
		return tx.PaymentOrder.UpdateOneID(order.ID).SetPayAmount(amount).Save(ctx)
	}
	return nil, fmt.Errorf("no unique Binance Pay amount available; choose a different recharge amount")
}

func (s *PaymentService) claimBinanceReceipt(ctx context.Context, order *dbent.PaymentOrder, tradeNo string) error {
	details := PaymentOrderBinanceDetails(order)
	if details == nil || details.ReceiverID == "" || tradeNo == "" {
		return fmt.Errorf("Binance Pay receipt identity is missing")
	}
	_, err := s.entClient.ExecContext(ctx, `INSERT INTO binance_payment_receipts(receiver_id,transaction_id,order_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, details.ReceiverID, tradeNo, order.ID)
	if err != nil {
		return fmt.Errorf("claim Binance Pay receipt: %w", err)
	}
	rows, err := s.entClient.QueryContext(ctx, `SELECT order_id FROM binance_payment_receipts WHERE receiver_id=$1 AND transaction_id=$2`, details.ReceiverID, tradeNo)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return fmt.Errorf("Binance Pay order already has a different receipt")
	}
	var owner int64
	if err = rows.Scan(&owner); err != nil {
		return err
	}
	if owner != order.ID {
		return fmt.Errorf("Binance Pay receipt is already assigned to another order")
	}
	return rows.Err()
}

// Rotate polls fairly; a large group of unpaid orders cannot starve later ones.
func (s *PaymentService) ReconcileBinancePaymentOrders(ctx context.Context) (int, error) {
	rows, err := s.entClient.QueryContext(ctx, `SELECT o.id FROM payment_orders o JOIN binance_payment_allocations a ON a.order_id=o.id WHERE o.provider_key='binance_pay' AND o.status IN ('PENDING','EXPIRED','CANCELLED') AND o.created_at > NOW()-INTERVAL '23 hours' ORDER BY a.last_checked_at NULLS FIRST,o.id LIMIT 100`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	recovered := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return recovered, ctx.Err()
		}
		order, err := s.entClient.PaymentOrder.Get(ctx, id)
		if err != nil {
			continue
		}
		if _, err = s.entClient.ExecContext(ctx, `UPDATE binance_payment_allocations SET last_checked_at=NOW() WHERE order_id=$1`, id); err != nil {
			return recovered, err
		}
		if s.reconcilePaid(ctx, order) == checkPaidResultAlreadyPaid {
			recovered++
		}
	}
	return recovered, nil
}
