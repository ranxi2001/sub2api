package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

type SupplierBindRule struct {
	Platform     string  `json:"platform" binding:"required"`
	ModelPattern string  `json:"model_pattern"`
	GroupIDs     []int64 `json:"group_ids" binding:"required,dive,gt=0"`
}

type SupplierBindingSettings struct {
	Rules     []SupplierBindRule `json:"rules" binding:"required,dive"`
	Overrides map[int64][]int64  `json:"overrides" binding:"required,dive,keys,gt=0,endkeys,required,dive,gt=0"`
}

type supplierBindingTx interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func LoadSupplierBindings(ctx context.Context, tx supplierBindingTx) (SupplierBindingSettings, error) {
	var settings SupplierBindingSettings
	rows, err := tx.QueryContext(ctx, `SELECT key,value FROM settings WHERE key IN ('supplier_auto_bind_rules','supplier_auto_bind_overrides') ORDER BY key FOR SHARE`)
	if err != nil {
		return settings, err
	}
	defer func() { _ = rows.Close() }()
	settings.Rules = []SupplierBindRule{}
	settings.Overrides = map[int64][]int64{}
	for rows.Next() {
		var key string
		var value []byte
		if err := rows.Scan(&key, &value); err != nil {
			return settings, err
		}
		if key == "supplier_auto_bind_rules" {
			err = json.Unmarshal(value, &settings.Rules)
		} else {
			err = json.Unmarshal(value, &settings.Overrides)
		}
		if err != nil {
			return settings, err
		}
	}
	return settings, rows.Err()
}

func (settings SupplierBindingSettings) Save(ctx context.Context, tx *sql.Tx) error {
	rules, err := json.Marshal(settings.Rules)
	if err != nil {
		return err
	}
	overrides, err := json.Marshal(settings.Overrides)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES ('supplier_auto_bind_overrides',$1),('supplier_auto_bind_rules',$2)
 ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=NOW()`, string(overrides), string(rules))
	if err != nil {
		return err
	}
	return settings.BindUnbound(ctx, tx, 0)
}

func (settings SupplierBindingSettings) targets(supplierID int64, platform string, models map[string]json.RawMessage) []int64 {
	ids, override := settings.Overrides[supplierID]
	if !override {
		for _, rule := range settings.Rules {
			if rule.Platform != platform {
				continue
			}
			match := rule.ModelPattern == ""
			for model := range models {
				if strings.HasPrefix(model, rule.ModelPattern) {
					match = true
					break
				}
			}
			if match {
				ids = append(ids, rule.GroupIDs...)
			}
		}
	}
	unique := make(map[int64]bool, len(ids))
	result := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !unique[id] {
			unique[id] = true
			result = append(result, id)
		}
	}
	sort.Slice(result, func(left, right int) bool { return result[left] < result[right] })
	return result
}

type SupplierBindingSkip struct {
	GroupID int64  `json:"group_id"`
	Reason  string `json:"reason"`
}

type supplierBindingResult struct {
	At            time.Time             `json:"at"`
	BoundGroupIDs []int64               `json:"bound_group_ids"`
	Skipped       []SupplierBindingSkip `json:"skipped"`
}

func (settings SupplierBindingSettings) ApplySupplierDefaultRate(ctx context.Context, tx *sql.Tx, supplierID int64, rate *float64, active bool) error {
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.supplier_actor',$1,true)`, strconv.FormatInt(SupplierActor(ctx), 10)); err != nil {
		return err
	}
	if rate == nil {
		_, err := tx.ExecContext(ctx, `WITH pending AS (
 UPDATE accounts SET supplier_review_status='pending',schedulable=false,supplier_reviewed_at=NULL,supplier_reviewed_by=NULL,updated_at=NOW()
 WHERE supplier_id=$1 AND deleted_at IS NULL AND NOT supplier_rate_override AND supplier_review_status='approved' RETURNING id),
 removed AS (DELETE FROM account_groups ag USING pending WHERE ag.account_id=pending.id RETURNING ag.account_id,ag.group_id)
 INSERT INTO scheduler_outbox(event_type,account_id,payload) SELECT 'account_changed',pending.id,
 jsonb_build_object('group_ids',COALESCE(jsonb_agg(removed.group_id) FILTER(WHERE removed.group_id IS NOT NULL),'[]'))
 FROM pending LEFT JOIN removed ON removed.account_id=pending.id GROUP BY pending.id`, supplierID)
		return err
	}
	_, err := tx.ExecContext(ctx, `WITH changed AS (
 UPDATE accounts SET rate_multiplier=$2,supplier_review_status='approved',
 supplier_reviewed_at=CASE WHEN supplier_review_status='pending' THEN NOW() ELSE supplier_reviewed_at END,
 supplier_reviewed_by=CASE WHEN supplier_review_status='pending' THEN $3 ELSE supplier_reviewed_by END,
 schedulable=$4 AND NOT supplier_paused AND (supplier_review_status='pending' OR schedulable),updated_at=NOW()
 WHERE supplier_id=$1 AND deleted_at IS NULL AND NOT supplier_rate_override
 AND (supplier_review_status='pending' OR (supplier_review_status='approved' AND rate_multiplier IS DISTINCT FROM $2)) RETURNING id)
 INSERT INTO scheduler_outbox(event_type,account_id) SELECT 'account_changed',id FROM changed`, supplierID, *rate, SupplierActor(ctx), active)
	if err != nil {
		return err
	}
	return settings.BindUnbound(ctx, tx, supplierID)
}

func (settings SupplierBindingSettings) BindUnbound(ctx context.Context, tx *sql.Tx, supplierID int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT a.id FROM accounts a WHERE a.supplier_id IS NOT NULL AND ($1::bigint=0 OR a.supplier_id=$1)
 AND a.supplier_review_status='approved' AND a.deleted_at IS NULL AND NOT a.supplier_paused
 AND NOT EXISTS (SELECT 1 FROM account_groups ag WHERE ag.account_id=a.id) ORDER BY a.id FOR UPDATE`, supplierID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := settings.ApplySupplierAutoBind(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

func (settings SupplierBindingSettings) ApplySupplierAutoBind(ctx context.Context, tx supplierBindingTx, accountID int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT supplier_id,platform,credentials->'model_mapping' FROM accounts
 WHERE id=$1 AND supplier_id IS NOT NULL AND supplier_review_status='approved' AND deleted_at IS NULL AND NOT supplier_paused FOR UPDATE`, accountID)
	if err != nil {
		return err
	}
	var supplierID int64
	var platform string
	var mapping []byte
	if err := scanSupplierRow(rows, &supplierID, &platform, &mapping); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	var models map[string]json.RawMessage
	if len(mapping) > 0 {
		if err := json.Unmarshal(mapping, &models); err != nil {
			return err
		}
	}
	result := supplierBindingResult{At: time.Now().UTC(), BoundGroupIDs: []int64{}, Skipped: []SupplierBindingSkip{}}
	for _, groupID := range settings.targets(supplierID, platform, models) {
		reason, err := bindSupplierGroup(ctx, tx, accountID, groupID)
		if err != nil {
			return err
		}
		if reason == "" {
			result.BoundGroupIDs = append(result.BoundGroupIDs, groupID)
		} else {
			result.Skipped = append(result.Skipped, SupplierBindingSkip{GroupID: groupID, Reason: reason})
		}
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE accounts SET extra=jsonb_set(COALESCE(extra,'{}'::jsonb),'{supplier_auto_bind}',$2::jsonb),updated_at=NOW() WHERE id=$1`, accountID, string(data))
	return err
}

func bindSupplierGroup(ctx context.Context, tx supplierBindingTx, accountID, groupID int64) (string, error) {
	if _, err := tx.ExecContext(ctx, `SAVEPOINT supplier_bind`); err != nil {
		return "", err
	}
	rows, err := tx.QueryContext(ctx, `WITH target AS (SELECT id FROM groups WHERE id=$2 AND deleted_at IS NULL FOR SHARE),
 added AS (INSERT INTO account_groups(account_id,group_id) SELECT $1,id FROM target
 WHERE NOT EXISTS (SELECT 1 FROM account_groups WHERE account_id=$1 AND group_id=$2)
 ON CONFLICT DO NOTHING RETURNING account_id,group_id),
 notified AS (INSERT INTO scheduler_outbox(event_type,account_id,payload)
 SELECT 'account_groups_changed',account_id,jsonb_build_object('group_ids',jsonb_build_array(group_id)) FROM added)
 SELECT EXISTS(SELECT 1 FROM target)`, accountID, groupID)
	var live bool
	if err == nil {
		err = scanSupplierRow(rows, &live)
	}
	var reason string
	if err != nil {
		if !strings.Contains(err.Error(), "supplier policy forbids group binding") {
			return "", err
		}
		if _, err = tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT supplier_bind`); err != nil {
			return "", err
		}
		reason = "supplier_binding_forbidden"
	} else if !live {
		reason = "group_unavailable"
	}
	_, err = tx.ExecContext(ctx, `RELEASE SAVEPOINT supplier_bind`)
	return reason, err
}
