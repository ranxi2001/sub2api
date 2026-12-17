//go:build unit

package routes

import (
	"bytes"
	"context"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type deepseekUploadSlots struct {
	service.ConcurrencyCache
	acquired, released int
	deny               bool
}

func (s *deepseekUploadSlots) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	if s.deny {
		return false, io.ErrClosedPipe
	}
	s.acquired++
	return true, nil
}

func (s *deepseekUploadSlots) ReleaseUserSlot(context.Context, int64, string) error {
	s.released++
	return nil
}

func newDeepseekUploadTestRouter(t *testing.T, cfg *config.Config, group *service.Group, slots *deepseekUploadSlots) *gin.Engine {
	t.Helper()
	cfg.RunMode = config.RunModeSimple
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	router := gin.New()
	h := &handler.Handlers{
		Gateway:       &handler.GatewayHandler{},
		OpenAIGateway: handler.NewOpenAIGatewayHandler(&service.OpenAIGatewayService{}, service.NewConcurrencyService(slots), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg),
		AsyncImage:    handler.NewAsyncImageHandler(nil, nil),
	}
	RegisterGatewayRoutes(router, h, func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{GroupID: &group.ID, Group: group, UserID: 7, User: &service.User{ID: 7}})
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7, Concurrency: 1})
		c.Next()
	}, nil, nil, nil, nil, nil, cfg)
	return router
}

func TestDeepseekToolsLimitsBeforeCompositePreread(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{MaxBodySize: 2048, TextMaxBodySize: 32}}
	router := newDeepseekUploadTestRouter(t, cfg, &service.Group{ID: 1, Platform: service.PlatformComposite}, &deepseekUploadSlots{})
	for _, path := range []string{"/v1/tools/search", "/v1/tools/fetch", "/v1/tools/tts", "/v1/files"} {
		bodySize := 33
		if path == "/v1/files" {
			bodySize = 2049
		}
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(strings.Repeat("x", bodySize)))
		req.ContentLength = -1
		req.Header.Set("anthropic-beta", "files-api-2025-04-14")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, 413, w.Code, path)
		require.Equal(t, path == "/v1/files", gjson.GetBytes(w.Body.Bytes(), "type").String() == "error")
		if path == "/v1/files" {
			require.Equal(t, "request_too_large", gjson.GetBytes(w.Body.Bytes(), "error.type").String())
		}
	}
}

func TestDeepseekFileContentRegisteredPlatformGate(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{MaxBodySize: 2048, TextMaxBodySize: 32}}
	router := newDeepseekUploadTestRouter(t, cfg, &service.Group{ID: 1, Platform: service.PlatformOpenAI}, &deepseekUploadSlots{})
	for _, beta := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodGet, "/v1/files/owned/content", nil)
		if beta {
			req.Header.Set("anthropic-beta", "files-api-2025-04-14")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if !beta {
			// The bare fixture has no account or store. OpenAI Files should now
			// reach its own dependency check, never the DeepSeek-only gate.
			require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
			continue
		}
		require.Equal(t, http.StatusNotFound, rec.Code)
		require.Equal(t, "DeepSeek tools API is not supported for this platform", gjson.GetBytes(rec.Body.Bytes(), "error.message").String())
		require.Equal(t, beta, gjson.GetBytes(rec.Body.Bytes(), "type").String() == "error")
	}
}

type admittedUploadReader struct {
	t     *testing.T
	slots *deepseekUploadSlots
	io.Reader
}

func (r admittedUploadReader) Read(p []byte) (int, error) {
	r.t.Helper()
	require.Equal(r.t, 1, r.slots.acquired-r.slots.released, "every body read must hold the user slot")
	return r.Reader.Read(p)
}

func TestDeepseekUploadAdmissionBeforeBodyRead(t *testing.T) {
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	require.NoError(t, w.WriteField("purpose", "user_data"))
	require.NoError(t, w.WriteField("purpose", "text_recognition"))
	require.NoError(t, w.Close())
	for _, tc := range []struct {
		path, platform  string
		allowlist, beta bool
	}{
		{"/v1/files", service.PlatformDeepseek, false, true},
		{"/v1/files", service.PlatformComposite, true, false},
		{"/v1/tools/ocr", service.PlatformDeepseek, true, false},
		{"/v1/tools/asr", service.PlatformComposite, false, false},
	} {
		t.Run(tc.path+"/"+tc.platform, func(t *testing.T) {
			cfg := &config.Config{Gateway: config.GatewayConfig{MaxBodySize: 1 << 20, TextMaxBodySize: 1024}}
			slots := &deepseekUploadSlots{}
			router := newDeepseekUploadTestRouter(t, cfg, allowlistGroup(tc.platform, tc.allowlist, "model"), slots)
			send := func(body []byte) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, tc.path, admittedUploadReader{t, slots, bytes.NewReader(body)})
				req.Header.Set("Content-Type", w.FormDataContentType())
				if tc.beta {
					req.Header.Set("anthropic-beta", "files-api-2025-04-14")
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				return rec
			}
			slots.deny = true
			require.Equal(t, http.StatusServiceUnavailable, send(form.Bytes()).Code)
			slots.deny = false
			rec := send(form.Bytes())
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), "purpose")
			require.Equal(t, tc.beta, gjson.GetBytes(rec.Body.Bytes(), "type").String() == "error")
			require.Equal(t, "invalid_request_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String())
			require.Equal(t, 1, slots.acquired)
			require.Equal(t, 1, slots.released)

			// An invalid part header passes duplicate validation and reaches the upload parser.
			rec = send([]byte("--" + w.Boundary() + "\r\ninvalid header\r\n\r\n"))
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), "Invalid multipart file upload")
			require.Equal(t, 2, slots.acquired)
			require.Equal(t, 2, slots.released)
		})
	}
}

type deepseekRouteKeys struct{ keyBillingRouteAPIKeyRepo }

func (*deepseekRouteKeys) UpdateLastUsed(context.Context, int64, time.Time) error { return nil }

type deepseekRouteGroups struct {
	service.GroupRepository
	groups map[int64]*service.Group
}

func (r deepseekRouteGroups) GetByIDLite(_ context.Context, id int64) (*service.Group, error) {
	return r.groups[id], nil
}

type deepseekRouteAccounts struct {
	service.AccountRepository
	accounts []service.Account
}

func (r deepseekRouteAccounts) ListSchedulableByPlatform(context.Context, string) ([]service.Account, error) {
	return r.accounts, nil
}
func (r deepseekRouteAccounts) ListSchedulableByGroupIDAndPlatform(context.Context, int64, string) ([]service.Account, error) {
	return r.accounts, nil
}

func (r deepseekRouteAccounts) GetByID(_ context.Context, id int64) (*service.Account, error) {
	for _, a := range r.accounts {
		if a.ID == id {
			return &a, nil
		}
	}
	return nil, service.ErrAccountNotFound
}

type deepseekRouteUpstream struct{ service.HTTPUpstream }

func (deepseekRouteUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	group := req.Context().Value(ctxkey.Group).(*service.Group)
	body := fmt.Sprintf(`{"account":%d,"group":%d,"results":[]}`, id, group.ID)
	if req.URL.Path == "/v1/tools/tts" {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"audio/pcm"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	if req.Method == http.MethodDelete {
		body = fmt.Sprintf(`{"id":%q,"deleted":true,"group":%d,"account":%d}`, strings.TrimPrefix(req.URL.Path, "/v1/files/"), group.ID, id)
	} else if req.Method == http.MethodPost && req.URL.Path == "/v1/files" {
		body = fmt.Sprintf(`{"id":"uploaded","object":"file","group":%d,"account":%d}`, group.ID, id)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type deepseekReadGate struct {
	io.Reader
	once  sync.Once
	enter func()
}

func (r *deepseekReadGate) Read(p []byte) (int, error) { r.once.Do(r.enter); return r.Reader.Read(p) }

func TestDeepseekMultiGroupAuthBeforeMultipartRead(t *testing.T) {
	groups := deepseekRouteGroups{groups: map[int64]*service.Group{}}
	for i, platform := range []string{service.PlatformOpenAI, service.PlatformComposite, service.PlatformDeepseek, service.PlatformDeepseek} {
		id := int64(i + 1)
		groups.groups[id] = &service.Group{ID: id, Status: service.StatusActive, Hydrated: true, Platform: platform, RateMultiplier: []float64{0.1, 3, 1, 2}[i]}
	}
	groups.groups[3].BlockSubagents = true
	key := &service.APIKey{ID: 8, Key: "deepseek-route-key", Group: groups.groups[1], GroupID: new(int64(1)), GroupIDs: []int64{1, 2, 3, 4}, UserID: 7, Status: service.StatusActive, ConcurrencyLimit: 1, User: &service.User{ID: 7, Concurrency: 1, Status: service.StatusActive, Balance: 5}}
	cfg := &config.Config{RunMode: config.RunModeSimple, Gateway: config.GatewayConfig{MaxBodySize: 1024 * 1024, TextMaxBodySize: 2048}}
	keys := service.NewAPIKeyService(&deepseekRouteKeys{keyBillingRouteAPIKeyRepo{apiKey: key}}, nil, groups, nil, nil, nil, cfg)
	acc := service.Account{ID: 10, GroupIDs: []int64{2}, Platform: service.PlatformDeepseek, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "fixture"}}
	composite := acc
	composite.ID, composite.GroupIDs = 11, []int64{3}
	cache := testutil.NewRedisGatewayCache(t)
	require.NoError(t, cache.(service.DeepseekFileStore).SaveDeepseekFile(t.Context(), 7, service.DeepseekFile{ID: "owned", AccountID: 10, Origin: service.DefaultDeepseekBaseURL}))
	subagentAccount := acc
	subagentAccount.ID, subagentAccount.GroupIDs = 12, []int64{4}
	accounts := deepseekRouteAccounts{accounts: []service.Account{acc, composite, subagentAccount}}
	gateway := service.NewGatewayService(accounts, groups, nil, nil, nil, nil, nil, cache, cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	keys.SetGroupRouter(gateway)
	slotCache := testutil.NewRedisConcurrencyCache(t)
	counts := service.NewConcurrencyService(slotCache)
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	r := gin.New()
	auth := middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)
	openAIGateway := service.NewOpenAIGatewayService(accounts, nil, nil, nil, nil, nil, nil, cache, cfg, nil, nil, nil, nil, billing, deepseekRouteUpstream{}, nil, nil, nil, nil, nil, nil, nil, nil)
	h := handler.NewOpenAIGatewayHandler(openAIGateway, counts, billing, keys, nil, nil, nil, nil, cfg)
	settings := service.NewSettingService(&unionSettings{values: map[string]string{
		service.SettingKeyCodexCLIOnlyEngineFingerprintSignals: `[{"type":"body_path","match":["client_metadata.tool_client"],"required":true}]`,
	}}, cfg)
	RegisterGatewayRoutes(r, &handler.Handlers{Gateway: &handler.GatewayHandler{}, OpenAIGateway: h, AsyncImage: handler.NewAsyncImageHandler(nil, nil)}, auth, keys, nil, nil, settings, nil, cfg)
	send := func(method, path string, body io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, body)
		req.Header.Set("Authorization", "Bearer "+key.Key)
		if method == "POST" && path == "/v1/files" {
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	for _, tc := range []struct{ method, path, group, account string }{
		{"POST", "/v1/tools/search", "3", "11"},
		{"GET", "/v1/files/owned", "2", "10"},
		{"GET", "/v1/files/owned/content", "2", "10"},
		{"DELETE", "/v1/files/owned", "2", "10"},
	} {
		w := send(tc.method, tc.path, strings.NewReader("{}"))
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Equal(t, tc.group, gjson.GetBytes(w.Body.Bytes(), "group").String(), w.Body.String())
		require.Equal(t, tc.account, gjson.GetBytes(w.Body.Bytes(), "account").String())
	}
	t.Run("JSON subagent skips the cheaper blocking group", func(t *testing.T) {
		for _, path := range []string{"/v1/tools/search", "/v1/tools/fetch"} {
			w := send("POST", path, strings.NewReader(`{"query":"hello","client_metadata":{"x-openai-subagent":"worker"}}`))
			require.Equal(t, 200, w.Code, w.Body.String())
			require.Equal(t, "4", gjson.GetBytes(w.Body.Bytes(), "group").String())
			require.Equal(t, "12", gjson.GetBytes(w.Body.Bytes(), "account").String())
		}
	})
	require.Equal(t, 404, send("GET", "/v1/files/owned", nil).Code)
	require.Equal(t, 404, send("GET", "/v1/files/owned/content", nil).Code)
	require.Equal(t, 404, send("GET", "/v1/files/unknown", nil).Code)
	require.Equal(t, 404, send("GET", "/v1/files/unknown/content", nil).Code)
	oversized := httptest.NewRequest("POST", "/v1/tools/search", strings.NewReader(strings.Repeat("a", 2049)))
	wTooLarge := httptest.NewRecorder()
	r.ServeHTTP(wTooLarge, oversized)
	require.Equal(t, 413, wTooLarge.Code, "known oversized body must be rejected before authentication")
	body := "--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a\"\r\n\r\na\r\n--x--\r\n"
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	out := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		out <- send("POST", "/v1/files", &deepseekReadGate{Reader: strings.NewReader(body), enter: func() { close(entered); <-release }})
	}()
	select {
	case <-entered:
	case w := <-out:
		t.Fatalf("upload rejected: %s", w.Body.String())
	case <-time.After(3 * time.Second):
		t.Fatal("first body was never admitted")
	}
	n, err := slotCache.GetUserConcurrency(t.Context(), 7)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	keySlots, err := counts.GetAPIKeyConcurrencyBatch(t.Context(), []int64{key.ID})
	require.NoError(t, err)
	require.Equal(t, 1, keySlots[key.ID])
	read := false
	w := send("POST", "/v1/files", &deepseekReadGate{Reader: strings.NewReader(body), enter: func() { read = true }})
	require.Equal(t, 429, w.Code, w.Body.String())
	require.False(t, read)
	unblock()
	w = <-out
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, "3", gjson.GetBytes(w.Body.Bytes(), "group").String())
	require.Equal(t, "11", gjson.GetBytes(w.Body.Bytes(), "account").String())
	t.Run("configured Codex tool policy", func(t *testing.T) {
		groups.groups[3].CodexCLIOnly = true
		for _, endpoint := range []string{"search", "fetch", "tts"} {
			for _, tc := range []struct{ body, group string }{
				{`{"text":"hello"}`, "4"},
				{`{"text":"hello","client_metadata":{"tool_client":true}}`, "3"},
			} {
				req := httptest.NewRequest(http.MethodPost, "/v1/tools/"+endpoint, strings.NewReader(tc.body))
				req.Header.Set("Authorization", "Bearer "+key.Key)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("User-Agent", "codex-tui/0.163.0")
				req.Header.Set("Originator", "codex-tui")
				req.Header.Set("X-Codex-Window-Id", "fixture")
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				require.Equal(t, http.StatusOK, rec.Code, "%s: %s", endpoint, rec.Body)
				require.Equal(t, tc.group, gjson.GetBytes(rec.Body.Bytes(), "group").String(), endpoint)
			}
		}
	})
}

type mediaFileAccounts struct{ deepseekRouteAccounts }

// The native MP4 path now checks the group's persistent account mix
// before choosing which provider should own the file.
func (r mediaFileAccounts) ListModelAvailabilityCandidates(context.Context, *int64, []string, bool) ([]service.Account, error) {
	return r.accounts, nil
}

func (r mediaFileAccounts) GetOpenAITurnAdmission(ctx context.Context, id int64) (*service.Account, *service.Account, error) {
	account, err := r.GetByID(ctx, id)
	return account, nil, err
}

type mediaFileUpstream struct {
	rejectedUploadAccount int64
	uploadAttempts        []int64
	deepseekRouteUpstream
	ids    []int64
	inputs [][]byte
}

func (u *mediaFileUpstream) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	if req.URL.Path == "/v1/files" && req.Method == http.MethodPost {
		u.uploadAttempts = append(u.uploadAttempts, id)
		if id == u.rejectedUploadAccount {
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("404 page not found"))}, nil
		}
	}
	if req.URL.Path != "/v1/responses" {
		return u.deepseekRouteUpstream.Do(req, proxy, id, concurrency)
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.ids = append(u.ids, id)
	u.inputs = append(u.inputs, body)
	data := `{"object":"response","status":"completed","id":"resp_test","model":"gpt-6.3-astra","output":[],"usage":{"input_tokens":2,"output_tokens":1}}`
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func TestOpenAIMediaFilesLifecycle(t *testing.T) {
	cfg := &config.Config{RunMode: config.RunModeSimple, Gateway: config.GatewayConfig{MaxBodySize: 1 << 20, TextMaxBodySize: 2048}}
	cache := testutil.NewRedisGatewayCache(t)
	group := &service.Group{ID: 2, Platform: service.PlatformOpenAI, Status: service.StatusActive, Hydrated: true}
	account := service.Account{ID: 10, GroupIDs: []int64{2}, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "fixture", "base_url": "https://upstream.example/v1"}}
	account.Priority = 2
	unsupported := account
	unsupported.ID, unsupported.Priority = 11, 1
	accounts := mediaFileAccounts{deepseekRouteAccounts{accounts: []service.Account{unsupported, account}}}
	upstream := &mediaFileUpstream{rejectedUploadAccount: unsupported.ID}
	counts := service.NewConcurrencyService(testutil.NewRedisConcurrencyCache(t))
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	keys := service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg)
	svc := service.NewOpenAIGatewayService(accounts, nil, nil, nil, nil, nil, nil, cache, cfg, nil, nil, nil, nil, billing, upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	h := handler.NewOpenAIGatewayHandler(svc, counts, billing, keys, nil, nil, nil, nil, cfg)
	r := gin.New()
	key := &service.APIKey{ID: 1, UserID: 7, GroupID: &group.ID, Group: group, User: &service.User{ID: 7, Concurrency: 1}, AllowLongContext: true}
	RegisterGatewayRoutes(r, &handler.Handlers{Gateway: &handler.GatewayHandler{}, OpenAIGateway: h, AsyncImage: handler.NewAsyncImageHandler(nil, nil)}, func(c *gin.Context) {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, group))
		c.Set(string(middleware.ContextKeyAPIKey), key)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7, Concurrency: 1})
		c.Next()
	}, keys, nil, nil, nil, nil, cfg)
	send := func(method, path string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		if method == "POST" {
			require.NoError(t, w.WriteField("purpose", "user_data"))
			file, err := w.CreateFormFile("file", "demo.mp4")
			require.NoError(t, err)
			_, err = file.Write([]byte("demo"))
			require.NoError(t, err)
			require.NoError(t, w.Close())
		}
		req := httptest.NewRequest(method, path, &body)
		if method == "POST" {
			req.Header.Set("Content-Type", w.FormDataContentType())
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	rec := send("POST", "/v1/files")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Equal(t, []int64{unsupported.ID, account.ID}, upstream.uploadAttempts)
	require.Equal(t, "uploaded", gjson.GetBytes(rec.Body.Bytes(), "id").Str)
	rec = send("GET", "/v1/files")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Equal(t, "uploaded", gjson.GetBytes(rec.Body.Bytes(), "data.0.id").Str)
	rec = send("GET", "/v1/files/uploaded")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	rec = send("GET", "/v1/files/uploaded/content")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	for _, kind := range []string{"input_audio", "input_video_reference"} {
		fields, execution := "", ""
		if kind == "input_video_reference" {
			fields = `"tools":[{"type":"video_read","execution":"server"}],`
			execution = `"execution":"server",`
		}
		body := []byte(`{"model":"gpt-6.3-astra",` + fields + `"input":[{"role":"user","content":[{"type":"` + kind + `",` + execution + `"file_id":"uploaded"}]}]}`)
		req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		got := httptest.NewRecorder()
		before := len(upstream.inputs)
		r.ServeHTTP(got, req)
		require.Equal(t, 200, got.Code, got.Body.String())
		require.Len(t, upstream.inputs, before+1)
		require.Equal(t, account.ID, upstream.ids[before])
		require.JSONEq(t, gjson.GetBytes(body, "input").Raw, gjson.GetBytes(upstream.inputs[before], "input").Raw)
		if fields != "" {
			require.JSONEq(t, gjson.GetBytes(body, "tools").Raw, gjson.GetBytes(upstream.inputs[before], "tools").Raw)
		}
		bound, err := svc.BindOpenAIMediaFiles(t.Context(), 7, body)
		require.NoError(t, err)
		require.NoError(t, svc.CheckOpenAIMediaFiles(bound, key, &account, body))
		_, err = svc.BindOpenAIMediaFiles(t.Context(), 8, body)
		require.Error(t, err)
		other := account
		other.ID = 11
		require.Error(t, svc.CheckOpenAIMediaFiles(bound, key, &other, body))
		other = account
		other.Credentials = map[string]any{"base_url": "https://other.example"}
		require.Error(t, svc.CheckOpenAIMediaFiles(bound, key, &other, body))
	}
	ds, err := svc.ListDeepseekFiles(t.Context(), 7, "", false)
	require.NoError(t, err)
	require.Empty(t, ds["data"])
	rec = send("DELETE", "/v1/files/uploaded")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	rec = send("GET", "/v1/files/uploaded")
	require.Equal(t, 404, rec.Code, rec.Body.String())
}
