package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMaintenancePreservesAdminAndExistingStreams(t *testing.T) {
	l := NewLifecycle()
	entered, finish := make(chan struct{}), make(chan struct{})
	h := l.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/responses" {
			close(entered)
			<-finish
		}
		w.WriteHeader(http.StatusOK)
	}))
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/responses", nil))
	}()
	<-entered
	l.SetMaintenance(true)
	for _, tc := range []struct {
		path string
		want int
	}{{"/api/v1/admin/system/load-balancer", 200}, {"/health", 200}, {"/readyz", 503}, {"/v1/messages", 503}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		require.Equal(t, tc.want, w.Code, tc.path)
		if tc.path == "/health" {
			require.Equal(t, "1", w.Header().Get("X-Sub2API-Active-Requests"))
			require.Equal(t, "true", w.Header().Get("X-Sub2API-Maintenance"))
		}
	}
	close(finish)
	<-done
	l.SetMaintenance(false)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 200, w.Code)
	l.BeginDrain()
	l.SetMaintenance(false)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 503, w.Code)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, l.Wait(ctx))
}

func TestBusinessTrafficAliasesAreCovered(t *testing.T) {
	for _, path := range []string{"/v1/responses", "/v1beta/models/gemini:generateContent", "/messages", "/responses", "/images/generations", "/videos"} {
		require.True(t, isBusinessRequest(path), path)
	}
	for _, path := range []string{"/health", "/readyz", "/admin/load-balancer", "/api/v1/admin/system/load-balancer", "/assets/main.js"} {
		require.False(t, isBusinessRequest(path), path)
	}
}
