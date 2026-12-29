package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/upstreamstats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"
)

// How many samples of one user may count towards a model's averages.
const modelPerformanceUserSamples = 20

type accountPerformanceRepository struct {
	poolGuard *accountPoolErrorGuard
	db        *sql.DB
	display   *accountPerformanceDisplayCache
}

func NewAccountPerformanceRepository(db *sql.DB, rdb *redis.Client, cfg *config.Config) service.AccountPerformanceRepository {
	r := &accountPerformanceRepository{db: db}
	r.display = newAccountPerformanceDisplayCache(rdb, cfg.Database.DBName, func(ctx context.Context, ids []int64, minutes int, now time.Time) (map[int64]service.AccountPerformance, error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return nil, err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err = tx.ExecContext(ctx, `SET LOCAL statement_timeout='4500ms'; SET LOCAL lock_timeout='500ms'; SET LOCAL work_mem='8MB'; SET LOCAL max_parallel_workers_per_gather=0`); err != nil {
			return nil, err
		}
		metrics, err := readAccountPerformanceWindow(ctx, tx, ids, minutes, now, performanceMetricsSQL)
		if err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return metrics, nil
	})
	return r
}

func (r *accountPerformanceRepository) Stop() {
	if r.display != nil {
		r.display.stop()
	}
}

func readAccountPerformanceWindowMinutes(ctx context.Context, db sqlExecutor) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT value FROM settings WHERE key=$1`, service.SettingKeyAccountPerformanceWindowMinutes)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	var value string
	if rows.Next() {
		if err := rows.Scan(&value); err != nil {
			return 0, err
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return service.ParseAccountPerformanceWindowMinutes(value)
}

func readAccountPerformance(ctx context.Context, db sqlExecutor, ids []int64, now time.Time) (map[int64]service.AccountPerformance, error) {
	return readAccountPerformanceWithSQL(ctx, db, ids, now, performanceMetricsSQL)
}

func readAccountPerformanceWithSQL(ctx context.Context, db sqlExecutor, ids []int64, now time.Time, query string) (map[int64]service.AccountPerformance, error) {
	out := make(map[int64]service.AccountPerformance, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	minutes, err := readAccountPerformanceWindowMinutes(ctx, db)
	if err != nil {
		return nil, err
	}
	return readAccountPerformanceWindow(ctx, db, ids, minutes, now, query)
}

// readModelPerformance reads the same metrics for one public model across all
// groups. Quality probes stay per account; errors use their own, shorter window.
func readModelPerformance(ctx context.Context, db sqlExecutor, ids []int64, model string, errorMinutes int, now time.Time) (map[int64]service.AccountPerformance, error) {
	return readModelPerformanceWithSQL(ctx, db, ids, model, errorMinutes, now, modelPerformanceMetricsSQL)
}

func readModelPerformanceWithSQL(ctx context.Context, db sqlExecutor, ids []int64, model string, errorMinutes int, now time.Time, query string) (map[int64]service.AccountPerformance, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	minutes, err := readAccountPerformanceWindowMinutes(ctx, db)
	if err != nil {
		return nil, err
	}
	since := now.Add(-time.Duration(minutes) * time.Minute)
	out, err := scanAccountPerformance(ctx, db, since, now, len(ids), query, pq.Array(ids), since, now, model, modelPerformanceUserSamples)
	if err != nil {
		return nil, err
	}
	if errorMinutes <= 0 {
		errorMinutes = minutes
	}
	evidence := upstreamstats.Default.SnapshotModel(ids, model, now.Add(-time.Duration(errorMinutes)*time.Minute), now)
	for id, m := range out {
		m.UpstreamError = evidence[id]
		out[id] = m
	}
	return out, nil
}

func readAccountPerformanceWindow(ctx context.Context, db sqlExecutor, ids []int64, minutes int, now time.Time, query string) (map[int64]service.AccountPerformance, error) {
	since := now.Add(-time.Duration(minutes) * time.Minute)
	out, err := scanAccountPerformance(ctx, db, since, now, len(ids), query, pq.Array(ids), since, now)
	if err != nil {
		return nil, err
	}
	// Read and the transactional evaluator share the exact process-local
	// response store and configured window, including incomplete windows.
	evidence := upstreamstats.Default.Snapshot(ids, since, now)
	for id, m := range out {
		m.UpstreamError = evidence[id]
		out[id] = m
	}
	return out, nil
}

func scanAccountPerformance(ctx context.Context, db sqlExecutor, since, now time.Time, size int, query string, args ...any) (map[int64]service.AccountPerformance, error) {
	out := make(map[int64]service.AccountPerformance, size)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var m service.AccountPerformance
		var config []byte
		if err := rows.Scan(&m.AccountID, &m.AvgTPS, &m.TPSSamples, &m.AvgTTFTMs, &m.TTFTSamples, &m.DegradationPercent, &m.QualitySamples, &config, &m.Revision, &m.Paused, &m.PauseGeneration, &m.PausedAt, &m.Reason, &m.AvgCachePercent, &m.CacheSamples,
			&m.CacheP95Percent, &m.P25TTFTMs, &m.DegradationPercent30m, &m.QualitySamples30m, &m.DegradationPercent60m, &m.QualitySamples60m, &m.DegradationPercent180m, &m.QualitySamples180m); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(config, &m.Config); err != nil {
			return nil, err
		}
		m.WindowStart, m.WindowEnd = since, now
		out[m.AccountID] = m
	}
	return out, rows.Err()
}

func (r *accountPerformanceRepository) Read(ctx context.Context, ids []int64, now time.Time) (map[int64]service.AccountPerformance, error) {
	if r.display == nil {
		return readAccountPerformance(ctx, r.db, ids, now)
	}
	return r.readDisplay(ctx, ids, now)
}
func (r *accountPerformanceRepository) EnabledIDs(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT m.account_id FROM account_performance_monitors m JOIN accounts a ON a.id=m.account_id WHERE m.config->>'enabled'='true' AND NOT m.paused AND a.deleted_at IS NULL ORDER BY m.account_id`)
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
func performancePaused(ctx context.Context, db sqlExecutor, ids []int64) (map[int64]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT account_id FROM account_performance_monitors WHERE paused AND account_id=ANY($1)
UNION SELECT account_id FROM ai_ops_controls WHERE ai_paused AND account_id=ANY($1)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
func (r *accountPerformanceRepository) Paused(ctx context.Context, ids []int64) (map[int64]bool, error) {
	return performancePaused(ctx, r.db, ids)
}
func (r *accountRepository) PerformancePaused(ctx context.Context, ids []int64) (map[int64]bool, error) {
	return performancePaused(ctx, r.sql, ids)
}
func (r *accountPerformanceRepository) Save(ctx context.Context, id int64, c service.PerformanceConfig, revision, actor int64) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = lockPerformanceAccount(ctx, tx, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO account_performance_monitors(account_id) VALUES($1) ON CONFLICT DO NOTHING`, id)
	if err != nil {
		return err
	}
	var gen int64
	err = tx.QueryRowContext(ctx, `UPDATE account_performance_monitors SET config=$2,revision=revision+1,updated_at=NOW() WHERE account_id=$1 AND revision=$3 RETURNING pause_generation`, id, string(raw), revision).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrPerformanceConflict
	}
	if err != nil {
		return err
	}
	if err = performanceAudit(ctx, tx, id, "configure", actor, revision+1, gen, raw); err != nil {
		return err
	}
	return tx.Commit()
}
func performanceAudit(ctx context.Context, tx *sql.Tx, id int64, action string, actor, revision, gen int64, evidence []byte) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO account_performance_events(account_id,action,actor_id,revision,pause_generation,evidence) VALUES($1,$2,NULLIF($3::bigint,0),$4,$5,$6)`, id, action, actor, revision, gen, string(evidence))
	return err
}

// Soft deletion changes a non-key column: KEY SHARE would allow it through.
// All monitor mutations lock account -> monitor, holding the account active
// until the state change and audit commit together.
func lockPerformanceAccount(ctx context.Context, tx *sql.Tx, id int64) error {
	var existing int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM accounts WHERE id=$1 AND deleted_at IS NULL FOR SHARE`, id).Scan(&existing)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrPerformanceConflict
	}
	return err
}

func (r *accountPerformanceRepository) Release(ctx context.Context, id, revision, generation, actor int64) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = lockPerformanceAccount(ctx, tx, id); err != nil {
		return err
	}
	// Explicit release disables evaluation atomically; no old evaluator can re-pause.
	res, err := tx.ExecContext(ctx, `UPDATE account_performance_monitors SET paused=false,paused_at=NULL,reason='',config=jsonb_set(config,'{enabled}','false'),revision=revision+1,updated_at=NOW() WHERE account_id=$1 AND revision=$2 AND pause_generation=$3 AND paused`, id, revision, generation)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return service.ErrPerformanceConflict
	}
	if err = performanceAudit(ctx, tx, id, "release", actor, revision+1, generation, []byte(`{"enabled":false}`)); err != nil {
		return err
	}
	return tx.Commit()
}
func (r *accountPerformanceRepository) Evaluate(ctx context.Context, id int64, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = lockPerformanceAccount(ctx, tx, id); err != nil {
		if errors.Is(err, service.ErrPerformanceConflict) {
			return nil // Deleted after EnabledIDs was captured.
		}
		return err
	}
	var raw []byte
	var revision, gen int64
	var paused bool
	// Multiple instances skip claimed rows. Configuration and release use the same lock.
	err = tx.QueryRowContext(ctx, `SELECT config,revision,paused,pause_generation FROM account_performance_monitors WHERE account_id=$1 FOR UPDATE SKIP LOCKED`, id).Scan(&raw, &revision, &paused, &gen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var cfg service.PerformanceConfig
	if err = json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	if !cfg.Enabled || paused {
		return nil
	}
	if err = cfg.Validate(); err != nil {
		return err
	}
	metrics, err := readAccountPerformanceWithSQL(ctx, tx, []int64{id}, now, accountDecisionSQL)
	if err != nil {
		return err
	}
	m := metrics[id]
	reasons := m.Breaches()
	if len(reasons) == 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE account_performance_monitors SET paused=true,pause_generation=pause_generation+1,paused_at=$2,reason=$3,updated_at=NOW() WHERE account_id=$1`, id, now, strings.Join(reasons, ","))
	if err != nil {
		return err
	}
	evidence, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err = performanceAudit(ctx, tx, id, "pause", 0, revision, gen+1, evidence); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *accountPerformanceRepository) Events(ctx context.Context, id int64) ([]service.PerformanceEvent, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,action,actor_id,revision,pause_generation,evidence,created_at FROM account_performance_events WHERE account_id=$1 ORDER BY id DESC LIMIT 50`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.PerformanceEvent, 0)
	for rows.Next() {
		var e service.PerformanceEvent
		if err := rows.Scan(&e.ID, &e.Action, &e.ActorID, &e.Revision, &e.PauseGeneration, &e.Evidence, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func ProvideAccountPerformanceRepository(db *sql.DB, rdb *redis.Client, cfg *config.Config, accounts service.AccountRepository) service.AccountPerformanceRepository {
	repository := NewAccountPerformanceRepository(db, rdb, cfg)
	if r, ok := repository.(*accountPerformanceRepository); ok {
		r.poolGuard = newAccountPoolErrorGuard(db, rdb, cfg.Database.DBName, accounts)
	}
	return repository
}
