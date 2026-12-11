//go:build unit

package service

import (
	"context"
	"testing"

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
