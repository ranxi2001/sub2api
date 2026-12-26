package service

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type teamRequestContextKey struct{}

// PersonalLeaseOrigin correlates unfinished admissions with Ops request logs.
// Never store a credential or use a trace ID as evidence of a debit.
type PersonalLeaseOrigin struct {
	APIKeyID        int64
	ClientRequestID *uuid.UUID
	Turn            int
}

type TeamRequest struct {
	repo      TeamRuntimeRepository
	id        string
	personal  bool
	userID    int64
	origin    PersonalLeaseOrigin
	refs      atomic.Int32
	uncertain atomic.Bool
	once      sync.Once
	ownerOnce sync.Once
}

func (s *APIKeyService) BeginTeamRequest(ctx context.Context, k *APIKey) (context.Context, func(), error) {
	if k == nil {
		return ctx, func() {}, nil
	}
	if s.teams == nil {
		if k.TeamID == nil {
			return ctx, func() {}, nil
		}
		return ctx, func() {}, ErrServiceUnavailable
	}
	r, ok := s.teams.teamRepo.(TeamRuntimeRepository)
	if !ok {
		return ctx, func() {}, ErrServiceUnavailable
	}
	lease := &TeamRequest{repo: r, id: uuid.NewString()}
	lease.refs.Store(1)
	if k.TeamID == nil {
		if s.teams.settingService == nil {
			return ctx, func() {}, nil
		}
		enabled, err := s.teams.settingService.IsTeamsEnabled(ctx)
		if err != nil {
			return ctx, func() {}, err
		}
		if !enabled {
			return ctx, func() {}, nil
		}
		lease.origin = PersonalLeaseOrigin{APIKeyID: k.ID, Turn: 1}
		clientID, _ := ctx.Value(ctxkey.ClientRequestID).(string)
		if trace, err := uuid.Parse(clientID); err == nil && trace != uuid.Nil {
			lease.origin.ClientRequestID = &trace
		}
		acquired, err := r.BeginPersonalTransferLease(ctx, k.UserID, lease.id, lease.origin)
		if err != nil {
			return ctx, func() {}, err
		}
		if !acquired {
			return ctx, func() {}, nil
		}
		lease.personal = true
		lease.userID = k.UserID
		return context.WithValue(ctx, teamRequestContextKey{}, lease), lease.releaseOwner, nil
	}
	if err := r.BeginRequest(ctx, *k.TeamID, k.UserID, k.ID, lease.id); err != nil {
		return ctx, func() {}, err
	}
	return context.WithValue(ctx, teamRequestContextKey{}, lease), lease.release, nil
}
func TeamRequestFromContext(ctx context.Context) *TeamRequest {
	if ctx == nil {
		return nil
	}
	v, _ := ctx.Value(teamRequestContextKey{}).(*TeamRequest)
	return v
}
func CopyTeamRequestContext(parent, base context.Context) context.Context {
	if v := TeamRequestFromContext(parent); v != nil {
		return context.WithValue(base, teamRequestContextKey{}, v)
	}
	return base
}
func (t *TeamRequest) Acquire() func() {
	if t == nil {
		return func() {}
	}
	t.refs.Add(1)
	var once sync.Once
	return func() { once.Do(t.release) }
}
func (t *TeamRequest) Hold() {
	if t != nil {
		t.uncertain.Store(true)
	}
}

func (t *TeamRequest) Personal() bool { return t != nil && t.personal }

// Uncertain prevents a new routing attempt from outliving unresolved funding.
func (t *TeamRequest) Uncertain() bool { return t != nil && t.uncertain.Load() }

func (t *TeamRequest) releaseOwner() {
	if t != nil {
		t.ownerOnce.Do(t.release)
	}
}

// EstimatePersonalCharge records a soft deposit buffer. It must never turn
// an uncertain charge into a settled or bounded lease.
func (t *TeamRequest) EstimatePersonalCharge(ctx context.Context, userID int64, amount float64) error {
	if !t.Personal() {
		return nil
	}
	if userID != t.userID || amount <= 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return ErrBillingServiceUnavailable
	}
	return t.repo.EstimatePersonalTransfer(ctx, userID, t.id, decimal.NewFromFloat(amount).RoundCeil(8))
}

// ReservePersonalCharge records an enforceable ceiling, never an estimate.
// A missing lease means the team feature is inactive for this user.
func (t *TeamRequest) ReservePersonalCharge(ctx context.Context, userID int64, amount float64) error {
	if !t.Personal() {
		return nil
	}
	if userID != t.userID || amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return ErrBillingServiceUnavailable
	}
	return t.repo.ReservePersonalTransfer(ctx, userID, t.id, decimal.NewFromFloat(amount).RoundCeil(8))
}

func (t *TeamRequest) finishPersonal() {
	release := t.repo.EndPersonalTransferLease
	if t.uncertain.Load() {
		release = t.repo.MarkPersonalTransferUncertain
	}
	// Both operations are idempotent, including after an ambiguous commit.
	// Do not let cancellation of the HTTP request strand an otherwise clean lease.
	for _, delay := range []time.Duration{0, 50 * time.Millisecond, 200 * time.Millisecond} {
		if delay > 0 {
			time.Sleep(delay)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		err := release(ctx, t.id)
		cancel()
		if err == nil {
			return
		}
	}
	slog.Error("personal transfer lease cleanup needs reconciliation", "lease_id", t.id, "uncertain", t.uncertain.Load())
}

func (t *TeamRequest) release() {
	if t == nil || t.refs.Add(-1) > 0 {
		return
	}
	t.once.Do(func() {
		if t.personal {
			t.finishPersonal()
			return
		}
		if t.uncertain.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = t.repo.EndRequest(ctx, t.id)
	})
}

func (t *TeamRequest) Reserve(ctx context.Context, amount float64) error {
	if t == nil {
		return ErrServiceUnavailable
	}
	return t.repo.ReserveRequest(ctx, t.id, amount)
}

func (t *TeamRequest) LeaseID() string {
	if t == nil {
		return ""
	}
	return t.id
}
