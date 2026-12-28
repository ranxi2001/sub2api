package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	dbaccountgroup "github.com/Wei-Shaw/sub2api/ent/accountgroup"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var _ service.ProviderHoldRepository = (*accountRepository)(nil)

func legacyProviderMemberID(account *service.Account) int64 {
	if account == nil {
		return 0
	}
	provenance, _ := account.Extra["provider_binding"].(map[string]any)
	value := provenance["provider_id"]
	if value == nil {
		return 0
	}
	text, ok := value.(string)
	if !ok {
		raw, err := json.Marshal(value)
		if err != nil {
			return 0
		}
		text = string(raw)
	}
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != text {
		return 0
	}
	return id
}

// A hold waiting on a membership writer must retry its serializable snapshot
// after the writer commits. A row lock alone leaves the provider row version
// unchanged and permits that snapshot to miss the membership write.
func lockProviderForMembershipChange(ctx context.Context, client *dbent.Client, providerID int64) (sql.NullString, error) {
	var hold sql.NullString
	err := scanSingleRow(ctx, client, "UPDATE mature_providers SET hold=hold WHERE id=$1 RETURNING hold::text", []any{providerID}, &hold)
	return hold, err
}

// Legacy imports and duplicates can join an upstream through their saved
// provenance alone. Resolve its current state before acquiring group locks.
func lockLegacyProviderHold(ctx context.Context, client *dbent.Client, account *service.Account) (json.RawMessage, error) {
	id := legacyProviderMemberID(account)
	if id == 0 {
		return nil, nil
	}
	hold, err := lockProviderForMembershipChange(ctx, client, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || !hold.Valid {
		return nil, err
	}
	return json.RawMessage(hold.String), nil
}

func (r *accountRepository) SetProviderHold(ctx context.Context, providerID int64, held, confirm bool) ([]service.ProviderHoldGroup, error) {
	// Independent provider holds can compete for the same group's last backup.
	// Recheck availability on a new snapshot if PostgreSQL finds that conflict.
	for attempt := 0; ; attempt++ {
		groups, err := r.setProviderHold(ctx, providerID, held, confirm)
		var pgErr *pq.Error
		if attempt >= 2 || !errors.As(err, &pgErr) || pgErr.Code != "40001" {
			return groups, err
		}
	}
}

func (r *accountRepository) setProviderHold(ctx context.Context, providerID int64, held, confirm bool) ([]service.ProviderHoldGroup, error) {
	tx, err := r.client.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	var current []byte
	if err = scanSingleRow(ctx, client, "SELECT hold FROM mature_providers WHERE id=$1 FOR NO KEY UPDATE", []any{providerID}, &current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrMatureProviderNotFound
		}
		return nil, err
	}
	if held == (len(current) != 0) {
		return nil, nil
	}
	ids, err := providerHoldMemberIDs(ctx, client, providerID)
	if err != nil {
		return nil, err
	}
	var state *string
	if held {
		if !confirm {
			groups, err := r.accountTransactionScope(dbent.NewTxContext(ctx, tx)).groupsEmptiedByProviderHold(ctx, ids)
			if err != nil {
				return nil, err
			}
			if len(groups) > 0 {
				return groups, service.ErrProviderHoldEmptiesGroups
			}
		}
		raw, err := json.Marshal(service.ProviderHold{ProviderID: providerID, Reason: "manual", HeldAt: time.Now().UTC()})
		if err != nil {
			return nil, err
		}
		value := string(raw)
		state = &value
	}
	if _, err = client.ExecContext(ctx, "UPDATE mature_providers SET hold=$2::jsonb WHERE id=$1", providerID, state); err != nil {
		return nil, err
	}
	changed, err := writeProviderAccountHold(ctx, client, ids, state)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	r.syncProviderHoldAccounts(ctx, changed)
	return nil, nil
}

func providerHoldMemberIDs(ctx context.Context, sqlq sqlExecutor, providerID int64) ([]int64, error) {
	rows, err := sqlq.QueryContext(ctx, `SELECT account_id FROM (`+providerMembership+`) m WHERE provider_id=$1 ORDER BY account_id`, providerID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *accountRepository) groupsEmptiedByProviderHold(ctx context.Context, memberIDs []int64) ([]service.ProviderHoldGroup, error) {
	members, err := r.GetByIDs(ctx, memberIDs)
	if err != nil {
		return nil, err
	}
	paused, err := performancePaused(ctx, r.sql, memberIDs)
	if err != nil {
		return nil, err
	}
	groups := make(map[int64]*service.Group)
	for _, account := range members {
		account.PerformancePaused = account.PerformancePaused || paused[account.ID]
		for _, group := range account.Groups {
			if account.CanScheduleInProviderGroup(group) {
				groups[group.ID] = group
			}
		}
	}
	if len(groups) == 0 {
		return nil, nil
	}
	groupIDs := make([]int64, 0, len(groups))
	for id := range groups {
		groupIDs = append(groupIDs, id)
	}
	ids, err := r.client.Account.Query().Where(
		dbaccount.DeletedAtIsNil(),
		dbaccount.StatusEQ(service.StatusActive),
		dbaccount.SchedulableEQ(true),
		dbaccount.IDNotIn(memberIDs...),
		dbaccount.HasAccountGroupsWith(dbaccountgroup.GroupIDIn(groupIDs...)),
	).IDs(ctx)
	if err != nil {
		return nil, err
	}
	backups, err := r.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	paused, err = performancePaused(ctx, r.sql, ids)
	if err != nil {
		return nil, err
	}
	for _, account := range backups {
		account.PerformancePaused = account.PerformancePaused || paused[account.ID]
		for _, groupID := range account.GroupIDs {
			if group := groups[groupID]; group != nil && account.CanScheduleInProviderGroup(group) {
				delete(groups, groupID)
			}
		}
	}
	var emptied []service.ProviderHoldGroup
	slices.Sort(groupIDs)
	for _, id := range groupIDs {
		if group := groups[id]; group != nil {
			emptied = append(emptied, service.ProviderHoldGroup{ID: group.ID, Name: group.Name})
		}
	}
	return emptied, nil
}

// The scheduler event and account marker share one database write. Extra is
// merged at the row so concurrent account edits preserve unrelated values.
func writeProviderAccountHold(ctx context.Context, sqlq sqlExecutor, ids []int64, state *string) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := sqlq.QueryContext(ctx, `WITH changed AS (
		UPDATE accounts SET extra=CASE WHEN $2::jsonb IS NULL
			THEN COALESCE(extra,'{}'::jsonb)-'provider_hold'
			ELSE jsonb_set(COALESCE(extra,'{}'::jsonb),'{provider_hold}',$2::jsonb,true) END,
			updated_at=clock_timestamp()
		WHERE id=ANY($1) AND deleted_at IS NULL AND extra->'provider_hold' IS DISTINCT FROM $2::jsonb
		RETURNING id)
		INSERT INTO scheduler_outbox(event_type,account_id,group_id,payload)
		SELECT $3,id,NULL,NULL FROM changed RETURNING account_id`,
		pq.Array(ids), state, service.SchedulerOutboxEventAccountChanged)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var changed []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		changed = append(changed, id)
	}
	return changed, rows.Err()
}

func (r *accountRepository) syncProviderHoldAccounts(ctx context.Context, ids []int64) {
	if len(ids) == 0 {
		return
	}
	refresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	r.syncSchedulerAccountSnapshots(refresh, ids)
}

func (r *accountRepository) syncProviderHoldAccountsAfterCommit(ctx context.Context, ids []int64) {
	if len(ids) == 0 {
		return
	}
	service.AfterAccountCommit(ctx, func(ctx context.Context) {
		r.syncProviderHoldAccounts(ctx, ids)
	})
}
