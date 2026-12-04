package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func issue1165Pool(t *testing.T) (*openAIWSConnPool, *openAIWSCountingDialer, openAIWSAcquireRequest) {
	t.Helper()
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
	dialer := &openAIWSCountingDialer{}
	// No background worker: each test controls admission and cleanup explicitly.
	pool := &openAIWSConnPool{cfg: cfg, clientDialer: dialer}
	t.Cleanup(pool.Close)
	return pool, dialer, openAIWSAcquireRequest{
		Account: &Account{ID: 1165}, WSURL: "wss://example.invalid/v1/responses", Headers: http.Header{},
	}
}

func issue1165Seed(pool *openAIWSConnPool, req openAIWSAcquireRequest, age time.Duration) *openAIWSConn {
	conn := newOpenAIWSConn("issue1165_old", req.Account.ID, &openAIWSFakeConn{}, nil)
	conn.createdAtNano.Store(time.Now().Add(-age).UnixNano())
	ap := pool.getOrCreateAccountPool(req.Account.ID)
	ap.mu.Lock()
	ap.conns[conn.id] = conn
	ap.lastCleanupAt = time.Now() // Exercise admission inside the cleanup throttle.
	ap.mu.Unlock()
	return conn
}

func TestIssue1165LifetimeAdmission(t *testing.T) {
	for _, mode := range []string{"ordinary", "advisory", "required"} {
		t.Run(mode, func(t *testing.T) {
			pool, dialer, req := issue1165Pool(t)
			old := issue1165Seed(pool, req, 55*time.Minute)
			if mode != "ordinary" {
				req.PreferredConnID = old.id
				req.ForcePreferredConn = mode == "required"
			}
			lease, err := pool.Acquire(t.Context(), req)
			if mode == "required" {
				require.ErrorIs(t, err, errOpenAIWSPreferredConnUnavailable)
				require.Nil(t, lease)
				require.Zero(t, dialer.DialCount(), "required continuation must not migrate")
			} else {
				require.NoError(t, err)
				defer lease.Release()
				require.NotEqual(t, old.id, lease.ConnID(), "ISSUE1165_AGED_ADMISSION")
				require.Equal(t, 1, dialer.DialCount())
			}
			require.True(t, old.isClosed(), "ISSUE1165_AGED_ADMISSION: retire before generation")
			fake, ok := old.ws.(*openAIWSFakeConn)
			require.True(t, ok)
			require.Empty(t, fake.payload, "retirement sends no generation")
		})
	}
}

// Signal only when the acquire actually starts waiting. No wall-clock aging or
// sleeps are needed to cross the retirement boundary while a turn owns the token.
type issue1165WaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *issue1165WaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestIssue1165LifetimeQueuedAdmission(t *testing.T) {
	for _, required := range []bool{false, true} {
		name := "ordinary"
		if required {
			name = "required"
		}
		t.Run(name, func(t *testing.T) {
			pool, dialer, req := issue1165Pool(t)
			old := issue1165Seed(pool, req, 49*time.Minute)
			require.True(t, old.tryAcquire())
			t.Cleanup(old.release)
			if required {
				req.PreferredConnID, req.ForcePreferredConn = old.id, true
			}
			baseCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ctx := &issue1165WaitContext{Context: baseCtx, waiting: make(chan struct{})}
			type outcome struct {
				lease *openAIWSConnLease
				err   error
			}
			result := make(chan outcome, 1)
			go func() {
				lease, err := pool.Acquire(ctx, req)
				result <- outcome{lease, err}
			}()
			select {
			case <-ctx.waiting:
			case <-baseCtx.Done():
				t.Fatal("acquire did not enter the queue")
			}
			old.createdAtNano.Store(time.Now().Add(-55 * time.Minute).UnixNano())
			pool.runBackgroundCleanupSweep(time.Now())
			require.False(t, old.isClosed(), "retirement must not interrupt the current turn")
			old.release()
			select {
			case got := <-result:
				if required {
					require.ErrorIs(t, got.err, errOpenAIWSPreferredConnUnavailable)
					require.Nil(t, got.lease)
					require.Zero(t, dialer.DialCount())
				} else {
					require.NoError(t, got.err)
					defer got.lease.Release()
					require.NotEqual(t, old.id, got.lease.ConnID(), "ISSUE1165_QUEUED_AGE")
				}
				require.True(t, old.isClosed(), "ISSUE1165_QUEUED_AGE: recheck after taking token")
			case <-baseCtx.Done():
				t.Fatal("queued acquire did not finish")
			}
		})
	}
}

func TestIssue1165LifetimeProtectionAndCleanup(t *testing.T) {
	for _, protection := range []string{"none", "anchor", "pin", "active", "young"} {
		t.Run(protection, func(t *testing.T) {
			pool, dialer, req := issue1165Pool(t)
			age := 55 * time.Minute
			if protection == "young" {
				age = 49 * time.Minute
			}
			conn := issue1165Seed(pool, req, age)
			switch protection {
			case "anchor":
				conn.anchorUntilNano.Store(time.Now().Add(time.Minute).UnixNano())
			case "pin":
				require.True(t, pool.PinConn(req.Account.ID, conn.id))
			case "active":
				require.True(t, conn.tryAcquire())
				defer conn.release()
			}
			pool.runBackgroundCleanupSweep(time.Now())
			if protection == "none" {
				require.True(t, conn.isClosed(), "ISSUE1165_IDLE_RETIREMENT")
				return
			}
			require.False(t, conn.isClosed())
			if protection != "active" {
				lease, err := pool.Acquire(t.Context(), req)
				require.NoError(t, err)
				defer lease.Release()
				require.Equal(t, conn.id, lease.ConnID(), "preserve protected continuation")
				require.Zero(t, dialer.DialCount())
			}
		})
	}
}

func TestIssue1165LifetimeAfterBinding(t *testing.T) {
	pool, dialer, req := issue1165Pool(t)
	old := issue1165Seed(pool, req, 49*time.Minute)
	req.CheckBinding = func(context.Context, *openAIWSTurnBinding) error {
		old.createdAtNano.Store(time.Now().Add(-55 * time.Minute).UnixNano())
		return nil
	}
	lease, err := pool.Acquire(t.Context(), req)
	require.NoError(t, err)
	defer lease.Release()
	require.NotEqual(t, old.id, lease.ConnID(), "ISSUE1165_BINDING_AGE")
	require.True(t, old.isClosed())
	require.Equal(t, 1, dialer.DialCount())
}

func TestIssue1165LifetimeRealSocket(t *testing.T) {
	var dials, creates atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		dials.Add(1)
		for {
			_, _, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			creates.Add(1)
			if err := conn.Write(r.Context(), coderws.MessageText, []byte(`{"type":"response.completed","response":{"id":"resp_fixture"}}`)); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	pool, _, req := issue1165Pool(t)
	pool.clientDialer = &coderOpenAIWSClientDialer{}
	req.WSURL = "ws" + strings.TrimPrefix(server.URL, "http")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	first, err := pool.Acquire(ctx, req)
	require.NoError(t, err)
	defer first.Release()
	require.NoError(t, first.WriteJSONWithContextTimeout(ctx, map[string]any{"type": "response.create"}, time.Second))
	_, err = first.ReadMessageWithContextTimeout(ctx, time.Second)
	require.NoError(t, err)
	first.Release()
	first.conn.createdAtNano.Store(time.Now().Add(-55 * time.Minute).UnixNano())
	ap := pool.getOrCreateAccountPool(req.Account.ID)
	ap.mu.Lock()
	ap.lastCleanupAt = time.Now()
	ap.mu.Unlock()
	second, err := pool.Acquire(ctx, req)
	require.NoError(t, err)
	defer second.Release()
	require.NotEqual(t, first.ConnID(), second.ConnID(), "ISSUE1165_REAL_SOCKET_RETIREMENT")
	require.EqualValues(t, 1, creates.Load(), "acquisition must not generate or replay")
	require.True(t, first.conn.isClosed())
	require.NoError(t, second.WriteJSONWithContextTimeout(ctx, map[string]any{"type": "response.create"}, time.Second))
	_, err = second.ReadMessageWithContextTimeout(ctx, time.Second)
	require.NoError(t, err)
	require.EqualValues(t, 2, dials.Load())
	require.EqualValues(t, 2, creates.Load(), "each caller-authorized create is sent once")
}
