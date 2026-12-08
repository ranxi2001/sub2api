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
	"github.com/Wei-Shaw/sub2api/internal/payment/provider"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

type BinancePaymentQuote struct {
	BaseAmount string
	Rate       string
	QuotedAt   string
}
type BinancePaymentDetails struct {
	Reference   string `json:"reference"`
	ReceiverID  string `json:"receiver_id"`
	ExactAmount string `json:"exact_amount"`
	FiatAmount  string `json:"fiat_amount"`
	Currency    string `json:"currency"`
	Rate        string `json:"rate"`
	QuotedAt    string `json:"quoted_at"`
}

func quoteBinancePayment(ctx context.Context, currency, fiatAmount string) (*BinancePaymentQuote, error) {
	rate, err := bepusdt.QuoteRate(ctx, "USDT", currency)
	if err != nil {
		return nil, infraerrors.ServiceUnavailable("BINANCE_RATE_UNAVAILABLE", "USDT exchange rate is unavailable; configure and synchronize the selected rate source")
	}
	amount, err := decimal.NewFromString(fiatAmount)
	if err != nil || !amount.IsPositive() {
		return nil, fmt.Errorf("invalid Binance UID fiat amount")
	}
	return &BinancePaymentQuote{BaseAmount: amount.Div(rate).RoundCeil(2).StringFixed(2), Rate: rate.String(), QuotedAt: time.Now().UTC().Format(time.RFC3339Nano)}, nil
}
func PaymentOrderBinanceDetails(order *dbent.PaymentOrder) *BinancePaymentDetails {
	snapshot := psOrderProviderSnapshot(order)
	if snapshot == nil || snapshot.ProviderKey != payment.TypeBinancePay {
		return nil
	}
	return &BinancePaymentDetails{Reference: psSnapshotStringValue(order.ProviderSnapshot["payment_reference"]), ReceiverID: snapshot.MerchantID, ExactAmount: psSnapshotStringValue(order.ProviderSnapshot["crypto_amount"]),
		FiatAmount: payment.FormatAmountForCurrency(order.PayAmount, snapshot.Currency), Currency: snapshot.Currency,
		Rate: psSnapshotStringValue(order.ProviderSnapshot["crypto_rate"]), QuotedAt: psSnapshotStringValue(order.ProviderSnapshot["rate_quoted_at"])}
}

// The payable amount uses cents. The independently random reference, sent as
// createReceive.description, identifies the order even when amounts coincide.
func reserveBinancePaymentAmount(ctx context.Context, tx *dbent.Tx, order *dbent.PaymentOrder, cfg map[string]string) (*dbent.PaymentOrder, error) {
	receiverID := strings.TrimSpace(cfg["receiverId"])
	amount, err := decimal.NewFromString(psSnapshotStringValue(order.ProviderSnapshot["crypto_base_amount"]))
	if receiverID == "" || err != nil || !amount.IsPositive() || !amount.Equal(amount.Truncate(2)) || amount.GreaterThan(decimal.NewFromInt(1000000)) {
		return nil, fmt.Errorf("invalid binance UID amount or receiving account")
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return nil, err
	}
	reference := "S2" + hex.EncodeToString(random[:])
	if _, err = tx.ExecContext(ctx, `INSERT INTO binance_payment_allocations(receiver_id,reference,order_id) VALUES($1,$2,$3)`, receiverID, reference, order.ID); err != nil {
		return nil, fmt.Errorf("reserve binance UID reference: %w", err)
	}
	snapshot := make(map[string]any, len(order.ProviderSnapshot)+2)
	for k, v := range order.ProviderSnapshot {
		snapshot[k] = v
	}
	snapshot["crypto_amount"], snapshot["payment_reference"] = amount.StringFixed(2), reference
	return tx.PaymentOrder.UpdateOneID(order.ID).SetProviderSnapshot(snapshot).Save(ctx)
}
func validateBinanceReceipt(order *dbent.PaymentOrder, metadata map[string]string) error {
	d := PaymentOrderBinanceDetails(order)
	if d == nil || d.ExactAmount == "" || metadata["crypto_amount"] != d.ExactAmount || d.Reference == "" || metadata["payment_reference"] != d.Reference {
		return fmt.Errorf("binance UID crypto receipt amount does not match frozen order quote")
	}
	return nil
}
func normalizeBinanceSettlement(order *dbent.PaymentOrder, result *payment.QueryOrderResponse) error {
	if err := validateProviderSnapshotMetadata(order, payment.TypeBinancePay, result.Metadata); err != nil {
		return err
	}
	if err := validateBinanceReceipt(order, result.Metadata); err != nil {
		return err
	}
	amount, err := payment.AmountToMinorUnit(strconv.FormatFloat(result.Amount, 'f', -1, 64), "USDT")
	expected, expectedErr := payment.AmountToMinorUnit(result.Metadata["crypto_amount"], "USDT")
	if err != nil || expectedErr != nil || amount != expected {
		return fmt.Errorf("binance UID query amount mismatch")
	}
	result.Amount = order.PayAmount // The existing ledger settles the original fiat order amount.
	return nil
}

func (s *PaymentService) claimBinanceReceipt(ctx context.Context, order *dbent.PaymentOrder, tradeNo string) error {
	details := PaymentOrderBinanceDetails(order)
	if details == nil || details.ReceiverID == "" || tradeNo == "" {
		return fmt.Errorf("binance Pay receipt identity is missing")
	}
	_, err := s.entClient.ExecContext(ctx, `INSERT INTO binance_payment_receipts(receiver_id,transaction_id,order_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, details.ReceiverID, tradeNo, order.ID)
	if err != nil {
		return fmt.Errorf("claim Binance Pay receipt: %w", err)
	}
	rows, err := s.entClient.QueryContext(ctx, `SELECT order_id FROM binance_payment_receipts WHERE receiver_id=$1 AND transaction_id=$2`, details.ReceiverID, tradeNo)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return fmt.Errorf("binance Pay order already has a different receipt")
	}
	var owner int64
	if err = rows.Scan(&owner); err != nil {
		return err
	}
	if owner != order.ID {
		return fmt.Errorf("binance Pay receipt is already assigned to another order")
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
		if _, err = s.entClient.ExecContext(ctx, `UPDATE binance_payment_allocations SET last_checked_at=NOW() WHERE order_id=$1`, id); err != nil {
			return recovered, err
		}
		if s.reconcilePaid(ctx, order) == checkPaidResultAlreadyPaid {
			recovered++
		}
	}
	return recovered, nil
}

type BinanceCustomerPaymentDetails struct {
	Reference   string `json:"reference"`
	ReceiverID  string `json:"receiver_id"`
	ExactAmount string `json:"exact_amount"`
	ReceiveLink string `json:"receive_link,omitempty"`
}

func PaymentOrderBinanceCustomerDetails(order *dbent.PaymentOrder) *BinanceCustomerPaymentDetails {
	d := PaymentOrderBinanceDetails(order)
	if d == nil {
		return nil
	}
	result := &BinanceCustomerPaymentDetails{Reference: d.Reference, ReceiverID: d.ReceiverID, ExactAmount: d.ExactAmount}
	if order.QrCode != nil && provider.ValidBinanceReceiveLink(*order.QrCode) {
		result.ReceiveLink = *order.QrCode
	}
	return result
}
