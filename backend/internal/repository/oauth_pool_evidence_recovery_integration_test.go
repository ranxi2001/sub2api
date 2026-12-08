//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/accounttimer"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type oauthPoolEvidenceAccounts struct {
	*accountRepository
	inventoryUnavailable bool
}

func (r *oauthPoolEvidenceAccounts) ListAllWithFilters(ctx context.Context, platform, kind, status, search string, groupID int64, privacy string) ([]service.Account, error) {
	if r.inventoryUnavailable {
		return nil, errors.New("synthetic inventory unavailable")
	}
	return r.accountRepository.ListAllWithFilters(ctx, platform, kind, status, search, groupID, privacy)
}

type oauthPoolEvidenceFixture struct {
	t      *testing.T
	repo   *oauthPoolEvidenceAccounts
	ops    *service.AccountOpsService
	cfg    service.OAuthAutoConfig
	oauth  []*service.Account
	target *service.Account
}

func newOAuthPoolEvidenceFixture(t *testing.T, count int) *oauthPoolEvidenceFixture {
	t.Helper()
	ctx := t.Context()
	f := &oauthPoolEvidenceFixture{t: t, repo: &oauthPoolEvidenceAccounts{accountRepository: newAccountRepositoryWithSQL(testEntClient(t), integrationDB, nil)}}
	originals := map[string]sql.NullString{}
	for _, key := range []string{service.SettingKeyOAuthAutoConfig, oauthPoolStateKey} {
		var value sql.NullString
		err := integrationDB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=$1", key).Scan(&value)
		require.True(t, err == nil || errors.Is(err, sql.ErrNoRows))
		originals[key] = value
	}
	t.Cleanup(func() {
		for key, value := range originals {
			if value.Valid {
				_, err := integrationDB.Exec("INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value.String)
				require.NoError(t, err)
			} else {
				_, err := integrationDB.Exec("DELETE FROM settings WHERE key=$1", key)
				require.NoError(t, err)
			}
		}
		accounts := append([]*service.Account{}, f.oauth...)
		if f.target != nil {
			accounts = append(accounts, f.target)
		}
		for _, a := range accounts {
			for _, query := range []string{"DELETE FROM account_schedulable_timer_audit WHERE account_id=$1", "DELETE FROM account_schedulable_timers WHERE account_id=$1", "DELETE FROM scheduler_outbox WHERE account_id=$1", "DELETE FROM accounts WHERE id=$1"} {
				_, err := integrationDB.Exec(query, a.ID)
				require.NoError(t, err)
			}
		}
	})
	for i := 0; i < count; i++ {
		f.oauth = append(f.oauth, mustCreateAccount(t, testEntClient(t), &service.Account{Name: fmt.Sprintf("pool-evidence-oauth-%d", i), Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Concurrency: 1}))
	}
	f.target = mustCreateAccount(t, testEntClient(t), &service.Account{Name: "pool-evidence-backup", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Concurrency: 1})
	_, err := integrationDB.ExecContext(ctx, "UPDATE accounts SET schedulable=false WHERE id=$1", f.target.ID)
	require.NoError(t, err)
	f.cfg = service.DefaultOAuthAutoConfig()
	f.cfg.Revision = "pool-evidence-fixture"
	f.cfg.OpenAIAPIKeyFallback.Enabled = true
	f.cfg.OpenAIAPIKeyFallback.AccountIDs = []int64{f.target.ID}
	ids := []int64{}
	for _, a := range f.oauth {
		ids = append(ids, a.ID)
	}
	f.cfg.OpenAIAPIKeyFallback.PoolPolicy = &service.OAuthPoolPolicy{Scope: "accounts", OAuthIDs: ids, CapacityEnabled: true, CapacityMode: "quota", Combination: "any", MinimumSamples: 1, RecoveryAction: "keep", RecoveryAvailable: 1, PauseMinutes: 5, Timezone: "UTC"}
	f.ops = service.NewAccountOpsService(NewSettingRepository(testEntClient(t)), nil, nil)
	f.ops.SetNotificationDependencies(f.repo, nil, false, "UTC")
	f.save()
	_, err = integrationDB.ExecContext(ctx, "DELETE FROM settings WHERE key=$1", oauthPoolStateKey)
	require.NoError(t, err)
	return f
}

func (f *oauthPoolEvidenceFixture) save() {
	f.t.Helper()
	require.NoError(f.t, service.ValidateOAuthAutoConfig(f.cfg))
	raw, err := json.Marshal(f.cfg)
	require.NoError(f.t, err)
	_, err = integrationDB.ExecContext(f.t.Context(), "INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value", service.SettingKeyOAuthAutoConfig, string(raw))
	require.NoError(f.t, err)
}

func (f *oauthPoolEvidenceFixture) cycle() *service.OAuthPoolState {
	f.t.Helper()
	// Recreate both objects on every sample: observations, ownership and stable
	// intervals must survive a process restart, not live in an in-memory stub.
	f.repo.accountRepository = newAccountRepositoryWithSQL(testEntClient(f.t), integrationDB, nil)
	f.ops = service.NewAccountOpsService(NewSettingRepository(testEntClient(f.t)), nil, nil)
	f.ops.SetNotificationDependencies(f.repo, nil, false, "UTC")
	cfg, err := f.ops.GetOAuthAutoConfig(f.t.Context())
	require.NoError(f.t, err)
	f.ops.EvaluateOAuthPoolForTesting(f.t.Context(), cfg)
	require.Empty(f.t, f.ops.OpenAIAPIKeyFallbackStatus().LastErrorCategory)
	state, err := f.repo.LoadOAuthPoolState(f.t.Context())
	require.NoError(f.t, err)
	return state
}

func (f *oauthPoolEvidenceFixture) write(at time.Time, fields map[string]any) {
	f.t.Helper()
	fields["codex_usage_updated_at"] = at.UTC().Format(time.RFC3339Nano)
	applied, err := f.repo.UpdateCodexUsageSnapshot(f.t.Context(), f.oauth[0].ID, fields)
	require.NoError(f.t, err)
	require.True(f.t, applied)
}

func (f *oauthPoolEvidenceFixture) targetOpen() bool {
	f.t.Helper()
	a, err := f.repo.GetByID(f.t.Context(), f.target.ID)
	require.NoError(f.t, err)
	return a.Schedulable
}

func TestOAuthPoolEvidenceFieldVersionsPostgres(t *testing.T) {
	for _, name := range []string{"stale_5h_partial_7d", "fresh_5h", "missing_version", "invalid_version", "legacy_unversioned", "relative_reset_elapsed", "relative_reset_future", "relative_reset_missing_version"} {
		t.Run(name, func(t *testing.T) {
			f := newOAuthPoolEvidenceFixture(t, 1)
			now := time.Now().UTC().Add(-2 * time.Second)
			old := now.Add(-30 * time.Minute)
			f.write(old, map[string]any{"codex_5h_used_percent": 100, "codex_5h_reset_at": now.Add(time.Hour).Format(time.RFC3339Nano)})
			partial := map[string]any{"codex_7d_used_percent": 20, "codex_7d_window_minutes": 10080, "codex_7d_reset_at": now.Add(24 * time.Hour).Format(time.RFC3339Nano)}
			f.write(now, partial)
			// A retried/coalesced write retains the 5h field's older generation.
			f.write(now.Add(time.Millisecond), map[string]any{"codex_5h_used_percent": 100, service.CodexUsageFieldVersionsKey: map[string]any{"codex_5h_used_percent": strconv.FormatInt(old.UnixNano(), 10)}})
			a, err := f.repo.GetByID(t.Context(), f.oauth[0].ID)
			require.NoError(t, err)
			require.Equal(t, strconv.FormatInt(old.UnixNano(), 10), a.Extra[service.CodexUsageFieldVersionsKey].(map[string]any)["codex_5h_used_percent"])
			wantOpen := false
			switch name {
			case "fresh_5h", "missing_version", "invalid_version", "legacy_unversioned":
				f.write(now.Add(-time.Second), map[string]any{"codex_5h_used_percent": 100})
				wantOpen = name == "fresh_5h" || name == "legacy_unversioned"
				var query string
				switch name {
				case "missing_version":
					query = "UPDATE accounts SET extra=extra #- '{codex_usage_field_versions,codex_5h_used_percent}' WHERE id=$1"
				case "invalid_version":
					query = `UPDATE accounts SET extra=jsonb_set(extra,'{codex_usage_field_versions,codex_5h_used_percent}','"invalid"'::jsonb) WHERE id=$1`
				case "legacy_unversioned":
					query = "UPDATE accounts SET extra=extra-'codex_usage_field_versions' WHERE id=$1"
				}
				if query != "" {
					_, err = integrationDB.ExecContext(t.Context(), query, f.oauth[0].ID)
					require.NoError(t, err)
				}
			case "relative_reset_elapsed", "relative_reset_future", "relative_reset_missing_version":
				_, err = integrationDB.ExecContext(t.Context(), "UPDATE accounts SET extra=extra-'codex_5h_reset_at' WHERE id=$1", f.oauth[0].ID)
				require.NoError(t, err)
				f.write(now.Add(-time.Second), map[string]any{
					"codex_5h_used_percent": 100, "codex_5h_reset_after_seconds": 600,
					service.CodexUsageFieldVersionsKey: map[string]any{"codex_5h_reset_after_seconds": strconv.FormatInt(old.UnixNano(), 10)},
				})
				if name == "relative_reset_future" {
					f.write(now, map[string]any{"codex_5h_reset_after_seconds": 600})
					wantOpen = true
				} else if name == "relative_reset_missing_version" {
					_, err = integrationDB.ExecContext(t.Context(), "UPDATE accounts SET extra=extra #- '{codex_usage_field_versions,codex_5h_reset_after_seconds}' WHERE id=$1", f.oauth[0].ID)
					require.NoError(t, err)
				}
			}
			state := f.cycle()
			if wantOpen {
				require.Equal(t, 1, state.Observation.Exhausted)
			} else {
				require.Zero(t, state.Observation.Exhausted, "R1: retained 5h evidence must not authorize exhaustion")
			}
			require.Equal(t, wantOpen, f.targetOpen(), "real partial snapshot -> observer -> planner -> durable execution")
		})
	}
}

func (f *oauthPoolEvidenceFixture) available(count int) {
	f.t.Helper()
	for i, a := range f.oauth {
		_, err := integrationDB.ExecContext(f.t.Context(), "UPDATE accounts SET schedulable=$2 WHERE id=$1", a.ID, i < count)
		require.NoError(f.t, err)
	}
}

func (f *oauthPoolEvidenceFixture) runDue() accounttimer.Snapshot {
	f.t.Helper()
	// Only remove the worker's retry delay; never write runtime phase,
	// observations, ownership, execute_at, status or the close/pause reason.
	_, err := integrationDB.ExecContext(f.t.Context(), "UPDATE account_schedulable_timers SET next_attempt_at=execute_at WHERE account_id=$1 AND status='pending'", f.target.ID)
	require.NoError(f.t, err)
	store := &accounttimer.Store{DB: integrationDB}
	require.NoError(f.t, store.RunDue(f.t.Context()))
	snapshot, err := store.List(f.t.Context(), f.target.ID)
	require.NoError(f.t, err)
	return snapshot
}

func TestOAuthPoolRecoveryRevalidatesStableEvidencePostgres(t *testing.T) {
	for _, action := range []string{"disable", "pause"} {
		for _, interruption := range []string{"hysteresis", "unknown_then_hysteresis"} {
			t.Run(action+"/"+interruption, func(t *testing.T) {
				f := newOAuthPoolEvidenceFixture(t, 2)
				p := f.cfg.OpenAIAPIKeyFallback.PoolPolicy
				p.CapacityMode, p.RecoveryAction, p.RecoveryAvailable, p.RecoverySeconds = "available", action, 2, 1
				f.save()
				f.available(0)
				state := f.cycle()
				require.True(t, state.Active)
				require.True(t, f.targetOpen())
				require.Contains(t, state.Owned, f.target.ID)
				f.available(2)
				f.cycle()
				time.Sleep(1100 * time.Millisecond)
				state = f.cycle()
				require.False(t, state.Active)
				require.Equal(t, "scheduled", state.History[len(state.History)-1].Result)
				if interruption == "unknown_then_hysteresis" {
					f.repo.inventoryUnavailable = true
					state = f.cycle()
					require.Equal(t, "unknown", state.Phase)
					f.runDue()
					require.True(t, f.targetOpen(), "unknown must defer the existing close")
					f.repo.inventoryUnavailable = false
				}
				f.available(1)
				state = f.cycle()
				require.Equal(t, "watching", state.Phase)
				snapshot := f.runDue()
				require.True(t, f.targetOpen(), "R2: hysteresis must revoke the queued close permission")
				for _, task := range snapshot.Tasks {
					require.Equal(t, "pending", task.Status)
					require.Zero(t, task.Attempts, "evidence deferral is not a failed write")
				}
				f.available(2)
				state = f.cycle()
				require.NotNil(t, state.Since)
				f.runDue()
				require.True(t, f.targetOpen(), "R2: reaching recovery threshold must rebuild the stable interval")
				time.Sleep(1100 * time.Millisecond)
				f.cycle()
				snapshot = f.runDue()
				require.False(t, f.targetOpen(), "a newly stable observation releases the same queued close")
				var closeTask, openTask *accounttimer.Task
				for i := range snapshot.Tasks {
					task := &snapshot.Tasks[i]
					if task.Action == "close" {
						closeTask = task
					} else {
						openTask = task
					}
				}
				require.NotNil(t, closeTask)
				require.Equal(t, "executed", closeTask.Status)
				require.NotNil(t, closeTask.ActualAt)
				require.Equal(t, int64(1), closeTask.Version, "resume the original task without rescheduling")
				if action == "pause" {
					require.NotNil(t, openTask)
					require.True(t, openTask.ExecuteAt.Equal(closeTask.ActualAt.Add(time.Duration(p.PauseMinutes)*time.Minute)))
					store := &accounttimer.Store{DB: integrationDB, Now: func() time.Time { return openTask.ExecuteAt }}
					require.NoError(t, store.RunDue(t.Context()))
					require.True(t, f.targetOpen(), "the original paired reopen still owns the close")
				} else {
					require.Nil(t, openTask)
				}
			})
		}
	}
}
