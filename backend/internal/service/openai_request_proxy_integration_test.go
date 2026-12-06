//go:build bps_request_integration

package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/mihomo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type requestProxyAccountTestRepo struct {
	AccountRepository
	account *Account
}
type requestProxyAccountTestUpstream struct{ HTTPUpstream }

func (u *requestProxyAccountTestUpstream) DoWithTLS(r *http.Request, p string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.HTTPUpstream.Do(r, p, id, n)
}

func (r *requestProxyAccountTestRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}
func (r *requestProxyAccountTestRepo) UpdateExtra(context.Context, int64, map[string]any) error {
	return nil
}

func (r *requestProxyAccountTestRepo) ListBPSWarmAccounts(context.Context) ([]Account, error) {
	return []Account{*r.account}, nil
}

func TestOpenAIRequestProxyPausedCatalogWarmup(t *testing.T) {
	hits := make(chan int, 2)
	gateway, account := localBPSRequestProxyFixture(t, 2, func(id int, w http.ResponseWriter, _ *http.Request) {
		hits <- id
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-6.1-sol"}]}`)
	})
	account.Status, account.Schedulable = StatusActive, false
	account.Extra["openai_excel_bps"] = false
	account.Extra[OpenAIProxyModeKey] = OpenAIProxyModeRequest
	account.Extra[OpenAIProxyIDsKey] = []int64{1, 2}
	gateway.accountRepo = &requestProxyAccountTestRepo{account: account}
	savedRepo := gateway.proxyRepo
	var records []Proxy
	for _, id := range account.OpenAIRequestProxyIDs() {
		p, err := savedRepo.GetByID(t.Context(), id)
		require.NoError(t, err)
		records = append(records, *p)
	}
	// Start with no membership or health state. Only the normal worker may fill it.
	restore := mihomo.InstallBPSRequestIntegrationProbe(func(context.Context, string) error { return nil })
	t.Cleanup(restore)
	gateway.proxyRepo = &ipPoolProxyRepoStub{proxies: records}
	gateway.syncBPSWarmPool(t.Context())
	gateway.proxyRepo = savedRepo
	originalURL := chatgptCodexModelsURL
	chatgptCodexModelsURL = "http://catalog.fixture.invalid/backend-api/codex/models"
	t.Cleanup(func() { chatgptCodexModelsURL = originalURL })
	for range 2 {
		catalog, err := gateway.FetchOpenAIModelsListFresh(t.Context(), account)
		require.NoError(t, err)
		require.Contains(t, string(catalog.Body), "gpt-6.1-sol")
	}
	require.NotEqual(t, <-hits, <-hits, "both selected exits remain available while paused")
	require.False(t, account.Schedulable)
}

func TestOpenAIRequestProxyInferenceAndCatalogShareHealthFeedback(t *testing.T) {
	for _, entry := range []string{"inference", "catalog"} {
		t.Run(entry, func(t *testing.T) {
			hits := make(chan int, 3)
			gateway, account := localBPSRequestProxyFixture(t, 2, func(id int, w http.ResponseWriter, _ *http.Request) {
				hits <- id
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-6.1-sol"}]}`)
			})
			account.Extra["openai_excel_bps"] = false
			account.Extra[OpenAIProxyModeKey] = OpenAIProxyModeRequest
			account.Extra[OpenAIProxyIDsKey] = []int64{1, 2}
			if entry == "catalog" {
				originalURL := chatgptCodexModelsURL
				chatgptCodexModelsURL = "http://catalog.fixture.invalid/backend-api/codex/models"
				t.Cleanup(func() { chatgptCodexModelsURL = originalURL })
				_, err := gateway.FetchCodexModelsManifest(t.Context(), account, CodexCanonicalClientVersion(), "")
				require.NoError(t, err)
				first := <-hits
				_, err = gateway.FetchOpenAIModelsListFresh(t.Context(), account)
				require.NoError(t, err)
				require.NotEqual(t, first, <-hits, "actual catalog sends rotate across both healthy selected exits")
				_, err = gateway.FetchCodexModelsManifest(t.Context(), account, CodexCanonicalClientVersion(), "")
				require.NoError(t, err)
				require.Empty(t, hits, "a cache hit sends nothing")
				_, err = gateway.FetchOpenAIModelsListFresh(t.Context(), account)
				require.NoError(t, err)
				require.Equal(t, first, <-hits, "a cache hit must not consume the next exit's turn")
			}
			ctx, release, err := gateway.beginOpenAIRequestProxy(t.Context(), nil, account)
			require.NoError(t, err)
			t.Cleanup(release)
			route, ok := openAIRequestProxyFromContext(ctx, account.ID)
			require.True(t, ok)
			resolved := &net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 8080}
			dialTimeout := &net.OpError{Op: "proxyconnect", Net: "tcp", Err: &net.OpError{Op: "dial", Net: "tcp", Addr: resolved, Err: context.DeadlineExceeded}}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			route.observeFailure(canceled, nil, dialTimeout)
			for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusInternalServerError} {
				route.observeFailure(ctx, &http.Response{StatusCode: status}, dialTimeout)
			}
			route.observeFailure(ctx, nil, &net.OpError{Op: "read", Net: "tcp", Err: context.DeadlineExceeded})
			select {
			case <-mihomo.BPSRequestRechecks():
				t.Fatal("caller cancellation, upstream response or upstream wait requested a proxy recheck")
			default:
			}
			requests := 0
			upstream := &requestProxyAccountTestUpstream{HTTPUpstream: &nativeAttachmentUpstream{do: func(r *http.Request, proxy string, id int64, _ int) (*http.Response, error) {
				requests++
				require.NoError(t, r.Context().Err(), "the caller remains live when the proxy dial times out")
				require.Equal(t, account.ID, id)
				require.Equal(t, route.proxy, proxy)
				return nil, dialTimeout
			}}}
			if entry == "inference" {
				gateway.httpUpstream = upstream
				_, _, err = forwardLocalBPSRequest(ctx, gateway, account, []byte(`{"model":"gpt-5.4","input":"hello","stream":true}`))
				require.Error(t, err)
			} else {
				tests := &AccountTestService{httpUpstream: upstream, openaiGatewayService: gateway, cfg: upstreamModelSyncTestConfig()}
				_, err = tests.FetchUpstreamSupportedModels(ctx, account)
				require.ErrorIs(t, err, context.DeadlineExceeded)
			}
			require.Equal(t, 1, requests, "the consumer cannot replay the failed business request")
			select {
			case <-mihomo.BPSRequestRechecks():
			default:
				t.Fatal("selected proxy failure did not wake the existing health worker")
			}
			bound, ok := openAIRequestProxyFromContext(ctx, account.ID)
			require.True(t, ok)
			require.Same(t, route, bound)
			release()
			_, err = route.bind(httptest.NewRequest(http.MethodGet, "/", nil))
			require.ErrorIs(t, err, errOpenAIRequestProxyUnavailable)
		})
	}
}

func TestOpenAIRequestProxyAccountTestUsesSelectedExit(t *testing.T) {
	observed := make(chan int, 1)
	gateway, account := localBPSRequestProxyFixture(t, 3, func(id int, w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		observed <- id
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, bpsRequestCompletedWire)
	})
	account.Extra["openai_excel_bps"] = false
	account.Extra["openai_proxy_mode"] = "request"
	account.Extra["openai_proxy_ids"] = []int64{2}
	svc := &AccountTestService{accountRepo: &requestProxyAccountTestRepo{account: account}, openaiGatewayService: gateway, httpUpstream: &requestProxyAccountTestUpstream{gateway.httpUpstream}}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/admin/accounts/300/test", nil)
	err := svc.TestAccountConnection(c, account.ID, "gpt-5.4", "", "")
	require.NoError(t, err)
	require.Contains(t, rec.Body.String(), "test_complete")
	require.Equal(t, 2, <-observed)
}

func TestOpenAIRequestProxyImagesUsesSelectedExit(t *testing.T) {
	observed := make(chan int, 1)
	svc, account := localBPSRequestProxyFixture(t, 3, func(id int, w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		observed <- id
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"image_generation_call\",\"result\":\"aW1hZ2U=\"}]}}\n\n")
	})
	account.Extra["openai_excel_bps"] = false
	account.Extra["openai_proxy_mode"] = "request"
	account.Extra["openai_proxy_ids"] = []int64{2}
	body := []byte(`{"model":"gpt-image-1","prompt":"local fixture"}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	parsed, err := svc.ParseOpenAIImagesRequest(c, body)
	require.NoError(t, err)
	result, err := svc.ForwardImages(t.Context(), c, account, body, parsed, "")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 1, result.ImageCount)
	require.Equal(t, 2, <-observed)
}

func TestOpenAIRequestProxyImagesEndpointFallbackKeepsLogicalExit(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			observed := make(chan requestProxyObservation, 2)
			svc, account := localBPSRequestProxyFixture(t, 3, func(id int, w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				observed <- requestProxyObservation{id: id, path: r.URL.Path}
				if r.URL.Path == "/backend-api/codex/images/generations" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					_, _ = io.WriteString(w, `{"error":{"message":"fixture endpoint unavailable"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"image_generation_call\",\"result\":\"aW1hZ2U=\"}],\"usage\":{\"input_tokens\":1,\"output_tokens\":20}}}\n\n")
			})
			account.Extra["openai_excel_bps"] = false
			account.Extra["openai_proxy_mode"] = "request"
			account.Extra["openai_proxy_ids"] = []int64{1, 2, 3}
			body := []byte(`{"model":"gpt-image-2","prompt":"local fallback fixture"}`)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			parsed, err := svc.ParseOpenAIImagesRequest(c, body)
			require.NoError(t, err)
			// Images must finish after a downstream disconnect, including an
			// endpoint fallback, so billing can retain completed output usage.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			result, err := svc.ForwardImages(ctx, c, account, body, parsed, "")
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, 1, result.ImageCount)
			require.Equal(t, 20, result.Usage.OutputTokens)
			direct, fallback := <-observed, <-observed
			require.Equal(t, "/backend-api/codex/images/generations", direct.path)
			require.Equal(t, "/backend-api/codex/responses", fallback.path)
			require.Equal(t, direct.id, fallback.id, "one Images operation must keep its selected exit across direct endpoint fallback")
		})
	}
}

func TestOpenAIRequestProxyForwardSameSessionDistributesSixThroughThree(t *testing.T) {
	arrived := make(chan int, 6)
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	svc, account := localBPSRequestProxyFixture(t, 4, func(id int, w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		arrived <- id
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, bpsRequestCompletedWire)
	})
	account.Extra["openai_excel_bps"] = false
	account.Extra["openai_proxy_mode"] = "request"
	account.Extra["openai_proxy_ids"] = []int64{1, 2, 3}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 6)
	for i := 0; i < 6; i++ {
		go func() {
			code, response, err := forwardLocalBPSRequest(ctx, svc, account, []byte(`{"model":"gpt-5.4","input":"test","stream":true,"prompt_cache_key":"same-session"}`))
			if err == nil && (code != 200 || !bytes.Contains([]byte(response), []byte("response.completed"))) {
				err = fmt.Errorf("incomplete OAuth response: status %d: %s", code, response)
			}
			done <- err
		}()
	}
	hits := map[int]int{}
	for i := 0; i < 6; i++ {
		select {
		case id := <-arrived:
			hits[id]++
		case <-ctx.Done():
			t.Fatal("six OAuth requests did not reach selected local proxies")
		}
	}
	once.Do(func() { close(release) })
	for i := 0; i < 6; i++ {
		require.NoError(t, <-done)
	}
	require.Equal(t, map[int]int{1: 2, 2: 2, 3: 2}, hits)
}

func TestOpenAIRequestProxyForwardCancellationReleasesExitWhileOtherStreamsStayBusy(t *testing.T) {
	arrived := make(chan int, 4)
	svc, account := localBPSRequestProxyFixture(t, 3, func(id int, w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"r\",\"status\":\"in_progress\"}}\n\n")
		w.(http.Flusher).Flush()
		arrived <- id
		<-r.Context().Done()
	})
	account.Extra["openai_excel_bps"] = false
	account.Extra["openai_proxy_mode"] = "request"
	account.Extra["openai_proxy_ids"] = []int64{1, 2, 3}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	type running struct {
		stop  context.CancelFunc
		done  chan error
		proxy int
	}
	start := func() running {
		child, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, _, err := forwardLocalBPSRequest(child, svc, account, []byte(`{"model":"gpt-5.4","input":"hold","stream":true}`))
			done <- err
		}()
		select {
		case id := <-arrived:
			return running{stop, done, id}
		case <-ctx.Done():
			stop()
			t.Fatal("OAuth stream did not start")
			return running{}
		}
	}
	a, b, c := start(), start(), start()
	t.Cleanup(a.stop)
	t.Cleanup(b.stop)
	t.Cleanup(c.stop)
	require.ElementsMatch(t, []int{1, 2, 3}, []int{a.proxy, b.proxy, c.proxy})
	a.stop()
	select {
	case <-a.done:
	case <-ctx.Done():
		t.Fatal("canceled OAuth stream did not release")
	}
	d := start()
	t.Cleanup(d.stop)
	require.Equal(t, a.proxy, d.proxy)
	for _, r := range []running{b, c, d} {
		r.stop()
		select {
		case <-r.done:
		case <-ctx.Done():
			t.Fatal("held OAuth stream did not finish")
		}
	}
}

func TestOpenAIRequestProxyForwardFinishedRequestReleasesExit(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		t.Run(fmt.Sprint("rejected=", rejected), func(t *testing.T) {
			arrived := make(chan int, 4)
			var mu sync.Mutex
			calls := 0
			svc, account := localBPSRequestProxyFixture(t, 3, func(id int, w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				mu.Lock()
				calls++
				order := calls
				mu.Unlock()
				arrived <- id
				if order <= 2 {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"held\",\"status\":\"in_progress\"}}\n\n")
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				if rejected && order == 3 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":{"code":"bad_request","message":"fixture rejected"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, bpsRequestCompletedWire)
			})
			account.Extra["openai_excel_bps"] = false
			account.Extra["openai_proxy_mode"] = "request"
			account.Extra["openai_proxy_ids"] = []int64{1, 2, 3}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			body := []byte(`{"model":"gpt-5.4","input":"test","stream":true}`)
			done := make(chan error, 2)
			for i := 0; i < 2; i++ {
				go func() { _, _, err := forwardLocalBPSRequest(ctx, svc, account, body); done <- err }()
				select {
				case <-arrived:
				case <-ctx.Done():
					t.Fatal("held OAuth request did not start")
				}
			}
			code, _, err := forwardLocalBPSRequest(ctx, svc, account, body)
			if rejected {
				require.Error(t, err)
				require.Equal(t, http.StatusBadRequest, code)
			} else {
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, code)
			}
			finished := <-arrived
			code, _, err = forwardLocalBPSRequest(ctx, svc, account, body)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, code)
			require.Equal(t, finished, <-arrived, "finished request must release its least-in-flight slot while other exits remain busy")
			cancel()
			for i := 0; i < 2; i++ {
				select {
				case <-done:
				case <-time.After(time.Second):
					t.Fatal("held OAuth request did not finish")
				}
			}
		})
	}
}

func TestOpenAIRequestProxyCompatibilityUsesSelectedExit(t *testing.T) {
	for _, entry := range []string{"native", "passthrough", "chat", "messages", "v1/alpha/search"} {
		t.Run(entry, func(t *testing.T) {
			observed := make(chan int, 1)
			svc, account := localBPSRequestProxyFixture(t, 3, func(id int, w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				observed <- id
				if r.URL.Path == "/backend-api/codex/alpha/search" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"output":"search result"}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, bpsRequestCompletedWire)
			})
			account.Extra["openai_excel_bps"] = false
			account.Extra["openai_passthrough"] = entry == "passthrough"
			account.Extra["openai_proxy_mode"] = "request"
			account.Extra["openai_proxy_ids"] = []int64{2}
			body := []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":"test"}],"input":"test","max_tokens":32,"stream":true}`)
			if entry == "v1/alpha/search" {
				body = []byte(`{"model":"gpt-5.4","commands":{"search_query":[{"q":"test"}]}}`)
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/"+entry, bytes.NewReader(body))
			var err error
			switch entry {
			case "chat":
				_, err = svc.ForwardAsChatCompletions(t.Context(), c, account, body, "", "")
			case "messages":
				_, err = svc.ForwardAsAnthropic(t.Context(), c, account, body, "", "")
			case "v1/alpha/search":
				_, err = svc.ForwardAlphaSearch(t.Context(), c, account, body)
				require.JSONEq(t, `{"output":"search result"}`, rec.Body.String())
			default:
				_, err = svc.Forward(t.Context(), c, account, body)
			}
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, 2, <-observed)
		})
	}
}
