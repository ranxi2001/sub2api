//go:build unit

package middleware

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestDeepseekToolsBodyLimits(t *testing.T) {
	const textLimit = 1024
	for _, tc := range []struct {
		path      string
		limit     int64
		anthropic bool
	}{
		{"/v1/tools/search", textLimit, false}, {"/v1/tools/fetch", textLimit, false},
		{"/v1/tools/tts", textLimit, false}, {"/v1/tools/asr", 9 << 20, false},
		{"/v1/tools/ocr", 101 << 20, false}, {"/v1/files", 101 << 20, false}, {"/v1/files", 101 << 20, true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			r := gin.New()
			r.Use(DeepseekToolsBodyLimit(textLimit, 256<<20))
			r.POST(tc.path, func(c *gin.Context) { c.Status(204) })
			for _, extra := range []int64{0, 1} {
				w := httptest.NewRecorder()
				req := httptest.NewRequest("POST", tc.path, nil)
				req.ContentLength = tc.limit + extra
				req.Body = unreadDeepseekBody{t}
				if tc.anthropic {
					req.Header.Set("anthropic-beta", "files-api-2025-04-14")
				}
				r.ServeHTTP(w, req)
				if extra == 0 {
					require.Equal(t, 204, w.Code)
					continue
				}
				require.Equal(t, 413, w.Code)
				require.Equal(t, tc.anthropic, gjson.GetBytes(w.Body.Bytes(), "type").String() == "error")
				require.Equal(t, tc.anthropic, gjson.GetBytes(w.Body.Bytes(), "error.type").String() == "request_too_large")
			}
		})
	}
}

type unreadDeepseekBody struct{ t *testing.T }

func (b unreadDeepseekBody) Read([]byte) (int, error) {
	b.t.Fatal("declared length must be checked before reading")
	return 0, io.EOF
}
func (unreadDeepseekBody) Close() error { return nil }

func TestDeepseekToolsChunkedAndDecodedLimits(t *testing.T) {
	for _, tc := range []struct {
		name, path       string
		textLimit, limit int
		gzip, beta       bool
	}{
		{"chunked TTS", "/v1/tools/tts", 1024, 1024, false, false},
		{"compressed TTS", "/v1/tools/tts", 1024, 1024, true, false},
		{"chunked TTS at fixed cap", "/v1/tools/tts", 128 << 10, 64 << 10, false, false},
		{"compressed TTS at fixed cap", "/v1/tools/tts", 128 << 10, 64 << 10, true, false},
		{"chunked Files under tighter gateway limit", "/v1/files", 1024, 256 << 10, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(DeepseekToolsBodyLimit(int64(tc.textLimit), 256<<10))
			r.POST(tc.path, func(c *gin.Context) {
				_, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
				if err != nil {
					AbortWithRequestBodyReadFailure(c, "test", err)
					return
				}
				c.Status(204)
			})
			for _, n := range []int{tc.limit, tc.limit + 1} {
				var data bytes.Buffer
				if tc.gzip {
					w := gzip.NewWriter(&data)
					_, err := io.WriteString(w, strings.Repeat("x", n))
					require.NoError(t, err)
					require.NoError(t, w.Close())
				} else {
					data.WriteString(strings.Repeat("x", n))
				}
				req := httptest.NewRequest("POST", tc.path, &data)
				req.ContentLength = -1
				if tc.gzip {
					req.Header.Set("Content-Encoding", "gzip")
				}
				if tc.beta {
					req.Header.Set("anthropic-beta", "files-api-2025-04-14")
				}
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				if n == tc.limit {
					require.Equal(t, 204, w.Code)
					continue
				}
				require.Equal(t, 413, w.Code)
				require.Equal(t, tc.beta, gjson.GetBytes(w.Body.Bytes(), "type").String() == "error")
			}
		})
	}
}

// net/http owns the final chunk. Exercise it over an in-memory connection so a
// recovery middleware that swallows ErrAbortHandler would produce a clean EOF.
func TestRecoveryAbortsChunkedStream(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	require.NoError(t, client.SetDeadline(time.Now().Add(5*time.Second)))
	r := gin.New()
	r.Use(Recovery())
	r.GET("/", func(c *gin.Context) {
		c.Writer.WriteHeader(200)
		_, _ = c.Writer.Write([]byte("audio"))
		c.Writer.Flush()
		panic(http.ErrAbortHandler)
	})
	srv := &http.Server{Handler: r}
	defer srv.Close()
	go func() { _ = srv.Serve(&deepseekPipeListener{conn: server}) }()
	_, err := io.WriteString(client, "GET / HTTP/1.1\r\nHost: test\r\n\r\n")
	require.NoError(t, err)
	resp, err := http.ReadResponse(bufio.NewReader(client), nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Equal(t, "audio", string(body))
}

type deepseekPipeListener struct{ conn net.Conn }

func (l *deepseekPipeListener) Accept() (net.Conn, error) {
	if l.conn == nil {
		return nil, net.ErrClosed
	}
	c := l.conn
	l.conn = nil
	return c, nil
}
func (*deepseekPipeListener) Close() error   { return nil }
func (*deepseekPipeListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestDeepseekASRMultipartRouteBoundary(t *testing.T) {
	router := gin.New()
	router.Use(DeepseekToolsBodyLimit(1024, 256<<20))
	router.POST("/v1/tools/asr", func(c *gin.Context) {
		body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, err)
		_, err = (&service.OpenAIGatewayService{}).PrepareDeepseekToolsRequest(c.Request.Context(), c, 1, "asr", body, c.GetHeader("Content-Type"))
		c.Status(infraerrors.Code(err))
	})
	for _, extra := range []int{0, 1} {
		var buf bytes.Buffer
		m := multipart.NewWriter(&buf)
		part, err := m.CreateFormFile("file", "speech.wav")
		require.NoError(t, err)
		_, err = part.Write(make([]byte, service.DeepseekASRFileLimit+extra))
		require.NoError(t, err)
		require.NoError(t, m.Close())
		req := httptest.NewRequest("POST", "/v1/tools/asr", &buf)
		req.Header.Set("Content-Type", m.FormDataContentType())
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if extra == 0 {
			require.Equal(t, 200, rec.Code)
		} else {
			require.Equal(t, 413, rec.Code)
		}
	}
}

type deepseekClientPolicySettings struct {
	service.SettingRepository
	values map[string]string
}

func (r deepseekClientPolicySettings) GetValue(_ context.Context, key string) (string, error) {
	return r.values[key], nil
}

type deepseekPolicyAdmissionBody struct {
	t        *testing.T
	admitted *bool
	io.Reader
}

func (r deepseekPolicyAdmissionBody) Read(p []byte) (int, error) {
	r.t.Helper()
	require.True(r.t, *r.admitted, "candidate selection must not read multipart uploads")
	return r.Reader.Read(p)
}

func TestDeepseekMultiGroupConfiguredClientPolicy(t *testing.T) {
	for _, platform := range []string{service.PlatformDeepseek, service.PlatformComposite} {
		for _, policy := range []string{"whitelist", "app-server", "blacklist", "delete headers only"} {
			for _, route := range []struct{ method, path, target string }{
				{http.MethodPost, "/v1/files", "/v1/files"},
				{http.MethodPost, "/v1/tools/ocr", "/v1/tools/ocr"},
				{http.MethodPost, "/v1/tools/asr", "/v1/tools/asr"},
				{http.MethodGet, "/v1/files", "/v1/files"},
				{http.MethodGet, "/v1/files/:file_id", "/v1/files/owned"},
				{http.MethodGet, "/v1/files/:file_id/content", "/v1/files/owned/content"},
				{http.MethodDelete, "/v1/files/:file_id", "/v1/files/owned"},
			} {
				if policy == "delete headers only" && route.method != http.MethodDelete {
					continue
				}
				t.Run(platform+"/"+policy+"/"+route.method+route.path, func(t *testing.T) {
					cfg := &config.Config{RunMode: config.RunModeSimple}
					values := map[string]string{}
					switch policy {
					case "whitelist", "blacklist":
						values[service.SettingKeyCodexCLIOnlyWhitelist] = `[{"originator":"fixture-client","ua_contains":["fixture-client/"],"skip_engine_fingerprint":true}]`
					case "app-server":
						values[service.SettingKeyCodexCLIOnlyAllowAppServerClients] = "true"
					}
					if policy == "blacklist" {
						values[service.SettingKeyCodexCLIOnlyBlacklist] = `[{"originator":"fixture-client"}]`
					}
					settings := service.NewSettingService(deepseekClientPolicySettings{values: values}, cfg)
					id := int64(1)
					groups := map[int64]*service.Group{
						1: {ID: 1, Status: service.StatusActive, Platform: platform, RateMultiplier: 0.1, CodexCLIOnly: true},
						2: {ID: 2, Status: service.StatusActive, Platform: platform, RateMultiplier: 1, CodexCLIOnly: true},
					}
					key := &service.APIKey{ID: 7, UserID: 8, GroupID: &id, GroupIDs: []int64{1, 2}, Group: groups[1], User: &service.User{ID: 8, Balance: 1}}
					keys := service.NewAPIKeyService(nil, nil, creditFallbackGroups{groups: groups}, nil, nil, nil, cfg)
					probe := &balanceGroupRouter{available: true}
					keys.SetGroupRouter(probe)
					admitted := false
					r := gin.New()
					r.Use(gin.HandlerFunc(ModelListingClientPolicy(settings, func(c *gin.Context) {
						selected, err := selectAPIKeyRequestGroup(c, keys, nil, cfg, key, false)
						if policy == "blacklist" {
							require.Equal(t, "NO_ELIGIBLE_API_KEY_GROUP", infraerrors.Reason(err))
							require.Zero(t, probe.calls)
							return
						}
						require.NoError(t, err)
						require.Equal(t, int64(1), *selected.GroupID)
						c.Set(string(ContextKeyAPIKey), selected)
						admitted = true
						c.Next()
					})))
					r.Use(GroupCodexCLIOnly(settings))
					r.Handle(route.method, route.path, func(c *gin.Context) { c.Status(http.StatusNoContent) })
					req := httptest.NewRequest(route.method, route.target, nil)
					req.Header.Set("User-Agent", "fixture-client/1.0")
					req.Header.Set("Originator", "fixture-client")
					if policy == "delete headers only" {
						req.Header.Set("User-Agent", "codex-tui/0.163.0")
						req.Header.Set("Originator", "codex-tui")
					} else {
						req.Header.Set("X-Codex-Window-Id", "fixture-window")
					}
					if route.method == http.MethodPost {
						req.Header.Set("Content-Type", "multipart/form-data; boundary=fixture")
						req.Body = io.NopCloser(deepseekPolicyAdmissionBody{t, &admitted, strings.NewReader("upload")})
					} else {
						req.Body = unreadDeepseekBody{t}
					}
					rec := httptest.NewRecorder()
					r.ServeHTTP(rec, req)
					if policy == "blacklist" {
						require.Equal(t, http.StatusForbidden, rec.Code)
					} else {
						require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
					}
				})
			}
		}
	}
}

type deepseekPenaltySettings struct{ service.SettingRepository }

func (deepseekPenaltySettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{service.SettingKeySecurityPenalty: `{"enabled":true,"observe_only":false,"policy":"session_block"}`, service.SettingKeyRiskControlEnabled: "true"}, nil
}

func TestDeepseekSessionPenaltyAfterBodyAdmission(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	keys := &service.APIKeyService{}
	service.NewSecurityPenaltyService(db, deepseekPenaltySettings{}, keys)
	key := &service.APIKey{ID: 1, UserID: 7, User: &service.User{ID: 7}}
	body := []byte(`{"query":"read","client_metadata":{"session_id":"session-body"}}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/tools/search", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r := gin.New()
	r.POST("/v1/tools/search", func(c *gin.Context) {
		selected, err := applySecurityPenalty(c, keys, key)
		require.NoError(t, err)
		require.Same(t, key, selected)
		raw, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		require.Equal(t, body, raw)
		identity := service.ResolveCyberSessionIdentity(key.ID, c, raw)
		require.NotEmpty(t, identity.BlockKey)
		now := time.Now()
		mock.ExpectQuery("FROM security_penalty_subjects").WithArgs(key.UserID, "session", identity.BlockKey, "session_block").WillReturnRows(
			sqlmock.NewRows([]string{"user_id", "scope", "subject_key", "policy", "strike_count", "window_started_at", "blocked_until", "route_until", "updated_at"}).AddRow(7, "session", identity.BlockKey, "session_block", 3, now, now.Add(time.Hour), nil, now))
		err = CheckDeepseekSessionPenalty(c, keys, key, raw)
		require.Equal(t, 403, infraerrors.Code(err))
		require.Equal(t, "security_penalty_blocked", infraerrors.Reason(err))
	})
	r.ServeHTTP(httptest.NewRecorder(), req)
	require.NoError(t, mock.ExpectationsWereMet())
}
