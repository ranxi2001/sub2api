package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

type pelicanSelfTestRepository struct{ db *sql.DB }

func NewPelicanSelfTestRepository(db *sql.DB) service.PelicanSelfTestRepository {
	return &pelicanSelfTestRepository{db}
}

// Serialize retries of the same user batch only. Other batches need no shared lock.
func (r *pelicanSelfTestRepository) Reserve(ctx context.Context, b service.PelicanSelfBatch) ([]service.PelicanSelfSample, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::uuid::text, $2::bigint))`, b.BatchID, b.UserID); err != nil {
		return nil, false, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,request_id FROM pelican_self_tests WHERE user_id=$1 AND batch_id=$2 ORDER BY sample`, b.UserID, b.BatchID)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	var samples []service.PelicanSelfSample
	for rows.Next() {
		var x service.PelicanSelfSample
		if err = rows.Scan(&x.ID, &x.RequestID); err != nil {
			return nil, false, err
		}
		samples = append(samples, x)
	}
	if err = rows.Err(); err != nil {
		return nil, false, err
	}
	if len(samples) > 0 {
		return samples, false, nil
	}
	for i := 0; i < b.Count; i++ {
		sample := service.PelicanSelfSample{RequestID: uuid.NewString()}
		err = tx.QueryRowContext(ctx, `INSERT INTO pelican_self_tests
   (user_id,api_key_id,group_id,model_id,batch_id,sample,request_id,source_kind,source_id,question_config,question_name,max_tokens,personal,status)
   VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'running') RETURNING id`,
			b.UserID, b.KeyID, b.GroupID, b.ModelID, b.BatchID, i, sample.RequestID, b.SourceKind, b.SourceID, marshalPelicanConfig(b.Question), b.Name, b.MaxTokens, b.Personal).Scan(&sample.ID)
		if err != nil {
			return nil, false, err
		}
		samples = append(samples, sample)
	}
	if err = tx.Commit(); err != nil {
		return nil, false, err
	}
	return samples, true, nil
}

func (r *pelicanSelfTestRepository) Finish(ctx context.Context, id int64, body, code string, ms int64) error {
	status := "success"
	if code != "" {
		status = "failed"
		body = ""
	}
	_, err := r.db.ExecContext(ctx, `UPDATE pelican_self_tests SET status=$2,response_text=$3,error_code=$4,latency_ms=$5,finished_at=now() WHERE id=$1 AND status='running'`, id, status, body, code, ms)
	return err
}

// Never join private data into the anonymous query. Usage is recorded asynchronously
// by the gateway; missing settlement is returned as null, never a guessed charge.
func (r *pelicanSelfTestRepository) List(ctx context.Context, cfg service.PelicanSelfSettings, q service.PelicanSelfQuery) ([]service.PelicanSelfWork, error) {
	private := q.UserID > 0 || q.Admin
	name, body := "t.question_name", "t.response_text"
	if q.Admin {
		// Admins can diagnose usage and status without viewing personal prompts or artwork.
		name = "CASE WHEN t.personal THEN '' ELSE t.question_name END"
		body = "CASE WHEN t.personal THEN '' ELSE t.response_text END"
	}
	selectCols := `SELECT t.id,t.group_id,g.name,t.model_id,t.question_config->>'reasoning_effort',` + name + `,t.latency_ms,
 coalesce(t.finished_at,t.created_at),CASE WHEN $1::bigint>0 THEN ` + body + ` ELSE '' END`
	from := ` FROM pelican_self_tests t JOIN groups g ON g.id=t.group_id `
	where := ` WHERE ($1::bigint=0 OR t.id=$1) AND ($2='' OR strpos(lower(g.name),lower($2))>0) AND ($3='' OR strpos(lower(t.model_id),lower($3))>0)
 AND ($4='' OR strpos(lower(` + name + `),lower($4))>0) AND ($5::timestamptz IS NULL OR t.created_at >= $5) `
	args := []any{q.ID, q.Group, q.Model, q.Question, nullableTime(cfg.Since), q.Limit, q.Offset}
	if private {
		selectCols += `,CASE WHEN t.status='running' AND t.created_at<=now()-interval '12 minutes' THEN 'failed' ELSE t.status END,
  t.source_kind,t.source_id,CASE WHEN t.status='running' AND t.created_at<=now()-interval '12 minutes' THEN 'interrupted' ELSE t.error_code END,
  u.actual_cost,t.removed_at IS NOT NULL,t.personal`
		from += ` LEFT JOIN usage_logs u ON u.request_id='client:'||t.request_id AND u.api_key_id=t.api_key_id AND u.user_id=t.user_id `
		if q.Admin {
			selectCols += `,t.user_id,t.request_id`
		} else {
			where += ` AND t.user_id=$8 `
			args = append(args, q.UserID)
		}
	} else {
		where += ` AND NOT t.personal AND t.status='success' AND t.removed_at IS NULL AND g.deleted_at IS NULL AND g.status='active' AND t.group_id=ANY($8) `
		args = append(args, pq.Array(cfg.GroupIDs))
	}
	query := selectCols + from + where + ` ORDER BY t.created_at DESC,t.id DESC LIMIT $6 OFFSET $7`
	grouped := !q.Admin && q.ID == 0 && q.Grouped
	if grouped {
		// Rank before paging so a busy group cannot displace a quieter group.
		query = `SELECT * FROM (` + selectCols + `,g.platform,count(*) OVER (PARTITION BY t.group_id),
 row_number() OVER (PARTITION BY t.group_id ORDER BY coalesce(t.finished_at,t.created_at) DESC,t.id DESC) AS rn` +
			from + where + ` AND ($9::bigint=0 OR t.group_id=$9)
 ) ranked WHERE rn > $7::bigint AND rn <= $7::bigint + $6::bigint ORDER BY group_id, rn`
		args = append(args, q.GroupID)
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []service.PelicanSelfWork{}
	for rows.Next() {
		var x service.PelicanSelfWork
		dst := []any{&x.ID, &x.GroupID, &x.GroupName, &x.ModelID, &x.ReasoningEffort, &x.Question, &x.LatencyMs, &x.GeneratedAt, &x.ResponseText}
		if private {
			d := &service.PelicanSelfDetails{}
			x.Private = d
			dst = append(dst, &d.Status, &d.SourceKind, &d.SourceID, &d.Error, &d.Cost, &d.Removed, &d.Personal)
			if q.Admin {
				dst = append(dst, &d.UserID, &d.RequestID)
			}
		}
		if grouped {
			var rank int
			dst = append(dst, &x.Platform, &x.GroupCount, &rank)
		}
		if err := rows.Scan(dst...); err != nil {
			return nil, err
		}
		items = append(items, x)
	}
	return items, rows.Err()
}

func (r *pelicanSelfTestRepository) Source(ctx context.Context, cfg service.PelicanSelfSettings, kind string, id, uid int64) (*service.PelicanTestConfig, int, error) {
	var raw []byte
	var limit int
	var err error
	switch kind {
	case "station":
		// The caller has checked the station gallery's visibility and retention rules.
		err = r.db.QueryRowContext(ctx, `SELECT question_config,max_tokens FROM pelican_showcase_items
   WHERE id=$1 AND max_tokens IS NOT NULL`, id).Scan(&raw, &limit)
	case "mine":
		err = r.db.QueryRowContext(ctx, `SELECT question_config,max_tokens FROM pelican_self_tests
   WHERE id=$1 AND user_id=$2 AND status='success' AND removed_at IS NULL
   AND ($3::timestamptz IS NULL OR created_at >= $3)`, id, uid, nullableTime(cfg.Since)).Scan(&raw, &limit)
	default:
		err = r.db.QueryRowContext(ctx, `SELECT t.question_config,t.max_tokens FROM pelican_self_tests t JOIN groups g ON t.group_id=g.id
   WHERE t.id=$1 AND NOT t.personal AND t.status='success' AND t.removed_at IS NULL AND t.group_id=ANY($2)
   AND g.status='active' AND g.deleted_at IS NULL AND ($3::timestamptz IS NULL OR t.created_at >= $3)`,
			id, pq.Array(cfg.GroupIDs), nullableTime(cfg.Since)).Scan(&raw, &limit)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, service.ErrPelicanSelfSource
	}
	if err != nil {
		return nil, 0, err
	}
	var question service.PelicanTestConfig
	if len(raw) == 0 || json.Unmarshal(raw, &question) != nil {
		return nil, 0, service.ErrPelicanSelfSource
	}
	return &question, limit, nil
}

func (r *pelicanSelfTestRepository) SetVisibility(ctx context.Context, cfg service.PelicanSelfSettings, uid, id int64, public bool) error {
	// The existing personal flag is the privacy boundary for listing, details and repeats.
	result, err := r.db.ExecContext(ctx, `UPDATE pelican_self_tests SET personal=NOT $3
 WHERE id=$1 AND user_id=$2 AND status='success' AND removed_at IS NULL
 AND ($4::timestamptz IS NULL OR created_at >= $4)
 AND (NOT $3 OR (group_id=ANY($5) AND EXISTS (
  SELECT 1 FROM groups g WHERE g.id=pelican_self_tests.group_id AND g.status='active' AND g.deleted_at IS NULL
 )))`, id, uid, public, nullableTime(cfg.Since), pq.Array(cfg.GroupIDs))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return service.ErrPelicanShowcaseItemNotFound
	}
	return err
}

func (r *pelicanSelfTestRepository) Remove(ctx context.Context, id int64) error {
	result, err := r.db.ExecContext(ctx, `UPDATE pelican_self_tests SET removed_at=now() WHERE id=$1 AND NOT personal AND status='success' AND removed_at IS NULL`, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return service.ErrPelicanShowcaseItemNotFound
	}
	return err
}

func (r *pelicanSelfTestRepository) Cleanup(ctx context.Context, before time.Time) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM pelican_self_tests WHERE created_at<$1`, before)
	return err
}

func (r *pelicanSelfTestRepository) PersonalBank(ctx context.Context, uid int64) (*service.PelicanPersonalBank, error) {
	bank := &service.PelicanPersonalBank{Questions: []string{}}
	err := r.db.QueryRowContext(ctx, `SELECT revision,questions FROM pelican_personal_banks WHERE user_id=$1`, uid).Scan(&bank.Revision, pq.Array(&bank.Questions))
	if errors.Is(err, sql.ErrNoRows) {
		return bank, nil
	}
	return bank, err
}

func (r *pelicanSelfTestRepository) SavePersonalBank(ctx context.Context, uid int64, bank *service.PelicanPersonalBank) error {
	var row *sql.Row
	if bank.Revision == 0 {
		row = r.db.QueryRowContext(ctx, `INSERT INTO pelican_personal_banks (user_id,revision,questions)
 VALUES ($1,1,$2) ON CONFLICT DO NOTHING RETURNING revision`, uid, pq.Array(bank.Questions))
	} else {
		row = r.db.QueryRowContext(ctx, `UPDATE pelican_personal_banks SET revision=revision+1,questions=$2
 WHERE user_id=$1 AND revision=$3 RETURNING revision`, uid, pq.Array(bank.Questions), bank.Revision)
	}
	err := row.Scan(&bank.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrPelicanBankConflict
	}
	return err
}
