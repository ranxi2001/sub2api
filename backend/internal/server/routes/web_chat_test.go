package routes

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type chatFixtures map[int64]*service.APIKey

func (f chatFixtures) GetByID(_ context.Context, id int64) (*service.APIKey, error) {
	return f[id], nil
}

func TestWebChatKeyEligibility(t *testing.T) {
	id := int64(1)
	expired := time.Now().Add(-time.Hour)
	k := service.APIKey{UserID: 7, Key: "fixture", Status: "active", GroupID: &id}
	require.True(t, usableChatKey(&k, 7))
	require.False(t, usableChatKey(nil, 7))
	for _, change := range []func(*service.APIKey){
		func(k *service.APIKey) { k.UserID++ },
		func(k *service.APIKey) { k.TeamID = &id },
		func(k *service.APIKey) { k.Key = "app:fixture" },
		func(k *service.APIKey) { k.Key = "sk-app.fixture" },
		func(k *service.APIKey) { k.Status = "inactive" },
		func(k *service.APIKey) { k.ExpiresAt = &expired },
		func(k *service.APIKey) { k.Quota = 1; k.QuotaUsed = 1 },
		func(k *service.APIKey) { k.GroupID = nil },
		func(k *service.APIKey) { k.IPWhitelist = []string{"localhost"} },
		func(k *service.APIKey) { k.IPBlacklist = []string{"localhost"} },
	} {
		bad := k
		change(&bad)
		require.False(t, usableChatKey(&bad, 7))
	}
}

func TestWebChatHandoff(t *testing.T) {
	id := int64(8)
	keys := chatFixtures{
		21: {ID: 21, Key: "first", UserID: 7, GroupID: &id, Status: "active"},
		22: {ID: 22, GroupIDs: []int64{8, 9}, Key: "second", UserID: 7, GroupID: &id, Status: "active"},
		23: {ID: 23, Key: "another", UserID: 4, GroupID: &id, Status: "active"},
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auths/signin":
			email := r.Header.Get("X-Sub2-Email")
			_ = json.NewEncoder(w).Encode(gin.H{"role": "user", "email": email, "token": "mock-" + email})
		case "/v1/chat/completions":
			var forwarded map[string]json.RawMessage
			if json.NewDecoder(r.Body).Decode(&forwarded) != nil || forwarded["sub2_route"] != nil || string(forwarded["model"]) != `"alpha"` {
				w.WriteHeader(400)
				return
			}
			if r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer second" || r.Header.Get("Cookie") != "" || r.Header.Get("X-OpenWebUI-User-Email") != "" {
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	b := chatBridge{webui: chatOrigin(upstream.URL), gateway: upstream.Config.Handler, models: []string{"alpha", "beta"}, policy: func(context.Context, int64) (chatPolicy, error) {
		return chatPolicy{multi: true, groups: []service.Group{{ID: 8, Status: "active"}, {ID: 9, Status: "active"}}}, nil
	}, keys: keys, secret: "provider", grants: map[string]chatSession{}}
	r := gin.New()
	r.Use(b.revokeOnLogout)
	r.POST("/api/v1/auth/logout", func(c *gin.Context) { c.Status(204) })
	r.POST("/start", func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) }, b.start)
	r.POST("/provider", b.provider, b.forward)
	r.POST("/logout", b.workspace, b.logout)
	r.POST("/browser", b.workspace, func(c *gin.Context) { require.Equal(t, "Bearer jwt", c.GetHeader("Authorization")); c.Status(204) })
	call := func(path, body, token, email string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		ctx, cancel := context.WithCancel(req.Context())
		defer cancel()
		req = req.WithContext(ctx)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Chat-Proxy", "provider")
		req.Header.Set("X-OpenWebUI-User-Email", email)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, 403, call("/start", `{"key_id":23}`, "jwt", "", nil).Code)
	general := call("/start", "{}", "jwt", "", nil)
	require.Equal(t, 200, general.Code)
	require.Zero(t, b.grants[general.Result().Cookies()[0].Value].key)
	workspaceCookie := general.Result().Cookies()[0]
	require.Equal(t, 403, call("/logout", "", "wrong", "", workspaceCookie).Code)
	require.Equal(t, 204, call("/logout", "", "mock-u7-k0@chat.example.com", "", workspaceCookie).Code)
	require.Empty(t, b.grants)

	require.Equal(t, 400, call("/start", `{"key_id":0}`, "jwt", "", nil).Code)
	a := call("/start", `{"key_id":21}`, "jwt", "", nil)
	require.Equal(t, 200, a.Code)
	old := a.Result().Cookies()[0]
	z := call("/start", `{"key_id":22}`, "jwt", "", old)
	require.Equal(t, 200, z.Code)
	require.NotContains(t, z.Body.String(), "second")
	cookie := z.Result().Cookies()[0]
	require.True(t, cookie.Secure && cookie.HttpOnly)
	email := "u7-k22@chat.example.com"
	require.Equal(t, 403, call("/browser", "", "mock-"+email, "", old).Code)
	require.Equal(t, 403, call("/browser", "", "stale", "", cookie).Code)
	require.Equal(t, 204, call("/browser", "", "mock-"+email, "", cookie).Code)
	require.Equal(t, 403, call("/provider", "", "wrong", email, nil).Code)
	require.Equal(t, 403, call("/provider", "", "provider", "u7-k21@chat.example.com", nil).Code)
	msg := func(key, group int64, model, rev string) string {
		payload, _ := json.Marshal(gin.H{"model": "alpha", "sub2_route": gin.H{"model": model, "key_id": key, "group_id": group, "revision": rev}})
		return string(payload)
	}
	rev := b.grants[cookie.Value].revision
	for _, payload := range []string{"{}", msg(21, 8, "alpha", rev), msg(22, 55, "alpha", rev), msg(22, 8, "beta", rev), msg(22, 8, "alpha", "stale")} {
		require.Equal(t, 403, call("/provider", payload, "provider", email, nil).Code)
	}
	require.Equal(t, 200, call("/provider", msg(22, 9, "alpha", rev), "provider", email, nil).Code)
	require.Equal(t, "data: [DONE]\n\n", call("/provider?ignore=true", msg(22, 8, "alpha", rev), "provider", email, cookie).Body.String())
	keys[22].Status = "inactive"
	require.Equal(t, 403, call("/provider", msg(22, 8, "alpha", rev), "provider", email, nil).Code)
	keys[22].Status = "active"
	require.Equal(t, 204, call("/api/v1/auth/logout", "", "jwt", "", cookie).Code)
	require.Equal(t, 403, call("/provider", msg(22, 8, "alpha", rev), "provider", email, nil).Code)
}

func TestWebChatUnconfigured(t *testing.T) {
	t.Setenv("WEB_CHAT_PROVIDER_SECRET", "")
	r := gin.New()
	RegisterWebChat(r.Group("/api/v1"), r, nil, func(c *gin.Context) { c.Next() }, nil, nil, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/web-chat/status", nil))
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"enabled":false`)
	for _, path := range []string{"session", "v1/chat/completions"} {
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/web-chat/"+path, nil))
		require.Equal(t, 404, w.Code)
	}
}

func TestWebChatGroupModels(t *testing.T) {
	primary := int64(8)
	k := &service.APIKey{ID: 22, UserID: 7, Key: "second", GroupID: &primary, GroupIDs: []int64{8, 9, 10}, Status: "active"}
	p := chatPolicy{multi: true, groups: []service.Group{
		{ID: 8, Status: "active", RateMultiplier: 1.25, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{"alpha"}}},
		{ID: 9, Status: "active"},
		{ID: 10, Status: "active", CodexCLIOnly: true},
		{ID: 11, Status: "active"},
	}, denied: map[int64][]string{9: {"alpha"}}}
	models := []string{"alpha", "beta"}
	options := p.options(k, 7, models)
	require.Len(t, options, 2)
	require.Equal(t, []string{"alpha"}, options[0].Models)
	require.Equal(t, 1.25, options[0].Rate)
	require.Equal(t, []string{"beta"}, options[1].Models)
	require.Empty(t, p.options(k, 4, models))
	p.multi = false
	require.Len(t, p.options(k, 7, models), 1)
	p.denied[8] = []string{"alpha"}
	require.Empty(t, p.options(k, 7, models))
}

type fixtureChatCatalog struct{}

func (fixtureChatCatalog) WebChatModels(_ context.Context, g *service.Group) ([]string, error) {
	if g.ID == 8 {
		return []string{"first", "hidden"}, nil
	}
	return []string{"second"}, nil
}

func TestWebChatAutoCatalog(t *testing.T) {
	p := chatPolicy{catalog: fixtureChatCatalog{}, ctx: context.Background(), cache: map[int64][]string{}, groups: []service.Group{{ID: 8, Status: "active"}, {ID: 9, Status: "active"}}, multi: true, denied: map[int64][]string{8: {"hidden"}}}
	key := &service.APIKey{ID: 5, Key: "fixture", UserID: 12, GroupIDs: []int64{8, 9}, Status: "active"}
	options := p.options(key, 12, nil)
	require.Len(t, options, 2)
	require.Equal(t, []string{"first"}, options[0].Models)
	require.Equal(t, []string{"second"}, options[1].Models)
	require.Len(t, p.options(key, 12, []string{"second"}), 1)
}

func TestWebChatPrivateProxy(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer workspace" || r.Header.Get("X-Sub2-Email") != "person@chat.example.com" ||
			r.Header.Get("Cookie") != "" || r.Header.Get("X-API-Key") != "" || r.Header.Get("X-Forwarded-For") != "" {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Set-Cookie", "not-forwarded=true")
		_, _ = w.Write([]byte(r.URL.Path))
	}))
	defer backend.Close()
	s := chatSession{cookie: "grant", host: "sub2.example.test", uid: 12, jwt: "Bearer panel", email: "person@chat.example.com", expiry: time.Now().Add(time.Minute), token: sha256.Sum256([]byte("workspace"))}
	b := chatBridge{grants: map[string]chatSession{s.cookie: s}, webui: chatOrigin(backend.URL)}
	r := gin.New()
	r.Any("/chat/api/*path", b.proxyAuth, func(c *gin.Context) {
		require.Equal(t, "Bearer panel", c.GetHeader("Authorization"))
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: s.uid})
	}, b.serveWorkspace)
	for _, tc := range []struct {
		path, origin, token string
		status              int
	}{
		{"/chat/api/v1/chats/a0x9", "https://sub2.example.test", "workspace", 200},
		{"/chat/api/v1/auths/signin", "https://sub2.example.test", "workspace", 403},
		{"/chat/api/v1/auths/update/timezone", "https://sub2.example.test", "workspace", 200},
		{"/chat/api/chat/completions", "https://sub2.example.test", "stale", 403},
		{"/chat/api/chat/completions", "https://other.example.test", "workspace", 403},
		{"/chat/api/chat/completions", "https://sub2.example.test", "workspace", 200},
	} {
		req := httptest.NewRequest("POST", "https://sub2.example.test"+tc.path, strings.NewReader("{}"))
		ctx, cancel := context.WithCancel(req.Context())
		req = req.WithContext(ctx)
		req.AddCookie(&http.Cookie{Name: chatCookie, Value: s.cookie})
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Authorization", "Bearer "+tc.token)
		req.Header.Set("X-Sub2-Email", "untrusted")
		req.Header.Set("X-API-Key", "untrusted")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		cancel()
		require.Equal(t, tc.status, w.Code, tc.path)
		require.Empty(t, w.Header().Get("Set-Cookie"))
		if tc.status == 200 {
			require.Equal(t, strings.TrimPrefix(tc.path, "/chat"), w.Body.String())
		}
	}
}

func TestWebChatPrivacyBoundary(t *testing.T) {
	// Only a regular, matching workspace identity can cross the sign-in bridge.
	for _, role := range []string{"admin", "pending", "user"} {
		t.Run(role, func(t *testing.T) {
			svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(gin.H{"role": role, "email": "alice@example.test", "token": "fixture"})
			}))
			defer svc.Close()
			b := chatBridge{webui: chatOrigin(svc.URL)}
			_, err := b.signIn(context.Background(), "alice@example.test")
			if role == "user" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			_, err = b.signIn(context.Background(), "bob@example.test")
			require.Error(t, err)
		})
	}
	for _, p := range []string{"/api/v1/analytics/users", "/api/v1/chats/all/db/", "/api/v1/chats/list/user/bob", "/api/v1/utils/db/download", "/api/v1/models/create", "/api/models/base"} {
		require.True(t, restrictedWorkspacePath(p), p)
	}
	for _, p := range []string{"/api/v1/chats/", "/api/v1/chats/own", "/api/v1/notes/search", "/api/models", "/api/v1/models/model/profile/image", "/api/chat/completions"} {
		require.False(t, restrictedWorkspacePath(p), p)
	}
}

func TestWebChatCatalogDoesNotLeakOtherWorkspaceModels(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			w.WriteHeader(304)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"alpha","name":"Visible"},{"id":"private-beta"},{"id":"unbound"}]}`))
	}))
	defer upstream.Close()
	b := chatBridge{webui: chatOrigin(upstream.URL), grants: map[string]chatSession{}, choices: func(_ context.Context, s chatSession) ([]chatChoice, error) {
		switch s.uid {
		case 1:
			return []chatChoice{{Models: []string{"alpha"}}}, nil
		case 2:
			return []chatChoice{{Models: []string{"private-beta"}}}, nil
		default:
			return nil, nil
		}
	}}
	router := gin.New()
	router.GET("/chat/api/models", b.proxyAuth, func(c *gin.Context) {
		s, valid := currentChatSession(c)
		require.True(t, valid)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: s.uid})
	}, b.serveWorkspace)
	for _, tc := range []struct {
		uid          int64
		cookie, want string
	}{
		{1, "alice", `{"data":[{"id":"alpha","name":"Visible"}]}`},
		{2, "bob", `{"data":[{"id":"private-beta"}]}`},
		{3, "empty", `{"data":[]}`},
	} {
		b.grants[tc.cookie] = chatSession{uid: tc.uid, host: "sub2.example.test", expiry: time.Now().Add(time.Minute), token: sha256.Sum256([]byte(tc.cookie))}
		req := httptest.NewRequest("GET", "https://sub2.example.test/chat/api/models", nil)
		req.Header.Set("Authorization", "Bearer "+tc.cookie)
		req.Header.Set("If-None-Match", "previous-user")
		req.AddCookie(&http.Cookie{Name: chatCookie, Value: tc.cookie})
		ctx, cancel := context.WithCancel(req.Context())
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(ctx))
		cancel()
		require.Equal(t, 200, w.Code)
		require.JSONEq(t, tc.want, w.Body.String())
	}
}

func TestWebChatRecoveredModelGroups(t *testing.T) {
	k := &service.APIKey{ID: 22, UserID: 7, Key: "fixture", GroupIDs: []int64{9, 8, 7}, Status: "active", ModelMapping: map[string]string{"alias": "gpt-image-2"}}
	policy := chatPolicy{multi: true, groups: []service.Group{{ID: 9, RateMultiplier: 1, Status: "active"}, {ID: 8, RateMultiplier: 1, Status: "active"}, {ID: 7, RateMultiplier: 0, Status: "active"}}}
	choices := policy.options(k, 7, []string{"gpt-6.3-astra", "gpt-6.3-astra", "alias", "gpt-image-2", "Seedance-test", "nano-banana-pro", "*", "grok-imagine-video", "text-vision"})
	k.ID = 21
	choices = append(choices, policy.options(k, 7, []string{"gpt-6.3-astra", "text-vision"})...)
	sortChatChoices(choices)
	require.Len(t, choices, 6)
	for i, choice := range choices {
		require.Equal(t, []string{"gpt-6.3-astra", "text-vision"}, choice.Models)
		require.Equal(t, int64(7+i/2), choice.GroupID)
		require.Equal(t, int64(21+i%2), choice.KeyID)
	}
}

func TestWebChatAssetGrant(t *testing.T) {
	b := chatBridge{grants: map[string]chatSession{"grant": {expiry: time.Now().Add(time.Minute), token: sha256.Sum256([]byte("fixture"))}}}
	r := gin.New()
	r.GET("/chat/api/*path", b.proxyAuth, func(c *gin.Context) {
		require.Equal(t, "Bearer fixture", c.GetString("workspace-auth"))
		c.Status(204)
	})
	for _, tc := range []struct {
		path, token string
		status      int
	}{
		{"/chat/api/v1/users/1/profile/image", "fixture", 204},
		{"/chat/api/v1/models/model/profile/image", "fixture", 204},
		{"/chat/api/v1/files/1/content", "fixture", 204},
		{"/chat/api/v1/files/1/content", "stale", 403},
		{"/chat/api/v1/chats/", "fixture", 403},
		{"/chat/api/v1/notes/", "fixture", 403},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		req.AddCookie(&http.Cookie{Name: chatCookie, Value: "grant"})
		req.AddCookie(&http.Cookie{Name: chatAssetCookie, Value: tc.token})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, tc.path)
	}
}

func TestWebChatMissingContextDenied(t *testing.T) {
	b := &chatBridge{}
	for _, value := range []any{nil, "invalid", chatSession{}} {
		for _, handler := range []gin.HandlerFunc{b.serveWorkspace, b.forward} {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			if value != nil {
				c.Set("web-chat", value)
			}
			handler(c)
			require.Equal(t, http.StatusForbidden, w.Code)
		}
	}
}
