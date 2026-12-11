package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/poolguard"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type poolGuardContextKey struct{}

// Keep caller cancellation distinct from the transport-owned Close cancellation.
type poolGuardRequest struct {
	guard  *accountPoolErrorGuard
	caller context.Context
}
type poolGuardAccount struct {
	policy              poolguard.Policy
	raw, state, version string
	loaded              time.Time
}

type poolGuardSettlement struct {
	account int64
	event   string
	lost    bool
}

// Collector reuses the native HTTP transport and account scheduler outbox.
// Work is bounded; incomplete evidence cannot produce a new automatic shutdown.
type accountPoolErrorGuard struct {
	db          *sql.DB
	store       *poolguard.Store
	accounts    service.AccountRepository
	mu          sync.Mutex
	cache       map[int64]poolGuardAccount
	gaps        map[poolguard.Gap]bool
	gapOverflow bool
	publishing  bool
	settlements map[string]poolGuardSettlement
	slots       chan struct{}
	collectOnly bool
	cursor      int64
}

func newAccountPoolErrorGuard(db *sql.DB, rdb *redis.Client, database string, accounts service.AccountRepository) *accountPoolErrorGuard {
	return &accountPoolErrorGuard{db: db, store: poolguard.NewStore(rdb, database), accounts: accounts, cache: map[int64]poolGuardAccount{}, gaps: map[poolguard.Gap]bool{}, slots: make(chan struct{}, 32)}
}
func (g *accountPoolErrorGuard) load(ctx context.Context, id int64) (poolGuardAccount, error) {
	g.mu.Lock()
	a, ok := g.cache[id]
	g.mu.Unlock()
	if ok && time.Since(a.loaded) < 10*time.Second {
		return a, nil
	}
	var raw, state []byte
	err := g.db.QueryRowContext(ctx, `SELECT COALESCE(credentials->'pool_error_guard','{}'), COALESCE(extra->'pool_error_guard_state','{}') FROM accounts WHERE id=$1 AND deleted_at IS NULL AND status='active' AND schedulable AND type='apikey' AND credentials->'pool_mode'='true'::jsonb`, id).Scan(&raw, &state)
	if err != nil && err != sql.ErrNoRows {
		return a, err
	}
	a = poolGuardAccount{loaded: time.Now()}
	if err == nil {
		var value any
		if err = json.Unmarshal(raw, &value); err != nil {
			return a, err
		}
		a.policy, err = poolguard.Parse(value)
		if err != nil {
			return a, err
		}
		a.raw, a.state = string(raw), string(state)
		a.version = a.policy.Fingerprint(a.state)
	}
	g.mu.Lock()
	if len(g.cache) >= 4096 {
		g.cache = map[int64]poolGuardAccount{}
	}
	g.cache[id] = a
	g.mu.Unlock()
	return a, nil
}
func (g *accountPoolErrorGuard) begin(ctx context.Context, id int64) func(poolguard.Outcome) {
	if g == nil || id <= 0 {
		return nil
	}
	// This acknowledgement must precede either collector rejection. It does
	// not share slots or serialization with the potentially blocked publisher.
	event := uuid.NewString()
	admitCtx, stopAdmission := context.WithTimeout(ctx, 150*time.Millisecond)
	err := g.store.Admit(admitCtx, id, event)
	stopAdmission()
	if err != nil {
		// Requests still proceed. Before any shared acknowledgement, a broken
		// Redis connection can only retain uncertainty locally for later flush.
		g.gap(id, "")
		return nil
	}
	dropped := func() func(poolguard.Outcome) {
		return g.observation(ctx, id, event, func(poolguard.Outcome) {
			g.settleAdmission(id, event, true)
		})
	}
	select {
	case g.slots <- struct{}{}:
	default:
		g.gap(id, "")
		return dropped()
	}
	loadCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	a, err := g.load(loadCtx, id)
	cancel()
	<-g.slots
	if err != nil {
		g.gap(id, "")
		return dropped()
	}
	if !a.policy.Enabled {
		g.settleAdmission(id, event, false)
		return nil
	}
	return g.observation(ctx, id, event, func(out poolguard.Outcome) {
		select {
		case g.slots <- struct{}{}:
		default:
			g.settleAdmission(id, event, true)
			g.gap(id, a.version)
			return
		}
		defer func() { <-g.slots }()
		writeCtx, stop := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer stop()
		if !g.flushGaps(writeCtx) {
			g.settleAdmission(id, event, true)
			g.gap(id, a.version)
			return
		}
		if err := g.store.PrepareRecord(writeCtx, id, a.version, event); err != nil {
			g.settleAdmission(id, event, true)
			g.gap(id, a.version)
			return
		}
		if err := g.store.Record(writeCtx, id, a.version, event, out.Failed, false, a.policy.WindowMinutes); err != nil {
			g.settleAdmission(id, event, true)
			g.gap(id, a.version)
			return
		}
		if !g.settleAdmission(id, event, false) {
			return
		}
		e, err := g.store.Snapshot(writeCtx, id, a.version, a.policy.WindowMinutes)
		if err != nil {
			g.gap(id, a.version)
			return
		}
		if g.collectOnly || !a.policy.Breached(e) {
			return
		}
		if err = g.pause(writeCtx, id, a, e); err != nil {
			slog.Warn("pool error-rate pause failed", "account_id", id)
		}
	})
}

// Exclusions and caller cancellation settle without adding denominator events.
// A close, EOF and cancellation racing each other can complete only once.
func (g *accountPoolErrorGuard) observation(ctx context.Context, id int64, event string, known func(poolguard.Outcome)) func(poolguard.Outcome) {
	var once sync.Once
	var leaseMu sync.Mutex
	active := true
	var timer *time.Timer
	var renew func()
	renew = func() {
		leaseMu.Lock()
		defer leaseMu.Unlock()
		if !active {
			return
		}
		// Long-lived bodies renew before their one-hour lease ends. The
		// timer stops on EOF/Close/caller cancellation; crashes still expire.
		renewCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		err := g.store.Admit(renewCtx, id, event)
		cancel()
		if err != nil {
			g.gap(id, "")
		}
		timer = time.AfterFunc(30*time.Minute, renew)
	}
	timer = time.AfterFunc(30*time.Minute, renew)
	complete := func(out poolguard.Outcome) {
		once.Do(func() {
			leaseMu.Lock()
			active = false
			timer.Stop()
			leaseMu.Unlock()
			if !out.Known {
				g.settleAdmission(id, event, false)
				return
			}
			known(out)
		})
	}
	stop := context.AfterFunc(ctx, func() { complete(poolguard.Outcome{}) })
	return func(out poolguard.Outcome) {
		stop()
		complete(out)
	}
}

func (g *accountPoolErrorGuard) settleAdmission(id int64, event string, lost bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if err := g.store.SettleAdmission(ctx, id, event, lost); err != nil {
		// A failed release leaves the shared lease in place, and its local gap
		// is retried through the existing bounded publisher/recovery path.
		g.mu.Lock()
		if g.settlements == nil {
			g.settlements = map[string]poolGuardSettlement{}
		}
		if len(g.settlements) < 4096 {
			g.settlements[event] = poolGuardSettlement{account: id, event: event, lost: lost}
		} else {
			// Unretained releases stay fenced by their shared bounded leases.
			g.gapOverflow = true
		}
		g.mu.Unlock()
		g.gap(id, "")
		return false
	}
	return true
}
func (g *accountPoolErrorGuard) gap(id int64, version string) {
	g.mu.Lock()
	g.rememberGap(poolguard.Gap{Account: id, Version: version})
	g.mu.Unlock()
	// This path has its own bounded publisher: a saturated collector cannot
	// hide a gateway's gap until that account happens to receive another request.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	g.flushGaps(ctx)
}

// Caller holds mu. Never discard uncertainty when the bounded map fills.
func (g *accountPoolErrorGuard) rememberGap(gap poolguard.Gap) {
	if g.gaps == nil {
		g.gaps = map[poolguard.Gap]bool{}
	}
	if g.gaps[gap] || len(g.gaps) < 4096 {
		g.gaps[gap] = true
	} else {
		g.gapOverflow = true
	}
}

func (g *accountPoolErrorGuard) flushGaps(ctx context.Context) bool {
	g.mu.Lock()
	if g.publishing {
		g.mu.Unlock()
		return false
	}
	if len(g.gaps) == 0 && !g.gapOverflow && len(g.settlements) == 0 {
		g.mu.Unlock()
		return true
	}
	g.publishing = true
	g.mu.Unlock()
	publication := uuid.NewString()
	err := g.store.BeginGapPublication(ctx, publication)
	g.mu.Lock()
	if err != nil {
		g.publishing = false
		g.mu.Unlock()
		return false
	}
	for {
		if len(g.settlements) > 0 {
			var pending poolGuardSettlement
			for _, pending = range g.settlements {
				break
			}
			g.mu.Unlock()
			err := g.store.SettleAdmission(ctx, pending.account, pending.event, pending.lost)
			g.mu.Lock()
			if err != nil {
				g.publishing = false
				g.mu.Unlock()
				return false
			}
			delete(g.settlements, pending.event)
			continue
		}
		if len(g.gaps) == 0 && !g.gapOverflow {
			// Keep mu until the fence is released: a new gap must either
			// join this publication or start a new fenced publication.
			err := g.store.EndGapPublication(ctx, publication)
			g.publishing = false
			g.mu.Unlock()
			return err == nil
		}
		pending, overflow := g.gaps, g.gapOverflow
		g.gaps, g.gapOverflow = map[poolguard.Gap]bool{}, false
		g.mu.Unlock()
		gaps := make([]poolguard.Gap, 0, len(pending))
		for gap := range pending {
			gaps = append(gaps, gap)
		}
		err := g.store.MarkGaps(ctx, gaps, overflow)
		g.mu.Lock()
		if err != nil {
			g.gapOverflow = g.gapOverflow || overflow
			for gap := range pending {
				g.rememberGap(gap)
			}
			g.publishing = false
			g.mu.Unlock()
			return false
		}
		// Drain gaps that arrived during publication too; gateways need no
		// subsequent response or background evaluator to publish that tail.
	}
}
func (g *accountPoolErrorGuard) pause(ctx context.Context, id int64, a poolGuardAccount, e poolguard.Evidence) error {
	state, _ := json.Marshal(map[string]any{"generation": uuid.NewString(), "triggered_at": time.Now().UTC(), "policy": a.policy, "evidence": e})
	message := fmt.Sprintf("Pool error-rate threshold reached: %.2f%% (%d/%d), %d minutes; clear error to observe a new window", 100*float64(e.Failures)/float64(e.Total), e.Failures, e.Total, a.policy.WindowMinutes)
	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE accounts SET status='error',error_message=$2,extra=jsonb_set(COALESCE(extra,'{}'),'{pool_error_guard_state}',$3::jsonb),updated_at=NOW() WHERE id=$1 AND deleted_at IS NULL AND status='active' AND schedulable AND type='apikey' AND credentials->'pool_mode'='true'::jsonb AND credentials->'pool_error_guard'=$4::jsonb AND COALESCE(extra->'pool_error_guard_state','{}')=$5::jsonb`, id, message, string(state), a.raw, a.state)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if err = enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO account_auto_config_events(account_id,kind,details) VALUES($1,'pool_error_rate_paused',$2::jsonb)`, id, string(state)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	g.mu.Lock()
	delete(g.cache, id)
	g.mu.Unlock()
	if r, ok := g.accounts.(*accountRepository); ok {
		r.syncSchedulerAccountSnapshotDetached(ctx, id)
	}
	return nil
}

func observePoolGuard(req *http.Request, resp *http.Response, err error, done func(poolguard.Outcome)) {
	if done == nil {
		return
	}
	caller := req.Context()
	if scope, ok := caller.Value(poolGuardContextKey{}).(poolGuardRequest); ok {
		caller = scope.caller
	}
	if err != nil {
		done(poolguard.Outcome{Known: caller.Err() == nil, Failed: true})
		return
	}
	if resp == nil || resp.Body == nil {
		done(poolguard.Outcome{})
		return
	}
	protocol := poolGuardProtocol(req)
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		done(poolguard.Outcome{})
		return
	}
	streaming := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	resp.Body = poolguard.ObserveBody(resp.Body, caller, resp.StatusCode, streaming, protocol, service.IsUpstreamContextRejection, done)
}

// Compile-time check documents that wrapping does not change response ownership.
var _ io.ReadCloser = (*poolguard.Body)(nil)

func poolGuardProtocol(req *http.Request) string {
	protocol := ""
	path := strings.TrimRight(req.URL.Path, "/")
	switch {
	case strings.HasSuffix(path, "/messages"):
		protocol = "messages"
	case strings.HasSuffix(path, "/responses"):
		protocol = "responses"
	case strings.HasSuffix(path, "/chat/completions") || strings.HasSuffix(path, "/completions"):
		protocol = "chat"
	case strings.Contains(path, ":generateContent") || strings.Contains(path, ":streamGenerateContent"):
		protocol = "gemini"
	}
	return protocol
}

// Reuse the existing background-job lifecycle, but keep account pool settings,
// states and audit independent from performance-monitor configuration.
func (r *accountPerformanceRepository) RunPoolErrorGuards(ctx context.Context) {
	if r.poolGuard == nil {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		r.poolGuard.evaluate(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (g *accountPoolErrorGuard) evaluate(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	if !g.flushGaps(ctx) {
		return
	}
	rows, err := g.db.QueryContext(ctx, `SELECT id FROM accounts WHERE id>$1 AND deleted_at IS NULL AND status='active' AND schedulable AND type='apikey' AND credentials->'pool_mode'='true'::jsonb AND credentials->'pool_error_guard'->'enabled'='true'::jsonb ORDER BY id LIMIT 200`, g.cursor)
	if err != nil {
		slog.Warn("pool error-rate policy scan unavailable")
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil {
		return
	}
	if len(ids) == 0 {
		g.cursor = 0
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		g.cursor = id
		a, err := g.load(ctx, id)
		if err != nil || !a.policy.Enabled {
			continue
		}
		evidence, err := g.store.Snapshot(ctx, id, a.version, a.policy.WindowMinutes)
		if err == nil && a.policy.Breached(evidence) {
			if err = g.pause(ctx, id, a, evidence); err != nil {
				slog.Warn("pool error-rate periodic pause failed", "account_id", id)
			}
		}
	}
	if len(ids) < 200 {
		g.cursor = 0
	}
}
