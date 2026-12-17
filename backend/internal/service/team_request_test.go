//go:build unit

package service

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

type teamLeaseRepo struct {
	TeamRuntimeRepository
	ended []string
}

func (r *teamLeaseRepo) EndRequest(_ context.Context, id string) error {
	r.ended = append(r.ended, id)
	return nil
}

func TestTeamRequestAsyncReferenceOutlivesHTTPResponse(t *testing.T) {
	repo := &teamLeaseRepo{}
	lease := &TeamRequest{repo: repo, id: "synthetic-lease"}
	lease.refs.Store(1)
	workerDone := lease.Acquire()
	lease.release()
	require.Empty(t, repo.ended, "HTTP 202 must not release the worker's funds")
	workerDone()
	workerDone()
	require.Equal(t, []string{"synthetic-lease"}, repo.ended)
}

func TestTeamRequestUncertainOutcomeKeepsFundingFence(t *testing.T) {
	repo := &teamLeaseRepo{}
	lease := &TeamRequest{repo: repo, id: "synthetic-unknown"}
	lease.refs.Store(1)
	lease.Hold()
	lease.release()
	require.Empty(t, repo.ended)
	require.Equal(t, "synthetic-unknown", lease.LeaseID())
	require.Empty(t, (*TeamRequest)(nil).LeaseID())
}

type personalLeaseRepo struct {
	TeamRuntimeRepository
	attempts int
	reviews  int
	amount   decimal.Decimal
}

func (r *personalLeaseRepo) BeginPersonalTransferLease(ctx context.Context, _ int64, _ string, _ PersonalLeaseOrigin) (bool, error) {
	return true, ctx.Err()
}

func TestTeamRequestPersonalWebSocketTurns(t *testing.T) {
	repo := &personalLeaseRepo{attempts: 1}
	first := &TeamRequest{repo: repo, id: "handshake", personal: true, userID: 7}
	first.refs.Store(1)
	ctx := context.WithValue(t.Context(), teamRequestContextKey{}, first)
	turns := NewPersonalBillingTurns(ctx)
	require.NoError(t, turns.Begin(ctx, 1))
	require.NoError(t, turns.Begin(ctx, 2))
	// Some transports start the next frame before the prior callback.
	ctx1, done1 := turns.Take(ctx, 1)
	ctx2, done2 := turns.Take(ctx, 2)
	require.Same(t, first, TeamRequestFromContext(ctx1))
	second := TeamRequestFromContext(ctx2)
	require.True(t, second.Personal())
	require.NotEqual(t, first.LeaseID(), second.LeaseID())
	workerDone := second.Acquire()
	done1()
	first.releaseOwner()
	done2()
	require.Equal(t, 2, repo.attempts)
	second.Hold()
	workerDone()
	require.Equal(t, 1, repo.reviews)
	turns.Close()
	require.NoError(t, turns.Begin(ctx, 1))
	retry, done := turns.Take(ctx, 1)
	require.NotEqual(t, first.LeaseID(), TeamRequestFromContext(retry).LeaseID())
	done()
	require.NoError(t, turns.Begin(ctx, 2))
	turns.Close()
	turns.Close()
	require.Equal(t, 4, repo.attempts)
	noTurns := NewPersonalBillingTurns(t.Context())
	require.Nil(t, noTurns)
	require.NoError(t, noTurns.Begin(ctx, 1))
	unchanged, done := noTurns.Take(ctx, 1)
	require.Same(t, ctx, unchanged)
	done()
	noTurns.Close()
}

func (r *personalLeaseRepo) EndPersonalTransferLease(ctx context.Context, _ string) error {
	r.attempts++
	if r.attempts == 1 {
		return errors.New("temporary interruption")
	}
	return ctx.Err()
}
func (r *personalLeaseRepo) MarkPersonalTransferUncertain(ctx context.Context, _ string) error {
	r.reviews++
	return ctx.Err()
}
func (r *personalLeaseRepo) ReservePersonalTransfer(ctx context.Context, _ int64, _ string, amount decimal.Decimal) error {
	r.amount = amount
	return ctx.Err()
}

func TestTeamRequestPersonalHandoffAndRetry(t *testing.T) {
	repo := &personalLeaseRepo{}
	lease := &TeamRequest{repo: repo, personal: true, id: "personal", userID: 7}
	lease.refs.Store(1)
	require.ErrorIs(t, lease.ReservePersonalCharge(t.Context(), 8, 1), ErrBillingServiceUnavailable)
	for _, amount := range []float64{-1, math.NaN(), math.Inf(1)} {
		require.ErrorIs(t, lease.ReservePersonalCharge(t.Context(), 7, amount), ErrBillingServiceUnavailable)
	}
	require.NoError(t, lease.ReservePersonalCharge(t.Context(), 7, 0.000000011))
	require.Equal(t, "0.00000002", repo.amount.StringFixed(8))
	done := lease.Acquire()
	lease.release()
	require.Zero(t, repo.attempts)
	done()
	done()
	require.Equal(t, 2, repo.attempts)
	require.Zero(t, repo.reviews)
	unknown := &TeamRequest{repo: repo, personal: true, id: "unknown", userID: 7}
	unknown.refs.Store(1)
	unknown.Hold()
	unknown.release()
	require.Equal(t, 1, repo.reviews)
	require.Equal(t, 2, repo.attempts)
}
