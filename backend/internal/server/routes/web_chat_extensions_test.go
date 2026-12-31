//go:build unit

package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func chatDB(t *testing.T) *redis.Client {
	db := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestWebChatDefaultsAndHistory(t *testing.T) {
	for _, k := range []string{"KEY_MODE", "HISTORY_SCOPE", "EXTENDED_SYNC", "REMEMBER_GROUP"} {
		t.Setenv("WEB_CHAT_"+k, "")
	}
	b := chatBridge{ext: chatConfig(nil)}
	require.Equal(t, "manual", b.ext.mode)
	require.False(t, b.ext.extended || b.ext.remember)
	require.Equal(t, "u7-k8@chat.example.com", b.identity(7, 8))
	p := chatPolicy{groups: []service.Group{{ID: 8, Status: "active", RateMultiplier: 0}}}
	require.Empty(t, b.ext.proposals(p, 7, []string{"text"}, nil))
	t.Setenv("WEB_CHAT_HISTORY_SCOPE", "user")
	t.Setenv("WEB_CHAT_KEY_MODE", "auto")
	b.ext = chatConfig(nil)
	require.Equal(t, "u7@chat.example.com", b.identity(7, 8))
	require.Equal(t, b.identity(7, 8), b.identity(7, 9))
	require.NotEqual(t, b.identity(7, 8), b.identity(8, 8))
	opts := b.ext.proposals(p, 7, []string{"text", "gpt-image-2"}, nil)
	require.Len(t, opts, 1)
	require.Zero(t, opts[0].Rate)
	zero := 0.0
	r := chatSelection{GroupID: 8, Model: "text", Rate: &zero}
	require.True(t, r.matches(opts[0]))
	changed := opts[0]
	changed.Rate = 0.01
	require.False(t, r.matches(changed))
	require.Zero(t, opts[0].KeyID)
	require.Equal(t, []string{"text"}, opts[0].Models)
}

func TestWebChatConcurrentDedicatedKey(t *testing.T) {
	for _, mode := range []string{"auto", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			db := chatDB(t)
			var calls atomic.Int64
			var id atomic.Int64
			create := func(_ context.Context, uid int64, r service.CreateAPIKeyRequest) (*service.APIKey, error) {
				calls.Add(1)
				time.Sleep(5 * time.Millisecond)
				id.Store(11)
				return &service.APIKey{ID: 11, Name: r.Name, GroupID: r.GroupID, Key: "fixture", UserID: uid, Status: "active"}, nil
			}
			choices := func(context.Context, chatSession) ([]chatChoice, error) {
				return []chatChoice{{GroupID: 8, KeyID: id.Load(), Models: []string{"text"}}}, nil
			}
			bridges := []*chatBridge{}
			for range 2 {
				bridges = append(bridges, &chatBridge{choices: choices, ext: &chatExtensions{ChatStorage: ChatStorage{Redis: db}, mode: mode, create: create}})
			}
			var wg sync.WaitGroup
			for i := range 32 {
				wg.Go(func() {
					k, err := bridges[i%2].prepare(context.Background(), chatSession{uid: 7}, chatSelection{GroupID: 8, Model: "text"})
					if k != 11 || err != nil {
						t.Errorf("unexpected key %d %v", k, err)
					}
				})
			}
			wg.Wait()
			require.EqualValues(t, 1, calls.Load())
			_, err := bridges[0].prepare(context.Background(), chatSession{uid: 7}, chatSelection{GroupID: 9, Model: "text"})
			require.ErrorIs(t, err, service.ErrGroupNotAllowed)
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestWebChatConfirmAndRemember(t *testing.T) {
	db := chatDB(t)
	opts := []chatChoice{{KeyID: 12, GroupID: 8, Models: []string{"text"}}}
	s := chatSession{uid: 7, revision: "r"}
	b := chatBridge{ext: &chatExtensions{mode: "hybrid", remember: true, ChatStorage: ChatStorage{Redis: db}}}
	b.choices = func(context.Context, chatSession) ([]chatChoice, error) { return opts, nil }
	b.ext.create = func(context.Context, int64, service.CreateAPIKeyRequest) (*service.APIKey, error) {
		return nil, service.ErrAPIKeyCountExceeded
	}
	post := func(body string, uid int64) int {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/route", strings.NewReader(body))
		c.Set("web-chat", s)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: uid})
		b.confirm(c)
		return w.Code
	}
	body := `{"revision":"r","key_id":12,"group_id":8,"model":"text"}`
	require.Equal(t, 403, post(body, 9))
	require.Equal(t, 200, post(body, 7))
	read := func(uid int64) map[string]int64 {
		got, err := b.remembered(context.Background(), chatSession{uid: uid}, opts)
		require.NoError(t, err)
		return got
	}
	require.EqualValues(t, 8, read(7)["text"])
	require.Empty(t, read(9))
	opts[0].GroupID = 9
	require.Empty(t, read(7))
	require.Equal(t, 403, post(body, 7))
	opts[0].KeyID = 0
	require.Equal(t, 403, post(`{"revision":"r","key_id":0,"group_id":9,"model":"text"}`, 7))
}

type familyFixture struct{ revoked string }

func (f *familyFixture) WebChatSessionActive(_ context.Context, uid int64, sid string) (bool, error) {
	return uid == 7 && sid == "device" && f.revoked == "", nil
}

func (f *familyFixture) RevokeSessionFamily(_ context.Context, s string) error {
	f.revoked = s
	return nil
}

func TestWebChatExtendedConditionalLogout(t *testing.T) {
	db := chatDB(t)
	families := &familyFixture{}
	e := &chatExtensions{extended: true, ChatStorage: ChatStorage{db, families}}
	s := chatSession{cookie: "first", uid: 7, key: 12}
	b := chatBridge{ext: e, grants: map[string]chatSession{"first": s}}
	request := func(cookie, ref string) (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", nil)
		c.Request.AddCookie(&http.Cookie{Name: chatCookie, Value: cookie})
		c.Request.Header.Set("X-Chat-Logout-Ref", ref)
		c.Set(middleware.ContextKeySessionID, "device")
		return c, w
	}
	c, _ := request("", "")
	ref, ok := e.issue(c, s)
	require.True(t, ok)
	raw, _ := json.Marshal(chatDevice{UID: 8, Family: "other", Ref: "new"})
	require.NoError(t, db.Set(context.Background(), deviceKey("second"), raw, time.Hour).Err())
	c, w := request("second", ref)
	b.conditionalLogout(c)
	require.Equal(t, 409, w.Code)
	require.Empty(t, families.revoked)
	c, w = request("first", ref)
	c.Request.Header.Set("X-Chat-Renew", ref)
	_, ok = e.issue(c, chatSession{uid: 8, key: 12})
	require.False(t, ok)
	require.Equal(t, 409, w.Code)
	c, w = request("first", ref)
	b.conditionalLogout(c)
	c.Writer.WriteHeaderNow()
	require.Equal(t, 204, w.Code)
	require.Equal(t, "device", families.revoked)
	require.Empty(t, b.grants)
	c, w = request("first", ref)
	b.conditionalLogout(c)
	require.Equal(t, 409, w.Code)
}
