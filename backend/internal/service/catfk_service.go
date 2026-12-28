package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
	"golang.org/x/sync/singleflight"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type CatfkService struct {
	settings          *SettingService
	redeem            *RedeemService
	proxyRepo         ProxyRepository
	client            *http.Client
	catalog           atomic.Pointer[catfkCatalog]
	refresh           singleflight.Group
	ldCatalog         atomic.Pointer[liandongCachedCatalog]
	ldRefresh         singleflight.Group
	ldClientFactory   liandongHTTPClientFactory
	ldPricingMu       sync.Mutex
	ldLastPricingSync time.Time
	ldLastPricingSig  string
}

func NewCatfkService(settings *SettingService, redeem *RedeemService) *CatfkService {
	return &CatfkService{settings: settings, redeem: redeem, client: newCatfkClient()}
}

func ProvideCatfkService(settings *SettingService, redeem *RedeemService, proxyRepo ProxyRepository) *CatfkService {
	svc := NewCatfkService(settings, redeem)
	svc.SetProxyRepository(proxyRepo)
	return svc
}

type catfkCatalog struct {
	shopURL string
	items   []CatfkProduct
	expires time.Time
}

func (s *CatfkService) cachedProducts(shopURL string) ([]CatfkProduct, bool) {
	entry := s.catalog.Load()
	if entry == nil || entry.shopURL != shopURL || !time.Now().Before(entry.expires) {
		return nil, false
	}
	return entry.items, true
}

type CatfkOrder struct {
	NativeQR string  `json:"native_qr,omitempty"`
	Status   string  `json:"status"`
	Amount   float64 `json:"amount"`
	quantity int
	goodsKey string
	visitor  string
}

func (service *CatfkService) Products(ctx context.Context) ([]CatfkProduct, error) {
	shop, err := service.shop(ctx)
	if err != nil {
		return nil, err
	}
	if items, ok := service.cachedProducts(shop.url); ok {
		return items, nil
	}
	result := service.refresh.DoChan(shop.url, func() (any, error) {
		if items, ok := service.cachedProducts(shop.url); ok {
			return items, nil
		}
		// A visitor navigating away must not cancel the shared catalog refresh.
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		items, err := shop.products(loadCtx)
		if err == nil {
			service.catalog.Store(&catfkCatalog{shopURL: shop.url, items: items, expires: time.Now().Add(time.Minute)})
		}
		return items, err
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		items, ok := r.Val.([]CatfkProduct)
		if !ok {
			return nil, errCatfkUpstream
		}
		return items, nil
	}
}

var (
	errCatfkCoupon       = infraerrors.BadRequest("CATFK_INVALID_COUPON", "Coupon unavailable for this purchase")
	errCatfkPriceChanged = infraerrors.Conflict("CATFK_PRICE_CHANGED", "Price changed, apply the coupon again")
)

type CatfkPurchase struct {
	Key           string      `json:"goods_key" binding:"required,max=128"`
	Quantity      int         `json:"quantity" binding:"required,min=1"`
	Coupon        string      `json:"coupon_code" binding:"max=128"`
	ExpectedTotal json.Number `json:"expected_total"`
}

func (shop *catfkShop) purchaseParams(ctx context.Context, input CatfkPurchase) (map[string]any, error) {
	items, err := shop.products(ctx)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.Key != input.Key || input.Quantity < item.Minimum || input.Quantity > item.Stock {
			continue
		}
		if input.Coupon != "" && !item.CouponEnabled {
			return nil, errCatfkCoupon
		}
		channel, err := shop.alipay(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"goods_key": input.Key, "quantity": input.Quantity, "coupon_code": input.Coupon, "channel_id": channel}, nil
	}
	return nil, infraerrors.BadRequest("CATFK_INVALID_PRODUCT", "Product or quantity unavailable")
}

func (service *CatfkService) Quote(ctx context.Context, input CatfkPurchase) (*CatfkQuote, error) {
	if input.Coupon == "" {
		return nil, errCatfkCoupon
	}
	shop, err := service.shop(ctx)
	if err != nil {
		return nil, err
	}
	params, err := shop.purchaseParams(ctx, input)
	if err != nil {
		return nil, err
	}
	return shop.quote(ctx, params)
}

func (service *CatfkService) Create(ctx context.Context, userID int64, input CatfkPurchase) (*CatfkPayment, error) {
	shop, err := service.shop(ctx)
	if err != nil {
		return nil, err
	}
	params, err := shop.purchaseParams(ctx, input)
	if err != nil {
		return nil, err
	}
	user, err := service.redeem.userRepo.GetByID(ctx, userID)
	if err != nil || user == nil || strings.TrimSpace(user.Email) == "" {
		return nil, infraerrors.BadRequest("CATFK_EMAIL_REQUIRED", "Account email required")
	}
	if input.Coupon != "" {
		quote, err := shop.quote(ctx, params)
		if err != nil {
			return nil, err
		}
		if !catfkCheckoutAmount.MatchString(input.ExpectedTotal.String()) || normalizeCatfkAmount(input.ExpectedTotal.String()) != normalizeCatfkAmount(quote.Total.String()) {
			return nil, errCatfkPriceChanged
		}
	} else if input.ExpectedTotal != "" {
		return nil, errCatfkCoupon
	}
	params["contact"], params["query_password"] = user.Email, ""
	params["select_cards_ids"], params["extend"] = []int{}, map[string]any{}
	var payment CatfkPayment
	if err := shop.post(ctx, "Pay/order", params, &payment); err != nil {
		return nil, err
	}
	if err := payment.validate(); err != nil {
		return nil, err
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	result, err := service.redeem.entClient.ExecContext(saveCtx, `INSERT INTO catfk_orders (trade_no,user_id,shop_url,goods_key,quantity,visitor_id)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (trade_no) DO NOTHING`, payment.TradeNo, userID, shop.url, input.Key, input.Quantity, shop.visitor)
	if err != nil {
		return nil, errCatfkUpstream
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return nil, errCatfkUpstream
	}
	if inserted == 0 {
		existing, err := service.load(saveCtx, userID, shop.url, payment.TradeNo)
		if err != nil || existing.Status != "pending" || existing.goodsKey != input.Key || existing.quantity != input.Quantity {
			return nil, errCatfkUpstream
		}
	}
	// Keep the order for reconciliation, but never present a changed payment amount.
	if input.Coupon != "" && normalizeCatfkAmount(payment.Total.String()) != normalizeCatfkAmount(input.ExpectedTotal.String()) {
		return nil, errCatfkPriceChanged
	}
	if _, err := service.redeem.entClient.ExecContext(saveCtx, `UPDATE catfk_orders SET receipt_paid_amount=COALESCE($1,receipt_paid_amount) WHERE trade_no=$2 AND user_id=$3 AND status='pending'`, catfkReceiptAmount(payment.Total), payment.TradeNo, userID); err != nil {
		return nil, errCatfkUpstream
	}
	return &payment, nil
}

// Checkout recovers payment details for the existing, owned order. Never create
// another upstream order or accept an arbitrary client-supplied cashier URL.
func (service *CatfkService) Checkout(ctx context.Context, userID int64, trade string) (*CatfkPayment, error) {
	if !catfkTradePattern.MatchString(trade) {
		return nil, infraerrors.BadRequest("CATFK_INVALID_TRADE", "Invalid order number")
	}
	shop, err := service.shop(ctx)
	if err != nil {
		return nil, err
	}
	order, err := service.load(ctx, userID, shop.url, trade)
	if order != nil && strings.HasPrefix(order.visitor, "ld:") {
		return nil, infraerrors.NotFound("CATFK_ORDER_NOT_FOUND", "Order not found")
	}
	if err != nil {
		return nil, err
	}
	if order.Status != "pending" {
		return nil, infraerrors.Conflict("CATFK_NOT_PENDING", "Order is no longer pending")
	}
	payment := &CatfkPayment{TradeNo: trade, PayURL: "https://catfk.com/payApi/AlipayPc/pay.html?trade_no=" + trade}
	payment.QRCode = service.alipayCheckoutQR(ctx, payment)
	if payment.Total == "" {
		return nil, errCatfkUpstream
	}
	return payment, nil
}

func (service *CatfkService) load(ctx context.Context, userID int64, shopURL, trade string) (*CatfkOrder, error) {
	rows, err := service.redeem.entClient.QueryContext(ctx, `SELECT status, amount, quantity, goods_key, visitor_id FROM catfk_orders WHERE trade_no=$1 AND user_id=$2 AND shop_url=$3`, trade, userID, shopURL)
	if err != nil {
		return nil, errCatfkUpstream
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if rows.Err() != nil {
			return nil, errCatfkUpstream
		}
		return nil, infraerrors.NotFound("CATFK_ORDER_NOT_FOUND", "Order not found")
	}
	var order CatfkOrder
	if err := rows.Scan(&order.Status, &order.Amount, &order.quantity, &order.goodsKey, &order.visitor); err != nil {
		return nil, errCatfkUpstream
	}
	return &order, nil
}

func (service *CatfkService) Check(ctx context.Context, userID int64, trade string, redeem bool) (*CatfkOrder, error) {
	if !catfkTradePattern.MatchString(trade) {
		return nil, infraerrors.BadRequest("CATFK_INVALID_TRADE", "Invalid order number")
	}
	shop, err := service.shop(ctx)
	if err != nil {
		return nil, err
	}
	order, err := service.load(ctx, userID, shop.url, trade)
	if order != nil && strings.HasPrefix(order.visitor, "ld:") {
		return nil, infraerrors.NotFound("CATFK_ORDER_NOT_FOUND", "Order not found")
	}
	if err != nil || order.Status == "redeemed" {
		return order, err
	}
	shop.visitor = order.visitor
	if order.Status == "pending" {
		var paid bool
		if err := shop.post(ctx, "Pay/query", map[string]string{"trade_no": trade}, &paid); err != nil {
			return nil, err
		}
		if !paid {
			return order, nil
		}
		_, err = service.redeem.entClient.ExecContext(ctx, `UPDATE catfk_orders SET status='paid' WHERE trade_no=$1 AND user_id=$2 AND shop_url=$3 AND status='pending'`, trade, userID, shop.url)
		if err != nil {
			return nil, errCatfkUpstream
		}
		order.Status = "paid"
	}
	if !redeem {
		return order, nil
	}
	var delivery struct {
		Status int    `json:"status"`
		Trade  string `json:"trade_no"`
		Goods  struct {
			Key string `json:"goods_key"`
		} `json:"goods"`
		Response struct {
			Cards []string `json:"cards"`
		} `json:"response"`
	}
	if err := shop.post(ctx, "Order/info", map[string]any{"trade_no": trade, "dump": 1}, &delivery); err != nil {
		return nil, err
	}
	if delivery.Status != 1 || len(delivery.Response.Cards) != order.quantity || delivery.Trade != trade || delivery.Goods.Key != order.goodsKey {
		return nil, errCatfkUpstream
	}
	if err := service.credit(ctx, userID, shop.url, trade, delivery.Response.Cards); err != nil {
		return nil, err
	}
	return service.load(ctx, userID, shop.url, trade)
}

func (service *CatfkService) reconcile(ctx context.Context) error {
	shopURL := service.shopURL(ctx)
	if shopURL == "" {
		return nil
	}
	client := service.redeem.entClient
	now := time.Now().UTC()
	rows, err := client.QueryContext(ctx, `SELECT trade_no, user_id FROM catfk_orders
		WHERE shop_url=$1 AND visitor_id NOT LIKE 'ld:%' AND status IN ('pending', 'paid')
		AND (created_at >= $2 OR (status='paid' AND created_at >= $3))
		ORDER BY last_checked_at ASC NULLS FIRST, created_at ASC LIMIT 20`, shopURL, now.Add(-time.Hour), now.Add(-24*time.Hour))
	if err != nil {
		return err
	}
	type candidate struct {
		trade  string
		userID int64
	}
	var orders []candidate
	for rows.Next() {
		var order candidate
		if err := rows.Scan(&order.trade, &order.userID); err != nil {
			_ = rows.Close()
			return err
		}
		orders = append(orders, order)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var lastErr error
	for _, order := range orders {
		if _, err := client.ExecContext(ctx, `UPDATE catfk_orders SET last_checked_at=CURRENT_TIMESTAMP WHERE trade_no=$1`, order.trade); err != nil {
			return err
		}
		if _, err := service.Check(ctx, order.userID, order.trade, true); err != nil {
			lastErr = err
		}
	}
	return lastErr
}

func (service *CatfkService) credit(ctx context.Context, userID int64, shopURL, trade string, cards []string) error {
	tx, err := service.redeem.entClient.Tx(ctx)
	if err != nil {
		return errCatfkUpstream
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	claimed, err := tx.Client().ExecContext(txCtx, `UPDATE catfk_orders SET status='redeemed', redeemed_at=CURRENT_TIMESTAMP WHERE trade_no=$1 AND user_id=$2 AND shop_url=$3 AND status='paid'`, trade, userID, shopURL)
	if err != nil {
		return errCatfkUpstream
	}
	count, err := claimed.RowsAffected()
	if err != nil {
		return errCatfkUpstream
	}
	if count == 0 {
		return nil
	}
	codes := make([]*RedeemCode, 0, len(cards))
	codeIDs := make([]int64, 0, len(cards))
	var amount float64
	for _, card := range cards {
		code, err := service.redeem.redeemRepo.GetByCode(txCtx, strings.TrimSpace(card))
		if err != nil || code == nil || code.Type != RedeemTypeBalance || code.Value <= 0 || slices.Contains(codeIDs, code.ID) {
			return errCatfkUpstream
		}
		if code.CanUse() {
			if err := service.redeem.applyRedeemTx(txCtx, userID, code); err != nil {
				return errCatfkUpstream
			}
			codes = append(codes, code)
		} else if !catfkRedeemedByBuyer(txCtx, tx.Client(), userID, trade, code) {
			return errCatfkUpstream
		}
		amount += code.Value
		codeIDs = append(codeIDs, code.ID)
	}
	if _, err := tx.Client().ExecContext(txCtx, `UPDATE catfk_orders SET amount=$1,receipt_redeem_ids=$3 WHERE trade_no=$2`, amount, trade, pq.Array(codeIDs)); err != nil {
		return errCatfkUpstream
	}
	if err := tx.Commit(); err != nil {
		return errCatfkUpstream
	}
	for _, code := range codes {
		service.redeem.afterRedeem(ctx, userID, code)
	}
	return nil
}

// catfkRedeemedByBuyer reports whether the buyer already redeemed this delivered
// card by hand, so the order can be closed without crediting it again. A card
// used before the order existed, or already linked to another order, was never
// delivered for this payment and must stay open for review.
func catfkRedeemedByBuyer(ctx context.Context, client *dbent.Client, userID int64, trade string, code *RedeemCode) bool {
	if !code.IsUsed() || code.UsedBy == nil || *code.UsedBy != userID || code.UsedAt == nil {
		return false
	}
	rows, err := client.QueryContext(ctx, `SELECT 1 FROM catfk_orders WHERE trade_no=$1 AND created_at <= $2
		AND NOT EXISTS (SELECT 1 FROM catfk_orders other WHERE other.trade_no <> $1
			AND REPLACE(REPLACE(CAST(other.receipt_redeem_ids AS TEXT), '{', ','), '}', ',') LIKE $3)`,
		trade, code.UsedAt.UTC(), fmt.Sprintf("%%,%d,%%", code.ID))
	if err != nil {
		return false
	}
	defer func() { _ = rows.Close() }()
	return rows.Next()
}

// A missing or malformed quote is unknown, never a fabricated zero payment.
func catfkReceiptAmount(total json.Number) any {
	if !catfkCheckoutAmount.MatchString(total.String()) {
		return nil
	}
	return total.String()
}
