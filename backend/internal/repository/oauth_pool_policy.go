package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/accounttimer"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const oauthPoolStateKey = "smart_ops_oauth_pool_runtime"

func (r *accountRepository) LoadOAuthPoolState(ctx context.Context) (*service.OAuthPoolState, error) {
	rows, err := r.sql.QueryContext(ctx, "SELECT value FROM settings WHERE key=$1", oauthPoolStateKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, sql.ErrNoRows
	}
	var raw string
	if err := rows.Scan(&raw); err != nil {
		return nil, err
	}
	var state service.OAuthPoolState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return nil, err
	}
	return &state, nil
}

// Lock configuration before runtime state, then accounts in ID order. The state,
// ownership timestamps, native timers and outbox events commit together.
func (r *accountRepository) RunOAuthPoolCycle(ctx context.Context, cfg service.OAuthAutoConfig, plan func(*service.OAuthPoolState) []service.OAuthPoolAction) (*service.OAuthPoolState, error) {
	db, ok := r.sql.(*sql.DB)
	if !ok {
		return nil, errors.New("pool scheduler needs a database transaction")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var raw string
	if err = tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=$1 FOR SHARE", service.SettingKeyOAuthAutoConfig).Scan(&raw); err != nil {
		return nil, err
	}
	var saved service.OAuthAutoConfig
	if err = json.Unmarshal([]byte(raw), &saved); err != nil {
		return nil, err
	}
	if saved.Revision != cfg.Revision || saved.OpenAIAPIKeyFallback.PoolPolicy == nil {
		return nil, errors.New("pool policy changed")
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES($1,'{}') ON CONFLICT(key) DO NOTHING", oauthPoolStateKey); err != nil {
		return nil, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=$1 FOR UPDATE", oauthPoolStateKey).Scan(&raw); err != nil {
		return nil, err
	}
	var state service.OAuthPoolState
	if err = json.Unmarshal([]byte(raw), &state); err != nil {
		return nil, err
	}
	actions := plan(&state)
	now := time.Now().UTC().Truncate(time.Microsecond)
	changed := []int64{}
	slices.SortFunc(actions, func(a, b service.OAuthPoolAction) int {
		if a.AccountID < b.AccountID {
			return -1
		}
		if a.AccountID > b.AccountID {
			return 1
		}
		return 0
	})
	p := cfg.OpenAIAPIKeyFallback.PoolPolicy
	for _, action := range actions {
		if !cfg.OpenAIAPIKeyFallback.Enabled || p.ObserveOnly || !slices.Contains(cfg.OpenAIAPIKeyFallback.AccountIDs, action.AccountID) {
			continue
		}
		var stamp time.Time
		var eligible, open bool
		err = tx.QueryRowContext(ctx, `SELECT updated_at,schedulable,deleted_at IS NULL AND platform='openai' AND type='apikey' AND status='active' AND parent_account_id IS NULL AND (expires_at IS NULL OR expires_at>NOW()) FROM accounts WHERE id=$1 FOR UPDATE`, action.AccountID).Scan(&stamp, &open, &eligible)
		result := "changed"
		if errors.Is(err, sql.ErrNoRows) {
			result = "missing"
		} else if err != nil {
			return nil, err
		} else if !eligible {
			result = "ineligible"
		} else if !stamp.Equal(action.Expected) {
			result = "manual_override"
		}
		if result == "changed" && action.Action != "open" {
			owner, ok := state.Owned[action.AccountID]
			if !ok || !owner.Equal(action.Expected) {
				result = "manual_override"
			}
		}
		if result == "changed" {
			// Emergency opening supersedes this panel's paired tasks only.
			if action.Action == "open" {
				_, err = tx.ExecContext(ctx, `WITH cancelled AS (
     UPDATE account_schedulable_timers SET status='cancelled',version=version+1,actual_at=$2
     WHERE account_id=$1 AND status='pending' AND (reason LIKE 'oauth_initial:%' OR reason LIKE 'oauth_pool:%') RETURNING *)
     INSERT INTO account_schedulable_timer_audit(account_id,action,version,actor_id,execute_at,timezone,actual_at,result,reason,recurrence,daily_time)
     SELECT account_id,action,version-1,0,execute_at,timezone,$2,'cancelled','pool_fallback_active',recurrence,daily_time FROM cancelled`, action.AccountID, now)
				if err != nil {
					return nil, err
				}
			}
			var pending bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account_schedulable_timers WHERE account_id=$1 AND status='pending')`, action.AccountID).Scan(&pending); err != nil {
				return nil, err
			}
			if pending {
				result = "pending_task"
			}
		}
		if result == "changed" && action.Action == "open" {
			if open {
				result = "already_open"
			} else {
				if _, err = tx.ExecContext(ctx, "UPDATE accounts SET schedulable=TRUE,updated_at=$2 WHERE id=$1", action.AccountID, now); err != nil {
					return nil, err
				}
				if err = enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountChanged, &action.AccountID, nil, nil); err != nil {
					return nil, err
				}
				state.Owned[action.AccountID] = now
				state.LastAction = &now
				changed = append(changed, action.AccountID)
			}
		} else if result == "changed" {
			if !open {
				result = "manual_override"
			} else {
				disposition := accounttimer.OAuthDispositionConfig{Enabled: true, Scope: "accounts", AccountIDs: []int64{action.AccountID}, Action: action.Action, PauseMinutes: p.PauseMinutes, Timezone: p.Timezone}
				if err = accounttimer.SchedulePoolRecovery(ctx, tx, disposition, state.PolicyKey, action.Expected, now); err != nil {
					return nil, err
				}
				result = "scheduled"
				state.LastAction = &now
			}
		}
		if action.Action == "open" {
			state.Handled[action.AccountID] = true
		} else {
			delete(state.Owned, action.AccountID)
		}
		state.History = append(state.History, service.OAuthPoolEvent{At: now, AccountID: action.AccountID, Action: action.Action, Result: result})
	}
	// Cancel only this feature's tasks when explicitly requested, never manual timers.
	if p.CancelPending {
		_, err = tx.ExecContext(ctx, `WITH cancelled AS (
   UPDATE account_schedulable_timers SET status='cancelled',version=version+1,actual_at=$1
   WHERE status='pending' AND reason LIKE 'oauth_pool:%' AND (NOT $2 OR reason NOT LIKE $3) RETURNING *)
   INSERT INTO account_schedulable_timer_audit(account_id,action,version,actor_id,execute_at,timezone,actual_at,result,reason,recurrence,daily_time)
   SELECT account_id,action,version-1,0,execute_at,timezone,$1,'cancelled','pool_policy_changed',recurrence,daily_time FROM cancelled`, now, cfg.OpenAIAPIKeyFallback.Enabled, "oauth_pool:"+state.PolicyKey+":%")
		if err != nil {
			return nil, err
		}
	}
	if len(state.History) > 100 {
		state.History = state.History[len(state.History)-100:]
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE settings SET value=$2,updated_at=NOW() WHERE key=$1", oauthPoolStateKey, string(data)); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("pool cycle commit: %w", err)
	}
	for _, id := range changed {
		r.syncSchedulerAccountSnapshotDetached(ctx, id)
	}
	return &state, nil
}
