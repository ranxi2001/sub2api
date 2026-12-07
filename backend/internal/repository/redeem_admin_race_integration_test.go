//go:build integration

package repository

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Pause the actual administrator after its stale read, before its repository
// write. Redemption uses a separate repository and commits while it is paused.
type redeemAdminReadBarrier struct {
	service.RedeemCodeRepository
	targetID int64
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
}

func (r *redeemAdminReadBarrier) GetByID(ctx context.Context, id int64) (*service.RedeemCode, error) {
	code, err := r.RedeemCodeRepository.GetByID(ctx, id)
	if err == nil && id == r.targetID {
		r.once.Do(func() {
			close(r.entered)
			select {
			case <-r.release:
			case <-ctx.Done():
			}
		})
	}
	return code, err
}

func TestRedeemAdminMutationAfterCommittedRedemptionPreservesHistory(t *testing.T) {
	for _, action := range []string{"expire", "admin_delete", "redeem_delete", "batch_delete"} {
		t.Run(action, func(t *testing.T) {
			db, client := newBillingAuditDatabase(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			user, err := client.User.Create().SetEmail("redeem-race@example.test").SetPasswordHash("test").Save(ctx)
			require.NoError(t, err)
			base := NewRedeemCodeRepository(client)
			target := &service.RedeemCode{Code: "REDEEM-RACE", Type: service.RedeemTypeBalance, Value: 7, Status: service.StatusUnused, Notes: "retain history"}
			removable := &service.RedeemCode{Code: "BATCH-UNUSED", Type: service.RedeemTypeBalance, Value: 3, Status: service.StatusUnused}
			neighbor := &service.RedeemCode{Code: "UNTOUCHED", Type: service.RedeemTypeBalance, Value: 11, Status: service.StatusUnused, Notes: "neighbor"}
			for _, code := range []*service.RedeemCode{target, removable, neighbor} {
				require.NoError(t, base.Create(ctx, code))
			}
			// Compare persisted DTOs so PostgreSQL timestamp precision and the
			// loss of Go's monotonic clock do not look like a neighbor mutation.
			neighbor, err = base.GetByID(ctx, neighbor.ID)
			require.NoError(t, err)
			barrier := &redeemAdminReadBarrier{RedeemCodeRepository: base, targetID: target.ID, entered: make(chan struct{}), release: make(chan struct{})}
			admin := service.NewAdminService(nil, nil, nil, nil, nil, nil, barrier, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			deleteService := service.NewRedeemService(barrier, nil, nil, nil, nil, client, nil, nil)
			type result struct {
				deleted int64
				err     error
			}
			outcome := make(chan result, 1)
			finished := make(chan struct{})
			var release sync.Once
			defer func() {
				release.Do(func() { close(barrier.release) })
				select {
				case <-finished:
				case <-ctx.Done():
				}
			}()
			go func() {
				defer close(finished)
				var got result
				switch action {
				case "expire":
					_, got.err = admin.ExpireRedeemCode(ctx, target.ID)
				case "admin_delete":
					got.err = admin.DeleteRedeemCode(ctx, target.ID)
				case "redeem_delete":
					got.err = deleteService.Delete(ctx, target.ID)
				case "batch_delete":
					got.deleted, got.err = admin.BatchDeleteRedeemCodes(ctx, []int64{target.ID, removable.ID, removable.ID})
				}
				outcome <- got
			}()
			select {
			case <-barrier.entered:
			case <-ctx.Done():
				t.Fatal("administrator did not reach the pre-write read barrier")
			}
			users := NewUserRepository(client, db)
			redeem := service.NewRedeemService(NewRedeemCodeRepository(client), users, nil, nil, nil, client, nil, nil)
			committed, err := redeem.RedeemForAdminFulfillment(ctx, user.ID, target.Code)
			require.NoError(t, err, "real redemption must commit before administrator resumes")
			require.Equal(t, service.StatusUsed, committed.Status)
			require.NotNil(t, committed.UsedBy)
			require.Equal(t, user.ID, *committed.UsedBy)
			require.NotNil(t, committed.UsedAt)
			release.Do(func() { close(barrier.release) })
			var got result
			select {
			case got = <-outcome:
			case <-ctx.Done():
				t.Fatal("administrator did not finish after redemption committed")
			}
			if action == "batch_delete" {
				require.NoError(t, got.err)
				require.EqualValues(t, 1, got.deleted, "count only the one eligible unused code, not the redeemed or duplicate ID")
				_, err = base.GetByID(ctx, removable.ID)
				require.ErrorIs(t, err, service.ErrRedeemCodeNotFound)
			} else {
				require.ErrorIs(t, got.err, service.ErrRedeemCodeUsed)
				retained, err := base.GetByID(ctx, removable.ID)
				require.NoError(t, err)
				require.Equal(t, service.StatusUnused, retained.Status)
			}
			retained, err := base.GetByID(ctx, target.ID)
			require.NoError(t, err)
			require.Equal(t, committed, retained, "status, used_by, used_at and financial DTO must survive the stale write")
			reset := service.StatusUnused
			_, err = base.BatchUpdate(ctx, []int64{target.ID}, service.RedeemCodeBatchUpdateFields{Status: &reset})
			require.ErrorIs(t, err, service.ErrRedeemCodeUsed)
			_, err = redeem.RedeemForAdminFulfillment(ctx, user.ID, target.Code)
			require.ErrorIs(t, err, service.ErrRedeemCodeUsed)
			credited, err := client.User.Get(ctx, user.ID)
			require.NoError(t, err)
			require.Equal(t, 7.0, credited.Balance, "one committed redemption must remain exactly one balance change")
			unchanged, err := base.GetByID(ctx, neighbor.ID)
			require.NoError(t, err)
			require.Equal(t, neighbor, unchanged)
		})
	}
}
