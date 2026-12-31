package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestWebChatRevocationScope(t *testing.T) {
	b := &chatBridge{grants: map[string]chatSession{}}
	for id, owner := range map[string]int64{"current": 7, "older": 7, "other": 8} {
		b.grants[id] = chatSession{uid: owner, cookie: id, expiry: time.Now().Add(time.Minute)}
	}
	r := gin.New()
	r.Use(b.revokeOnLogout)
	r.POST("/api/v1/auth/logout", func(c *gin.Context) { c.Status(204) })
	req := httptest.NewRequest("POST", "/api/v1/auth/logout", strings.NewReader("{}"))
	req.AddCookie(&http.Cookie{Name: chatCookie, Value: "current"})
	out := httptest.NewRecorder()
	r.ServeHTTP(out, req)
	require.Equal(t, 204, out.Code)
	require.NotContains(t, b.grants, "current")
	require.Contains(t, b.grants, "older")
	require.Contains(t, b.grants, "other")
	require.Len(t, out.Result().Cookies(), 2)
	for _, cookie := range out.Result().Cookies() {
		require.Negative(t, cookie.MaxAge)
	}
	b.revokeAccount(7)
	require.NotContains(t, b.grants, "older")
	require.Contains(t, b.grants, "other")
}

func TestWebChatRevokeDuringSignIn(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte(`{"role":"user","email":"u7-k0@chat.example.com","token":"fixture"}`))
	}))
	defer upstream.Close()
	b := &chatBridge{webui: chatOrigin(upstream.URL), grants: map[string]chatSession{}}
	r := gin.New()
	r.POST("/start", func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) }, b.start)
	out := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ServeHTTP(out, httptest.NewRequest("POST", "/start", strings.NewReader("{}")))
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("missing handoff")
	}
	b.revokeAccount(7)
	close(release)
	<-done
	require.Equal(t, http.StatusUnauthorized, out.Code)
	require.Empty(t, out.Result().Cookies())
	require.Empty(t, b.grants)
}

func TestWebChatSocketRevocation(t *testing.T) {
	for _, reason := range []string{"account", "replacement", "family", "disconnect"} {
		t.Run(reason, func(t *testing.T) {
			session := chatSession{cookie: "fixture", revision: "one", family: "device", uid: 7}
			families := &socketFamilyFixture{}
			b := chatBridge{grants: map[string]chatSession{"fixture": session}, ext: &chatExtensions{extended: true, ChatStorage: ChatStorage{Families: families}}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch reason {
			case "account":
				b.revokeAccount(7)
			case "replacement":
				b.grants["fixture"] = chatSession{uid: 7, revision: "two"}
			case "family":
				families.revoked = "device"
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				b.watchWorkspaceSocket(ctx, cancel, session, time.Millisecond)
			}()
			if reason == "disconnect" {
				select {
				case <-done:
					t.Fatal("active session disconnected")
				case <-time.After(20 * time.Millisecond):
				}
				cancel()
			}
			select {
			case <-done:
				require.ErrorIs(t, ctx.Err(), context.Canceled)
			case <-time.After(time.Second):
				t.Fatal("socket monitor did not stop")
			}
		})
	}
}

type socketFamilyFixture struct{ revoked string }

func (f *socketFamilyFixture) WebChatSessionActive(_ context.Context, uid int64, sid string) (bool, error) {
	return uid == 7 && sid == "device" && f.revoked == "", nil
}

func (f *socketFamilyFixture) RevokeSessionFamily(_ context.Context, s string) error {
	f.revoked = s
	return nil
}
