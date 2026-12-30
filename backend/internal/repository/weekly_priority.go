package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"time"
)

// Only a timer (actor=0) or an explicit admin save may adjust priorities.
func (r *accountRepository) WeeklyPriority(ctx context.Context, c *service.WeeklyConfig, actor int64) (service.WeeklyPanel, error) {
	p := service.WeeklyPanel{Accounts: []service.WeeklyAccount{}}
	db, ok := r.sql.(*sql.DB)
	if !ok {
		return p, errors.New("weekly db unavailable")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer func() { _ = tx.Rollback() }()
	var state []byte
	err = tx.QueryRowContext(ctx, "SELECT state FROM weekly_priority WHERE id=1 FOR UPDATE").Scan(&state)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(state, &p.WeeklyState); err != nil {
		return p, err
	}
	if actor == 0 && !p.Enabled {
		return p, nil
	}
	if c != nil {
		if actor <= 0 || c.Revision != p.Revision {
			return p, service.ErrWeekly
		}
		if !c.Enabled {
			p.Enabled = false
		} else {
			if c.Primary <= 0 || c.Backup <= 0 || c.Primary == c.Backup || c.Threshold < 1 || c.Threshold > 100 {
				return p, service.ErrWeekly
			}
			if p.Primary != c.Primary || p.Backup != c.Backup || p.Threshold != c.Threshold {
				p.Until = nil
				p.Changed = nil
				p.Transition = ""
			}
			p.WeeklyConfig = *c
		}
		p.Revision++
	}
	query := `SELECT id,name,priority,coalesce(extra->>'codex_7d_used_percent',''),coalesce(extra->>'codex_7d_reset_at',''),coalesce(extra->>'codex_usage_updated_at',''),coalesce(extra->>'auto_pause_7d_threshold','') FROM accounts WHERE platform='openai' AND type='oauth' AND deleted_at IS NULL`
	var args []any
	if actor == 0 {
		query += " AND id IN ($1,$2)"
		args = []any{p.Primary, p.Backup}
	}
	query += " ORDER BY id"
	if actor == 0 {
		query += " FOR UPDATE"
	} else if c != nil && c.Enabled {
		// Lock only the selected pair, then return all choices to the dialog.
		locked, lockErr := tx.QueryContext(ctx, "SELECT id FROM accounts WHERE id IN ($1,$2) ORDER BY id FOR UPDATE", p.Primary, p.Backup)
		if lockErr != nil {
			return p, lockErr
		}
		for locked.Next() {
		}
		if err := locked.Err(); err != nil {
			return p, err
		}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return p, err
	}
	defer func() { _ = rows.Close() }()
	var primary, backup *service.WeeklyAccount
	for rows.Next() {
		var a service.WeeklyAccount
		if err = rows.Scan(&a.ID, &a.Name, &a.Priority, &a.Used, &a.Reset, &a.Updated, &a.Pause); err != nil {
			return p, err
		}
		p.Accounts = append(p.Accounts, a)
	}
	if err = rows.Err(); err != nil {
		return p, err
	}
	if actor > 0 && c == nil {
		return p, nil
	}
	for i := range p.Accounts {
		a := &p.Accounts[i]
		if a.ID == p.Primary {
			primary = a
		}
		if a.ID == p.Backup {
			backup = a
		}
	}
	now := time.Now().UTC()
	target := 0
	if p.Enabled && (primary == nil || backup == nil) {
		if c != nil {
			return p, service.ErrWeekly
		}
		p.Checked = &now
		p.Reason = "账号不可用，暂停调整"
	} else if !p.Enabled {
		p.Target(service.WeeklyAccount{}, now)
	} else {
		target = p.Target(*primary, now)
	}
	var changed []int64
	if target > 0 {
		for _, a := range []*service.WeeklyAccount{primary, backup} {
			want := 1
			if a == backup {
				want = target
			}
			if a.Priority == want {
				continue
			}
			if _, err = tx.ExecContext(ctx, "UPDATE accounts SET priority=$1,updated_at=now() WHERE id=$2", want, a.ID); err != nil {
				return p, err
			}
			if err = enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountChanged, &a.ID, nil, nil); err != nil {
				return p, err
			}
			changed = append(changed, a.ID)
			a.Priority = want
		}
		if len(changed) > 0 {
			p.Changed = &now
			p.Transition = fmt.Sprintf("%s · #%d → 1，#%d → %d", p.Reason, p.Primary, p.Backup, target)
		}
	}
	data, err := json.Marshal(p.WeeklyState)
	if err != nil {
		return p, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE weekly_priority SET state=$1,actor_id=CASE WHEN $2::bigint>0 THEN $2 ELSE actor_id END,saved_at=CASE WHEN $2::bigint>0 THEN now() ELSE saved_at END WHERE id=1`, string(data), actor)
	if err != nil {
		return p, err
	}
	if err = tx.Commit(); err != nil {
		return p, err
	}
	for _, id := range changed {
		r.syncSchedulerAccountSnapshotDetached(ctx, id)
	}
	return p, nil
}
