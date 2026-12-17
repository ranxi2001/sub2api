package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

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
	stopped := make(chan error, 1)
	go func() {
		err := serveUntilStop(ctx, func() error { return srv.Serve(listener) }, restart)
		if err == nil {
			err = srv.Shutdown(ctx)
		}
		stopped <- err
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
	err := errors.New("listen failed")
	require.ErrorIs(t, serveUntilStop(t.Context(), func() error { return err }, nil), err)
}

func TestServerRestartAcceptsTerminationSignal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	drained := make(chan struct{})
	defer close(drained)
	require.NoError(t, serveUntilStop(ctx, func() error {
		cancel()
		<-drained
		return http.ErrServerClosed
	}, nil))
}
