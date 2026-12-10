package server

import (
	"context"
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
)

type drainingImageStore struct {
	mu      sync.Mutex
	task    service.ImageTaskRecord
	created func()
	storing chan struct{}
	finish  chan struct{}
}

func (s *drainingImageStore) Save(_ context.Context, task *service.ImageTaskRecord, _ time.Duration) error {
	if task.Status == service.ImageTaskStatusProcessing {
		s.created()
	} else {
		close(s.storing)
		<-s.finish
	}
	s.mu.Lock()
	s.task = *task
	s.mu.Unlock()
	return nil
}

func (s *drainingImageStore) Get(context.Context, string) (*service.ImageTaskRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task := s.task
	return &task, nil
}

func TestAsyncImageSubmissionRetainsLifecycleThroughMaintenanceAndPersistence(t *testing.T) {
	l := NewLifecycle()
	store := &drainingImageStore{
		created: func() { l.SetMaintenance(true) },
		storing: make(chan struct{}), finish: make(chan struct{}),
	}
	var finishOnce sync.Once
	finish := func() { finishOnce.Do(func() { close(store.finish) }) }
	defer finish()
	tasks := service.NewImageTaskServiceWithUploader(store, nil, time.Hour, time.Minute)
	h := handler.NewAsyncImageHandler(tasks, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
			ID: 9, UserID: 7, Group: &service.Group{ID: 3, Platform: service.PlatformOpenAI, AllowImageGeneration: true},
		})
		c.Next()
	})
	router.POST("/v1/images/generations/async", h.Submit)
	router.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })
	srv := ProvideHTTPServer(&config.Config{}, router, l)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations/async", strings.NewReader(`{"model":"gpt-image-1","prompt":"cat"}`))
	req.Header.Set("Content-Type", "application/json")
	srv.Handler.ServeHTTP(w, req)
	require.Equal(t, http.StatusAccepted, w.Code)
	select {
	case <-store.storing:
	case <-time.After(time.Second):
		t.Fatal("task did not reach terminal result persistence")
	}
	health := httptest.NewRecorder()
	srv.Handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/health", nil))
	require.Equal(t, "1", health.Header().Get("X-Sub2API-Active-Requests"))
	require.Equal(t, "true", health.Header().Get("X-Sub2API-Maintenance"))
	l.BeginDrain()
	select {
	case <-l.idle:
		t.Fatal("drain completed before terminal task storage")
	default:
	}
	finish()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, l.Wait(ctx))
	stored, err := store.Get(context.Background(), "")
	require.NoError(t, err)
	require.Equal(t, service.ImageTaskStatusFailed, stored.Status, "the unavailable gateway result must be stored before release")
}
