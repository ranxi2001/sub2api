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

type videoFramingWriter struct {
	http.ResponseWriter
	events *videoAcceptanceEvents
}

func (w *videoFramingWriter) WriteHeader(code int) {
	w.events.add("reply")
	w.ResponseWriter.WriteHeader(code)
}
func (w *videoFramingWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
	w.events.add("flush")
}

// Keep the original OpenAI eight-case fixture and its assertions untouched.
// These fixtures exercise the actual native handlers and Wan create adapter.
func TestVideoTaskBufferedAcknowledgements(t *testing.T) {
	for _, protocol := range []string{"grok", "seedance", "minimax", "wan"} {
		t.Run(protocol, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			platform, model, path := service.PlatformGrok, "grok-imagine-video", "/v1/videos/generations"
			requestBody := `{"model":"grok-imagine-video","prompt":"waves","duration":8,"resolution":"720p"}`
			upstreamBody := `{"request_id":"native-framing-task","status":"pending"}`
			idField, expectedTaskID := "request_id", "native-framing-task"
			duration, resolution := 8, "720p"
			switch protocol {
			case "seedance":
				platform, model, path = service.PlatformOpenAI, "doubao-seedance", "/api/v3/contents/generations/tasks"
				requestBody = `{"model":"doubao-seedance","content":[{"type":"text","text":"waves"}]}`
				upstreamBody = `{"id":"native-framing-task","status":"queued"}`
				idField, expectedTaskID = "id", "seedance:native-framing-task"
				duration, resolution = 0, ""
			case "minimax":
				platform, model, path = service.PlatformMiniMax, "MiniMax-H3", "/v1/videos"
				requestBody = `{"model":"MiniMax-H3","prompt":"waves","seconds":"1"}`
				upstreamBody = `{"id":"native-framing-task","status":"queued"}`
				idField, expectedTaskID = "id", "minimax-h3:native-framing-task"
				duration, resolution = 1, "768p"
			case "wan":
				platform, model, path = service.PlatformQwen, "wan3.0-video", "/v1/videos"
				requestBody = `{"model":"wan3.0-video","prompt":"waves","seconds":8,"resolution":"720p"}`
				upstreamBody = `{"output":{"task_id":"native-framing-task","task_status":"PENDING"}}`
				idField, expectedTaskID = "id", ""
			}
			events := &videoAcceptanceEvents{}
			groupID, unitPrice := int64(24), 0.25
			group := &service.Group{ID: groupID, Platform: platform, AllowImageGeneration: true, RateMultiplier: 1,
				VideoPrice720P: &unitPrice, VideoModelPrices: map[string]map[string]float64{service.MiniMaxH3PriceFamily: {"request_1s": 0.02}}}
			if protocol == "wan" {
				group.ModelPricing = []service.ChannelModelPricing{{Models: []string{model}, BillingMode: service.BillingModeVideo, PerRequestPrice: &unitPrice}}
			}
			account := service.Account{ID: 1, Platform: platform, Type: service.AccountTypeAPIKey, Status: service.StatusActive,
				Schedulable: true, Concurrency: 5, GroupIDs: []int64{groupID}, Credentials: map[string]any{
					"api_key": "fixture-upstream-key", "base_url": "https://video-fixture.example/v1",
					"openai_capabilities": []string{"seedance", "videos"}, "qwen_video_protocol": "dashscope",
					"model_mapping": map[string]any{model: model},
				}}
			repo := openAIImagesFailoverAccountRepo{accounts: []service.Account{account}}
			bindings := &videoAcceptanceBindings{openAIVideoBindings: openAIVideoBindings{tasks: map[string]int64{}}, events: events}
			upstream := &grokMediaSlotUpstream{call: func(req *http.Request, _ int64) (*http.Response, error) {
				if req.Method != http.MethodPost {
					return nil, errors.New("fixture accepts only the single generation POST")
				}
				events.add("upstream")
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}, "Content-Length": {"999999"}},
					Body: io.NopCloser(strings.NewReader(upstreamBody))}, nil
			}}
			slots := &grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}}
			concurrency := service.NewConcurrencyService(slots)
			cfg := &config.Config{RunMode: config.RunModeSimple}
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			pricing := service.NewBillingService(cfg, nil)
			var resolver *service.ModelPricingResolver
			if protocol == "wan" {
				resolver = service.NewModelPricingResolver(nil, pricing)
			}
			usage := &cachedBillingUsageRepo{}
			gateway := service.NewOpenAIGatewayService(repo, nil, usage, nil, nil, nil, nil, bindings, cfg, nil, concurrency,
				pricing, nil, billing, upstream, nil, nil, service.NewGrokTokenProvider(repo, nil), resolver, nil, nil, nil, nil)
			h := NewOpenAIGatewayHandler(gateway, concurrency, billing, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
			entered, finished, release := make(chan string, 1), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			h.videoTasks = &videoAcceptanceHistory{create: func(ctx context.Context, task *service.VideoTask) error {
				events.add("history")
				entered <- task.TaskID
				defer close(finished)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 20, UserID: 10, GroupID: &groupID, Group: group, User: &service.User{ID: 10}})
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 10, Concurrency: 5})
			})
			switch protocol {
			case "grok":
				router.POST(path, h.GrokVideoGeneration)
			case "seedance":
				router.POST(path, h.SeedanceTasks)
			case "minimax":
				router.POST(path, h.MiniMaxH3Videos)
			case "wan":
				router.POST(path, func(c *gin.Context) { h.TryOpenAIVideoGeneration(c) })
			}
			done := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				defer close(done)
				router.ServeHTTP(&videoFramingWriter{ResponseWriter: w, events: events}, req)
			}))
			defer server.Close()
			defer unblock()
			type reply struct {
				status int
				length int64
				body   []byte
				err    error
			}
			replies := make(chan reply, 1)
			go func() {
				// Shorter than history's two-second budget: EOF cannot depend on it.
				client := &http.Client{Timeout: 1500 * time.Millisecond}
				resp, err := client.Post(server.URL+path, "application/json", strings.NewReader(requestBody))
				if err != nil {
					replies <- reply{err: err}
					return
				}
				defer func() { _ = resp.Body.Close() }()
				body, err := io.ReadAll(resp.Body)
				replies <- reply{status: resp.StatusCode, length: resp.ContentLength, body: body, err: err}
			}()
			var taskID string
			select {
			case taskID = <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("history was not reached")
			}
			select {
			case result := <-replies:
				require.NoError(t, result.err, "buffered acknowledgement must finish before history, including under a short client deadline")
				require.Equal(t, http.StatusOK, result.status)
				require.Equal(t, int64(len(result.body)), result.length, "frame the actual downstream bytes, not the upstream length")
				select {
				case <-finished:
					t.Fatal("history delayed complete acknowledgement")
				default:
				}
				require.NotEmpty(t, gjson.GetBytes(result.body, idField).String())
				if protocol == "wan" {
					require.Equal(t, gjson.GetBytes(result.body, idField).String(), taskID)
					require.True(t, service.IsOpenAIVideoTaskID(taskID))
				} else {
					require.Equal(t, expectedTaskID, taskID)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("acknowledgement was not received")
			}
			owner, err := gateway.ResolveGrokMediaVideoRequestAccount(context.Background(), &groupID, taskID, 10, 20)
			require.NoError(t, err)
			require.Equal(t, int64(1), owner)
			pending, err := gateway.LoadGrokVideoPendingBilling(context.Background(), taskID, 10, 20)
			require.NoError(t, err)
			require.NotNil(t, pending)
			require.Equal(t, model, pending.Model)
			require.Equal(t, duration, pending.VideoDurationSeconds)
			require.Equal(t, resolution, pending.VideoResolution)
			order := []string{"upstream", "reply", "bind", "pending", "flush", "history"}
			if protocol == "wan" {
				order = []string{"upstream", "bind", "pending", "reply", "flush", "history"}
				require.Equal(t, "native-framing-task", pending.UpstreamTaskID)
				require.NotNil(t, pending.WanUnitPrice)
				require.Equal(t, unitPrice, *pending.WanUnitPrice)
			}
			if protocol == "minimax" {
				require.NotNil(t, pending.MiniMaxH3BaseCost)
				require.Equal(t, 0.02, *pending.MiniMaxH3BaseCost)
			}
			require.Equal(t, order, events.snapshot(), "history must follow the existing critical acceptance chain")
			require.Equal(t, 1, upstream.calls, "framing/history must not replay generation")
			require.Empty(t, usage.logs, "create/history must not settle billing")
			unblock()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("handler did not finish")
			}
			slots.assertReleased(t)
		})
	}
}
