package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/bepusdt"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

type OKXPaymentQuote struct {
	BaseAmount string
	Rate       string
	QuotedAt   string
}
type OKXPaymentDetails struct {
	Reference   string `json:"reference"`
	ReceiverID  string `json:"receiver_id"`
	ExactAmount string `json:"exact_amount"`
	FiatAmount  string `json:"fiat_amount"`
	Currency    string `json:"currency"`
	Rate        string `json:"rate"`
	QuotedAt    string `json:"quoted_at"`
}

func quoteOKXPayment(ctx context.Context, currency, fiatAmount string) (*OKXPaymentQuote, error) {
	rate, err := bepusdt.QuoteRate(ctx, "USDT", currency)
	if err != nil {
		return nil, infraerrors.ServiceUnavailable("OKX_RATE_UNAVAILABLE", "USDT exchange rate is unavailable; configure and synchronize the selected rate source")
	}
	amount, err := decimal.NewFromString(fiatAmount)
	if err != nil || !amount.IsPositive() {
		return nil, fmt.Errorf("invalid OKX UID fiat amount")
	}
	return &OKXPaymentQuote{BaseAmount: amount.Div(rate).RoundCeil(2).StringFixed(2), Rate: rate.String(), QuotedAt: time.Now().UTC().Format(time.RFC3339Nano)}, nil
}
func PaymentOrderOKXDetails(order *dbent.PaymentOrder) *OKXPaymentDetails {
	snapshot := psOrderProviderSnapshot(order)
	if snapshot == nil || snapshot.ProviderKey != payment.TypeOKXPay {
		return nil
	}
	return &OKXPaymentDetails{Reference: psSnapshotStringValue(order.ProviderSnapshot["payment_reference"]), ReceiverID: snapshot.MerchantID, ExactAmount: psSnapshotStringValue(order.ProviderSnapshot["crypto_amount"]),
		FiatAmount: payment.FormatAmountForCurrency(order.PayAmount, snapshot.Currency), Currency: snapshot.Currency,
		Rate: psSnapshotStringValue(order.ProviderSnapshot["crypto_rate"]), QuotedAt: psSnapshotStringValue(order.ProviderSnapshot["rate_quoted_at"])}
}

// Amount slots and receipt IDs are scoped to the receiving OKX UID.
// OKX does not provide a transfer note; every receipt requires unique allocation.
func reserveOKXPaymentAmount(ctx context.Context, tx *dbent.Tx, order *dbent.PaymentOrder, cfg map[string]string) (*dbent.PaymentOrder, error) {
	receiverID := strings.TrimSpace(cfg["receiverId"])
	amount, err := decimal.NewFromString(psSnapshotStringValue(order.ProviderSnapshot["crypto_base_amount"]))
	if receiverID == "" || err != nil || !amount.IsPositive() || !amount.Equal(amount.Truncate(2)) || amount.GreaterThan(decimal.NewFromInt(1000000)) {
		return nil, fmt.Errorf("invalid okx UID amount or receiving account")
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return nil, err
	}
	reference := "S2" + hex.EncodeToString(random[:])
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('okx-match:' || $1,0))`, receiverID); err != nil {
		return nil, err
	}
	baseCents := amount.Mul(decimal.NewFromInt(100)).IntPart()
	rows, err := tx.QueryContext(ctx, `SELECT candidate FROM generate_series($2::bigint,$2::bigint+99) candidate WHERE NOT EXISTS (SELECT 1 FROM okx_payment_allocations a WHERE a.receiver_id=$1 AND a.amount_cents=candidate AND a.expires_at>$3) ORDER BY candidate LIMIT 1`, receiverID, baseCents, time.Now().Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	var cents int64
	if !rows.Next() {
		_ = rows.Close()
		return nil, infraerrors.TooManyRequests("OKX_AMOUNT_BUSY", "no payment amount available; choose another payment method or try later")
	}
	scanErr := rows.Scan(&cents)
	closeErr := rows.Close()
	if scanErr != nil {
		return nil, scanErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO okx_payment_allocations(receiver_id,reference,order_id,amount_cents,starts_at,expires_at,user_id,client_ip) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, receiverID, reference, order.ID, cents, order.CreatedAt.Truncate(time.Millisecond), order.ExpiresAt.Truncate(time.Millisecond), order.UserID, order.ClientIP); err != nil {
		return nil, fmt.Errorf("reserve okx UID reference: %w", err)
	}
	snapshot := make(map[string]any, len(order.ProviderSnapshot)+2)
	for k, v := range order.ProviderSnapshot {
		snapshot[k] = v
	}
	snapshot["crypto_amount"], snapshot["payment_reference"] = decimal.NewFromInt(cents).Div(decimal.NewFromInt(100)).StringFixed(2), reference
	return tx.PaymentOrder.UpdateOneID(order.ID).SetProviderSnapshot(snapshot).Save(ctx)
}
func validateOKXReceipt(order *dbent.PaymentOrder, metadata map[string]string) error {
	d := PaymentOrderOKXDetails(order)
	if d == nil || d.ExactAmount == "" || metadata["crypto_amount"] != d.ExactAmount || d.Reference == "" || (metadata["payment_reference"] != "" && metadata["payment_reference"] != d.Reference) {
		return fmt.Errorf("okx UID crypto receipt amount does not match frozen order quote")
	}
	{
		at, err := strconv.ParseInt(metadata["transaction_time_ms"], 10, 64)
		if err != nil || at < order.CreatedAt.UnixMilli() || at > order.ExpiresAt.UnixMilli() || at > time.Now().Add(time.Minute).UnixMilli() {
			return fmt.Errorf("okx unreferenced receipt time is invalid")
		}
	}
	return nil
}
func normalizeOKXSettlement(order *dbent.PaymentOrder, result *payment.QueryOrderResponse) error {
	if err := validateProviderSnapshotMetadata(order, payment.TypeOKXPay, result.Metadata); err != nil {
		return err
	}
	if err := validateOKXReceipt(order, result.Metadata); err != nil {
		return err
	}
	amount, err := payment.AmountToMinorUnit(strconv.FormatFloat(result.Amount, 'f', -1, 64), "USDT")
	expected, expectedErr := payment.AmountToMinorUnit(result.Metadata["crypto_amount"], "USDT")
	if err != nil || expectedErr != nil || amount != expected {
		return fmt.Errorf("okx UID query amount mismatch")
	}
	result.Amount = order.PayAmount // The existing ledger settles the original fiat order amount.
	return nil
}

func (s *PaymentService) claimOKXReceiptWithMetadata(ctx context.Context, order *dbent.PaymentOrder, tradeNo string, metadata map[string]string) error {
	d := PaymentOrderOKXDetails(order)
	if d == nil || d.ReceiverID == "" || tradeNo == "" {
		return fmt.Errorf("okx receipt identity is missing")
	}
	if err := validateOKXReceipt(order, metadata); err != nil {
		return err
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('okx-match:' || $1,0))`, d.ReceiverID); err != nil {
		return err
	}
	{
		cents, err := payment.AmountToMinorUnit(d.ExactAmount, "USDT")
		if err != nil {
			return err
		}
		ms, err := strconv.ParseInt(metadata["transaction_time_ms"], 10, 64)
		if err != nil {
			return err
		}
		at := time.UnixMilli(ms)
		// Keep historical reservations even after cancellation or deletion: a late
		// receipt must not become uniquely attributable merely because a row vanished.
		rows, err := tx.QueryContext(ctx, `SELECT count(*),COALESCE(min(order_id),0) FROM okx_payment_allocations WHERE receiver_id=$1 AND amount_cents=$2 AND starts_at<=$3 AND expires_at>=$3`, d.ReceiverID, cents, at)
		if err != nil {
			return err
		}
		var count, owner int64
		if !rows.Next() {
			_ = rows.Close()
			return fmt.Errorf("okx candidate query returned no result")
		}
		scanErr := rows.Scan(&count, &owner)
		closeErr := rows.Close()
		if scanErr != nil {
			return scanErr
		}
		if closeErr != nil {
			return closeErr
		}
		if count != 1 || owner != order.ID {
			return infraerrors.Conflict("OKX_PAYMENT_AMBIGUOUS", "multiple same-amount orders overlap this transfer; reconciliation is required")
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO okx_payment_receipts(receiver_id,transaction_id,order_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, d.ReceiverID, tradeNo, order.ID); err != nil {
		return fmt.Errorf("claim okx receipt: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT order_id FROM okx_payment_receipts WHERE receiver_id=$1 AND transaction_id=$2`, d.ReceiverID, tradeNo)
	if err != nil {
		return err
	}
	if !rows.Next() {
		_ = rows.Close()
		return fmt.Errorf("okx order already has a different receipt")
	}
	var owner int64
	scanErr := rows.Scan(&owner)
	closeErr := rows.Close()
	if scanErr != nil {
		return scanErr
	}
	if closeErr != nil {
		return closeErr
	}
	if owner != order.ID {
		return fmt.Errorf("okx receipt already belongs to another order")
	}
	return tx.Commit()
}

// Rotate polls fairly; a large group of unpaid orders cannot starve later ones.
func (s *PaymentService) ReconcileOKXPaymentOrders(ctx context.Context) (int, error) {
	rows, err := s.entClient.QueryContext(ctx, `SELECT o.id FROM payment_orders o JOIN okx_payment_allocations a ON a.order_id=o.id WHERE o.provider_key='okx_pay' AND o.status IN ('PENDING','EXPIRED','CANCELLED') AND o.created_at > NOW()-INTERVAL '23 hours' ORDER BY a.last_checked_at NULLS FIRST,o.id LIMIT 100`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	_ = rows.Close()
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
		if _, err = s.entClient.ExecContext(ctx, `UPDATE okx_payment_allocations SET last_checked_at=NOW() WHERE order_id=$1`, id); err != nil {
			return recovered, err
		}
		if s.reconcilePaid(ctx, order) == checkPaidResultAlreadyPaid {
			recovered++
		}
	}
	return recovered, nil
}

type OKXCustomerPaymentDetails struct {
	Reference   string `json:"reference"`
	ReceiverID  string `json:"receiver_id"`
	ExactAmount string `json:"exact_amount"`
}

func PaymentOrderOKXCustomerDetails(order *dbent.PaymentOrder) *OKXCustomerPaymentDetails {
	// PayURL is persisted only after the upstream UID and read-only permission
	// checks succeed. A reserved amount alone is not ready to invite payment.
	if order == nil || strings.TrimSpace(psStringValue(order.PayURL)) == "" {
		return nil
	}

	d := PaymentOrderOKXDetails(order)
	if d == nil {
		return nil
	}
	result := &OKXCustomerPaymentDetails{Reference: d.Reference, ReceiverID: d.ReceiverID, ExactAmount: d.ExactAmount}
	return result
}
