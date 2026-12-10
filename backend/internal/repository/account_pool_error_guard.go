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

// Collector reuses the native HTTP transport and account scheduler outbox.
// Work is bounded; incomplete evidence cannot produce a new automatic shutdown.
type accountPoolErrorGuard struct {
	db       *sql.DB
	store    *poolguard.Store
	accounts service.AccountRepository
	mu       sync.Mutex
	cache    map[int64]poolGuardAccount
	gaps     map[int64]bool
	slots    chan struct{}
}

func newAccountPoolErrorGuard(db *sql.DB, rdb *redis.Client, database string, accounts service.AccountRepository) *accountPoolErrorGuard {
	return &accountPoolErrorGuard{db: db, store: poolguard.NewStore(rdb, database), accounts: accounts, cache: map[int64]poolGuardAccount{}, gaps: map[int64]bool{}, slots: make(chan struct{}, 32)}
}
func (g *accountPoolErrorGuard) load(ctx context.Context, id int64) (poolGuardAccount, error) {
	g.mu.Lock()
	a, ok := g.cache[id]
	g.mu.Unlock()
	if ok && time.Since(a.loaded) < 10*time.Second {
		return a, nil
	}
	var raw, state []byte
	err := g.db.QueryRowContext(ctx, `SELECT COALESCE(credentials->'pool_error_guard','{}'), COALESCE(extra->'pool_error_guard_state','{}') FROM accounts WHERE id=$1 AND deleted_at IS NULL AND status='active' AND schedulable AND type IN ('apikey','bedrock') AND credentials->'pool_mode'='true'::jsonb`, id).Scan(&raw, &state)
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
	select {
	case g.slots <- struct{}{}:
	default:
		g.gap(id)
		return nil
	}
	loadCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	a, err := g.load(loadCtx, id)
	cancel()
	<-g.slots
	if err != nil {
		g.gap(id)
		return nil
	}
	if !a.policy.Enabled {
		return nil
	}
	event := uuid.NewString()
	return func(out poolguard.Outcome) {
		if !out.Known {
			return
		}
		select {
		case g.slots <- struct{}{}:
		default:
			g.gap(id)
			return
		}
		defer func() { <-g.slots }()
		writeCtx, stop := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer stop()
		g.mu.Lock()
		gap := g.gaps[id]
		delete(g.gaps, id)
		g.mu.Unlock()
		if err := g.store.Record(writeCtx, id, a.version, event, out.Failed, gap); err != nil {
			g.gap(id)
			return
		}
		e, err := g.store.Snapshot(writeCtx, id, a.version, a.policy.WindowMinutes)
		if err != nil {
			g.gap(id)
			return
		}
		if !a.policy.Breached(e) {
			return
		}
		if err = g.pause(writeCtx, id, a, e); err != nil {
			slog.Warn("pool error-rate pause failed", "account_id", id)
		}
	}
}
func (g *accountPoolErrorGuard) gap(id int64) {
	g.mu.Lock()
	if len(g.gaps) < 4096 {
		g.gaps[id] = true
	}
	g.mu.Unlock()
}
func (g *accountPoolErrorGuard) pause(ctx context.Context, id int64, a poolGuardAccount, e poolguard.Evidence) error {
	state, _ := json.Marshal(map[string]any{"generation": uuid.NewString(), "triggered_at": time.Now().UTC(), "policy": a.policy, "evidence": e})
	message := fmt.Sprintf("Pool error-rate threshold reached: %.2f%% (%d/%d), %d minutes; clear error to observe a new window", 100*float64(e.Failures)/float64(e.Total), e.Failures, e.Total, a.policy.WindowMinutes)
	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE accounts SET status='error',error_message=$2,extra=jsonb_set(COALESCE(extra,'{}'),'{pool_error_guard_state}',$3::jsonb),updated_at=NOW() WHERE id=$1 AND deleted_at IS NULL AND status='active' AND schedulable AND type IN ('apikey','bedrock') AND credentials->'pool_mode'='true'::jsonb AND credentials->'pool_error_guard'=$4::jsonb AND COALESCE(extra->'pool_error_guard_state','{}')=$5::jsonb`, id, message, string(state), a.raw, a.state)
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
		return
	}
	protocol := poolGuardProtocol(req)
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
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
