//go:build unit

package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type videoAcceptanceEvents struct {
	mu    sync.Mutex
	names []string
}

func (e *videoAcceptanceEvents) add(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.names = append(e.names, name)
}
func (e *videoAcceptanceEvents) snapshot() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.names...)
}

// Unlike the older in-memory cache fake, these writes honor cancellation just
// as the actual Redis client does. This makes the acceptance failure observable.
type videoAcceptanceBindings struct {
	openAIVideoBindings
	events *videoAcceptanceEvents
}

func (b *videoAcceptanceBindings) SetSessionAccountID(ctx context.Context, group int64, key string, owner int64, ttl time.Duration) error {
	b.events.add("bind")
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.openAIVideoBindings.SetSessionAccountID(ctx, group, key, owner, ttl)
}
func (b *videoAcceptanceBindings) SetGrokVideoPendingBilling(ctx context.Context, key string, body []byte, ttl time.Duration) error {
	b.events.add("pending")
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.openAIVideoBindings.SetGrokVideoPendingBilling(ctx, key, body, ttl)
}

type videoAcceptanceHistory struct {
	service.VideoTaskRepository
	create func(context.Context, *service.VideoTask) error
}

func (r *videoAcceptanceHistory) Create(ctx context.Context, task *service.VideoTask) error {
	return r.create(ctx, task)
}

type videoAcceptanceWriter struct {
	*httptest.ResponseRecorder
	events     *videoAcceptanceEvents
	afterReply func()
}

func (w *videoAcceptanceWriter) WriteHeader(code int) {
	w.events.add("reply")
	w.ResponseRecorder.WriteHeader(code)
}
func (w *videoAcceptanceWriter) Write(body []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(body)
	if w.afterReply != nil {
		w.afterReply()
		w.afterReply = nil
	}
	return n, err
}
func (w *videoAcceptanceWriter) Flush() { w.ResponseRecorder.Flush(); w.events.add("flush") }

type videoAcceptanceFixture struct {
	router   *gin.Engine
	handler  *OpenAIGatewayHandler
	gateway  *service.OpenAIGatewayService
	bindings *videoAcceptanceBindings
	events   *videoAcceptanceEvents
	upstream *grokMediaSlotUpstream
	slots    *grokMediaSlotsCache
	usage    *cachedBillingUsageRepo
	groupID  int64
}

func newVideoAcceptanceFixture(t *testing.T) *videoAcceptanceFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	f := &videoAcceptanceFixture{events: &videoAcceptanceEvents{}, groupID: 24, usage: &cachedBillingUsageRepo{}}
	unitPrice := 0.25
	group := &service.Group{ID: f.groupID, Platform: service.PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1, VideoPrice720P: &unitPrice}
	account := service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive,
		Schedulable: true, GroupIDs: []int64{f.groupID}, Concurrency: 5, Credentials: map[string]any{
			"base_url": "https://video-fixture.example/v1", "api_key": "fixture-upstream-key", "openai_capabilities": []string{"videos"},
			"model_mapping": map[string]any{"fixture-video": "fixture-video"},
		}}
	f.bindings = &videoAcceptanceBindings{openAIVideoBindings: openAIVideoBindings{tasks: map[string]int64{}}, events: f.events}
	f.upstream = &grokMediaSlotUpstream{call: func(req *http.Request, _ int64) (*http.Response, error) {
		if req.Method != http.MethodPost {
			return nil, errors.New("fixture only permits the single create POST")
		}
		f.events.add("upstream")
		return &http.Response{StatusCode: http.StatusAccepted, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"fixture-upstream-task","status":"queued"}`))}, nil
	}}
	f.slots = &grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}}
	concurrency := service.NewConcurrencyService(f.slots)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	f.gateway = service.NewOpenAIGatewayService(openAIImagesFailoverAccountRepo{accounts: []service.Account{account}}, nil, f.usage, nil,
		nil, nil, nil, f.bindings, cfg, nil, concurrency, service.NewBillingService(cfg, nil), nil, billing, f.upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	f.handler = NewOpenAIGatewayHandler(f.gateway, concurrency, billing, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	f.router = gin.New()
	f.router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 20, UserID: 10, GroupID: &f.groupID, Group: group, User: &service.User{ID: 10}})
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 10, Concurrency: 5})
	})
	f.router.POST("/v1/videos", func(c *gin.Context) { f.handler.TryOpenAIVideoGeneration(c) })
	return f
}

func (f *videoAcceptanceFixture) assertAccepted(t *testing.T, status int, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusAccepted, status, "history must not change accepted video acknowledgement")
	require.Equal(t, "queued", gjson.GetBytes(body, "status").String())
	id := gjson.GetBytes(body, "id").String()
	require.True(t, service.IsOpenAIVideoTaskID(id))
	owner, err := f.gateway.ResolveGrokMediaVideoRequestAccount(context.Background(), &f.groupID, id, 10, 20)
	require.NoError(t, err)
	require.Equal(t, int64(1), owner, "accepted task must retain its account binding")
	pending, err := f.gateway.LoadGrokVideoPendingBilling(context.Background(), id, 10, 20)
	require.NoError(t, err)
	require.NotNil(t, pending)
	require.Equal(t, "fixture-upstream-task", pending.UpstreamTaskID)
	require.Equal(t, "fixture-video", pending.Model)
	require.Equal(t, 8, pending.VideoDurationSeconds)
	require.Equal(t, "720p", pending.VideoResolution)
	require.Equal(t, 1, f.upstream.calls, "history outcomes must not replay the accepted POST")
	require.Empty(t, f.usage.logs, "acceptance/history must not perform settlement")
}

func TestVideoTaskHistoryPreservesAcceptance(t *testing.T) {
	for _, mode := range []string{"none", "none_cancelled", "healthy", "failure", "blocked", "timeout", "cancelled", "blocked_cancelled"} {
		t.Run(mode, func(t *testing.T) {
			f := newVideoAcceptanceFixture(t)
			requestCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			entered := make(chan struct{})
			release := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			defer unblock()
			var historyDeadline bool
			var historyErr error
			if mode != "none" && mode != "none_cancelled" {
				f.handler.videoTasks = &videoAcceptanceHistory{create: func(ctx context.Context, _ *service.VideoTask) error {
					f.events.add("history")
					deadline, ok := ctx.Deadline()
					historyDeadline = ok && time.Until(deadline) <= 2*time.Second
					close(entered)
					switch mode {
					case "failure":
						return errors.New("fixture history write failed")
					case "blocked", "blocked_cancelled":
						select {
						case <-release:
						case <-ctx.Done():
						}
					case "timeout":
						<-ctx.Done()
					case "cancelled":
						cancel()
					}
					historyErr = ctx.Err()
					return historyErr
				}}
			}
			writer := &videoAcceptanceWriter{ResponseRecorder: httptest.NewRecorder(), events: f.events}
			if mode == "none_cancelled" {
				writer.afterReply = cancel
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"fixture-video","prompt":"waves","seconds":8,"size":"1280x720"}`)).WithContext(requestCtx)
			req.Header.Set("Content-Type", "application/json")
			done := make(chan struct{})
			go func() { defer close(done); f.router.ServeHTTP(writer, req) }()
			t.Cleanup(func() {
				unblock()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Error("handler did not exit bounded history write")
				}
			})
			if mode == "blocked" || mode == "blocked_cancelled" {
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("history was not reached")
				}
				// The handler is still inside history.Create here. Its successful
				// acknowledgement and both critical writes must already exist.
				require.Equal(t, []string{"upstream", "bind", "pending", "reply", "flush", "history"}, f.events.snapshot(), "critical acceptance must precede history")
				f.assertAccepted(t, writer.Code, writer.Body.Bytes())
				require.True(t, writer.Flushed, "success bytes must be flushed before history blocks")
				if mode == "blocked_cancelled" {
					cancel()
				}
				unblock()
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("history exceeded its bounded lifecycle")
			}
			f.assertAccepted(t, writer.Code, writer.Body.Bytes())
			if mode == "none" || mode == "none_cancelled" {
				require.Equal(t, []string{"upstream", "bind", "pending", "reply"}, f.events.snapshot())
			} else {
				require.True(t, historyDeadline, "history must retain its own bounded deadline")
				require.Equal(t, []string{"upstream", "bind", "pending", "reply", "flush", "history"}, f.events.snapshot())
			}
			if mode == "timeout" {
				require.ErrorIs(t, historyErr, context.DeadlineExceeded)
			}
			if mode == "cancelled" || mode == "blocked_cancelled" {
				require.ErrorIs(t, requestCtx.Err(), context.Canceled)
				require.NoError(t, historyErr)
			}
			f.slots.assertReleased(t)
		})
	}
}

func TestVideoTaskHistoryDoesNotDelayReceiptBody(t *testing.T) {
	f := newVideoAcceptanceFixture(t)
	entered := make(chan struct{})
	finished := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	f.handler.videoTasks = &videoAcceptanceHistory{create: func(ctx context.Context, _ *service.VideoTask) error {
		close(entered)
		defer close(finished)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	handlerDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { defer close(handlerDone); f.router.ServeHTTP(w, r) }))
	defer server.Close()
	// Registered last so a failed assertion unblocks the handler before Close.
	defer unblock()
	type reply struct {
		status int
		length int64
		body   []byte
		err    error
	}
	replies := make(chan reply, 1)
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Post(server.URL+"/v1/videos", "application/json", strings.NewReader(`{"model":"fixture-video","seconds":8,"size":"1280x720"}`))
		if err != nil {
			replies <- reply{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		replies <- reply{status: resp.StatusCode, length: resp.ContentLength, body: body, err: err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("history was not reached")
	}
	select {
	case result := <-replies:
		require.NoError(t, result.err)
		require.Equal(t, int64(len(result.body)), result.length, "known reply length lets clients finish reading before handler return")
		select {
		case <-finished:
			t.Fatal("history delayed the complete HTTP acceptance body")
		default:
		}
		f.assertAccepted(t, result.status, result.body)
	case <-time.After(5 * time.Second):
		t.Fatal("acceptance body was not delivered")
	}
	unblock()
	select {
	case <-handlerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not return")
	}
	f.slots.assertReleased(t)
}
