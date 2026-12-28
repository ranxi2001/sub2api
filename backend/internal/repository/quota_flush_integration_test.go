//go:build integration

package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Billing fixtures have no quota worker. Drive the production flusher through
// all pending batches before checking persisted key usage and status.
func FlushBillingKeyQuota(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	repo := &usageBillingRepository{db: db}
	for {
		n, err := repo.FlushAPIKeyQuotaDeltas(ctx, nil)
		require.NoError(t, err)
		if n < quotaDeltaBatchSize {
			return
		}
	}
}
