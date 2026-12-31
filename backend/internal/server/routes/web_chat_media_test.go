//go:build unit

package routes

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type imageCatalog struct{}

func (imageCatalog) WebChatModels(_ context.Context, g *service.Group) ([]string, error) {
	return []string{editModel, "grok-imagine-image", "gpt-image-hidden", "gpt-image-*", "grok-imagine-video", "seedance-2", nanoBananaPro, "chat"}, nil
}

type imageFixture struct {
	b                  *chatBridge
	engine             *gin.Engine
	created, forwarded atomic.Int32
	key                *service.APIKey
	providerSecret     string
}

func newImageFixture(t *testing.T, mode string) *imageFixture {
	t.Helper()
	t.Setenv("WEB_CHAT_KEY_MODE", mode)
	t.Setenv("WEB_CHAT_IMAGE_EDIT_GROUP", "")
	t.Setenv("WEB_CHAT_IMAGE_EDIT_MODEL", "")
	s := chatSession{uid: 7, cookie: "fixture", email: "test@example.invalid", revision: "first", expiry: time.Now().Add(time.Hour)}
	gid := int64(8)
	key := &service.APIKey{ID: 3, UserID: 7, Name: mediaName(gid), Key: rand.Text(), GroupID: &gid, Status: "active"}
	b := &chatBridge{ext: chatConfig(nil), secret: rand.Text(), grants: map[string]chatSession{s.cookie: s}, keys: chatFixtures{3: key}}
	f := &imageFixture{b: b, engine: gin.New(), key: key, providerSecret: b.secret}
	b.policy = func(context.Context, int64) (chatPolicy, error) {
		groups := []service.Group{}
		for _, id := range []int64{10, 9, 8, 7, 6} {
			g := service.Group{ID: id, Status: "active", Platform: "openai", AllowImageGeneration: id != 7}
			if id == 10 {
				g.RateMultiplier = 2
			}
			if id == 6 {
				g.Platform = "gemini"
			}
			if id == 9 {
				g.ModelAllowlist = service.GroupModelAllowlist{Enabled: true, Models: []string{editModel}}
			}
			groups = append(groups, g)
		}
		return chatPolicy{groups: groups, catalog: imageCatalog{}, denied: map[int64][]string{8: {"gpt-image-hidden"}, 10: {"gpt-image-hidden"}}}, nil
	}
	b.ext.mediaKeys = func(context.Context, int64) ([]service.APIKey, error) {
		if f.created.Load() > 0 || mode == "manual" {
			return []service.APIKey{*key}, nil
		}
		return nil, nil
	}
	b.ext.create = func(_ context.Context, uid int64, r service.CreateAPIKeyRequest) (*service.APIKey, error) {
		f.created.Add(1)
		if r.Name != mediaName(gid) || uid != 7 || r.GroupID == nil || *r.GroupID != gid {
			return nil, service.ErrGroupNotAllowed
		}
		return key, nil
	}
	b.gateway = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.forwarded.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+key.Key || r.Header.Get("X-Group-ID") != "" || r.URL.RawQuery != "" {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(201)
	})
	b.registerMedia(f.engine.Group("/api/v1/web-chat"), nil)
	return f
}

func (f *imageFixture) call(method, path, content string, raw []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/web-chat/media/v1/"+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+f.providerSecret)
	req.Header.Set("X-OpenWebUI-User-Email", "test@example.invalid")
	req.Header.Set("X-Group-ID", "10")
	req.Header.Set("Content-Type", content)
	w := httptest.NewRecorder()
	f.engine.ServeHTTP(w, req)
	return w
}

func TestWebChatMediaCatalog(t *testing.T) {
	t.Setenv("WEB_CHAT_MEDIA_ENABLED", "")
	f := newImageFixture(t, "auto")
	require.Equal(t, 404, f.call("GET", "models", "", nil).Code)
	t.Setenv("WEB_CHAT_MEDIA_ENABLED", "true")
	f = newImageFixture(t, "auto")
	w := f.call("GET", "models", "", nil)
	require.JSONEq(t, `{"data":[{"id":"gpt-image-2","object":"model","group_id":8,"rate_multiplier":0},{"id":"grok-imagine-image","object":"model","group_id":8,"rate_multiplier":0},{"id":"nano-banana-pro","object":"model","group_id":6,"rate_multiplier":0}]}`, w.Body.String())
	require.Contains(t, f.call("GET", "model/info", "", nil).Body.String(), "/v1/images/edits")
	require.Equal(t, 403, f.call("GET", "models?group_id=7", "", nil).Code)
	require.Equal(t, 404, f.call("POST", "videos", "", nil).Code)
	require.Equal(t, 403, f.call("POST", "images/edits/check?model=gpt-image-1", "", nil).Code)
	f.b.ext.editGroup = 10
	w = f.call("POST", "images/edits/check", "", nil)
	require.Equal(t, 204, w.Code)
	require.Equal(t, "10", w.Header().Get("X-WebChat-Group"))
	require.Equal(t, 403, f.call("POST", "images/edits/check?group_id=8", "", nil).Code)
	for code, err := range map[int]error{401: infraerrors.Unauthorized("TEST", "fixture"), 403: service.ErrGroupNotAllowed, 429: service.ErrAPIKeyCreateLimited, 503: errors.New("fixture")} {
		f.b.policy = func(context.Context, int64) (chatPolicy, error) { return chatPolicy{}, err }
		require.Equal(t, code, f.call("POST", "images/edits/check", "", nil).Code)
	}
	require.Zero(t, f.created.Load())
	require.Zero(t, f.forwarded.Load())
	f.b.secret = rand.Text()
	require.Equal(t, 403, f.call("POST", "images/edits/check", "", nil).Code)
}

func TestWebChatMediaKeys(t *testing.T) {
	t.Setenv("WEB_CHAT_MEDIA_ENABLED", "true")
	data := []byte(`{"model":"gpt-image-2","prompt":"fixture"}`)
	for _, mode := range []string{"auto", "hybrid", "manual"} {
		t.Run(mode, func(t *testing.T) {
			f := newImageFixture(t, mode)
			f.b.ext.Redis = chatDB(t)
			var wg sync.WaitGroup
			for range 12 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if w := f.call("POST", "images/generations", "application/json", data); w.Code != 201 {
						t.Errorf("status %d", w.Code)
					}
				}()
			}
			wg.Wait()
			require.EqualValues(t, 12, f.forwarded.Load())
			if mode == "manual" {
				require.Zero(t, f.created.Load())
				f.key.Status = "inactive"
				require.Equal(t, 403, f.call("POST", "images/generations", "application/json", data).Code)
			} else {
				require.EqualValues(t, 1, f.created.Load())
				f.created.Store(0)
				f.b.ext.create = func(context.Context, int64, service.CreateAPIKeyRequest) (*service.APIKey, error) {
					return nil, service.ErrAPIKeyCountExceeded
				}
				require.Equal(t, 403, f.call("POST", "images/generations", "application/json", data).Code)
			}
		})
	}
}

func TestWebChatMediaEdit(t *testing.T) {
	t.Setenv("WEB_CHAT_MEDIA_ENABLED", "true")
	f := newImageFixture(t, "manual")
	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("fixture", 100)
	f.b.gateway = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/images/edits", r.URL.Path)
		require.Equal(t, "b64_json", r.FormValue("response_format"))
		file, _, err := r.FormFile("image[]")
		require.NoError(t, err)
		defer func() { require.NoError(t, file.Close()) }()
		raw, err := io.ReadAll(file)
		require.NoError(t, err)
		require.Equal(t, png, string(raw))
		w.WriteHeader(201)
	})
	for _, tc := range []struct {
		count         int
		size, body, n string
		status        int
	}{
		{1, "auto", png, "1", 201}, {4, "1024x1536", png, "1", 201}, {5, "auto", png, "1", 400},
		{0, "auto", png, "1", 400}, {1, "auto", "not an image here", "1", 400}, {1, "bad", png, "1", 400}, {1, "auto", png, "2", 400},
	} {
		var buf bytes.Buffer
		m := multipart.NewWriter(&buf)
		for k, v := range map[string]string{"size": tc.size, "model": editModel, "prompt": "fixture", "n": tc.n} {
			require.NoError(t, m.WriteField(k, v))
		}
		for range tc.count {
			part, err := m.CreateFormFile("image[]", "fixture.png")
			require.NoError(t, err)
			_, err = io.WriteString(part, tc.body)
			require.NoError(t, err)
		}
		require.NoError(t, m.Close())
		w := f.call("POST", "images/edits", m.FormDataContentType(), buf.Bytes())
		require.Equal(t, tc.status, w.Code)
	}
	require.Equal(t, 413, f.call("POST", "images/edits", "multipart/form-data", make([]byte, 32<<20+1)).Code)
	require.Zero(t, f.created.Load())
}

func TestWebChatMediaGemini(t *testing.T) {
	t.Setenv("WEB_CHAT_MEDIA_ENABLED", "true")
	f := newImageFixture(t, "manual")
	gid := int64(6)
	f.key.GroupID = &gid
	f.b.gateway = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1beta/models/nano-banana-pro:generateContent", r.URL.Path)
		require.Equal(t, f.key.Key, r.Header.Get("x-goog-api-key"))
		data, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Contains(t, string(data), "IMAGE")
		_, err = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"fixture"}}]}}]}`)
		require.NoError(t, err)
	})
	w := f.call("POST", "images/generations", "application/json", []byte(`{"model":"nano-banana-pro","prompt":"hello"}`))
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"b64_json":"fixture"`)
}

func TestWebChatMediaPolicy(t *testing.T) {
	t.Setenv("WEB_CHAT_MEDIA_ENABLED", "true")
	f := newImageFixture(t, "auto")
	t.Setenv("WEB_CHAT_IMAGE_EDIT_MODEL", "gpt-image-1")
	require.Equal(t, "gpt-image-1", chatConfig(nil).editModel)
	t.Setenv("WEB_CHAT_IMAGE_EDIT_MODEL", "grok-imagine-video")
	require.Empty(t, chatConfig(nil).editModel)
	t.Setenv("WEB_CHAT_IMAGE_EDIT_GROUP", "oops")
	require.EqualValues(t, -1, chatConfig(nil).editGroup)
	for _, query := range []string{"?group_id=7", "?group_id=8&rate_multiplier=1", "?group_id=10&rate_multiplier=0"} {
		require.Equal(t, 403, f.call("POST", "images/edits/check"+query, "", nil).Code)
	}
	s := f.b.grants["fixture"]
	s.key = 3
	f.b.grants["fixture"] = s
	require.Equal(t, 403, f.call("POST", "images/edits/check?group_id=10", "", nil).Code)
	require.Equal(t, 204, f.call("POST", "images/edits/check", "", nil).Code)
	require.Zero(t, f.created.Load())
	delete(f.b.grants, "fixture")
	require.Equal(t, 403, f.call("GET", "models", "", nil).Code)
}

func TestWebChatMediaProxyGate(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		b := chatBridge{ext: &chatExtensions{media: enabled}}
		r := gin.New()
		r.Any("/chat/api/*path", b.proxyAuth)
		for _, path := range []string{"videos/generations", "images/edit", "images/connections/models", "images/chat-edit", "images/generations"} {
			w := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/chat/api/v1/"+path, nil)
			r.ServeHTTP(w, req)
			if enabled && (path == "images/chat-edit" || path == "images/generations") {
				require.Equal(t, 403, w.Code)
			} else {
				require.Equal(t, 404, w.Code)
			}
		}
	}
}
