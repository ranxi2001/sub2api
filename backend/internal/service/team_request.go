package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

type teamRequestContextKey struct{}
type TeamRequest struct {
	repo      TeamRuntimeRepository
	id        string
	personal  bool
	refs      atomic.Int32
	uncertain atomic.Bool
	once      sync.Once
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
		acquired, err := r.BeginPersonalTransferLease(ctx, k.UserID, lease.id)
		if err != nil {
			return ctx, func() {}, err
		}
		if !acquired {
			return ctx, func() {}, nil
		}
		lease.personal = true
		return context.WithValue(ctx, teamRequestContextKey{}, lease), lease.release, nil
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
func (t *TeamRequest) release() {
	if t == nil || t.refs.Add(-1) > 0 {
		return
	}
	t.once.Do(func() {
		if t.uncertain.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if t.personal {
			_ = t.repo.EndPersonalTransferLease(ctx, t.id)
		} else {
			_ = t.repo.EndRequest(ctx, t.id)
		}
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
