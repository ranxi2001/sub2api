//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const failoverE2EGroupID = int64(7700)

// relayCall is what a relay saw of one attempt.
type relayCall struct {
	relay, key, session string
}

// failoverE2E runs the real handlers, schedulers and HTTP transport against
// local relays.
type failoverE2E struct {
	mu    sync.Mutex
	calls []relayCall
}

type relayAnswer func(w http.ResponseWriter, r *http.Request, attempt int)

func (e *failoverE2E) relay(t *testing.T, name string, answer relayAnswer) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		session := r.Header.Get("session_id")
		if parsed := service.ParseMetadataUserID(gjson.GetBytes(body, "metadata.user_id").String()); parsed != nil {
			session = parsed.SessionID
		}
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if key == "" {
			key = r.Header.Get("x-api-key")
		}
		e.mu.Lock()
		e.calls = append(e.calls, relayCall{relay: name, key: key, session: session})
		attempt := len(e.calls)
		e.mu.Unlock()
		answer(w, r, attempt)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func (e *failoverE2E) keys() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	keys := make([]string, 0, len(e.calls))
	for _, call := range e.calls {
		keys = append(keys, call.key)
	}
	return keys
}

func failoverE2EAccount(id int64, platform, key, baseURL string) *service.Account {
	return &service.Account{
		ID: id, Name: key, Platform: platform, Type: service.AccountTypeAPIKey, Status: service.StatusActive,
		Schedulable: true, Concurrency: 5, Priority: int(id), GroupIDs: []int64{failoverE2EGroupID},
		AccountGroups: []service.AccountGroup{{AccountID: id, GroupID: failoverE2EGroupID}},
		Credentials:   map[string]any{"api_key": key, "base_url": baseURL},
		Extra:         map[string]any{"openai_responses_supported": true},
	}
}

type failoverSettingRepo struct {
	service.SettingRepository
	value string
}

func (r failoverSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if key == service.SettingKeyRetryMode {
		return service.RetryModeFull, nil
	}
	if key == service.SettingKeyRequestFailoverSettings && r.value != "" {
		return r.value, nil
	}
	return "", service.ErrSettingNotFound
}

func (r failoverSettingRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (e *failoverE2E) gateway(t *testing.T, platform, settings string, accounts ...*service.Account) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	group := &service.Group{ID: failoverE2EGroupID, Platform: platform, Status: service.StatusActive, Hydrated: true, AllowMessagesDispatch: true}
	settingService := service.NewSettingService(failoverSettingRepo{value: settings}, cfg)
	snapshot := service.NewSchedulerSnapshotService(&platformScopedSchedulerCache{fakeSchedulerCache{accounts: accounts}}, nil, nil, nil, nil)
	plain := make([]service.Account, 0, len(accounts))
	for _, account := range accounts {
		plain = append(plain, *account)
	}
	repo := excelBPSFailoverAccountRepo{openAIImagesFailoverAccountRepo{accounts: plain}}
	upstream := repository.NewHTTPUpstream(cfg)
	billing := service.NewBillingService(cfg, nil)
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	usage := &compositePoolUsageLogRepo{}
	deferred := service.NewDeferredService(nil, nil, 0)

	claude := service.NewGatewayService(repo, &fakeGroupRepo{group: group}, usage, nil, nil, nil, nil, nil, cfg, snapshot, nil,
		billing, nil, nil, nil, upstream, deferred, nil, nil, nil, nil, settingService, nil, nil, nil, nil, nil, nil)
	openAI := service.NewOpenAIGatewayService(repo, nil, usage, nil, nil, nil, nil, nil, cfg, nil, nil, billing, nil, nil, upstream,
		deferred, nil, nil, nil, nil, nil, settingService, nil)
	t.Cleanup(openAI.StopOpenAICodexTicketHarvester)
	t.Cleanup(openAI.CloseOpenAIWSPool)
	concurrency := service.NewConcurrencyService(&fakeConcurrencyCache{})
	openAIHandler := NewOpenAIGatewayHandler(openAI, concurrency, billingCache, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	openAIHandler.maxAccountSwitches = 5
	claudeHandler := &GatewayHandler{
		gatewayService: claude, openAIGatewayService: openAI, billingCacheService: billingCache,
		concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatClaude, 0), maxAccountSwitches: 5, cfg: cfg, openAIHandler: openAIHandler,
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		groupID := failoverE2EGroupID
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 1, UserID: 2, GroupID: &groupID, Group: group, Status: service.StatusActive,
			User: &service.User{ID: 2, Concurrency: 10, Balance: 100, Status: service.StatusActive}, AllowLongContext: true})
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 2, Concurrency: 10})
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, group))
	})
	router.POST("/v1/responses", openAIHandler.Responses)
	router.POST("/v1/chat/completions", openAIHandler.ChatCompletions)
	if platform == service.PlatformAnthropic {
		router.POST("/v1/messages", claudeHandler.Messages)
	} else {
		router.POST("/v1/messages", openAIHandler.Messages)
	}
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server.URL
}

type failoverE2ERoute struct {
	name, platform, path, body string
	success                    string
	opening                    string
}

const failoverE2ESession = "11111111-2222-4333-8444-555555555555"

func failoverE2ERoutes() []failoverE2ERoute {
	responses := "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r1\",\"status\":\"in_progress\"}}\n\n"
	responsesDone := responses + "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"content_index\":0,\"delta\":\"all good\"}\n\n" +
		"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\",\"model\":\"gpt-5.4\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"all good\"}]}],\"usage\":{\"input_tokens\":3,\"output_tokens\":1}}}\n\n"
	claude := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-sonnet-4-5\",\"content\":[],\"usage\":{\"input_tokens\":3,\"output_tokens\":0}}}\n\n"
	claudeDone := claude + "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"all good\"}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	userID := fmt.Sprintf(`{\"device_id\":\"%s\",\"account_uuid\":\"\",\"session_id\":\"%s\"}`, strings.Repeat("a", 64), failoverE2ESession)
	messages := `"max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"` + userID + `"}}`
	return []failoverE2ERoute{
		{"responses", service.PlatformOpenAI, "/v1/responses", `{"model":"gpt-5.4","stream":true,"input":"hi"}`, responsesDone, responses},
		{"chat completions", service.PlatformOpenAI, "/v1/chat/completions", `{"model":"gpt-5.4","stream":true,"messages":[{"role":"user","content":"hi"}]}`, responsesDone, responses},
		{"messages through OpenAI", service.PlatformOpenAI, "/v1/messages", `{"model":"gpt-5.4",` + messages, responsesDone, responses},
		{"messages", service.PlatformAnthropic, "/v1/messages", `{"model":"claude-sonnet-4-5",` + messages, claudeDone, claude},
	}
}

func (r failoverE2ERoute) post(t *testing.T, gateway string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, gateway+r.path, strings.NewReader(r.body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("session_id", failoverE2ESession)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}

func answerStatus(status int, body string) relayAnswer {
	return func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func answerStream(stream string, thenHang bool) relayAnswer {
	return func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
		w.(http.Flusher).Flush()
		if thenHang {
			<-r.Context().Done()
		}
	}
}

const relayBusy = `{"error":{"type":"upstream_error","message":"Upstream request failed"}}`

func TestRequestFailoverEndToEnd(t *testing.T) {
	const enabled = `{"enabled":true}`
	const fast = `{"enabled":true,"first_output_seconds":5,"high_effort_first_output_seconds":5,"max_timeout_switches":2}`
	for _, route := range failoverE2ERoutes() {
		t.Run(route.name, func(t *testing.T) {
			t.Parallel()
			t.Run("502 moves to another provider", func(t *testing.T) {
				e := &failoverE2E{}
				a := e.relay(t, "a", answerStatus(http.StatusBadGateway, relayBusy))
				b := e.relay(t, "b", answerStream(route.success, false))
				gateway := e.gateway(t, route.platform, enabled,
					failoverE2EAccount(1, route.platform, "a1", a), failoverE2EAccount(2, route.platform, "a2", a), failoverE2EAccount(3, route.platform, "b1", b))
				status, body := route.post(t, gateway)
				require.Equal(t, http.StatusOK, status, body)
				require.Contains(t, body, "all good")
				require.Equal(t, []string{"a1", "b1"}, e.keys(), "the second key of the broken provider must be skipped")
			})

			t.Run("off by default", func(t *testing.T) {
				e := &failoverE2E{}
				a := e.relay(t, "a", answerStatus(http.StatusBadGateway, relayBusy))
				b := e.relay(t, "b", answerStream(route.success, false))
				gateway := e.gateway(t, route.platform, "",
					failoverE2EAccount(1, route.platform, "a1", a), failoverE2EAccount(2, route.platform, "a2", a), failoverE2EAccount(3, route.platform, "b1", b))
				status, body := route.post(t, gateway)
				require.Equal(t, http.StatusOK, status, body)
				require.Equal(t, []string{"a1", "a2", "b1"}, e.keys())
			})

			t.Run("the only account gets a new session", func(t *testing.T) {
				e := &failoverE2E{}
				a := e.relay(t, "a", func(w http.ResponseWriter, r *http.Request, attempt int) {
					if attempt == 1 {
						answerStatus(http.StatusBadGateway, relayBusy)(w, r, attempt)
						return
					}
					answerStream(route.success, false)(w, r, attempt)
				})
				gateway := e.gateway(t, route.platform, enabled, failoverE2EAccount(1, route.platform, "a1", a))
				status, body := route.post(t, gateway)
				require.Equal(t, http.StatusOK, status, body)
				require.Contains(t, body, "all good")
				require.Len(t, e.calls, 2)
				require.NotEmpty(t, e.calls[1].session)
				require.NotEqual(t, e.calls[0].session, e.calls[1].session)
			})

			t.Run("a bad request is returned", func(t *testing.T) {
				e := &failoverE2E{}
				a := e.relay(t, "a", answerStatus(http.StatusBadRequest, `{"error":{"type":"invalid_request_error","message":"max_tokens is too large"}}`))
				b := e.relay(t, "b", answerStream(route.success, false))
				gateway := e.gateway(t, route.platform, enabled, failoverE2EAccount(1, route.platform, "a1", a), failoverE2EAccount(3, route.platform, "b1", b))
				status, _ := route.post(t, gateway)
				require.Equal(t, http.StatusBadRequest, status)
				require.Equal(t, []string{"a1"}, e.keys())
			})

			t.Run("silence moves on", func(t *testing.T) {
				e := &failoverE2E{}
				a := e.relay(t, "a", answerStream(route.opening, true))
				b := e.relay(t, "b", answerStream(route.success, false))
				gateway := e.gateway(t, route.platform, fast, failoverE2EAccount(1, route.platform, "a1", a), failoverE2EAccount(3, route.platform, "b1", b))
				begin := time.Now()
				status, body := route.post(t, gateway)
				require.Equal(t, http.StatusOK, status, body)
				require.Contains(t, body, "all good")
				require.Equal(t, []string{"a1", "b1"}, e.keys())
				require.Equal(t, 1, strings.Count(body, strings.TrimSpace(failoverE2EOpeningEvent(route, body))), "the customer sees one opening event")
				require.InDelta(t, 5, time.Since(begin).Seconds(), 2)
			})
		})
	}
}

// failoverE2EOpeningEvent returns the event that opens a stream of this route.
func failoverE2EOpeningEvent(route failoverE2ERoute, body string) string {
	switch route.path {
	case "/v1/messages":
		return "event: message_start"
	case "/v1/responses":
		return "event: response.created"
	default:
		first, _, _ := strings.Cut(body, "\n")
		return first
	}
}
