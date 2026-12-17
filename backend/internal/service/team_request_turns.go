package service

import (
	"context"
	"sync"

	"github.com/google/uuid"
)

// PersonalBillingTurns follows the independent settlement lifetime of each
// Responses WebSocket turn. A handler can start a turn before the previous
// AfterTurn finishes. Never wait for the database while holding the mutex.
type PersonalBillingTurns struct {
	mu      sync.Mutex
	repo    TeamRuntimeRepository
	userID  int64
	origin  PersonalLeaseOrigin
	pending map[int]*TeamRequest
}

func NewPersonalBillingTurns(ctx context.Context) *PersonalBillingTurns {
	first := TeamRequestFromContext(ctx)
	if !first.Personal() {
		return nil
	}
	return &PersonalBillingTurns{
		repo: first.repo, userID: first.userID, origin: first.origin,
		pending: map[int]*TeamRequest{1: first},
	}
}

func (p *PersonalBillingTurns) Begin(ctx context.Context, turn int) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	_, exists := p.pending[turn]
	p.mu.Unlock()
	if exists {
		return nil
	}

	id := uuid.NewString()
	origin := p.origin
	origin.Turn = turn
	ok, err := p.repo.BeginPersonalTransferLease(ctx, p.userID, id, origin)
	if err != nil {
		return err
	}
	var lease *TeamRequest
	if ok {
		lease = &TeamRequest{repo: p.repo, id: id, personal: true, userID: p.userID, origin: origin}
		lease.refs.Store(1)
	}
	p.mu.Lock()
	_, exists = p.pending[turn]
	if !exists {
		p.pending[turn] = lease
	}
	p.mu.Unlock()
	if exists {
		lease.releaseOwner()
	}
	return nil
}

// Take transfers the turn to its usage callback. The worker acquires its own
// reference before the callback releases the owner. An inactive membership
// must not inherit the already settled handshake ID.
func (p *PersonalBillingTurns) Take(ctx context.Context, turn int) (context.Context, func()) {
	if p == nil {
		return ctx, func() {}
	}
	p.mu.Lock()
	lease := p.pending[turn]
	delete(p.pending, turn)
	p.mu.Unlock()
	return context.WithValue(ctx, teamRequestContextKey{}, lease), lease.releaseOwner
}

// Close releases unconsumed admissions on cancellation or account failover.
// A new ingress attempt can then reuse turn numbers with fresh leases.
func (p *PersonalBillingTurns) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	pending := p.pending
	p.pending = make(map[int]*TeamRequest)
	p.mu.Unlock()
	for _, lease := range pending {
		lease.releaseOwner()
	}
}
