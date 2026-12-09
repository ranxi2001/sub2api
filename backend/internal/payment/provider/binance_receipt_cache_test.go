//go:build unit

package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type binanceReceiptCacheTestClock struct{ nanos atomic.Int64 }

func (c *binanceReceiptCacheTestClock) now() time.Time          { return time.Unix(0, c.nanos.Load()) }
func (c *binanceReceiptCacheTestClock) advance(d time.Duration) { c.nanos.Add(int64(d)) }

func newBinanceReceiptCacheTestStore() (*binanceReceiptCacheStore, *binanceReceiptCacheTestClock) {
	clock := &binanceReceiptCacheTestClock{}
	clock.nanos.Store(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	return &binanceReceiptCacheStore{entries: make(map[[32]byte]*binanceReceiptCache), now: clock.now}, clock
}

type binanceReceiptCacheTestTransport func(*http.Request) (*http.Response, error)

func (f binanceReceiptCacheTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func binanceReceiptCacheTestResponse(r *http.Request) (*http.Response, error) {
	body := `{"serverTime":123456789}`
	if r.URL.Path == "/sapi/v1/pay/transactions" {
		body = `{"code":"000000","success":true,"data":[{"transactionId":"cached-receipt"}]}`
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
}

func binanceReceiptCacheTestSize(c *binanceReceiptCacheStore) int {
	c.Lock()
	defer c.Unlock()
	return len(c.entries)
}

func TestBinanceReceiptCacheReclaimsExpiredEntries(t *testing.T) {
	t.Parallel()
	c, clock := newBinanceReceiptCacheTestStore()
	b := binanceTestProvider(t)
	var historyCalls atomic.Int32
	b.httpClient = &http.Client{Transport: binanceReceiptCacheTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/sapi/v1/pay/transactions" {
			historyCalls.Add(1)
		}
		return binanceReceiptCacheTestResponse(r)
	})}
	for batch := range 3 {
		for i := range 128 {
			n := batch*128 + i
			b.apiKey, b.secretKey = fmt.Sprintf("key-%d", n), fmt.Sprintf("secret-%d", n)
			b.proxyURL = fmt.Sprintf("http://route-%d.example:8080", n)
			rows, err := c.recentReceipts(context.Background(), b)
			require.NoError(t, err, "credential/route combination %d", n)
			require.Len(t, rows, 1)
			require.Equal(t, "cached-receipt", rows[0].TransactionID)
			require.LessOrEqual(t, binanceReceiptCacheTestSize(c), 128)
		}
		require.Equal(t, 128, binanceReceiptCacheTestSize(c))
		// A full cache must preserve fresh results and admit existing keys.
		other := *b
		other.apiKey = "not-yet-admitted"
		_, err := c.recentReceipts(context.Background(), &other)
		require.ErrorContains(t, err, "receipt cache is full")
		_, err = c.recentReceipts(context.Background(), b)
		require.NoError(t, err)
		require.Equal(t, int32((batch+1)*128), historyCalls.Load())
		clock.advance(10 * time.Second)
	}
	// A previously evicted combination can return without restarting the process.
	b.apiKey, b.secretKey, b.proxyURL = "key-0", "secret-0", "http://route-0.example:8080"
	_, err := c.recentReceipts(context.Background(), b)
	require.NoError(t, err)
	require.Equal(t, int32(385), historyCalls.Load())
	require.LessOrEqual(t, binanceReceiptCacheTestSize(c), 128)
}

func TestBinanceReceiptCachePinsAcquiredEntries(t *testing.T) {
	t.Parallel()
	c, _ := newBinanceReceiptCacheTestStore()
	b := binanceTestProvider(t)
	var calls atomic.Int32
	b.httpClient = &http.Client{Transport: binanceReceiptCacheTestTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return binanceReceiptCacheTestResponse(r)
	})}
	// Deliberately pause all holders after acquisition, before taking entry.mu.
	// Their zero deadlines and unlocked mutexes must not make them evictable.
	var pinned []*binanceReceiptCache
	t.Cleanup(func() {
		for _, entry := range pinned {
			if entry != nil {
				c.release(entry)
			}
		}
	})
	for i := range 128 {
		other := *b
		other.apiKey = fmt.Sprintf("pinned-%d", i)
		entry, err := c.acquire(&other)
		require.NoError(t, err)
		pinned = append(pinned, entry)
	}
	_, err := c.recentReceipts(context.Background(), b)
	require.ErrorContains(t, err, "receipt cache is full")
	require.Zero(t, calls.Load(), "capacity errors must not query upstream")
	first := *b
	first.apiKey = "pinned-0"
	again, err := c.acquire(&first)
	require.NoError(t, err, "existing keys remain available at capacity")
	require.Same(t, pinned[0], again)
	c.release(again)

	// Only the released slot may be reclaimed; other acquired pointers survive.
	c.release(pinned[1])
	pinned[1] = nil
	_, err = c.recentReceipts(context.Background(), b)
	require.NoError(t, err)
	require.Equal(t, 128, binanceReceiptCacheTestSize(c))
	again, err = c.acquire(&first)
	require.NoError(t, err)
	require.Same(t, pinned[0], again)
	c.release(again)
	_, err = pinned[0].recentReceipts(context.Background(), &first, c.now)
	require.NoError(t, err)
	_, err = c.recentReceipts(context.Background(), &first)
	require.NoError(t, err)
	require.Equal(t, int32(6), calls.Load(), "the retained pointer and a later lookup share one fetch")
}

func TestBinanceReceiptCacheActiveAndQueuedSingleflight(t *testing.T) {
	t.Parallel()
	c, clock := newBinanceReceiptCacheTestStore()
	b := binanceTestProvider(t)
	started, unblock := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var historyCalls atomic.Int32
	b.httpClient = &http.Client{Transport: binanceReceiptCacheTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/sapi/v1/pay/transactions" && r.Header.Get("X-MBX-APIKEY") == b.apiKey {
			if historyCalls.Add(1) == 1 {
				close(started)
			}
			select {
			case <-unblock:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return binanceReceiptCacheTestResponse(r)
	})}
	type result struct {
		rows []binanceReceipt
		err  error
	}
	results := make(chan result, 3)
	go func() {
		rows, err := c.recentReceipts(ctx, b)
		results <- result{rows, err}
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("upstream request did not start")
	}
	// Use the same acquire/read/release lifecycle as recentReceipts, pausing
	// precisely between acquire and entry.mu.Lock without a scheduler delay.
	waiter, err := c.acquire(b)
	require.NoError(t, err)
	clock.advance(time.Hour)
	for i := range 127 {
		other := *b
		other.apiKey = fmt.Sprintf("expired-%d", i)
		entry, err := c.acquire(&other)
		require.NoError(t, err)
		c.release(entry)
	}
	other := *b
	other.apiKey = "pressure"
	_, err = c.recentReceipts(ctx, &other)
	require.NoError(t, err, "another key must progress while the first is in the network")
	again, err := c.acquire(b)
	require.NoError(t, err)
	require.Same(t, waiter, again, "pressure must not replace an active or queued entry")
	c.release(again)
	go func() {
		defer c.release(waiter)
		rows, err := waiter.recentReceipts(ctx, b, c.now)
		results <- result{rows, err}
	}()
	go func() {
		rows, err := c.recentReceipts(ctx, b)
		results <- result{rows, err}
	}()
	close(unblock)
	for range 3 {
		select {
		case got := <-results:
			require.NoError(t, got.err)
			require.Len(t, got.rows, 1)
			require.Equal(t, "cached-receipt", got.rows[0].TransactionID)
		case <-ctx.Done():
			t.Fatal("receipt callers did not finish")
		}
	}
	require.Equal(t, int32(1), historyCalls.Load())
	require.LessOrEqual(t, binanceReceiptCacheTestSize(c), 128)
}

func TestBinanceReceiptCacheSuccessAndFailureTTL(t *testing.T) {
	t.Parallel()
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%t", fail), func(t *testing.T) {
			c, clock := newBinanceReceiptCacheTestStore()
			b := binanceTestProvider(t)
			var calls atomic.Int32
			b.httpClient = &http.Client{Transport: binanceReceiptCacheTestTransport(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				clock.advance(time.Second) // TTL starts at completion, not request start.
				if fail {
					return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody, Header: make(http.Header)}, nil
				}
				return binanceReceiptCacheTestResponse(r)
			})}
			firstRows, firstErr := c.recentReceipts(context.Background(), b)
			if fail {
				require.ErrorContains(t, firstErr, "503")
			} else {
				require.NoError(t, firstErr)
				require.Len(t, firstRows, 1)
			}
			perFetch := calls.Load()
			clock.advance(10*time.Second - time.Nanosecond)
			rows, err := c.recentReceipts(context.Background(), b)
			require.Equal(t, firstRows, rows)
			require.Equal(t, firstErr, err)
			require.Equal(t, perFetch, calls.Load())
			clock.advance(time.Nanosecond)
			_, err = c.recentReceipts(context.Background(), b)
			if fail {
				require.ErrorContains(t, err, "503")
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, 2*perFetch, calls.Load(), "refresh at the exact ten-second deadline")
		})
	}
}

func TestBinanceReceiptCacheCredentialAndRouteIsolation(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"apiKey", "secretKey", "proxyURL", "apiBase"} {
		t.Run(field, func(t *testing.T) {
			c, _ := newBinanceReceiptCacheTestStore()
			b := binanceTestProvider(t)
			var calls atomic.Int32
			b.httpClient = &http.Client{Transport: binanceReceiptCacheTestTransport(func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 {
					return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody, Header: make(http.Header)}, nil
				}
				return binanceReceiptCacheTestResponse(r)
			})}
			_, err := c.recentReceipts(context.Background(), b)
			require.ErrorContains(t, err, "403")
			other := *b
			switch field {
			case "apiKey":
				other.apiKey = "another-key"
			case "secretKey":
				other.secretKey = "another-secret"
			case "proxyURL":
				other.proxyURL = "http://another-route.example:8080"
			case "apiBase":
				other.apiBase = "https://another-api.example"
			}
			rows, err := c.recentReceipts(context.Background(), &other)
			require.NoError(t, err, "a changed combination must not inherit the cached failure")
			require.Len(t, rows, 1)
			_, err = c.recentReceipts(context.Background(), b)
			require.ErrorContains(t, err, "403", "the original combination retains its failure TTL")
			require.Equal(t, int32(4), calls.Load())
			require.Equal(t, 2, binanceReceiptCacheTestSize(c))
		})
	}
}
