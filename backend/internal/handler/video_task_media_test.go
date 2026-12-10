//go:build unit

package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type videoTaskReaderStub struct {
	calls  int
	output string
	err    error
}

func (r *videoTaskReaderStub) Receipt(*gin.Context, *service.VideoTask) (*service.VideoTaskReceipt, error) {
	r.calls++
	return nil, r.err
}
func (r *videoTaskReaderStub) Media(_ *gin.Context, _ *service.VideoTask, output string) ([]byte, string, error) {
	r.calls++
	r.output = output
	return []byte("fixture-video"), "video/mp4", r.err
}

func TestVideoTaskContentRequiresOwnerAndNeverRedirects(t *testing.T) {
	gin.SetMode(gin.TestMode)
	id := "1489f9a5-08cb-408e-9549-5ca9a0842ee0"
	repo := &videoTaskRepoStub{}
	reader := &videoTaskReaderStub{}
	h := NewVideoTaskHandler(repo)
	h.reader = reader
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42}) })
	router.GET("/video-tasks/:id/outputs/:output/content", h.Content)
	get := func(rangeValue string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/video-tasks/"+id+"/outputs/output-two/content", nil)
		req.Header.Set("Range", rangeValue)
		router.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, 404, get("").Code)
	require.Zero(t, reader.calls)
	require.Equal(t, int64(42), repo.owner)
	repo.task = &service.VideoTask{ID: id, UserID: 42}
	for _, rangeValue := range []string{"bytes=0-", "bytes=0-1,3-4", "bytes=-999999999999"} {
		require.Equal(t, 416, get(rangeValue).Code)
	}
	require.Zero(t, reader.calls)
	w := get("")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "fixture-video", w.Body.String())
	require.Equal(t, "output-two", reader.output)
	require.Empty(t, w.Header().Get("Location"))
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	reader.err = errors.New("https://upstream.example/private?token=secret")
	w = get("")
	require.Equal(t, 502, w.Code)
	require.NotContains(t, w.Body.String(), "secret")
	require.Empty(t, w.Header().Get("Location"))
}

func TestVideoTaskBoundedCaptureDoesNotForwardOversizedBodies(t *testing.T) {
	w := &boundedVideoResponse{header: make(http.Header), limit: 4}
	n, err := w.Write([]byte("12345"))
	require.Error(t, err)
	require.Zero(t, n)
	require.True(t, w.exceeded)
	require.Empty(t, w.body.String())
}

type videoReadKeyRepo struct {
	service.APIKeyRepository
	key *service.APIKey
}

func (r videoReadKeyRepo) GetByID(context.Context, int64) (*service.APIKey, error) { return r.key, nil }

func TestVideoTaskGatewayReaderUsesOnlyGETAndSameOutput(t *testing.T) {
	key := &service.APIKey{ID: 17, UserID: 42, Key: "server-only-key"}
	keys := service.NewAPIKeyService(videoReadKeyRepo{key: key}, nil, nil, nil, nil, nil, nil)
	task := &service.VideoTask{ID: "directory", TaskID: "video_proxy_fixture", UserID: 42, APIKeyID: 17, Protocol: string(service.OpenAIVideoEndpointCreate)}
	router := gin.New()
	calls := 0
	router.GET("/v1/videos/panel", func(c *gin.Context) {
		calls++
		require.Equal(t, "Bearer server-only-key", c.GetHeader("Authorization"))
		require.True(t, service.HTTPUpstreamPublicHostsOnly(c.Request.Context()))
		require.True(t, service.HTTPUpstreamRedirectsDisabled(c.Request.Context()))
		op := c.Request.Context().Value(videoTaskOperationKey{}).(videoTaskReadOperation)
		if op.endpoint == service.OpenAIVideoEndpointContent {
			c.Data(200, "video/mp4", []byte("the-same-output"))
			return
		}
		c.Data(200, "application/json", []byte(`{"id":"video_proxy_fixture","status":"completed"}`))
	})
	r := &videoTaskGatewayReader{keys: keys, router: router, permits: make(chan struct{}, 1)}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/panel", nil)
	body, kind, err := r.Media(c, task, "content")
	require.NoError(t, err)
	require.Equal(t, "the-same-output", string(body))
	require.Equal(t, "video/mp4", kind)
	require.Equal(t, 2, calls)
	_, _, err = r.Media(c, task, "different-output")
	require.Error(t, err)
	require.Equal(t, 3, calls, "unknown output must not fetch another output's content")
	task.UserID = 99
	_, err = r.Receipt(c, task)
	require.Error(t, err)
	require.Equal(t, 3, calls, "foreign key ownership must stop before gateway dispatch")
}
