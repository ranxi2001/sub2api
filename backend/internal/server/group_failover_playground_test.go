//go:build unit

package server

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// This opt-in harness is excluded from production builds. It serves a local UI,
// not an admin console. Every click creates fresh, simulated durable repositories.
//
//go:embed testdata/group_failover_playground.html
var groupFailoverPlaygroundHTML string

type playgroundRequest struct {
	Enabled     bool   `json:"enabled"`
	Scenario    string `json:"scenario"`
	RequestKind string `json:"request_kind"`
	Prompt      string `json:"prompt"`
	Stream      bool   `json:"stream"`
}

type playgroundEvent struct {
	Kind string `json:"kind"`
	Data any    `json:"data"`
}

type playgroundUsage struct {
	GroupID        *int64  `json:"group_id"`
	InputTokens    int     `json:"input_tokens"`
	OutputTokens   int     `json:"output_tokens"`
	RateMultiplier float64 `json:"rate_multiplier"`
	SimulatedCost  float64 `json:"simulated_cost"`
}

type playgroundRecoverySignals struct {
	usagePanics atomic.Int32
	ginWrites   atomic.Int32
}

func (s *playgroundRecoverySignals) WriteLogEvent(event *logger.LogEvent) {
	if event != nil && strings.Contains(event.Message, "panic_recovered") {
		s.usagePanics.Add(1)
	}
}

func (s *playgroundRecoverySignals) Write(p []byte) (int, error) {
	// Only the project/Gin recovery handler uses this writer in this harness.
	// Any recovery output invalidates the run, including broken-pipe bypasses.
	s.ginWrites.Add(1)
	return len(p), nil
}

func TestGroupFailoverPlayground(t *testing.T) {
	address := os.Getenv("SUB2API_PLAYGROUND_ADDR")
	if address == "" {
		t.Skip("interactive playground is opt-in; use the local launcher")
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" {
		t.Fatal("playground must bind to IPv4 loopback only")
	}
	var recoveries playgroundRecoverySignals
	logger.InitBootstrap()
	logger.SetSink(&recoveries)
	defer logger.SetSink(nil)
	previousErrorWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = io.MultiWriter(os.Stderr, &recoveries)
	defer func() { gin.DefaultErrorWriter = previousErrorWriter }()
	var workers sync.WaitGroup
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var secret [24]byte
	if _, err := rand.Read(secret[:]); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(secret[:])
	origin := "http://" + listener.Addr().String()
	page := strings.ReplaceAll(groupFailoverPlaygroundHTML, "__PLAYGROUND_TOKEN__", token)
	stopped := make(chan struct{})
	stopOnce := sync.OnceFunc(func() { close(stopped) })
	busy := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"app": "sub2api-group-failover-playground", "running": true, "busy": len(busy) != 0})
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+token+"'; style-src 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		_, _ = io.WriteString(w, page)
	})
	mux.HandleFunc("POST /stop", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"stopped":true}`)
		stopOnce()
	})
	mux.HandleFunc("POST /run", func(w http.ResponseWriter, r *http.Request) {
		select {
		case busy <- struct{}{}:
		default:
			http.Error(w, "已有请求运行，请稍后再试。", http.StatusConflict)
			return
		}
		workerStarted := false
		defer func() {
			if !workerStarted {
				<-busy
			}
		}()
		var input playgroundRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			http.Error(w, "无效的体验台请求", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			http.Error(w, "请求只能包含一个 JSON 对象", http.StatusBadRequest)
			return
		}
		if len(input.Prompt) > 12000 || strings.TrimSpace(input.Prompt) == "" {
			http.Error(w, "请输入 1 至 12000 字节的测试内容。", http.StatusBadRequest)
			return
		}
		switch input.Scenario {
		case "first_empty", "all_empty", "healthy", "upstream_503", "upstream_400", "upstream_429", "all_503", "group_recovers", "group_exhausted", "same_account_retry", "session_recovery", "revoked":
		default:
			http.Error(w, "未知故障场景", http.StatusBadRequest)
			return
		}
		switch input.RequestKind {
		case "text", "tools", "unowned", "owned":
		default:
			http.Error(w, "未知请求类型", http.StatusBadRequest)
			return
		}
		if input.RequestKind == "owned" && input.Scenario != "first_empty" {
			http.Error(w, "合法续接演示仅支持原账号不可用场景。", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		events := make(chan playgroundEvent, 128)
		var dropped atomic.Int32
		emit := func(kind string, data any) {
			select {
			case events <- playgroundEvent{Kind: kind, Data: data}:
			default:
				dropped.Add(1)
			}
		}
		workers.Add(1)
		workerStarted = true
		go func() {
			defer workers.Done()
			defer func() { <-busy }()
			defer close(events)
			defer func() {
				if recovered := recover(); recovered != nil {
					emit("error", map[string]any{"message": fmt.Sprintf("体验夹具异常，不能作为功能结果：%v", recovered)})
				}
			}()
			if err := runGroupFailoverPlayground(ctx, input, emit, &dropped, &recoveries); err != nil {
				emit("error", map[string]any{"message": err.Error()})
			}
		}()
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("X-Accel-Buffering", "no")
		encoder := json.NewEncoder(w)
		controller := http.NewResponseController(w)
		for {
			select {
			case event, ok := <-events:
				if !ok {
					return
				}
				if err := encoder.Encode(event); err != nil {
					return
				}
				if err := controller.Flush(); err != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	})
	guard := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != listener.Addr().String() || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != origin) {
			http.Error(w, "loopback same-origin only", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Playground-Token") != token {
			http.Error(w, "missing playground token", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/run" {
			select {
			case <-stopped:
				http.Error(w, "playground is stopping", http.StatusServiceUnavailable)
				return
			default:
			}
		}
		mux.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: guard, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: time.Minute}
	serveResult := make(chan error, 1)
	go func() { serveResult <- srv.Serve(listener) }()
	fmt.Println("PLAYGROUND_READY=" + origin)
	select {
	case <-stopped:
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			_ = srv.Close()
			t.Errorf("playground HTTP shutdown: %v", err)
		}
		drained := make(chan struct{})
		go func() { workers.Wait(); close(drained) }()
		select {
		case <-drained:
		case <-ctx.Done():
			t.Error("playground workers did not drain within shutdown bound")
		}
	case err := <-serveResult:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatal(err)
		}
	}
}

func runGroupFailoverPlayground(ctx context.Context, input playgroundRequest, emit func(string, any), dropped *atomic.Int32, recoveries *playgroundRecoverySignals) error {
	usagePanicsBefore, ginWritesBefore := recoveries.usagePanics.Load(), recoveries.ginWrites.Load()
	started := time.Now()
	redisServer, err := miniredis.Run()
	if err != nil {
		return err
	}
	defer redisServer.Close()
	redisServer.SetTime(time.Now())
	rdb := redis.NewClient(&redis.Options{Addr: redisServer.Addr(), MaxRetries: -1, DialTimeout: time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second})
	defer rdb.Close()
	slotCache := repository.NewConcurrencyCacheWithAPIKeyTTL(rdb, 15, 900, 120)
	keySlots := slotCache.(service.APIKeyConcurrencyCache)
	slots := service.NewConcurrencyService(slotCache)
	sessionScenario := input.Scenario == "session_recovery"
	var currentRound atomic.Int32
	currentRound.Store(1)
	twoAccounts := sessionScenario || input.Scenario == "group_recovers" || input.Scenario == "group_exhausted" || input.Scenario == "same_account_retry"
	observe := func(phase string, group int64, accountID ...int64) {
		readCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		keys, e1 := keySlots.GetAPIKeyConcurrencyBatch(readCtx, []int64{7})
		users, e2 := slotCache.GetUserConcurrency(readCtx, 8)
		accounts, e3 := slotCache.GetAccountConcurrency(readCtx, 9911)
		if twoAccounts {
			for _, id := range []int64{9912, 9920, 9921} {
				count, err := slotCache.GetAccountConcurrency(readCtx, id)
				accounts += count
				e3 = errors.Join(e3, err)
			}
		}
		event := map[string]any{"round": currentRound.Load(), "phase": phase, "group": group, "slots": [3]int{keys[7], users, accounts}, "ms": time.Since(started).Milliseconds()}
		if len(accountID) > 0 {
			event["account"] = accountID[0]
		}
		if err := errors.Join(e1, e2, e3); err != nil {
			event["error"] = err.Error()
		}
		emit("trace", event)
	}
	var upstreamCalls, selectedGroup atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		group := selectedGroup.Load()
		accountID := int64(9911)
		if twoAccounts {
			if _, err := fmt.Sscanf(r.Header.Get("Authorization"), "Bearer local-upstream-fixture-%d", &accountID); err != nil {
				emit("error", map[string]any{"message": "invalid fixture credential"})
				http.Error(w, "fixture auth error", 500)
				return
			}
		}
		observe("upstream", int64(group), accountID)
		failureStatus := map[string]int{"upstream_503": 503, "upstream_400": 400, "upstream_429": 429, "all_503": 503}[input.Scenario]
		if twoAccounts && group == 1 && (accountID == 9911 || input.Scenario != "group_recovers") {
			failureStatus = 503
		}
		if sessionScenario {
			failureStatus = 0
			if currentRound.Load() == 1 && accountID != 9921 {
				failureStatus = 503
			}
		}
		if failureStatus != 0 && (sessionScenario || group == 1 || input.Scenario == "all_503") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(failureStatus)
			_, _ = io.WriteString(w, `{"error":{"type":"server_error","message":"controlled playground upstream failure"}}`)
			return
		}
		text := fmt.Sprintf("【模拟上游 / 分组 %d】已收到：%s", group, input.Prompt)
		response := map[string]any{"id": "resp_playground", "object": "response", "model": "gpt-5.1", "status": "completed", "output": []any{map[string]any{"id": "msg_playground", "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}}}, "usage": map[string]any{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15}}
		if !input.Stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(response)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(name string, data any) bool {
			encoded, err := json.Marshal(data)
			if err != nil {
				return false
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, encoded); err != nil {
				return false
			}
			return http.NewResponseController(w).Flush() == nil
		}
		if !send("response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "resp_playground", "object": "response", "model": "gpt-5.1", "status": "in_progress", "output": []any{}}}) {
			return
		}
		// Deliberate fixture pacing, not provider/network latency.
		for _, part := range []string{fmt.Sprintf("【模拟上游 / 分组 %d】", group), "已收到：", input.Prompt} {
			timer := time.NewTimer(220 * time.Millisecond)
			select {
			case <-r.Context().Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if !send("response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": "msg_playground", "output_index": 0, "content_index": 0, "delta": part}) {
				return
			}
		}
		send("response.completed", map[string]any{"type": "response.completed", "response": response})
	}))
	defer upstream.Close()
	cfg := &config.Config{}
	cfg.Default.RateMultiplier = 1
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.StreamDataIntervalTimeout = 5
	settings := service.NewSettingService(&failoverAcceptanceSettings{enabled: input.Enabled}, nil)
	groups := &failoverIntegrationGroups{groups: map[int64]*service.Group{
		1: {ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1, RPMLimit: 100},
		2: {ID: 2, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 2, RPMLimit: 100},
		3: {ID: 3, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 3, RPMLimit: 100},
	}}
	user := &service.User{ID: 8, Status: service.StatusActive, Balance: 100, Concurrency: 1}
	users := &failoverIntegrationUsers{user: user}
	groupID := int64(1)
	key := &service.APIKey{ID: 7, UserID: 8, Key: "sk-playground-local-only", Status: service.StatusActive, GroupID: &groupID, GroupIDs: []int64{1, 2, 3}, Group: groups.groups[1], User: user, AllowLongContext: true, ConcurrencyLimit: 1}
	// The two-account scenarios only populate groups 1 and 2. Let the
	// second group exercise the real last-group account retry path.
	if twoAccounts {
		key.GroupIDs = []int64{1, 2}
	}
	keysRepo := &failoverIntegrationKeys{key: key, revoke: input.Scenario == "revoked"}
	keys := service.NewAPIKeyService(keysRepo, users, groups, nil, nil, nil, cfg)
	keys.SetGroupPolicy(settings)
	keys.SetGroupRouter(failoverIntegrationPolicy{})
	if sessionScenario {
		keys.SetGroupRouter(affinityIntegrationPolicy{cache: repository.NewGatewayCache(rdb).(service.RouteGroupBindingCache)})
	}
	keys.SetConcurrencyService(slots)
	accounts := &failoverIntegrationAccounts{firstAvailable: twoAccounts || input.Scenario == "healthy" || strings.HasPrefix(input.Scenario, "upstream_") || input.Scenario == "all_503", allUnavailable: input.Scenario == "all_empty", beforeSelect: func(id int64) {
		selectedGroup.Store(int32(id))
		observe("scheduler", id)
	}, account: service.Account{ID: 9911, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{1, 2, 3}, Credentials: map[string]any{"api_key": "local-upstream-fixture", "base_url": upstream.URL}, Extra: map[string]any{"openai_passthrough": true}}}
	if twoAccounts {
		accounts.groupAccounts = make(map[int64][]service.Account)
		ids := []int64{9911, 9912, 9921}
		if sessionScenario {
			ids = []int64{9911, 9912, 9920, 9921}
		}
		for i, id := range ids {
			a := accounts.account
			a.ID, a.Priority = id, i+1
			group := int64(1)
			if id >= 9920 {
				group = 2
			}
			a.GroupIDs = []int64{group}
			a.Credentials = map[string]any{"api_key": fmt.Sprintf("local-upstream-fixture-%d", id), "base_url": upstream.URL}
			if input.Scenario == "same_account_retry" && id == 9911 {
				a.Credentials["pool_mode"] = true
				a.Credentials["pool_mode_retry_count"] = float64(1)
				a.Credentials["pool_mode_retry_status_codes"] = []any{float64(503)}
			}
			accounts.groupAccounts[group] = append(accounts.groupAccounts[group], a)
		}
	}
	payload := map[string]any{"model": "gpt-5.1", "input": input.Prompt, "stream": input.Stream}
	var continuationCache service.GatewayCache
	if sessionScenario {
		continuationCache = repository.NewGatewayCache(rdb)
	}
	switch input.RequestKind {
	case "tools":
		payload["tools"] = []any{map[string]any{"type": "function", "name": "fixture_tool", "parameters": map[string]any{"type": "object"}}}
	case "unowned":
		payload["previous_response_id"] = "resp_unowned_local_fixture"
	case "owned":
		payload["previous_response_id"] = "resp_owned_local_fixture"
		accounts.account.Schedulable = false
		accounts.beforeGet = func(int64) { selectedGroup.Store(1); observe("owner_scheduler", 1) }
		continuationCache = repository.NewGatewayCache(rdb)
		store := service.NewOpenAIWSStateStore(continuationCache)
		if err := store.BindResponseAccount(ctx, 1, "resp_owned_local_fixture", 9911, time.Minute); err != nil {
			return err
		}
		if err := store.BindHTTPResponseOwner(ctx, 1, "resp_owned_local_fixture", user.ID, key.ID, time.Minute); err != nil {
			return err
		}
	}
	rpm := repository.NewUserRPMCache(rdb)
	billing := service.NewBillingCacheService(nil, users, nil, keysRepo, rpm, nil, cfg, nil)
	defer billing.Stop()
	usage := &failoverIntegrationUsage{logs: make(chan *service.UsageLog, 8)}
	settlement := &failoverAcceptanceBilling{commands: make(chan service.UsageBillingCommand, 8)}
	gateway := service.NewOpenAIGatewayService(accounts, nil, usage, settlement, users, nil, nil, continuationCache, cfg, nil, slots, service.NewBillingService(cfg, nil), nil, billing, repository.NewHTTPUpstream(cfg), &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
	defer gateway.StopOpenAICodexTicketHarvester()
	defer gateway.CloseOpenAIWSPool()
	h := handler.NewOpenAIGatewayHandler(gateway, slots, billing, keys, nil, nil, nil, nil, cfg)
	logCore, logs := observer.New(zap.DebugLevel)
	router := gin.New()
	var attempts atomic.Int32
	router.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(logger.IntoContext(c.Request.Context(), zap.New(logCore)))
		c.Next()
	})
	router.Use(middleware.Recovery())
	router.Use(func(c *gin.Context) {
		attempts.Add(1)
		observe("attempt_start", 0)
		defer observe("attempt_end", 0)
		c.Next()
	})
	router.Use(gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)))
	router.POST("/v1/responses", h.Responses)
	srv := ProvideHTTPServer(cfg, router, NewLifecycle())
	finished := make(chan struct{}, 1)
	ingress := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { finished <- struct{}{} }()
		srv.Handler.ServeHTTP(w, r)
	}))
	defer ingress.Close()
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	rounds := 1
	if sessionScenario {
		rounds = 2
	}
	var roundResults []map[string]any
	var wire bytes.Buffer
	var status int
	for round := 1; round <= rounds; round++ {
		currentRound.Store(int32(round))
		emit("round", map[string]any{"round": round, "recovered": round > 1, "session_id": "playground-session"})
		emit("request", payload)
		beforeCalls, beforeAttempts := upstreamCalls.Load(), attempts.Load()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ingress.URL+"/v1/responses", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+key.Key)
		req.Header.Set("Content-Type", "application/json")
		if sessionScenario {
			req.Header.Set("Session-Id", "playground-session")
		}
		res, err := ingress.Client().Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		emit("response", map[string]any{"status": res.StatusCode, "content_type": res.Header.Get("Content-Type")})
		// Emit complete UTF-8 lines (all fixture JSON/SSE has newline boundaries).
		wire.Reset()
		buffer := make([]byte, 4096)
		var pending []byte
		for {
			n, readErr := res.Body.Read(buffer)
			if n > 0 {
				wire.Write(buffer[:n])
				pending = append(pending, buffer[:n]...)
				if end := bytes.LastIndexByte(pending, '\n'); end >= 0 {
					emit("chunk", map[string]any{"text": string(pending[:end+1])})
					pending = append(pending[:0], pending[end+1:]...)
				}
			}
			if readErr != nil {
				if readErr != io.EOF {
					return readErr
				}
				break
			}
		}
		if len(pending) > 0 {
			emit("chunk", map[string]any{"text": string(pending)})
		}
		select {
		case <-finished:
		case <-ctx.Done():
			return ctx.Err()
		}
		observe("request_end", 0)
		status = res.StatusCode
		roundResults = append(roundResults, map[string]any{"round": round, "status": status, "attempts": attempts.Load() - beforeAttempts, "upstream_calls": upstreamCalls.Load() - beforeCalls})
		_ = res.Body.Close()
	}
	userRPM, err := rpm.GetUserRPM(ctx, user.ID)
	if err != nil {
		return err
	}
	groupRPM := make([]int, 3)
	for i := range groupRPM {
		groupRPM[i], err = rpm.GetUserGroupRPM(ctx, user.ID, int64(i+1))
		if err != nil {
			return err
		}
	}
	usageRows := make([]playgroundUsage, 0)
	for len(usage.logs) > 0 {
		row := <-usage.logs
		usageRows = append(usageRows, playgroundUsage{GroupID: row.GroupID, InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, RateMultiplier: row.RateMultiplier, SimulatedCost: row.ActualCost})
	}
	panicCount := logs.FilterMessage("openai.responses_panic_recovered").Len() + int(recoveries.usagePanics.Load()-usagePanicsBefore) + int(recoveries.ginWrites.Load()-ginWritesBefore)
	emit("result", map[string]any{"status": status, "rounds": roundResults, "attempts": attempts.Load(), "auth_reads": keysRepo.reads, "groups": accounts.selected, "upstream_calls": upstreamCalls.Load(), "user_rpm": userRPM, "group_rpm": groupRPM, "usage": usageRows, "settlements": len(settlement.commands), "panics": panicCount, "diagnostics_dropped": dropped.Load(), "buffer_overflow": usage.overflow.Load() || settlement.overflow.Load(), "elapsed_ms": time.Since(started).Milliseconds(), "body": wire.String(), "fixture": true})
	return nil
}
