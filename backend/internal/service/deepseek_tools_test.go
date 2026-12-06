//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Exercise the forwarded HTTP request without opening a network listener.
type deepseekToolsHTTPUpstream struct{ handler http.Handler }

func (u *deepseekToolsHTTPUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	rec := httptest.NewRecorder()
	if req.Body == nil {
		req.Body = http.NoBody
	}
	u.handler.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func (u *deepseekToolsHTTPUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

func newDeepseekToolsTestAccount(baseURL string) *Account {
	return &Account{
		ID:          901,
		Name:        "deepseek-tools",
		Platform:    PlatformDeepseek,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "sk-dstest",
			"base_url": baseURL,
		},
	}
}

func newDeepseekToolsTestContext(method, path string, body []byte) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, path, bytes.NewReader(body))
	return c, rec
}

func forwardDeepseekToolsTest(svc *OpenAIGatewayService, c *gin.Context, account *Account, userID int64, endpoint string, body []byte, contentType string) (*DeepseekToolsForwardResult, error) {
	ctx := context.Background()
	request, err := svc.PrepareDeepseekToolsRequest(ctx, c, userID, endpoint, body, contentType)
	if err != nil {
		return nil, err
	}
	return svc.ForwardDeepseekTools(request.SchedulingContext(ctx, nil), c, account, request)
}

func TestDeepseekStandaloneWireUsage(t *testing.T) {
	const multipartType = "multipart/form-data; boundary=dstest"
	const part = "--dstest\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.png\"\r\n\r\nPNG\r\n--dstest--\r\n"
	for _, tc := range []struct {
		endpoint, requestType, body, responseType, reply string
		units                                            int
	}{
		{"search", "application/json", `{"query":"docs"}`, "application/json", `{"results":[{"title":"doc"}]}`, 1},
		{"fetch", "application/json", `{"url":"https://example.test"}`, "application/json", `{"content":"hello"}`, 1},
		{"ocr", multipartType, part, "application/json", `{"pages":[{"text":"a"},{"text":"b"},{"text":"c"}],"usage":{"pages":99}}`, 3},
		{"asr", multipartType, part, "application/json", `{"text":"hi","duration_ms":3200}`, 4},
		{"tts", "application/json", `{"text":"你好 world"}`, "audio/wav", string(bytes.Repeat([]byte{1, 2, 3, 255}, 512)), 10},
	} {
		t.Run(tc.endpoint, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "Bearer sk-dstest", r.Header.Get("Authorization"))
				require.Equal(t, "POST", r.Method)
				require.Equal(t, "/v1/tools/"+tc.endpoint, r.URL.Path)
				require.Equal(t, tc.requestType, r.Header.Get("Content-Type"))
				b, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.Equal(t, tc.body, string(b))
				w.Header().Set("Content-Type", tc.responseType)
				_, _ = io.WriteString(w, tc.reply)
			})
			c, rec := newDeepseekToolsTestContext("POST", "/v1/tools/"+tc.endpoint, []byte(tc.body))
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: &deepseekToolsHTTPUpstream{handler: handler}}
			result, err := forwardDeepseekToolsTest(svc, c, newDeepseekToolsTestAccount("https://relay.test"), 0, tc.endpoint, []byte(tc.body), tc.requestType)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, tc.responseType, rec.Header().Get("Content-Type"))
			require.Equal(t, tc.reply, rec.Body.String())
			require.Equal(t, DeepseekToolsUsage{Endpoint: tc.endpoint, Units: tc.units}, result.Usage)
		})
	}
}

func TestForwardDeepseekTools_OwnedGetDelete(t *testing.T) {
	var paths []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.RequestURI())
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Empty(t, body)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete {
			if r.Header.Get("anthropic-beta") != "" {
				_, _ = w.Write([]byte(`{"id":"file-abc_1","type":"file_deleted"}`))
			} else {
				_, _ = w.Write([]byte(`{"id":"file-abc_1","object":"file","deleted":true}`))
			}
			return
		}
		_, _ = w.Write([]byte(`{"id":"file-abc_1"}`))
	})
	account := newDeepseekToolsTestAccount("https://relay.test")
	cache := &testDeepseekFileCache{}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: &deepseekToolsHTTPUpstream{handler: handler}, cache: cache}
	const query = "?tag=one&tag=two&q=some%20text"
	for _, format := range []string{"openai", "anthropic"} {
		require.NoError(t, cache.SaveDeepseekFile(context.Background(), 1, DeepseekFile{ID: "file-abc_1", AccountID: account.ID, Origin: "https://relay.test"}))
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			endpoint := "files_get/file-abc_1"
			if method == http.MethodDelete {
				endpoint = "files_delete/file-abc_1"
			}
			c, _ := newDeepseekToolsTestContext(method, "/v1/files/file-abc_1"+query, nil)
			path := "/v1/files/file-abc_1"
			if format == "anthropic" {
				c.Request.Header.Set("anthropic-beta", deepseekFilesBetaHeader)
				path = "/anthropic" + path
			}
			count := len(paths)
			_, err := forwardDeepseekToolsTest(svc, c, account, 2, endpoint, nil, "")
			require.ErrorIs(t, err, errDeepseekFileNotFound)
			wrong := *account
			wrong.ID++
			_, err = forwardDeepseekToolsTest(svc, c, &wrong, 1, endpoint, nil, "")
			require.ErrorIs(t, err, errDeepseekFileNotFound)
			require.Len(t, paths, count)
			result, err := forwardDeepseekToolsTest(svc, c, account, 1, endpoint, nil, "")
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, result.StatusCode)
			require.Zero(t, result.Usage.Units)
			require.Equal(t, method+" "+path, paths[count])
		}
		require.Empty(t, cache.files[1])
	}
}

func TestForwardDeepseekTools_UpstreamClientError(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad audio"}}`))
	})

	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: &deepseekToolsHTTPUpstream{handler: handler}}

	c, _ := newDeepseekToolsTestContext(http.MethodPost, "/v1/tools/asr", []byte(`{}`))
	result, err := forwardDeepseekToolsTest(svc, c, newDeepseekToolsTestAccount("https://relay.test"), 0, "asr", []byte(`{}`), "application/json")
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Equal(t, "bad audio", infraerrors.Message(err))
	require.False(t, c.Writer.Written())
	require.Nil(t, result)
}

type deepseekContentReadCloser struct {
	t      *testing.T
	rec    *httptest.ResponseRecorder
	closed bool
	io.Reader
}

func (r *deepseekContentReadCloser) Read(p []byte) (int, error) {
	r.t.Helper()
	require.True(r.t, r.rec.Flushed, "content must stream without buffering the whole response")
	return r.Reader.Read(p)
}

func (r *deepseekContentReadCloser) Close() error {
	r.closed = true
	return nil
}

func TestDeepseekFileContentBoundStreaming(t *testing.T) {
	for _, anthropic := range []bool{false, true} {
		for _, length := range []int64{-1, 96 << 10} {
			t.Run(strconv.FormatBool(anthropic)+"/length="+strconv.FormatInt(length, 10), func(t *testing.T) {
				account := newDeepseekToolsTestAccount("https://relay.test/prefix/v1?partition=one")
				c, rec := newDeepseekToolsTestContext(http.MethodGet, "/v1/files/owned/content?url=http://127.0.0.1/internal", nil)
				prefix := "https://relay.test/prefix"
				if anthropic {
					c.Request.Header.Set("anthropic-beta", deepseekFilesBetaHeader)
					prefix += "/anthropic"
				}
				data := bytes.Repeat([]byte{0, 255, 'a'}, 32<<10)
				body := &deepseekContentReadCloser{t: t, rec: rec, Reader: bytes.NewReader(data)}
				up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, ContentLength: length, Body: body,
					Header: http.Header{"Content-Type": {"application/pdf"}, "Content-Disposition": {`attachment; filename="fixture.pdf"`}}}}
				cache := &testDeepseekFileCache{}
				svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: cache, httpUpstream: up}
				uploadURL, err := buildDeepseekToolsURL(account, "files_create", "", anthropic, svc.validateUpstreamBaseURL)
				require.NoError(t, err)
				require.NoError(t, cache.SaveDeepseekFile(t.Context(), 1, DeepseekFile{ID: "owned", AccountID: account.ID, Origin: deepseekStorageOrigin(uploadURL)}))
				for _, userID := range []int64{0, 2} {
					_, err := forwardDeepseekToolsTest(svc, c, account, userID, "files_content/owned", nil, "")
					require.ErrorIs(t, err, errDeepseekFileNotFound)
				}
				for _, id := range []string{"missing", "../owned", "owned/content", "owned%2fcontent"} {
					_, err := forwardDeepseekToolsTest(svc, c, account, 1, "files_content/"+id, nil, "")
					require.ErrorIs(t, err, errDeepseekFileNotFound)
				}
				wrong := *account
				wrong.ID++
				_, err = forwardDeepseekToolsTest(svc, c, &wrong, 1, "files_content/owned", nil, "")
				require.ErrorIs(t, err, errDeepseekFileNotFound)
				moved := newDeepseekToolsTestAccount("https://relay.test/other/v1?partition=one")
				_, err = forwardDeepseekToolsTest(svc, c, moved, 1, "files_content/owned", nil, "")
				require.ErrorIs(t, err, errDeepseekFileNotFound)
				moved = newDeepseekToolsTestAccount("https://relay.test/prefix/v1?partition=two")
				_, err = forwardDeepseekToolsTest(svc, c, moved, 1, "files_content/owned", nil, "")
				require.ErrorIs(t, err, errDeepseekFileNotFound)
				require.Nil(t, up.lastReq, "rejected access must never reach upstream")
				result, err := forwardDeepseekToolsTest(svc, c, account, 1, "files_content/owned", nil, "")
				require.NoError(t, err)
				require.Equal(t, http.MethodGet, up.lastReq.Method)
				require.Equal(t, prefix+"/v1/files/owned/content?partition=one", up.lastReq.URL.String())
				require.Equal(t, "Bearer sk-dstest", up.lastReq.Header.Get("Authorization"))
				require.True(t, HTTPUpstreamRedirectsDisabled(up.lastReq.Context()))
				require.Equal(t, data, rec.Body.Bytes())
				require.Equal(t, "application/pdf", rec.Header().Get("Content-Type"))
				require.Equal(t, `attachment; filename="fixture.pdf"`, rec.Header().Get("Content-Disposition"))
				require.True(t, body.closed)
				require.Zero(t, result.Usage.Units)
			})
		}
	}
}

func TestForwardDeepseekTools_RejectsBadInput(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: &deepseekToolsHTTPUpstream{}}

	_, err := forwardDeepseekToolsTest(svc, nil, &Account{Platform: PlatformOpenAI}, 0, "search", nil, "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "not supported")

	_, err = forwardDeepseekToolsTest(svc, nil, &Account{Platform: PlatformDeepseek}, 0, "unknown", nil, "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "Unsupported")

	_, err = forwardDeepseekToolsTest(svc, nil, &Account{Platform: PlatformDeepseek}, 0, "files_get/../etc", nil, "")
	require.Error(t, err)
}

func TestProbeDeepseekToolsSupportClearsStaleMarker(t *testing.T) {
	for _, tc := range []struct {
		name, base, body string
		status           int
	}{
		{"legacy official", "https://api.deepseek.com", "", 0},
		{"HTML 200", "https://relay.test", "<html>login</html>", 200},
		{"generic JSON", "https://relay.test", `{"ok":true}`, 200},
		{"error with results", "https://relay.test", `{"results":[],"error":{}}`, 200},
		{"truncated JSON", "https://relay.test", `{"results":[]`, 200},
		{"inconclusive HTTP", "https://relay.test", "", 429},
		{"invalid URL", "ftp://invalid", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := newDeepseekToolsTestAccount(tc.base)
			account.Extra = map[string]any{deepseekToolsSupportedExtraKey: true}
			s, repo, up := newDeepseekToolsProbeTestService(*account, &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))})
			s.ProbeDeepseekToolsSupport(context.Background(), account.ID)
			require.Len(t, repo.updateExtraCalls, 1)
			require.Equal(t, map[string]any{deepseekToolsSupportedExtraKey: nil}, <-repo.updateExtraCalls)
			if tc.status == 0 {
				require.Nil(t, up.lastReq)
			}
		})
	}
}

func TestDeepseekToolsUpstreamPassthroughRule(t *testing.T) {
	for _, tc := range []struct {
		endpoint              string
		status, accountErrors int
	}{
		{"search", 401, 1}, {"fetch", 403, 0},
	} {
		t.Run(tc.endpoint, func(t *testing.T) {
			c, _ := newDeepseekToolsTestContext(http.MethodPost, "/v1/tools/"+tc.endpoint, nil)
			rules := &ErrorPassthroughService{}
			rule := newNonFailoverPassthroughRule(tc.status, "rejected", 422, "Configured rejection")
			rule.Platforms = []string{PlatformDeepseek}
			rule.SkipMonitoring = true
			rules.setLocalCache([]*model.ErrorPassthroughRule{rule})
			BindErrorPassthroughService(c, rules)
			repo := &compatStreamSideEffectsRepo{}
			s := &OpenAIGatewayService{rateLimitService: NewRateLimitService(repo, nil, &config.Config{}, nil, nil)}
			resp := &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"rejected"}}`))}
			err := s.deepseekToolsUpstreamError(context.Background(), c, newDeepseekToolsTestAccount("https://relay.test"), resp, tc.endpoint)
			require.Equal(t, 422, infraerrors.Code(err))
			require.Equal(t, "Configured rejection", infraerrors.Message(err))
			require.True(t, c.GetBool(OpsSkipPassthroughKey))
			require.False(t, c.Writer.Written())
			require.Len(t, repo.errorCalls, tc.accountErrors)
		})
	}
}

func TestDeepseekToolsBillableUnits(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint string
		status         int
		request, reply string
		units          int
	}{
		{"search counts a call", "search", 200, "", `{"results":[{"url":"https://example.test"},{"title":"found"}]}`, 1},
		{"empty results", "search", 200, "", `{"results":[]}`, 0},
		{"empty and unusable search objects", "search", 200, "", `{"results":[{},{"title":" "},{"url":false},{"text":[]},{"random":"no"}]}`, 0},
		{"malformed result", "search", 200, "", `{"results":[false]}`, 0},
		{"mixed results", "search", 200, "", `{"results":[false,{},null,{"snippet":" match "}]}`, 1},
		{"missing results", "search", 200, "", `{}`, 0},
		{"non-array results", "search", 200, "", `{"results":{"0":{},"#":1}}`, 0},
		{"incomplete result", "search", 200, "", `{"results":[{}]`, 0},
		{"accepted search", "search", 202, "", `{"results":[{}]}`, 0},
		{"fetch page", "fetch", 200, "", `{"content":" text "}`, 1},
		{"fetch title only", "fetch", 200, "", `{"title":"Title"}`, 0},
		{"fetch empty page", "fetch", 200, "", `{"content":" \n "}`, 0},
		{"non-text content", "fetch", 200, "", `{"content":{}}`, 0},
		{"partial page", "fetch", 206, "", `{"content":"text"}`, 0},
		{"OCR result", "ocr", 200, "", "\n" + `{"object":"ocr.result","page_count":3}`, 3},
		{"OCR pages fallback", "ocr", 200, "", `{"pages":[{"text":"first"},{"text":"second"}]}`, 2},
		{"OCR malformed page", "ocr", 200, "", `{"pages":[null]}`, 0},
		{"OCR mixed pages", "ocr", 200, "", `{"pages":[null,{},false,{"text":"one"},{"text":"two"}]}`, 2},
		{"OCR empty objects", "ocr", 200, "", `{"pages":[{},{"text":" "},{"text":null}]}`, 0},
		{"OCR completed blank page", "ocr", 200, "", `{"pages":[{"index":0,"text":"","finish_reason":"stop"}]}`, 1},
		{"OCR exact limit", "ocr", 200, "", `{"object":"ocr.result","page_count":1000}`, 1000},
		{"OCR oversized count", "ocr", 200, "", `{"object":"ocr.result","page_count":1001,"pages":[{"text":"one"}]}`, 0},
		{"OCR fractional count", "ocr", 200, "", `{"object":"ocr.result","page_count":1.5}`, 0},
		{"OCR capped fallback", "ocr", 200, "", `{"pages":[` + strings.Repeat(`{"text":"one"},`, 1000) + `{"text":"last"}]}`, 1000},
		{"OCR empty result", "ocr", 200, "", `{"object":"ocr.result","pages":[]}`, 0},
		{"OCR count is authoritative", "ocr", 200, "", `{"object":"ocr.result","page_count":0,"pages":[{}]}`, 0},
		{"OCR error after keepalive", "ocr", 200, "", "\n\n" + `{"error":{"code":"gateway_timeout_error"},"page_count":5,"pages":[{}]}`, 0},
		{"wrong OCR object", "ocr", 200, "", `{"object":"file","page_count":3}`, 0},
		{"unrecognized envelope", "ocr", 200, "", `{"status":"failed","page_count":3}`, 0},
		{"negative OCR pages", "ocr", 200, "", `{"object":"ocr.result","page_count":-1}`, 0},
		{"accepted OCR", "ocr", 202, "", `{"object":"ocr.result","page_count":3}`, 0},
		{"fraction of a second", "asr", 200, "", `{"duration_ms":1}`, 1},
		{"whole seconds", "asr", 200, "", `{"duration_ms":3000}`, 3},
		{"rounded seconds", "asr", 200, "", `{"duration_ms":3200}`, 4},
		{"zero duration", "asr", 200, "", `{"duration_ms":0}`, 0},
		{"missing duration", "asr", 200, "", `{}`, 0},
		{"redirect with duration", "asr", 307, "", `{"duration_ms":1000}`, 0},
		{"TTS sample", "tts", 200, `{"text":"你好，世界。Hello DeepSeek"}`, "", 24},
		{"TTS preserves whitespace", "tts", 200, `{"text":" \t你\n "}`, "", 6},
		{"TTS whitespace only", "tts", 200, `{"text":"  "}`, "", 2},
		{"TTS empty", "tts", 200, `{"text":""}`, "", 0},
		{"TTS redirect", "tts", 302, `{"text":"hi"}`, "", 0},
		{"TTS no content", "tts", 204, `{"text":"hi"}`, "", 0},
		{"TTS upstream error", "tts", 503, `{"text":"hi"}`, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			usage := extractDeepseekToolsUsage(tc.endpoint, []byte(tc.request), []byte(tc.reply), tc.status)
			require.Equal(t, tc.units, usage.Units)
			if tc.units > 0 {
				require.Equal(t, tc.endpoint, usage.Endpoint)
			}
		})
	}
}

func TestCountTTSBillableChars(t *testing.T) {
	for text, want := range map[string]int{
		"": 0, "A9 ": 3, "你好": 4, "𠀀": 2, "こんにちは": 5, "한글": 2,
		"。！，": 3, "Ａ１": 2, "🙂": 1, "你好，世界。Hello DeepSeek": 24,
	} {
		require.Equal(t, want, countTTSBillableChars(text), "%q", text)
	}
}

func TestDeepseekToolsPricing(t *testing.T) {
	key := &APIKey{User: &User{ID: 1}, GroupID: groupIDPtr(), Group: &Group{
		ID: *groupIDPtr(), Platform: PlatformDeepseek, RateMultiplier: 2, SearchPricePer1k: testPtrFloat64(999),
	}}
	billing := newTestBillingServiceForResolver()
	for _, tc := range []struct {
		endpoint       string
		units          int
		list, override float64
	}{
		{"search", 1, 0.75 / 1000, 0.03},
		{"fetch", 1, 0.75 / 1000, 0.04},
		{"ocr", 3, 0.225 / 1000, 0.05},
		{"asr", 4, 0.116 / 3600, 0.06},
		{"tts", 24, 0.45 / 10000, 0.07},
	} {
		u := DeepseekToolsUsage{Endpoint: tc.endpoint, Units: tc.units}
		for _, pricing := range []struct {
			name    string
			channel *float64
			units   int
			want    float64
		}{
			{"USD list", nil, u.Units, float64(u.Units) * tc.list},
			{"channel", &tc.override, u.Units, float64(u.Units) * tc.override},
			{"free channel", testPtrFloat64(0), u.Units, 0},
			{"zero units at list", nil, 0, 0},
			{"zero units with channel", &tc.override, 0, 0},
		} {
			t.Run(tc.endpoint+"/"+pricing.name, func(t *testing.T) {
				usage := DeepseekToolsUsage{Endpoint: tc.endpoint, Units: pricing.units}
				svc := &OpenAIGatewayService{billingService: billing}
				if pricing.channel != nil {
					svc.resolver = newResolverWithChannelForPlatform(t, PlatformDeepseek, []ChannelModelPricing{{
						Platform: PlatformDeepseek, Models: []string{usage.Model()},
						BillingMode: BillingModePerRequest, PerRequestPrice: pricing.channel,
					}})
				}
				result := &OpenAIForwardResult{Model: usage.Model()}
				cost, err := svc.calculateOpenAIRecordUsageCost(context.WithValue(t.Context(), deepseekSettlementKey{}, &usage), result, key, []string{result.Model},
					2, 2, 2, 2, UsageTokens{}, "", nil, false, time.Time{})
				require.NoError(t, err)
				require.Equal(t, string(BillingModePerRequest), cost.BillingMode)
				require.InDelta(t, pricing.want, cost.TotalCost, 1e-12)
				require.InDelta(t, 2*pricing.want, cost.ActualCost, 1e-12)
				amount, priced := svc.EstimateInflightReservation(t.Context(), key, InflightEstimateRequest{DeepseekTool: &usage})
				require.True(t, priced)
				require.InDelta(t, cost.ActualCost, amount, 1e-12)
			})
		}
	}
}

func TestGrokZeroTokenSearchUsesModelPricing(t *testing.T) {
	key := &APIKey{GroupID: groupIDPtr(), Group: &Group{ID: *groupIDPtr(), Platform: PlatformGrok}}
	result := &OpenAIForwardResult{Model: "grok-custom-search", SearchCount: 2}
	svc := &OpenAIGatewayService{billingService: newTestBillingServiceForResolver()}
	charge := func() (*CostBreakdown, error) {
		return svc.calculateOpenAIRecordUsageCost(t.Context(), result, key, []string{result.Model},
			1, 1, 1, 1, UsageTokens{}, "", nil, false, time.Time{})
	}
	svc.resolver = newResolverWithChannelForPlatform(t, PlatformGrok, []ChannelModelPricing{{
		Platform: PlatformGrok, Models: []string{result.Model}, BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(0.25),
	}})
	cost, err := charge()
	require.NoError(t, err)
	require.InDelta(t, 0.25+2*5.0/1000, cost.ActualCost, 1e-12)
	result.Model = "unknown-unpriced-model"
	_, err = charge()
	require.ErrorIs(t, err, ErrModelPricingUnavailable)
}

func TestDeepseekToolsCompositeChannelPricing(t *testing.T) {
	usage := DeepseekToolsUsage{Endpoint: "tts", Units: 24}
	model := usage.Model()
	resolver := newResolverWithChannelForPlatform(t, PlatformComposite, []ChannelModelPricing{
		{Platform: PlatformOpenAI, Models: []string{model}, BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(1)},
		{Platform: PlatformDeepseek, Models: []string{model}, BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(0.002)},
	})
	key := &APIKey{User: &User{ID: 1}, GroupID: groupIDPtr(), Group: &Group{ID: *groupIDPtr(), Platform: PlatformComposite, RateMultiplier: 1}}
	gateway := &OpenAIGatewayService{billingService: resolver.billingService, resolver: resolver}
	result := &OpenAIForwardResult{Model: model}
	cost, err := gateway.calculateOpenAIRecordUsageCost(context.WithValue(t.Context(), deepseekSettlementKey{}, &usage), result, key, []string{model}, 1, 1, 1, 1,
		UsageTokens{}, "", nil, false, time.Time{})
	require.NoError(t, err)
	require.InDelta(t, 0.048, cost.ActualCost, 1e-12)
	estimate, priced := gateway.EstimateInflightReservation(t.Context(), key, InflightEstimateRequest{DeepseekTool: &usage})
	require.True(t, priced)
	require.InDelta(t, cost.ActualCost, estimate, 1e-12)
}

func TestDeepseekToolsCompositeGroupPricingIsolation(t *testing.T) {
	for _, endpoint := range []string{"search", "fetch", "ocr", "asr", "tts"} {
		usage := DeepseekToolsUsage{Endpoint: endpoint, Units: 3}
		model := usage.Model()
		rule := func(platform, pattern string, price float64) ChannelModelPricing {
			return ChannelModelPricing{Platform: platform, Models: []string{pattern}, BillingMode: BillingModePerRequest, PerRequestPrice: &price}
		}
		for _, tc := range []struct {
			name string
			rows []ChannelModelPricing
			want float64
		}{
			{"foreign exact falls back to channel", []ChannelModelPricing{rule(PlatformOpenAI, model, 9)}, 0.03},
			{"foreign wildcard cannot mask DeepSeek", []ChannelModelPricing{rule(PlatformOpenAI, "deepseek-tools-*", 9), rule(PlatformDeepseek, model, 0.07)}, 0.07},
			{"same name on different platforms", []ChannelModelPricing{rule(PlatformOpenAI, model, 9), rule(PlatformDeepseek, model, 0.07)}, 0.07},
			{"concrete wildcard before legacy exact", []ChannelModelPricing{rule(PlatformComposite, model, 9), rule(PlatformDeepseek, "deepseek-tools-*", 0.07)}, 0.07},
			{"legacy composite fallback", []ChannelModelPricing{rule(PlatformOpenAI, model, 9), rule(PlatformComposite, model, 0.05)}, 0.05},
			{"legacy unscoped fallback", []ChannelModelPricing{rule("", "deepseek-tools-*", 0.05)}, 0.05},
			{"explicit zero", []ChannelModelPricing{rule(PlatformOpenAI, model, 9), rule(PlatformDeepseek, model, 0)}, 0},
		} {
			for _, reverse := range []bool{false, true} {
				t.Run(endpoint+"/"+tc.name+"/reverse="+strconv.FormatBool(reverse), func(t *testing.T) {
					rows := append([]ChannelModelPricing(nil), tc.rows...)
					if reverse {
						slices.Reverse(rows)
					}
					resolver := newResolverWithChannelForPlatform(t, PlatformComposite, []ChannelModelPricing{rule(PlatformDeepseek, model, 0.03)})
					key := &APIKey{User: &User{ID: 1}, GroupID: groupIDPtr(), Group: &Group{
						ID: *groupIDPtr(), Platform: PlatformComposite, RateMultiplier: 2, ModelPricing: rows,
					}}
					gateway := &OpenAIGatewayService{billingService: resolver.billingService, resolver: resolver}
					result := &OpenAIForwardResult{Model: model}
					cost, err := gateway.calculateOpenAIRecordUsageCost(context.WithValue(t.Context(), deepseekSettlementKey{}, &usage), result, key, []string{model},
						2, 2, 2, 2, UsageTokens{}, "", nil, false, time.Time{})
					require.NoError(t, err)
					require.InDelta(t, 6*tc.want, cost.ActualCost, 1e-12)
					estimate, priced := gateway.EstimateInflightReservation(t.Context(), key, InflightEstimateRequest{DeepseekTool: &usage})
					require.True(t, priced)
					require.InDelta(t, cost.ActualCost, estimate, 1e-12)
				})
			}
		}
	}
}

func newDeepseekToolsAnthropicFilesAccount(baseURL string) *Account {
	return &Account{
		ID:          902,
		Name:        "deepseek-anthropic-files",
		Platform:    PlatformDeepseek,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":      "sk-dstest",
			"api_protocol": "adaptive",
			"base_url":     "https://api.deepseek.com",
			"api_base_urls": map[string]any{
				"anthropic": baseURL,
			},
		},
	}
}

func TestIssue1081DeepseekToolsFirstWrite(t *testing.T) {
	ctx, key := issue1081OpenAIContext(t, []int64{7, 8}, true)
	account := newDeepseekToolsTestAccount("https://upstream.invalid")
	recorder := &httpUpstreamRecorder{}
	svc := &OpenAIGatewayService{cfg: &config.Config{RunMode: config.RunModeSimple}, httpUpstream: recorder}
	for _, endpoint := range []string{"search", "files_create", "files_get", "files_delete"} {
		t.Run(endpoint, func(t *testing.T) {
			c, _ := newDeepseekToolsTestContext(http.MethodPost, "/v1/tools/search", nil)
			c.Request = c.Request.WithContext(ctx)
			c.Set("api_key", key)
			gated := false
			SetUpstreamModerationGate(c, func(context.Context, *Account) error {
				gated = true
				return &UpstreamModerationDeniedError{Message: "blocked"}
			})
			request := &DeepseekToolsRequest{endpoint: endpoint}
			account.GroupIDs = []int64{8}
			result, err := svc.ForwardDeepseekTools(ctx, c, account, request)
			requireGroupMembershipDenied(t, err)
			require.Nil(t, result)
			require.False(t, gated)
			require.Nil(t, recorder.lastReq)
			account.GroupIDs = []int64{7}
			result, err = svc.ForwardDeepseekTools(ctx, c, account, request)
			require.True(t, IsUpstreamModerationDenied(err))
			require.Nil(t, result)
			require.True(t, gated)
			require.Nil(t, recorder.lastReq)
		})
	}
}

func TestDeepseekToolsDrainLifetime(t *testing.T) {
	client, disconnect := context.WithCancel(t.Context())
	upstream, release := deepseekUpstreamContext(client, 20*time.Millisecond)
	defer release()
	disconnect()
	select {
	case <-upstream.Done():
	case <-time.After(time.Second):
		t.Fatal("upstream exceeded disconnect drain budget")
	}
	owner, revoke := WithAPIKeyAdmissionOwner(t.Context())
	upstream, release = deepseekUpstreamContext(owner, time.Hour)
	defer release()
	revoke()
	require.ErrorIs(t, upstream.Err(), context.Canceled)
}

func TestAdminGroupDeepseekToolPrices_CreateUpdateAndBill(t *testing.T) {
	ctx := t.Context()
	repo := &groupRepoStubForAdmin{createID: 100}
	admin := &adminServiceImpl{groupRepo: repo}
	units := []DeepseekToolsUsage{{"search", 1}, {"fetch", 1}, {"ocr", 3}, {"tts", 24}, {"asr", 4}}
	prices := []float64{0.001, 0.002, 0.003, 0.0004, 0.0005}
	var groupPrices, channelPrices []ChannelModelPricing
	for i, usage := range units {
		entry := ChannelModelPricing{Platform: PlatformDeepseek, Models: []string{usage.Model()}, BillingMode: BillingModePerRequest}
		entry.PerRequestPrice = &prices[i]
		groupPrices = append(groupPrices, entry)
		entry.PerRequestPrice = testPtrFloat64(0.5)
		channelPrices = append(channelPrices, entry)
	}
	group, err := admin.CreateGroup(ctx, &CreateGroupInput{
		Name: "DeepSeek tools", Platform: PlatformDeepseek, RateMultiplier: 2.5, ModelPricing: groupPrices,
	})
	require.NoError(t, err)
	require.Equal(t, groupPrices, repo.created.ModelPricing)

	logs := &openAIRecordUsageLogRepoStub{}
	bills := &openAIRecordUsageBillingRepoStub{}
	gateway := newOpenAIRecordUsageServiceForTest(logs, nil, nil, nil)
	gateway.usageBillingRepo = bills
	gateway.resolver = newResolverWithChannelForPlatform(t, PlatformDeepseek, channelPrices)
	user := &User{ID: 7}
	bill := func(group *Group, usage DeepseekToolsUsage, price float64) {
		t.Helper()
		key := &APIKey{ID: 1, User: user, GroupID: &group.ID, Group: group}
		err := gateway.RecordDeepseekToolUsage(ctx, &OpenAIRecordUsageInput{
			Result: &OpenAIForwardResult{Model: usage.Model()},
			APIKey: key, User: user, Account: &Account{ID: 8, Platform: PlatformDeepseek},
			QuotaPlatform: PlatformDeepseek,
		}, usage)
		require.NoError(t, err)
		total := price * float64(usage.Units)
		require.InDelta(t, total, logs.lastLog.TotalCost, 1e-12)
		require.Equal(t, group.RateMultiplier, logs.lastLog.RateMultiplier)
		require.InDelta(t, total*group.RateMultiplier, bills.lastCmd.BalanceCost, 1e-12)
	}
	for i, usage := range units {
		bill(group, usage, prices[i])
	}

	// Clearing search restores its channel price. An explicit zero makes fetch free.
	updatedPrices := append([]ChannelModelPricing(nil), groupPrices[1:]...)
	updatedPrices[0].PerRequestPrice = testPtrFloat64(0)
	updatedPrices[1].PerRequestPrice = testPtrFloat64(0.02)
	repo.getByID = repo.created
	group, err = admin.UpdateGroup(ctx, group.ID, &UpdateGroupInput{ModelPricing: &updatedPrices})
	require.NoError(t, err)
	require.Equal(t, updatedPrices, repo.updated.ModelPricing)
	repo.getByID = repo.updated
	group, err = admin.GetGroup(ctx, group.ID)
	require.NoError(t, err)
	require.Equal(t, updatedPrices, group.ModelPricing)
	for i, price := range []float64{0.5, 0, 0.02, prices[3], prices[4]} {
		bill(group, units[i], price)
	}
}

func TestAdminGroupDeepseekToolPrices_RejectNegative(t *testing.T) {
	for _, endpoint := range []string{"search", "fetch", "ocr", "tts", "asr"} {
		t.Run(endpoint, func(t *testing.T) {
			repo := &groupRepoStubForAdmin{getByID: &Group{ID: 1, Platform: PlatformDeepseek}}
			admin := &adminServiceImpl{groupRepo: repo}
			pricing := []ChannelModelPricing{{
				Models: []string{"deepseek-tools-" + endpoint}, BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(-0.001),
			}}
			_, err := admin.CreateGroup(t.Context(), &CreateGroupInput{Name: "negative", Platform: PlatformDeepseek, RateMultiplier: 1, ModelPricing: pricing})
			require.Equal(t, int32(http.StatusBadRequest), infraerrors.FromError(err).Code)
			require.Nil(t, repo.created)
			_, err = admin.UpdateGroup(t.Context(), 1, &UpdateGroupInput{ModelPricing: &pricing})
			require.Equal(t, int32(http.StatusBadRequest), infraerrors.FromError(err).Code)
			require.Nil(t, repo.updated)
		})
	}
}

func TestDeepseekDuplicateGroupPricing(t *testing.T) {
	source := &Group{ID: 41, Name: "source", Platform: PlatformDeepseek, LongContextPricingEnabled: true, ModelPricing: []ChannelModelPricing{
		{Platform: PlatformDeepseek, Models: []string{"deepseek-*"}, InputPrice: new(1.25)},
		{Platform: PlatformDeepseek, Models: []string{"deepseek-tools-search"}, PerRequestPrice: new(0.0)},
	}}
	repo := newDuplicateGroupRepoStub(source)
	svc := &adminServiceImpl{groupRepo: repo, groupDuplicateRepo: repo}
	copy, err := svc.DuplicateGroup(t.Context(), source.ID, "admin:1", "pricing")
	require.NoError(t, err)
	saved := repo.groups[copy.ID]
	require.True(t, saved.LongContextPricingEnabled)
	require.Equal(t, source.ModelPricing, saved.ModelPricing)
	source.ModelPricing[0].Models[0] = "changed"
	*source.ModelPricing[0].InputPrice = 2
	*source.ModelPricing[1].PerRequestPrice = 5
	require.Equal(t, []string{"deepseek-*"}, saved.ModelPricing[0].Models)
	require.Equal(t, 1.25, *saved.ModelPricing[0].InputPrice)
	require.Zero(t, *saved.ModelPricing[1].PerRequestPrice)
}
