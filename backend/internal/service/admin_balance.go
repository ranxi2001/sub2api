package service

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/repository/adminbalance"
	"github.com/shopspring/decimal"
)

// AdminBalanceRepository extends UserRepository for transactional admin writes.
type AdminBalanceRepository interface {
	LockAdminBalance(context.Context, int64) error
	CreditAdminBalance(context.Context, int64, float64) (BalanceChange, error)
}

func (s *adminServiceImpl) applyAdminBalance(ctx context.Context, uid int64, amount float64, operation string, repo AdminBalanceRepository) (BalanceChange, error) {
	switch operation {
	case "set":
		return s.userRepo.SetBalance(ctx, uid, amount)
	case "add":
		if amount > 0 && repo != nil {
			return repo.CreditAdminBalance(ctx, uid, amount)
		}
		return s.userRepo.AdjustBalance(ctx, uid, amount)
	case "subtract":
		return s.userRepo.AdjustBalance(ctx, uid, -amount)
	default:
		return BalanceChange{}, fmt.Errorf("unsupported balance operation: %q", operation)
	}
}

func (s *adminServiceImpl) updateAdminBalance(ctx context.Context, uid int64, amount float64, operation, notes string) (*User, error) {
	repo, _ := s.userRepo.(AdminBalanceRepository)
	deadline := time.Now().Add(29 * time.Second)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	code, _ := ctx.Value(adminBalanceOperationKey{}).(string)
	if code == "" {
		var err error
		code, err = GenerateRedeemCode()
		if err != nil {
			return nil, err
		}
	}
	// Reserve time for the response and post-commit work even under contention.
	writeCtx, stop := context.WithTimeout(ctx, 23*time.Second)
	defer stop()
	record, err := retryAdminBalance(writeCtx, func() (*RedeemCode, error) {
		return s.adminBalanceAttempt(writeCtx, repo, uid, amount, operation, notes, code)
	})
	if err != nil {
		return nil, err
	}
	if record != nil {
		// A disconnected caller must not cancel cache invalidation after commit.
		effects, end := context.WithTimeout(context.WithoutCancel(ctx), min(5*time.Second, time.Until(deadline)))
		defer end()
		s.afterAdminBalance(effects, uid, operation, amount, record)
	}
	return s.userRepo.GetByID(ctx, uid)
}

func retryAdminBalance(ctx context.Context, attempt func() (*RedeemCode, error)) (*RedeemCode, error) {
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record, err := attempt()
		var state interface{ SQLState() string }
		// PostgreSQL lock_not_available and deadlock_detected only.
		if err == nil || i >= 12 || !errors.As(err, &state) ||
			(state.SQLState() != "55P03" && state.SQLState() != "40P01") {
			return record, err
		}
		delay := 25 * time.Millisecond << min(i, 3)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay + rand.N(delay/2)):
		}
	}
}

func (s *adminServiceImpl) adminBalanceAttempt(ctx context.Context, repo AdminBalanceRepository, uid int64, amount float64, operation, notes, code string) (*RedeemCode, error) {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	// UserRepository decorators may expose only AdjustBalance and SetBalance.
	// Keep the same row lock before checking the audit code on either path.
	lock := adminbalance.LockAdminBalance
	if repo != nil {
		lock = repo.LockAdminBalance
	}
	if err = lock(txCtx, uid); err != nil {
		return nil, err
	}
	// READ COMMITTED: after waiting on the row, this statement sees any prior
	// commit even if the caller lost its acknowledgement.
	existing, err := s.redeemCodeRepo.GetByCode(txCtx, code)
	if err == nil {
		if existing.Type != AdjustmentTypeAdminBalance || existing.UsedBy == nil || *existing.UsedBy != uid {
			return nil, errors.New("balance operation key already used")
		}
		return nil, nil
	}
	if !errors.Is(err, ErrRedeemCodeNotFound) {
		return nil, err
	}
	change, err := s.applyAdminBalance(txCtx, uid, amount, operation, repo)
	if err != nil {
		return nil, err
	}
	delta := decimal.NewFromFloat(change.New).Sub(decimal.NewFromFloat(change.Old)).Round(8).InexactFloat64()
	if s.lottery == nil && delta == 0 {
		return nil, tx.Commit()
	}
	now := time.Now()
	record := &RedeemCode{Code: code, Type: AdjustmentTypeAdminBalance, Value: delta, Status: StatusUsed, UsedBy: &uid, UsedAt: &now, Notes: notes}
	if err = s.redeemCodeRepo.Create(txCtx, record); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		// A lost COMMIT acknowledgement can still mean success. Match the
		// inserted ID too, so another caller's commit cannot trigger rewards.
		saved, lookupErr := s.redeemCodeRepo.GetByCode(ctx, code)
		if lookupErr != nil || saved.ID != record.ID {
			return nil, err
		}
	}
	return record, nil
}
