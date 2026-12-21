package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	mu       sync.Mutex
	task     service.ImageTaskRecord
	created  func()
	storing  chan struct{}
	finish   chan struct{}
	failures int
	failed   chan struct{}
}

func (s *drainingImageStore) Save(_ context.Context, task *service.ImageTaskRecord, _ time.Duration) error {
	s.created()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.task = *task
	return nil
}

func (s *drainingImageStore) CompareAndSwap(_ context.Context, before, after *service.ImageTaskRecord, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !reflect.DeepEqual(s.task, *before) {
		return false, nil
	}
	if after.Status != service.ImageTaskStatusProcessing {
		if s.failures > 0 {
			s.failures--
			s.failed <- struct{}{}
			return false, errors.New("fixture terminal storage unavailable")
		}
		close(s.storing)
		<-s.finish
	}
	s.task = *after
	return true, nil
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

func newRetryingImageServer(l *Lifecycle, store *drainingImageStore) *http.Server {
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
	return ProvideHTTPServer(&config.Config{}, router, l)
}

func TestAsyncImageTerminalStoreFailureRetainsDrainUntilRecovery(t *testing.T) {
	l := NewLifecycle()
	store := &drainingImageStore{
		created: func() { l.SetMaintenance(true) }, failures: 1,
		storing: make(chan struct{}), finish: make(chan struct{}), failed: make(chan struct{}, 1),
	}
	var once sync.Once
	finish := func() { once.Do(func() { close(store.finish) }) }
	defer finish()
	srv := newRetryingImageServer(l, store)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations/async", strings.NewReader(`{"model":"gpt-image-1","prompt":"cat"}`))
	req.Header.Set("Content-Type", "application/json")
	srv.Handler.ServeHTTP(w, req)
	require.Equal(t, http.StatusAccepted, w.Code)
	select {
	case <-store.failed:
	case <-time.After(5 * time.Second):
		t.Fatal("terminal store did not fail")
	}
	l.BeginDrain()
	stored, err := store.Get(context.Background(), "")
	require.NoError(t, err)
	require.Equal(t, service.ImageTaskStatusProcessing, stored.Status)
	health := httptest.NewRecorder()
	srv.Handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/health", nil))
	require.Equal(t, "1", health.Header().Get("X-Sub2API-Active-Requests"))
	select {
	case <-store.storing:
	case <-time.After(5 * time.Second):
		t.Fatal("terminal persistence was not retried after storage recovery")
	}
	select {
	case <-l.idle:
		t.Fatal("drain released before confirmed terminal storage")
	default:
	}
	finish()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, l.Wait(ctx))
	stored, err = store.Get(context.Background(), "")
	require.NoError(t, err)
	require.Equal(t, service.ImageTaskStatusFailed, stored.Status)
}

func TestAsyncImageTerminalStoreOutageKeepsDrainBlocked(t *testing.T) {
	l := NewLifecycle()
	store := &drainingImageStore{
		created: func() { l.SetMaintenance(true) }, failures: 3,
		storing: make(chan struct{}), finish: make(chan struct{}), failed: make(chan struct{}, 3),
	}
	srv := newRetryingImageServer(l, store)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations/async", strings.NewReader(`{"model":"gpt-image-1","prompt":"cat"}`))
	req.Header.Set("Content-Type", "application/json")
	srv.Handler.ServeHTTP(w, req)
	require.Equal(t, http.StatusAccepted, w.Code)
	for attempt := 0; attempt < 3; attempt++ {
		select {
		case <-store.failed:
		case <-time.After(5 * time.Second):
			t.Fatal("bounded terminal persistence attempt was not exercised")
		}
		l.BeginDrain()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, l.Wait(ctx), context.DeadlineExceeded, "exhausting retries must retain drain responsibility")
	stored, err := store.Get(context.Background(), "")
	require.NoError(t, err)
	require.Equal(t, service.ImageTaskStatusProcessing, stored.Status, "no fabricated terminal result")
	health := httptest.NewRecorder()
	srv.Handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/health", nil))
	require.Equal(t, "1", health.Header().Get("X-Sub2API-Active-Requests"))
}
