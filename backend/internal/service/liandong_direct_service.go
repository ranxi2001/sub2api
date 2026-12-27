package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/internal/coupon"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/lib/pq"
)

const (
	liandongCatalogTTL          = 30 * time.Second
	liandongPricingSyncCooldown = 30 * time.Second
	liandongOrderTimeoutSec     = 30 * 60
)

type liandongCachedCatalog struct {
	configSig string
	snapshot  *liandongCatalogSnapshot
	name      string
	expiresAt time.Time
}

func ldRandomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// SetProxyRepository attaches a ProxyRepository for resolving admin-selected pool proxies.
func (s *CatfkService) SetProxyRepository(repo ProxyRepository) {
	if s != nil {
		s.proxyRepo = repo
	}
}

// InvalidateLiandongCache drops cached catalog state so updated settings take effect immediately.
func (s *CatfkService) InvalidateLiandongCache() {
	if s != nil {
		s.ldCatalog.Store(nil)
	}
}

func (s *CatfkService) liandongPaymentConfig(ctx context.Context, feeRate float64) *PaymentConfig {
	mult := 1.0
	mode := RechargeBonusModeBonus
	var tiers []RechargeBonusTier
	if s != nil && s.settings != nil && s.settings.settingRepo != nil {
		if vals, err := s.settings.settingRepo.GetMultiple(ctx, []string{
			SettingBalanceRechargeMult,
			SettingRechargeBonusMode,
			SettingRechargeBonusTiers,
		}); err == nil {
			if parsed, e := strconv.ParseFloat(strings.TrimSpace(vals[SettingBalanceRechargeMult]), 64); e == nil {
				mult = normalizeBalanceRechargeMultiplier(parsed)
			}
			if m, ok := NormalizeRechargeBonusMode(vals[SettingRechargeBonusMode]); ok {
				mode = m
			}
			tiers = parseRechargeBonusTiers(vals[SettingRechargeBonusTiers])
		}
	}
	return &PaymentConfig{
		Enabled:                   true,
		BalanceRechargeMultiplier: mult,
		RechargeFeeRate:           feeRate,
		RechargeBonusMode:         mode,
		RechargeBonusTiers:        tiers,
	}
}

func (s *CatfkService) liandongTargetPrices(ctx context.Context, cfg LiandongDirectConfig) map[string]int {
	out := make(map[string]int, len(cfg.GoodsMap))
	pcfg := s.liandongPaymentConfig(ctx, 0)
	for _, m := range cfg.GoodsMap {
		basePay := float64(m.Face) / pcfg.BalanceRechargeMultiplier
		pay := basePay
		if pcfg.RechargeBonusMode == RechargeBonusModeDiscount {
			pay = quoteRechargeBonus(pcfg, basePay, "CNY").PayBase
		}
		fen := int(math.Round(pay * 100))
		if ldValidFen(m.Face, fen) {
			out[m.GoodsKey] = fen
		} else {
			out[m.GoodsKey] = m.Face * 100
		}
	}
	return out
}

func (s *CatfkService) maybeSyncLiandongPricing(ctx context.Context, client *liandongClient, cfg LiandongDirectConfig, snap *liandongCatalogSnapshot) bool {
	if !cfg.SyncPricing || len(cfg.GoodsMap) == 0 {
		return false
	}
	targets := s.liandongTargetPrices(ctx, cfg)
	if len(targets) == 0 {
		return false
	}
	alreadySynced := snap != nil && snap.FeeRate == 0 && len(snap.Prices) > 0
	if alreadySynced {
		for _, m := range cfg.GoodsMap {
			if cur, ok := snap.Prices[m.Face]; !ok || cur != targets[m.GoodsKey] {
				alreadySynced = false
				break
			}
		}
	}
	if alreadySynced {
		return false
	}
	sigBytes, _ := json.Marshal(targets)
	sig := liandongConfigSignature(cfg, "") + "|" + string(sigBytes)

	s.ldPricingMu.Lock()
	if s.ldLastPricingSig == sig && time.Since(s.ldLastPricingSync) < liandongPricingSyncCooldown {
		s.ldPricingMu.Unlock()
		return false
	}
	s.ldLastPricingSig = sig
	s.ldLastPricingSync = time.Now()
	s.ldPricingMu.Unlock()

	updated, err := client.syncMerchantPricing(ctx, targets)
	return err == nil && updated > 0
}

func (s *CatfkService) liandongPaymentEnabled(ctx context.Context) error {
	if s == nil || s.settings == nil || s.settings.settingRepo == nil {
		return errLDOffline
	}
	vals, err := s.settings.settingRepo.GetMultiple(ctx, []string{
		SettingPaymentEnabled,
		SettingBalancePayDisabled,
	})
	if err != nil || vals[SettingPaymentEnabled] != "true" || vals[SettingBalancePayDisabled] == "true" {
		return infraerrors.Forbidden("PAYMENT_DISABLED", "Recharge disabled")
	}
	return nil
}

func liandongConfigSignature(cfg LiandongDirectConfig, resolvedProxy string) string {
	raw, _ := json.Marshal(struct {
		Config LiandongDirectConfig
		Proxy  string
	}{cfg, resolvedProxy})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (s *CatfkService) loadCachedLiandongCatalog(ctx context.Context, requireEnabled bool) (*liandongCatalogSnapshot, LiandongDirectConfig, error) {
	cfg, err := s.loadLiandongConfig(ctx, nil)
	if err != nil {
		return nil, cfg, err
	}
	if requireEnabled {
		if !cfg.Enabled {
			return nil, cfg, infraerrors.NotFound("LIANDONG_DISABLED", "Channel unavailable")
		}
		if err := s.liandongPaymentEnabled(ctx); err != nil {
			return nil, cfg, err
		}
	}
	if cfg.ShopURL == "" {
		return nil, cfg, errLDOffline
	}
	if cfg.MerchantToken == "" {
		return nil, cfg, errLDAuthExpired
	}
	client, proxyInfo, err := s.newLiandongClient(ctx, cfg)
	if err != nil {
		return nil, cfg, err
	}
	sig := liandongConfigSignature(cfg, proxyInfo.URL)
	if cached := s.ldCatalog.Load(); cached != nil && cached.configSig == sig && time.Now().Before(cached.expiresAt) {
		return cached.snapshot, cfg, nil
	}

	resCh := s.ldRefresh.DoChan(sig, func() (any, error) {
		if cached := s.ldCatalog.Load(); cached != nil && cached.configSig == sig && time.Now().Before(cached.expiresAt) {
			return cached.snapshot, nil
		}
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if _, err := client.merchantUserInfo(loadCtx); err != nil {
			return nil, err
		}
		snap, err := client.fetchCatalog(loadCtx)
		if err != nil {
			return nil, err
		}
		if s.maybeSyncLiandongPricing(loadCtx, client, cfg, snap) {
			if refreshed, e := client.fetchCatalog(loadCtx); e == nil {
				snap = refreshed
			}
		}
		s.ldCatalog.Store(&liandongCachedCatalog{
			configSig: sig,
			snapshot:  snap,
			name:      cfg.DisplayName,
			expiresAt: time.Now().Add(liandongCatalogTTL),
		})
		return snap, nil
	})

	select {
	case <-ctx.Done():
		return nil, cfg, ctx.Err()
	case r := <-resCh:
		if r.Err != nil {
			return nil, cfg, r.Err
		}
		snap, ok := r.Val.(*liandongCatalogSnapshot)
		if !ok || snap == nil {
			return nil, cfg, errLDOffline
		}
		return snap, cfg, nil
	}
}

// LiandongReadiness reports the current availability status for the user payment page.
func (s *CatfkService) LiandongReadiness(ctx context.Context) string {
	cfg, err := s.loadLiandongConfig(ctx, nil)
	if err != nil {
		return "offline"
	}
	if !cfg.Enabled {
		return "disabled"
	}
	if err := s.liandongPaymentEnabled(ctx); err != nil {
		return "disabled"
	}
	if cfg.ShopURL == "" || cfg.MerchantToken == "" || len(cfg.GoodsMap) == 0 {
		return "unconfigured"
	}
	snap, _, err := s.loadCachedLiandongCatalog(ctx, true)
	if err != nil {
		status, _ := classifyLiandongError(err)
		return status
	}
	if len(snap.Faces) == 0 {
		return "offline"
	}
	return "ready"
}

// LiandongCatalog returns the active Liandong WeChat catalog for the recharge view.
func (s *CatfkService) LiandongCatalog(ctx context.Context) (*LiandongCatalog, error) {
	snap, cfg, err := s.loadCachedLiandongCatalog(ctx, true)
	if err != nil {
		return nil, err
	}
	prices := make(map[int]int, len(snap.Prices))
	for k, v := range snap.Prices {
		prices[k] = v
	}
	return &LiandongCatalog{
		Channel: liandongNativeChannelCode,
		Name:    cfg.DisplayName,
		Faces:   append([]int{}, snap.Faces...),
		Prices:  prices,
		Fee:     snap.FeeRate,
	}, nil
}

// LiandongProbe executes a live read-only diagnostic check against the storefront and merchant backend
// via the configured (or overridden) proxy.
func (s *CatfkService) LiandongProbe(ctx context.Context, override *LiandongProbeOverride) *LiandongProbeResult {
	res := &LiandongProbeResult{
		Status:    "unconfigured",
		Faces:     []int{},
		Prices:    map[int]int{},
		CheckedAt: time.Now(),
	}
	cfg, err := s.loadLiandongConfig(ctx, override)
	if err != nil {
		res.Status = "invalid_config"
		res.Message = err.Error()
		return res
	}
	proxyInfo, proxyErr := s.resolveLiandongProxy(ctx, cfg)
	res.ProxyMode = proxyInfo.Mode
	res.ProxySummary = proxyInfo.Summary
	if proxyErr != nil {
		res.Status = "proxy_error"
		res.Message = proxyErr.Error()
		return res
	}
	if cfg.ShopURL == "" {
		res.Status = "unconfigured"
		res.Message = "请先填写链动小铺店铺地址"
		return res
	}
	client, _, err := s.newLiandongClient(ctx, cfg)
	if err != nil {
		res.Status = "proxy_error"
		res.Message = err.Error()
		return res
	}

	// Step 1: Check storefront reachability, WeixinNative channel, and discover card products.
	snap, shopErr := client.fetchCatalog(ctx)
	if shopErr != nil {
		st, msg := classifyLiandongError(shopErr)
		res.Status = st
		res.Message = "店铺接口检测失败：" + msg
		return res
	}
	res.ChannelID = snap.ChannelID
	res.ChannelRate = snap.ChannelRate
	res.FeeRate = snap.FeeRate
	res.Faces = append([]int{}, snap.Faces...)
	res.Prices = snap.Prices
	res.ShopProducts = snap.ShopProducts

	// Step 2: Check merchant backend auth (Merchant-Token).
	if cfg.MerchantToken == "" {
		res.Status = "auth_expired"
		res.Message = "店铺可访问，但尚未配置商户后台 Merchant-Token"
		return res
	}
	profile, mErr := client.merchantUserInfo(ctx)
	if mErr != nil {
		st, msg := classifyLiandongError(mErr)
		res.Status = st
		res.Message = "商户后台登录态检测失败：" + msg
		return res
	}
	if err := client.probeMerchantOrderList(ctx); err != nil {
		st, msg := classifyLiandongError(err)
		res.Status = st
		res.Message = "商户订单列表接口检测失败：" + msg
		return res
	}
	res.MerchantReady = true
	res.MerchantUser = profile.Username
	res.DefaultFeePayer = profile.DefaultFeePayer

	if len(cfg.GoodsMap) == 0 {
		res.Status = "no_mapping"
		res.Message = fmt.Sprintf("连接与商户登录正常，共发现 %d 个卡密商品，请先配置商品面额映射", len(snap.ShopProducts))
		return res
	}
	if len(snap.Faces) == 0 {
		res.Status = "no_stock"
		res.Message = "连接与商户登录正常，但当前已映射商品暂无可用库存或价格超出校验范围"
		return res
	}

	res.OK = true
	res.Status = "ready"
	res.Message = fmt.Sprintf("连接正常，商户已登录，当前可用 %d 个充值面额", len(snap.Faces))
	return res
}

// LiandongSyncPricingNow manually triggers merchant fee_payer & price synchronization from Admin Settings.
func (s *CatfkService) LiandongSyncPricingNow(ctx context.Context, override *LiandongProbeOverride) (int, error) {
	cfg, err := s.loadLiandongConfig(ctx, override)
	if err != nil {
		return 0, err
	}
	if cfg.ShopURL == "" {
		return 0, infraerrors.BadRequest("LIANDONG_SHOP_REQUIRED", "Liandong shop URL is required")
	}
	if len(cfg.GoodsMap) == 0 {
		return 0, infraerrors.BadRequest("LIANDONG_MAPPING_REQUIRED", "At least one goods mapping is required")
	}
	client, _, err := s.newLiandongClient(ctx, cfg)
	if err != nil {
		return 0, err
	}
	targets := s.liandongTargetPrices(ctx, cfg)
	updated, err := client.syncMerchantPricing(ctx, targets)
	if err != nil {
		return updated, err
	}
	s.InvalidateLiandongCache()
	return updated, nil
}

type ldOrderQuote struct {
	origFen       int
	discountFen   int
	payFen        int
	creditedCents int
	bonusCents    int
	couponBonus   float64
	inputAmount   float64
}

func (s *CatfkService) quoteLiandongOrder(ctx context.Context, uid int64, face, origFen, feeRate int, couponID int64) (ldOrderQuote, error) {
	var q ldOrderQuote
	q.origFen = origFen
	cfg := s.liandongPaymentConfig(ctx, float64(feeRate))
	q.inputAmount = float64(face) / cfg.BalanceRechargeMultiplier
	bq := quoteRechargeBonus(cfg, q.inputAmount, "CNY")
	_, expectedShopPay, err := calculateCreateOrderPayAmountForOrderType(bq.PayBase, float64(feeRate), "CNY", payment.OrderTypeBalance, 0)
	if err != nil {
		return q, errLDInvalid
	}
	expectedOrigFen := int(math.Round(expectedShopPay * 100))
	if origFen != expectedOrigFen {
		if couponID > 0 {
			return q, infraerrors.Conflict("COUPON_QUOTE_CHANGED", "商品金额正在同步，请稍后重试")
		}
		q.payFen = origFen
		q.creditedCents = face * 100
		if origFen < face*100 {
			q.bonusCents = face*100 - origFen
		}
		return q, nil
	}
	if couponID <= 0 {
		q.payFen = origFen
		q.creditedCents = int(math.Round(bq.Credited * 100))
		q.bonusCents = int(math.Round(bq.Bonus * 100))
		return q, nil
	}
	if feeRate != 0 {
		return q, coupon.ErrInvalid
	}
	c, err := coupon.ReadOwned(ctx, s.redeem.entClient, couponID, uid, false)
	if err != nil {
		return q, err
	}
	cq, err := couponRechargeQuote(c, cfg, q.inputAmount, "CNY")
	if err != nil {
		return q, err
	}
	targetPayFen := int(math.Round(cq.PayAmount * 100))
	q.discountFen = origFen - targetPayFen
	q.payFen = targetPayFen
	if q.discountFen < 0 || !ldValidPayFen(face, q.payFen) {
		return q, coupon.ErrInvalid
	}
	q.creditedCents = int(math.Round(cq.Credited * 100))
	q.bonusCents = int(math.Round(cq.BonusAmount * 100))
	q.couponBonus = cq.CouponBonus
	return q, nil
}

func cancelLiandongPaymentOrderTx(ctx context.Context, client *dbent.Client, paymentOrderID int64) error {
	if paymentOrderID <= 0 {
		return nil
	}
	order, err := client.PaymentOrder.Get(ctx, paymentOrderID)
	if err != nil {
		return err
	}
	if orderHasCoupon(order) {
		if err := releaseOrderCoupon(ctx, client, paymentOrderID); err != nil {
			return err
		}
	}
	_, err = client.PaymentOrder.Update().
		Where(paymentorder.IDEQ(paymentOrderID), paymentorder.StatusEQ(OrderStatusPending)).
		ClearQrCode().SetStatus(OrderStatusCancelled).
		Save(ctx)
	return err
}

// LiandongOrderWithCoupon synchronously creates a Liandong WeChat native order from the server via the configured proxy.
func (s *CatfkService) LiandongOrderWithCoupon(ctx context.Context, uid int64, face int, couponID int64, expected json.Number, srcHost string) (*CatfkPayment, error) {
	if uid <= 0 || face <= 0 || couponID < 0 || !catfkCheckoutAmount.MatchString(expected.String()) {
		return nil, errLDInvalid
	}
	snap, cfg, err := s.loadCachedLiandongCatalog(ctx, true)
	if err != nil {
		return nil, err
	}
	goods := cfg.goodsKeyForFace(face)
	if goods == "" {
		return nil, errLDInvalid
	}
	expectedFen, e := parseCentsStrict(expected.String())
	if e != nil || expectedFen <= 0 {
		return nil, errLDInvalid
	}
	if s.redeem == nil || s.redeem.entClient == nil {
		return nil, errLDOffline
	}
	db := s.redeem.entClient
	rows, err := db.QueryContext(ctx,
		`SELECT id,shop_url,goods_key,face,cancel_req,phase,COALESCE(trade_no,''),COALESCE(native_qr,''),COALESCE(pay_fen,0),COALESCE(coupon_id,0)
		 FROM liandong_tasks
		 WHERE user_id=$1 AND channel='WeixinNative' AND phase NOT IN ('redeemed','closed')`, uid)
	if err != nil {
		return nil, errLDOffline
	}
	var exID, exShop, exGoods, exPhase, exTrade, exQR string
	var exPayFen, exFace int
	var cancelling bool
	var exCouponID int64
	hasActive := rows.Next()
	if hasActive {
		err = rows.Scan(&exID, &exShop, &exGoods, &exFace, &cancelling, &exPhase, &exTrade, &exQR, &exPayFen, &exCouponID)
	}
	if closeErr := rows.Close(); err != nil || rows.Err() != nil || closeErr != nil {
		return nil, errLDOffline
	}

	if hasActive {
		if cancelling || exFace != face || exShop != cfg.ShopURL || exGoods != goods || exPayFen != expectedFen || exCouponID != couponID {
			return nil, infraerrors.Conflict("LIANDONG_ACTIVE_ORDER", "您有一笔待处理的微信订单，请先完成支付或点击取消未付款订单")
		}
		if exPhase == "paid" {
			return nil, errLDWaiting
		}
		if exPhase == "pending" && catfkTradePattern.MatchString(exTrade) && liandongQRPattern.MatchString(exQR) {
			return &CatfkPayment{TradeNo: exTrade, Total: liandongFormatFen(exPayFen), QRCode: exQR}, nil
		}
		// Existing "creating" task: recover via merchant order list by contact rather than creating a duplicate order.
		if err := s.advanceLiandongTaskByID(ctx, exID); err != nil {
			return nil, errLDWaiting
		}
		rows2, e := db.QueryContext(ctx, `SELECT phase,COALESCE(trade_no,''),COALESCE(native_qr,'') FROM liandong_tasks WHERE id=$1`, exID)
		if e == nil {
			var p2, t2, qr2 string
			ok2 := rows2.Next() && rows2.Scan(&p2, &t2, &qr2) == nil
			_ = rows2.Close()
			if ok2 && p2 == "pending" && catfkTradePattern.MatchString(t2) && liandongQRPattern.MatchString(qr2) {
				return &CatfkPayment{TradeNo: t2, Total: liandongFormatFen(exPayFen), QRCode: qr2}, nil
			}
		}
		return nil, errLDWaiting
	}

	idx := sort.SearchInts(snap.Faces, face)
	if idx >= len(snap.Faces) || snap.Faces[idx] != face {
		return nil, errLDOffline
	}
	origFen := snap.Prices[face]
	if !ldValidFen(face, origFen) {
		return nil, errLDInvalid
	}
	q, err := s.quoteLiandongOrder(ctx, uid, face, origFen, snap.FeeRate, couponID)
	if err != nil {
		return nil, err
	}
	if expectedFen != q.payFen {
		return nil, errLDInvalid
	}

	client, _, err := s.newLiandongClient(ctx, cfg)
	if err != nil {
		return nil, err
	}

	taskID := ldRandomHex(16)
	contact := "LD" + ldRandomHex(8)
	visitor := ldRandomHex(12)

	// Mint one-time merchant coupon before creating the storefront order if a site coupon discount applies.
	couponCode := ""
	if q.discountFen > 0 {
		if snap.FeeRate != 0 {
			return nil, coupon.ErrInvalid
		}
		minted, err := client.mintMerchantCoupon(ctx, taskID[:12], q.origFen, q.discountFen)
		if err != nil {
			return nil, err
		}
		couponCode = minted
	}

	// Verify live storefront price with coupon before persisting intent.
	liveQuote, err := client.getGoodsPrice(ctx, goods, snap.ChannelID, couponCode, visitor)
	if err != nil {
		return nil, err
	}
	if q.discountFen > 0 {
		if !liveQuote.CouponAvailable || liveQuote.CouponPriceFen != q.discountFen || liveQuote.OrigFen != q.origFen || liveQuote.TotalFen != q.payFen {
			s.InvalidateLiandongCache()
			return nil, errLDInvalid
		}
	} else {
		if liveQuote.TotalFen != q.payFen || !ldValidFen(face, liveQuote.OrigFen) {
			s.InvalidateLiandongCache()
			return nil, errLDInvalid
		}
		if liveQuote.FeePayer != nil && *liveQuote.FeePayer == 0 && liveQuote.TotalFen != liveQuote.OrigFen {
			return nil, errLDInvalid
		}
	}

	// Persist durable intent (payment_orders + coupon reservation + liandong_tasks in 'creating')
	// BEFORE issuing the non-idempotent Pay/order call.
	now := time.Now().Unix()
	tx, err := db.Tx(ctx)
	if err != nil {
		return nil, errLDOffline
	}
	txCtx := dbent.NewTxContext(ctx, tx)
	email, uname := "", ""
	if u, uErr := tx.User.Get(txCtx, uid); uErr == nil && u != nil {
		email, uname = u.Email, u.Username
	}
	snapMeta := map[string]any{"currency": "CNY", "provider_key": "liandong"}
	if couponID > 0 {
		snapMeta["recharge_coupon_id"] = couponID
	}
	po, err := tx.PaymentOrder.Create().
		SetUserID(uid).
		SetUserEmail(email).
		SetUserName(uname).
		SetAmount(float64(q.creditedCents) / 100.0).
		SetPayAmount(float64(q.payFen) / 100.0).
		SetFeeRate(float64(snap.FeeRate)).
		SetBonusAmount(float64(q.bonusCents) / 100.0).
		SetRechargeCode("").
		SetOutTradeNo("ld_" + taskID).
		SetPaymentType("liandong_wechat").
		SetPaymentTradeNo("").
		SetOrderType(payment.OrderTypeBalance).
		SetProviderKey("liandong").
		SetProviderSnapshot(snapMeta).
		SetStatus(OrderStatusPending).
		SetExpiresAt(time.Now().Add(time.Duration(liandongOrderTimeoutSec) * time.Second)).
		SetClientIP("").
		SetSrcHost(strings.TrimSpace(srcHost)).
		Save(txCtx)
	if err != nil {
		_ = tx.Rollback()
		return nil, errLDOffline
	}
	if couponID > 0 {
		nowTime := time.Now()
		claimRes, cErr := tx.Client().ExecContext(txCtx,
			`UPDATE user_recharge_coupons SET status='reserved',order_id=$1
			 WHERE id=$2 AND user_id=$3 AND status='available' AND expires_at>$4`,
			po.ID, couponID, uid, nowTime)
		if cErr != nil {
			_ = tx.Rollback()
			return nil, errLDOffline
		}
		if n, _ := claimRes.RowsAffected(); n != 1 {
			_ = tx.Rollback()
			return nil, coupon.ErrUnavailable
		}
		if _, cErr = tx.Client().ExecContext(txCtx,
			`INSERT INTO recharge_coupon_orders(order_id,coupon_id,user_id,original_amount,discount_amount,bonus_amount,currency,status)
			 VALUES($1,$2,$3,$4,$5,$6,'CNY','reserved')`,
			po.ID, couponID, uid, q.inputAmount, float64(q.discountFen)/100.0, q.couponBonus); cErr != nil {
			_ = tx.Rollback()
			return nil, errLDOffline
		}
	}
	insRes, err := tx.Client().ExecContext(txCtx,
		`INSERT INTO liandong_tasks(
			id,user_id,shop_url,goods_key,face,channel,contact,visitor_id,coupon_code,
			phase,orig_fen,discount_fen,pay_fen,credited_cents,bonus_cents,coupon_id,payment_order_id,created_sec,due_sec
		) VALUES($1,$2,$3,$4,$5,'WeixinNative',$6,$7,$8,'creating',$9,$10,$11,$12,$13,$14,$15,$16,$17)
		ON CONFLICT DO NOTHING`,
		taskID, uid, cfg.ShopURL, goods, face, contact, visitor, couponCode,
		q.origFen, q.discountFen, q.payFen, q.creditedCents, q.bonusCents, couponID, po.ID, now, now+5)
	if err != nil {
		_ = tx.Rollback()
		return nil, errLDOffline
	}
	if n, _ := insRes.RowsAffected(); n != 1 {
		_ = tx.Rollback()
		return nil, errLDWaiting
	}
	if err := tx.Commit(); err != nil {
		return nil, errLDOffline
	}

	// Issue the storefront Pay/order call and extract the verified WeixinNative QR.
	orderCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	tradeNo, qr, err := client.createStorefrontOrder(orderCtx, goods, snap.ChannelID, couponCode, contact, visitor, q.payFen)
	if err != nil {
		// If tradeNo is empty, the upstream request outcome is uncertain: keep the 'creating' row
		// so reconciliation can inspect by contact without creating a second order.
		if tradeNo != "" {
			_ = s.bindLiandongTaskTrade(orderCtx, taskID, uid, cfg.ShopURL, goods, tradeNo, "", po.ID)
		}
		return nil, errLDWaiting
	}
	if err := s.bindLiandongTaskTrade(orderCtx, taskID, uid, cfg.ShopURL, goods, tradeNo, qr, po.ID); err != nil {
		return nil, errLDWaiting
	}
	return &CatfkPayment{
		TradeNo: tradeNo,
		Total:   liandongFormatFen(q.payFen),
		QRCode:  qr,
	}, nil
}

func (s *CatfkService) bindLiandongTaskTrade(ctx context.Context, taskID string, uid int64, shopURL, goods, tradeNo, qr string, paymentOrderID int64) error {
	db := s.redeem.entClient
	tx, err := db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)

	insert, err := tx.Client().ExecContext(txCtx,
		`INSERT INTO catfk_orders(trade_no,user_id,shop_url,goods_key,quantity,visitor_id)
		 VALUES($1,$2,$3,$4,1,$5) ON CONFLICT (trade_no) DO NOTHING`,
		tradeNo, uid, shopURL, goods, "ld:"+taskID)
	if err != nil {
		return err
	}
	if n, _ := insert.RowsAffected(); n != 1 {
		rows, e := tx.Client().QueryContext(txCtx, `SELECT visitor_id FROM catfk_orders WHERE trade_no=$1 AND user_id=$2 AND shop_url=$3 AND goods_key=$4`, tradeNo, uid, shopURL, goods)
		if e != nil {
			return e
		}
		var owner string
		ok := rows.Next() && rows.Scan(&owner) == nil && owner == "ld:"+taskID
		if closeErr := rows.Close(); closeErr != nil || rows.Err() != nil {
			return errLDOffline
		}
		if !ok {
			return errLDInvalid
		}
	}
	nextPhase := "creating"
	if liandongQRPattern.MatchString(qr) {
		nextPhase = "pending"
	}
	bound, err := tx.Client().ExecContext(txCtx,
		`UPDATE liandong_tasks SET phase=$1,trade_no=$2,native_qr=NULLIF($3,''),due_sec=$4 WHERE id=$5 AND phase IN ('creating','pending') AND (trade_no IS NULL OR trade_no=$2)`,
		nextPhase, tradeNo, qr, time.Now().Unix()+3, taskID)
	if err != nil {
		return err
	}
	if n, _ := bound.RowsAffected(); n != 1 {
		return errLDInvalid
	}
	if paymentOrderID > 0 {
		upd := tx.Client().PaymentOrder.Update().
			Where(paymentorder.IDEQ(paymentOrderID), paymentorder.StatusEQ(OrderStatusPending)).
			SetPaymentTradeNo(tradeNo)
		if qr != "" {
			upd = upd.SetQrCode(qr)
		}
		if n, e := upd.Save(txCtx); e != nil || n != 1 {
			return errLDInvalid
		}
	}
	return tx.Commit()
}

type liandongTaskRow struct {
	id             string
	userID         int64
	shopURL        string
	goodsKey       string
	face           int
	tradeNo        string
	nativeQR       string
	contact        string
	visitorID      string
	couponCode     string
	phase          string
	cancelReq      bool
	origFen        int
	discountFen    int
	payFen         int
	creditedCents  int
	bonusCents     int
	couponID       int64
	paymentOrderID int64
	createdSec     int64
}

func (s *CatfkService) loadLiandongTaskByID(ctx context.Context, id string) (*liandongTaskRow, error) {
	rows, err := s.redeem.entClient.QueryContext(ctx,
		`SELECT id,user_id,shop_url,goods_key,face,COALESCE(trade_no,''),COALESCE(native_qr,''),contact,visitor_id,COALESCE(coupon_code,''),
		        phase,COALESCE(cancel_req,FALSE),orig_fen,discount_fen,pay_fen,credited_cents,bonus_cents,coupon_id,payment_order_id,created_sec
		 FROM liandong_tasks WHERE id=$1`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return nil, nil
	}
	var t liandongTaskRow
	if err := rows.Scan(
		&t.id, &t.userID, &t.shopURL, &t.goodsKey, &t.face, &t.tradeNo, &t.nativeQR, &t.contact, &t.visitorID, &t.couponCode,
		&t.phase, &t.cancelReq, &t.origFen, &t.discountFen, &t.payFen, &t.creditedCents, &t.bonusCents, &t.couponID, &t.paymentOrderID, &t.createdSec,
	); err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *CatfkService) advanceLiandongTaskByID(ctx context.Context, id string) error {
	task, err := s.loadLiandongTaskByID(ctx, id)
	if err != nil || task == nil {
		return err
	}
	if task.phase == "redeemed" || task.phase == "closed" {
		return nil
	}
	return s.advanceLiandongTask(ctx, task)
}

func (s *CatfkService) advanceLiandongTask(ctx context.Context, task *liandongTaskRow) error {
	cfg, err := s.loadLiandongConfig(ctx, nil)
	if err != nil {
		return err
	}
	// Preserve the original task's shop URL for in-flight order verification.
	if task.shopURL != "" {
		canonical, origin, token, category, parseErr := ParseLiandongShopURL(task.shopURL)
		if parseErr != nil {
			return parseErr
		}
		if origin != cfg.Origin {
			return errLDInvalid
		}
		cfg.ShopURL = canonical
		cfg.Origin = origin
		cfg.ShopToken = token
		cfg.Category = category
	}
	client, _, err := s.newLiandongClient(ctx, cfg)
	if err != nil {
		return err
	}

	db := s.redeem.entClient
	now := time.Now().Unix()

	// Phase "creating" without a bound trade_no: recover via merchant order list by unique contact.
	if task.tradeNo == "" {
		res, err := client.inspectMerchantOrder(ctx, task.contact, "", task.goodsKey, task.payFen, task.discountFen, task.couponCode)
		if err != nil {
			return err
		}
		if !res.Found {
			// If creating has been orphaned without any upstream order for > 90s (or cancel requested), close cleanly.
			if task.cancelReq || now-task.createdSec >= 90 {
				return s.closeLiandongTask(ctx, task)
			}
			_, _ = db.ExecContext(ctx, `UPDATE liandong_tasks SET due_sec=$1 WHERE id=$2`, now+5, task.id)
			return nil
		}
		task.tradeNo = res.TradeNo
		if err := s.bindLiandongTaskTrade(ctx, task.id, task.userID, task.shopURL, task.goodsKey, res.TradeNo, "", task.paymentOrderID); err != nil {
			return err
		}
		return s.applyMerchantCheckResult(ctx, client, task, res)
	}

	// If trade_no is bound, check Pay/query first.
	paid, err := client.queryPaid(ctx, task.tradeNo, task.visitorID)
	if err != nil {
		return err
	}
	if !paid {
		age := now - task.createdSec
		// Check merchant order list on cancel request, recovery without QR, or expiry/periodic check.
		if task.cancelReq || task.phase == "creating" || age >= int64(liandongOrderTimeoutSec) {
			res, err := client.inspectMerchantOrder(ctx, task.contact, task.tradeNo, task.goodsKey, task.payFen, task.discountFen, task.couponCode)
			if err != nil {
				return err
			}
			if res.Found {
				if res.State == "closed" || (task.cancelReq && res.State == "pending") || (age >= int64(liandongOrderTimeoutSec) && res.State == "pending") {
					return s.closeLiandongTask(ctx, task)
				}
				if res.State == "paid" || res.State == "delivered" || res.State == "refunded" {
					return s.applyMerchantCheckResult(ctx, client, task, res)
				}
			} else if task.cancelReq || age >= int64(liandongOrderTimeoutSec) {
				return errLDWaiting
			}
		}
		// Recover missing QR if we bound trade_no before QR extraction finished.
		if task.nativeQR == "" {
			if qr, e := client.fetchNativeQR(ctx, task.tradeNo, task.payFen); e == nil && liandongQRPattern.MatchString(qr) {
				_ = s.bindLiandongTaskTrade(ctx, task.id, task.userID, task.shopURL, task.goodsKey, task.tradeNo, qr, task.paymentOrderID)
			}
		}
		_, _ = db.ExecContext(ctx, `UPDATE liandong_tasks SET due_sec=$1 WHERE id=$2 AND phase IN ('creating','pending')`, now+3, task.id)
		return nil
	}

	// Paid according to Pay/query: verify payment and delivered card from merchant backend.
	res, err := client.inspectMerchantOrder(ctx, task.contact, task.tradeNo, task.goodsKey, task.payFen, task.discountFen, task.couponCode)
	if err != nil {
		return err
	}
	if res.State == "closed" {
		return errLDInvalid
	}
	if !res.Found || res.State == "pending" {
		_, _ = db.ExecContext(ctx, `UPDATE liandong_tasks SET due_sec=$1 WHERE id=$2`, now+2, task.id)
		return nil
	}
	return s.applyMerchantCheckResult(ctx, client, task, res)
}

func (s *CatfkService) applyMerchantCheckResult(ctx context.Context, client *liandongClient, task *liandongTaskRow, res *liandongMerchantOrderCheck) error {
	db := s.redeem.entClient
	now := time.Now().Unix()
	switch res.State {
	case "pending":
		if task.nativeQR == "" {
			if qr, e := client.fetchNativeQR(ctx, task.tradeNo, task.payFen); e == nil && liandongQRPattern.MatchString(qr) {
				return s.bindLiandongTaskTrade(ctx, task.id, task.userID, task.shopURL, task.goodsKey, task.tradeNo, qr, task.paymentOrderID)
			}
		}
		_, _ = db.ExecContext(ctx, `UPDATE liandong_tasks SET due_sec=$1 WHERE id=$2`, now+3, task.id)
		return nil
	case "closed":
		return s.closeLiandongTask(ctx, task)
	case "refunded":
		// Do not credit refunded orders; hold for review and stop auto-crediting.
		_, _ = db.ExecContext(ctx, `UPDATE liandong_tasks SET due_sec=$1 WHERE id=$2`, now+3600, task.id)
		return errLDInvalid
	case "paid", "delivered":
		if err := s.markLiandongTaskPaid(ctx, task); err != nil {
			return err
		}
		if res.State == "delivered" && res.Card != "" {
			return s.creditLiandongTask(ctx, task, res.Card)
		}
		_, _ = db.ExecContext(ctx, `UPDATE liandong_tasks SET due_sec=$1 WHERE id=$2 AND phase='paid'`, now+2, task.id)
		return nil
	default:
		return errLDInvalid
	}
}

func (s *CatfkService) markLiandongTaskPaid(ctx context.Context, task *liandongTaskRow) error {
	tx, err := s.redeem.entClient.Tx(ctx)
	if err != nil {
		return errLDOffline
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	changed, err := tx.Client().ExecContext(txCtx, `UPDATE liandong_tasks SET phase='paid',native_qr=NULL,due_sec=$1 WHERE id=$2 AND trade_no=$3 AND phase IN ('creating','pending','paid')`, time.Now().Unix()+2, task.id, task.tradeNo)
	if err != nil {
		return errLDOffline
	}
	if n, _ := changed.RowsAffected(); n != 1 {
		return errLDWaiting
	}
	if result, err := tx.Client().ExecContext(txCtx,
		`UPDATE catfk_orders SET status='paid' WHERE trade_no=$1 AND user_id=$2 AND shop_url=$3 AND goods_key=$4 AND visitor_id=$5 AND status IN ('pending','paid')`,
		task.tradeNo, task.userID, task.shopURL, task.goodsKey, "ld:"+task.id); err != nil {
		return errLDOffline
	} else if n, _ := result.RowsAffected(); n != 1 {
		return errLDInvalid
	}
	if task.paymentOrderID > 0 && task.phase != "paid" {
		n, e := tx.PaymentOrder.Update().Where(paymentorder.IDEQ(task.paymentOrderID), paymentorder.StatusEQ(OrderStatusPending), paymentorder.UserIDEQ(task.userID), paymentorder.ProviderKeyEQ("liandong")).SetPaymentTradeNo(task.tradeNo).SetPaidAt(time.Now()).ClearQrCode().Save(txCtx)
		if e != nil || n != 1 {
			return errLDInvalid
		}
	}
	return tx.Commit()
}

func (s *CatfkService) closeLiandongTask(ctx context.Context, task *liandongTaskRow) error {
	tx, err := s.redeem.entClient.Tx(ctx)
	if err != nil {
		return errLDOffline
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	res, err := tx.Client().ExecContext(txCtx,
		`UPDATE liandong_tasks SET phase='closed',native_qr=NULL WHERE id=$1 AND phase IN ('creating','pending')`, task.id)
	if err != nil {
		return errLDOffline
	}
	if n, _ := res.RowsAffected(); n == 1 && task.paymentOrderID > 0 {
		if err := cancelLiandongPaymentOrderTx(txCtx, tx.Client(), task.paymentOrderID); err != nil {
			return errLDOffline
		}
	}
	return tx.Commit()
}

func (s *CatfkService) creditLiandongTask(ctx context.Context, task *liandongTaskRow, card string) error {
	card = strings.TrimSpace(card)
	if card == "" || task.face <= 0 {
		return errLDOffline
	}
	creditedCents := task.creditedCents
	if creditedCents <= 0 {
		creditedCents = task.face * 100
	}
	bonusCents := max(0, task.bonusCents)
	creditedAmount := math.Round(float64(creditedCents)) / 100.0
	bonusAmount := math.Round(float64(bonusCents)) / 100.0

	tx, err := s.redeem.entClient.Tx(ctx)
	if err != nil {
		return errLDOffline
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)

	claimed, err := tx.Client().ExecContext(txCtx,
		`UPDATE catfk_orders SET status='redeemed', amount=$1, receipt_paid_amount=$2, redeemed_at=CURRENT_TIMESTAMP
 WHERE trade_no=$3 AND user_id=$4 AND shop_url=$5 AND goods_key=$6 AND visitor_id=$7 AND status='paid'`,
		creditedAmount, float64(task.payFen)/100, task.tradeNo, task.userID, task.shopURL, task.goodsKey, "ld:"+task.id)
	if err != nil {
		return errLDOffline
	}
	count, err := claimed.RowsAffected()
	if err != nil {
		return errLDOffline
	}
	if count == 0 {
		// A concurrent successful transaction finalizes both rows atomically.
		rows, e := tx.Client().QueryContext(txCtx, `SELECT phase FROM liandong_tasks WHERE id=$1`, task.id)
		if e != nil {
			return errLDOffline
		}
		var phase string
		redeemed := rows.Next() && rows.Scan(&phase) == nil && phase == "redeemed"
		if closeErr := rows.Close(); closeErr != nil || rows.Err() != nil {
			return errLDOffline
		}
		if redeemed {
			return nil
		}
		return errLDInvalid
	}

	code, err := s.redeem.redeemRepo.GetByCode(txCtx, card)
	if err != nil || code == nil || !code.CanUse() || code.Type != RedeemTypeBalance || code.Value <= 0 || code.Value != float64(task.face) {
		return errLDInvalid
	}
	if err := s.redeem.redeemRepo.Use(txCtx, code.ID, task.userID); err != nil {
		return errLDOffline
	}
	if err := s.redeem.userRepo.UpdateBalance(txCtx, task.userID, creditedAmount); err != nil {
		return errLDOffline
	}
	now := time.Now()
	if extraBonus := math.Round((creditedAmount-code.Value)*100) / 100; extraBonus > 0 && len(task.id) >= 29 {
		if _, err := tx.RedeemCode.Create().
			SetCode("LDB" + task.id[:29]).
			SetType("admin_balance").
			SetValue(extraBonus).
			SetStatus(StatusUsed).
			SetUsedBy(task.userID).
			SetUsedAt(now).
			SetNotes(fmt.Sprintf("链动微信充值赠送 (%s)", task.tradeNo)).
			Save(txCtx); err != nil {
			return errLDOffline
		}
	}
	if _, err := tx.Client().ExecContext(txCtx,
		`UPDATE catfk_orders SET receipt_redeem_ids=$1 WHERE trade_no=$2`,
		pq.Array([]int64{code.ID}), task.tradeNo); err != nil {
		return errLDOffline
	}
	if s.redeem.lottery != nil {
		lotterySrc, lotteryRef := "redeem", fmt.Sprint(code.ID)
		if task.paymentOrderID > 0 {
			lotterySrc, lotteryRef = "payment", strconv.FormatInt(task.paymentOrderID, 10)
		}
		if err := s.redeem.lottery.RecordRechargeTx(txCtx, task.userID, lotterySrc, lotteryRef, creditedAmount); err != nil {
			return errLDOffline
		}
	}
	if task.paymentOrderID > 0 {
		if task.couponID > 0 {
			usedRes, cErr := tx.Client().ExecContext(txCtx,
				`UPDATE user_recharge_coupons SET status='used',used_at=$1
 WHERE id=$2 AND user_id=$3 AND status='reserved' AND order_id=$4`, now, task.couponID, task.userID, task.paymentOrderID)
			if cErr != nil {
				return errLDOffline
			}
			if n, _ := usedRes.RowsAffected(); n != 1 {
				return errLDInvalid
			}
			ledger, e := tx.Client().ExecContext(txCtx, `UPDATE recharge_coupon_orders SET status='used',used_at=$1 WHERE order_id=$2 AND coupon_id=$3 AND status='reserved'`, now, task.paymentOrderID, task.couponID)
			if e != nil {
				return errLDOffline
			}
			if n, _ := ledger.RowsAffected(); n != 1 {
				return errLDInvalid
			}
		}
		if n, err := tx.PaymentOrder.Update().Where(paymentorder.IDEQ(task.paymentOrderID), paymentorder.UserIDEQ(task.userID), paymentorder.ProviderKeyEQ("liandong"), paymentorder.StatusEQ(OrderStatusPending), paymentorder.PaymentTradeNoEQ(task.tradeNo)).
			SetStatus(OrderStatusCompleted).
			SetPaymentTradeNo(task.tradeNo).
			SetPaidAt(now).
			SetCompletedAt(now).
			Save(txCtx); err != nil || n != 1 {
			return errLDOffline
		}
	}
	if _, err := tx.Client().ExecContext(txCtx, `UPDATE liandong_tasks SET phase='redeemed',native_qr=NULL WHERE id=$1`, task.id); err != nil {
		return errLDOffline
	}
	if err := tx.Commit(); err != nil {
		return errLDOffline
	}
	s.redeem.invalidateRedeemCaches(ctx, task.userID, code)
	principal := math.Round(math.Max(creditedAmount-bonusAmount, 0)*100) / 100
	if principal > 0 {
		s.redeem.tryAccrueAffiliateRebateForRedeem(ctx, task.userID, principal)
	}
	return nil
}

// LiandongCheck checks the live status of a user's Liandong order and credits immediately once delivered.
func (s *CatfkService) LiandongCheck(ctx context.Context, uid int64, trade string) (*CatfkOrder, error) {
	if uid <= 0 || !catfkTradePattern.MatchString(trade) {
		return nil, errLDInvalid
	}
	rows, err := s.redeem.entClient.QueryContext(ctx,
		`SELECT id,shop_url,phase,COALESCE(native_qr,'') FROM liandong_tasks
		 WHERE user_id=$1 AND trade_no=$2 AND channel='WeixinNative'`, uid, trade)
	if err != nil {
		return nil, errLDOffline
	}
	var id, shopURL, phase, qr string
	ok := rows.Next() && rows.Scan(&id, &shopURL, &phase, &qr) == nil
	_ = rows.Close()
	if !ok {
		return nil, errLDInvalid
	}
	if phase == "closed" {
		return &CatfkOrder{Status: "closed"}, nil
	}
	if phase != "redeemed" {
		// Trigger an immediate server-side direct check (errors are non-fatal if order is still pending).
		if err := s.advanceLiandongTaskByID(ctx, id); err != nil && (errors.Is(err, errLDInvalid) || errors.Is(err, errLDProxyUnavailable)) {
			return nil, err
		}
		rows2, e := s.redeem.entClient.QueryContext(ctx, `SELECT phase,COALESCE(native_qr,'') FROM liandong_tasks WHERE id=$1`, id)
		if e == nil {
			if rows2.Next() {
				_ = rows2.Scan(&phase, &qr)
			}
			_ = rows2.Close()
		}
		if phase == "closed" {
			return &CatfkOrder{Status: "closed"}, nil
		}
	}
	result, err := s.load(ctx, uid, shopURL, trade)
	if err != nil {
		return nil, err
	}
	if phase == "pending" && result.Status == "pending" && liandongQRPattern.MatchString(qr) {
		result.NativeQR = qr
	}
	return result, nil
}

// LiandongCancel verifies non-payment directly against Liandong and closes an unpaid order.
func (s *CatfkService) LiandongCancel(ctx context.Context, uid int64, trade string) (*CatfkOrder, error) {
	if uid <= 0 || !catfkTradePattern.MatchString(trade) {
		return nil, errLDInvalid
	}
	db := s.redeem.entClient
	rows, err := db.QueryContext(ctx,
		`SELECT id,phase FROM liandong_tasks WHERE user_id=$1 AND trade_no=$2 AND channel='WeixinNative'`, uid, trade)
	if err != nil {
		return nil, errLDOffline
	}
	var id, phase string
	ok := rows.Next() && rows.Scan(&id, &phase) == nil
	_ = rows.Close()
	if !ok {
		return nil, errLDInvalid
	}
	if phase == "closed" {
		return &CatfkOrder{Status: "closed"}, nil
	}
	if phase == "paid" || phase == "redeemed" {
		return s.LiandongCheck(ctx, uid, trade)
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE liandong_tasks SET cancel_req=TRUE,due_sec=$1 WHERE id=$2 AND phase IN ('creating','pending')`,
		time.Now().Unix(), id); err != nil {
		return nil, errLDOffline
	}
	return s.LiandongCheck(ctx, uid, trade)
}

// reconcileLiandong advances due active Liandong tasks in the background (invoked under PaymentOrderExpiryService leader lock).
func (s *CatfkService) reconcileLiandong(ctx context.Context) error {
	if s == nil || s.redeem == nil || s.redeem.entClient == nil {
		return nil
	}
	now := time.Now().Unix()
	rows, err := s.redeem.entClient.QueryContext(ctx,
		`SELECT id FROM liandong_tasks
		 WHERE channel='WeixinNative' AND phase NOT IN ('redeemed','closed') AND due_sec<=$1
		 ORDER BY CASE WHEN COALESCE(cancel_req,FALSE) THEN 0 WHEN phase='paid' THEN 1 ELSE 2 END, due_sec ASC, created_sec ASC
		 LIMIT 20`, now)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	var lastErr error
	for _, id := range ids {
		if err := s.advanceLiandongTaskByID(ctx, id); err != nil {
			lastErr = err
		}
	}
	return lastErr
}
