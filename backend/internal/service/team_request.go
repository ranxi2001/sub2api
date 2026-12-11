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
	refs      atomic.Int32
	uncertain atomic.Bool
	once      sync.Once
}

func (s *APIKeyService) BeginTeamRequest(ctx context.Context, k *APIKey) (context.Context, func(), error) {
	if k == nil || k.TeamID == nil {
		return ctx, func() {}, nil
	}
	if s.teams == nil {
		return ctx, func() {}, ErrServiceUnavailable
	}
	r, ok := s.teams.teamRepo.(TeamRuntimeRepository)
	if !ok {
		return ctx, func() {}, ErrServiceUnavailable
	}
	lease := &TeamRequest{repo: r, id: uuid.NewString()}
	lease.refs.Store(1)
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
		_ = t.repo.EndRequest(ctx, t.id)
	})
}
