package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/graceful"
	"github.com/stretchr/testify/require"
)

func TestServerRestartAllowsActiveRequestCleanup(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	restart := make(chan struct{})
	started := make(chan struct{})
	finish := make(chan struct{})
	cleaned := make(chan struct{})
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(cleaned)
		close(started)
		select {
		case <-ctx.Done():
			return
		case <-r.Context().Done():
			return
		case <-finish:
			_, _ = io.WriteString(w, "settled")
		}
	})}
	defer func() { _ = srv.Close() }()
	stopping := make(chan struct{})
	srv.RegisterOnShutdown(func() { close(stopping) })
	serveErr := startHTTPServer(srv, listener)
	stopped := make(chan error, 1)
	go func() {
		select {
		case <-restart:
			shutdownServer(srv, config.ServerConfig{ShutdownTimeoutSeconds: 5}, graceful.ShutdownSignal{Mode: graceful.ModeServiceStop}, nil)
			stopped <- <-serveErr
		case err := <-serveErr:
			stopped <- err
		}
	}()
	result := make(chan string, 1)
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+listener.Addr().String(), nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			result <- err.Error()
			return
		}
		defer func() { _ = res.Body.Close() }()
		b, _ := io.ReadAll(res.Body)
		result <- string(b)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(restart)
	select {
	case <-stopping:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-stopped:
		t.Fatalf("exited before settlement: %v", err)
	default:
	}
	close(finish)
	select {
	case got := <-result:
		require.Equal(t, "settled", got)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-cleaned:
	default:
		t.Fatal("cleanup did not finish before shutdown")
	}
}

func TestServerRestartReturnsListenError(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = occupied.Close() })
	srv := &http.Server{Addr: occupied.Addr().String(), ReadHeaderTimeout: time.Second}
	var listenErr *net.OpError
	require.ErrorAs(t, <-startHTTPServer(srv, nil), &listenErr)
	require.Equal(t, "listen", listenErr.Op)
}

func TestServerRestartAcceptsTerminationSignal(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	srv := &http.Server{ReadHeaderTimeout: time.Second}
	stopped := startHTTPServer(srv, listener)
	shutdownServer(srv, config.ServerConfig{}, graceful.ShutdownSignal{Mode: graceful.ModeServiceStop}, nil)
	require.NoError(t, <-stopped)
}
