//go:build unit

package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type videoTaskRepoStub struct {
	created          []service.VideoTask
	filter           service.VideoTaskFilter
	owner            int64
	id               string
	calls            int
	err              error
	createContextErr error
	task             *service.VideoTask
}

func (r *videoTaskRepoStub) Create(ctx context.Context, task *service.VideoTask) error {
	r.createContextErr = ctx.Err()
	r.created = append(r.created, *task)
	return r.err
}
func (r *videoTaskRepoStub) List(_ context.Context, filter service.VideoTaskFilter) ([]service.VideoTask, int64, error) {
	r.filter, r.calls = filter, r.calls+1
	return []service.VideoTask{{ID: "1489f9a5-08cb-408e-9549-5ca9a0842ee0", TaskID: "video-fixture", UserID: filter.UserID,
		AccountID: 9, APIKeyID: 17, APIKeyName: "studio", Status: "submitted", SettlementStatus: "unknown", RefundStatus: "unknown"}}, 1, r.err
}
func (r *videoTaskRepoStub) Get(_ context.Context, owner int64, id string) (*service.VideoTask, error) {
	r.owner, r.id, r.calls = owner, id, r.calls+1
	return r.task, r.err
}

func (r *videoTaskRepoStub) BeginRefresh(context.Context, int64, string) (bool, error) {
	return true, nil
}
func (r *videoTaskRepoStub) SaveReceipt(context.Context, int64, string, *service.VideoTaskReceipt, string) error {
	return nil
}
func (r *videoTaskRepoStub) KeyOptions(context.Context, int64) ([]service.VideoTaskKeyOption, error) {
	return []service.VideoTaskKeyOption{}, nil
}

func videoTaskRouter(repo *videoTaskRepoStub, authenticated bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if authenticated {
		router.Use(func(c *gin.Context) {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
		})
	}
	h := NewVideoTaskHandler(repo)
	router.GET("/video-tasks", h.List)
	router.GET("/video-tasks/:id", h.Get)
	return router
}

func TestVideoTaskListUsesSessionOwnerAndExplicitUTC(t *testing.T) {
	repo := &videoTaskRepoStub{}
	router := videoTaskRouter(repo, true)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
		"/video-tasks?user_id=99&task_id=video-fixture&model=wan3.0-video&status=submitted&api_key_id=17&page=2&page_size=5&created_after=2026-12-01T00:00:00%2B09:00&created_before=2026-12-02T00:00:00%2B09:00", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, int64(42), repo.filter.UserID)
	require.Equal(t, int64(17), repo.filter.APIKeyID)
	require.Equal(t, "video-fixture", repo.filter.TaskID)
	require.Equal(t, "wan3.0-video", repo.filter.Model)
	require.Equal(t, "submitted", repo.filter.Status)
	require.Equal(t, 2, repo.filter.Page)
	require.Equal(t, 5, repo.filter.PageSize)
	require.Equal(t, "2026-11-30T15:00:00Z", repo.filter.CreatedAfter.Format(time.RFC3339))
	require.Equal(t, "2026-12-01T15:00:00Z", repo.filter.CreatedBefore.Format(time.RFC3339))
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	body := w.Body.String()
	require.Equal(t, int64(1), gjson.Get(body, "data.total").Int())
	require.Equal(t, "studio", gjson.Get(body, "data.items.0.api_key_name").String())
	for _, field := range []string{"actual_cost", "output_count", "generation_duration_ms", "video_duration_seconds"} {
		require.Equal(t, "null", gjson.Get(body, "data.items.0."+field).Raw, field+" must not fabricate zero")
	}
	for _, field := range []string{"user_id", "account_id", "group_id", "upstream_task_id", "key", "url"} {
		require.False(t, gjson.Get(body, "data.items.0."+field).Exists(), field)
	}
}

func TestVideoTaskInvalidFiltersDoNotQueryRepository(t *testing.T) {
	for _, query := range []string{"page=0", "page=10001", "page_size=101", "page_size=-1", "api_key_id=0", "api_key_id=secret", "status=made-up", "created_after=2026-12-01", "created_before=invalid", "created_after=2026-12-02T00:00:00Z&created_before=2026-12-01T00:00:00Z"} {
		t.Run(query, func(t *testing.T) {
			repo := &videoTaskRepoStub{}
			w := httptest.NewRecorder()
			videoTaskRouter(repo, true).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/video-tasks?"+query, nil))
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Zero(t, repo.calls)
		})
	}
}

func TestVideoTaskDetailHidesMissingAndForeignRecords(t *testing.T) {
	repo := &videoTaskRepoStub{}
	router := videoTaskRouter(repo, true)
	id := "1489f9a5-08cb-408e-9549-5ca9a0842ee0"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/video-tasks/"+id+"?user_id=99", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Equal(t, int64(42), repo.owner)
	require.Equal(t, id, repo.id)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/video-tasks/not-a-task", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Equal(t, 1, repo.calls)
	repo.err = errors.New("private database connection detail")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/video-tasks/"+id, nil))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.NotContains(t, w.Body.String(), repo.err.Error())
}

func TestVideoTaskHandlersRequireSubject(t *testing.T) {
	repo := &videoTaskRepoStub{}
	router := videoTaskRouter(repo, false)
	for _, path := range []string{"/video-tasks", "/video-tasks/1489f9a5-08cb-408e-9549-5ca9a0842ee0"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusUnauthorized, w.Code)
	}
	require.Zero(t, repo.calls)
}

func TestVideoTaskCaptureRedactsBeforeTruncatingAndSurvivesDisconnect(t *testing.T) {
	for _, prefix := range []string{"short-key", "upstream-secret", "https://media.example/video.mp4?signature=private", "Bearer a-secret-value"} {
		t.Run(prefix, func(t *testing.T) {
			repo := &videoTaskRepoStub{}
			h := &OpenAIGatewayHandler{videoTasks: repo}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil).WithContext(ctx)
			h.rememberVideoTask(c, service.OpenAIVideoEndpointCreate,
				&service.APIKey{ID: 17, UserID: 42, Key: "short-key"},
				&service.Account{ID: 9, Credentials: map[string]any{"api_key": "upstream-secret"}},
				"video-fixture", "fixture-model", "2026-12-01T10:00:00Z",
				service.GrokMediaRequestInfo{Prompt: prefix + " " + strings.Repeat("private prompt ", 20)})
			require.Len(t, repo.created, 1)
			require.NoError(t, repo.createContextErr, "accepted job history must survive the caller's disconnect")
			task := repo.created[0]
			require.NotNil(t, task.PromptSummary)
			require.NotContains(t, *task.PromptSummary, prefix)
			require.NotContains(t, *task.PromptSummary, "signature")
			require.NotContains(t, *task.PromptSummary, "https://")
			require.LessOrEqual(t, len([]rune(*task.PromptSummary)), 28)
			require.Equal(t, "/v1/videos", task.Endpoint)
			require.Equal(t, "2026-12-01T10:00:00Z", task.CreatedAt.Format(time.RFC3339))
		})
	}
}
