package service

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
)

const expiryCheckTimeout = 30 * time.Second

const (
	// paymentOrderExpiryLeaderLockKey gates the periodic reconcile + expiry sweep so
	// that only one instance issues the upstream payment-provider calls per cycle.
	paymentOrderExpiryLeaderLockKey = "payment:order:expiry:leader"
	// paymentOrderExpiryLeaderLockTTL must exceed regular reconciliation +
	// EasyPay recovery + expiry (30 + 15 + 30 seconds).
	paymentOrderExpiryLeaderLockTTL = 3 * time.Minute
)

// PaymentOrderExpiryService periodically expires timed-out payment orders.
type PaymentOrderExpiryService struct {
	paymentSvc *PaymentService
	catfk      *CatfkService
	interval   time.Duration
	stopCh     chan struct{}
	stopOnce   sync.Once
	wg         sync.WaitGroup

	lockCache  LeaderLockCache
	db         *sql.DB
	instanceID string
}

func NewPaymentOrderExpiryService(paymentSvc *PaymentService, interval time.Duration) *PaymentOrderExpiryService {
	return &PaymentOrderExpiryService{
		paymentSvc: paymentSvc,
		interval:   interval,
		stopCh:     make(chan struct{}),
		instanceID: uuid.NewString(),
	}
}

// SetLeaderLock injects the leader-lock cache and DB used to elect a single
// instance for the periodic reconcile/expiry sweep. When both are nil the job
// runs ungated (single-instance / test behavior).
func (s *PaymentOrderExpiryService) SetLeaderLock(lockCache LeaderLockCache, db *sql.DB) {
	if s == nil {
		return
	}
	s.lockCache = lockCache
	s.db = db
}

func (s *PaymentOrderExpiryService) Start() {
	if s == nil || s.paymentSvc == nil || s.interval <= 0 {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()

		s.runOnce()
		for {
			select {
			case <-ticker.C:
				s.runOnce()
			case <-s.stopCh:
				return
			}
		}
	}()
}

func (s *PaymentOrderExpiryService) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
	s.wg.Wait()
}

func (s *PaymentOrderExpiryService) runOnce() {
	// Multi-instance guard: only the leader reconciles/expires orders per cycle,
	// avoiding N× upstream payment-provider API calls and update races.
	lockCtx, lockCancel := context.WithTimeout(context.Background(), 2*time.Second)
	release, ok := tryAcquireSingletonLeaderLock(lockCtx, s.lockCache, s.db, paymentOrderExpiryLeaderLockKey, s.instanceID, paymentOrderExpiryLeaderLockTTL)
	lockCancel()
	if !ok {
		return
	}
	defer release()

	reconcileCtx, cancel := context.WithTimeout(context.Background(), expiryCheckTimeout)
	recovered, err := s.paymentSvc.ReconcilePendingPaymentOrders(reconcileCtx)
	cancel()
	if err != nil {
		slog.Warn("[PaymentOrderExpiry] failed to reconcile pending payment orders", "error", err)
	} else if recovered > 0 {
		slog.Info("[PaymentOrderExpiry] reconciled paid orders", "count", recovered)
	}

	// Use an independent deadline: ordinary provider failures must not consume
	// the entire opportunity to recover a previously unconfirmed EasyPay order.
	recoveryCtx, recoveryCancel := context.WithTimeout(context.Background(), easyPayRecoveryCheckTimeout)
	recovered, err = s.paymentSvc.ReconcileRecoverableEasyPayOrders(recoveryCtx)
	recoveryCancel()
	if err != nil {
		slog.Warn("[PaymentOrderExpiry] failed to reconcile recoverable EasyPay orders", "error", err)
	} else if recovered > 0 {
		slog.Info("[PaymentOrderExpiry] recovered EasyPay orders", "count", recovered)
	}

	binanceCtx, binanceCancel := context.WithTimeout(context.Background(), expiryCheckTimeout)
	_, binanceErr := s.paymentSvc.ReconcileBinancePaymentOrders(binanceCtx)
	binanceCancel()
	if binanceErr != nil {
		slog.Warn("[PaymentOrderExpiry] failed to reconcile Binance UID orders", "error", binanceErr)
	}
	okxCtx, okxCancel := context.WithTimeout(context.Background(), expiryCheckTimeout)
	_, okxErr := s.paymentSvc.ReconcileOKXPaymentOrders(okxCtx)
	okxCancel()
	if okxErr != nil {
		slog.Warn("[PaymentOrderExpiry] failed to reconcile OKX UID orders", "error", okxErr)
	}

	expireCtx, cancel := context.WithTimeout(context.Background(), expiryCheckTimeout)
	defer cancel()
	expired, err := s.paymentSvc.ExpireTimedOutOrders(expireCtx)
	if err != nil {
		slog.Error("[PaymentOrderExpiry] failed to expire orders", "error", err)
	} else if expired > 0 {
		slog.Info("[PaymentOrderExpiry] expired timed-out orders", "count", expired)
	}
	if s.catfk != nil {
		ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := s.catfk.reconcile(ctx); err != nil {
			slog.Warn("[PaymentOrderExpiry] failed to reconcile Catfk orders", "error", err)
		}
		ldCtx, ldStop := context.WithTimeout(context.Background(), 25*time.Second)
		defer ldStop()
		if err := s.catfk.reconcileLiandong(ldCtx); err != nil {
			slog.Warn("[PaymentOrderExpiry] failed to reconcile Liandong orders", "error", err)
		}
	}
}
