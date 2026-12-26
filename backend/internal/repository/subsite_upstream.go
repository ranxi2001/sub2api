package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.CommissionStore = (*subsiteRepository)(nil)

func (repo *subsiteRepository) ConfigureUpstream(ctx context.Context, site int64, mode string, account int64) error {
	if (mode != "resale" && mode != "self") || account < 0 || (mode == "resale" && account != 0) {
		return service.ErrTeamInvalidInput
	}
	tx, err := repo.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = subsiteAffected(tx.ExecContext(ctx, `UPDATE subsites SET rebate_mode=$2,updated_at=now() WHERE id=$1 AND status='active'`, site, mode)); err != nil {
		return err
	}
	if account > 0 {
		err = subsiteAffected(tx.ExecContext(ctx, `UPDATE accounts SET upstream_subsite_id=$1,updated_at=now() WHERE id=$2 AND deleted_at IS NULL AND
 (upstream_subsite_id=$1 OR (upstream_subsite_id IS NULL AND NOT EXISTS(SELECT 1 FROM account_groups WHERE account_id=$2)))`, site, account))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (repo *subsiteRepository) CreateUpstreamGroup(ctx context.Context, site, owner, account int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 70 || account <= 0 {
		return service.ErrTeamInvalidInput
	}
	tx, err := repo.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var platform string
	err = tx.QueryRowContext(ctx, `SELECT a.platform FROM subsites s JOIN accounts a ON a.upstream_subsite_id=s.id
 WHERE s.id=$1 AND s.owner_user_id=$2 AND s.status='active' AND s.rebate_mode='self' AND a.id=$3 AND a.deleted_at IS NULL AND a.status='active' FOR UPDATE`, site, owner, account).Scan(&platform)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrSubsiteForbidden
	}
	if err != nil {
		return err
	}
	var group int64
	err = tx.QueryRowContext(ctx, `INSERT INTO groups(name,platform,is_exclusive,upstream_subsite_id,subsite_distributable) VALUES('site-'||$1::bigint||'-'||$2,$3,true,$1,false) RETURNING id`, site, name, platform).Scan(&group)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO account_groups(account_id,group_id) VALUES($1,$2)`, account, group); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO subsite_groups(subsite_id,group_id,display_name) VALUES($1,$2,$3)`, site, group, name); err != nil {
		return err
	}
	if err = enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventGroupChanged, nil, &group, nil); err != nil {
		return err
	}
	if err = enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountGroupsChanged, &account, nil, buildSchedulerGroupPayload([]int64{group})); err != nil {
		return err
	}
	return tx.Commit()
}
