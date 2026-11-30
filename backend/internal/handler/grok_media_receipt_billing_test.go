//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

type grokVideoReceiptUsageRepo struct {
	service.UsageLogRepository
	rows []service.UsageLog
}

func (r *grokVideoReceiptUsageRepo) Create(_ context.Context, row *service.UsageLog) (bool, error) {
	r.rows = append(r.rows, *row)
	return true, nil
}

func grokVideoReceiptContext() (*gin.Context, *httptest.ResponseRecorder) {
	c, w := grokMediaSlotContext(context.Background(), false)
	key, _ := middleware2.GetAPIKeyFromContext(c)
	key.Group.RateMultiplier = 1
	key.Group.VideoRateIndependent = true
	key.Group.VideoRateMultiplier = 1
	key.Group.VideoModelPrices = map[string]map[string]float64{
		"grok-imagine-video-1.5": {"720p": 0.09},
		"grok-imagine-video":     {"720p": 0.01},
		"vendor-video":           {"720p": 0.03},
	}
	return c, w
}

// Exercise real create extraction, saved request, completion merging and
// RecordUsage pricing. Only upstream transport and persistence are fixtures;
// simple mode records calculated costs without debiting a wallet.
func newGrokVideoReceiptHandler(t *testing.T, receipt string) (*OpenAIGatewayHandler, *grokMediaSlotBindings, *grokMediaSlotUpstream, *grokVideoReceiptUsageRepo) {
	t.Helper()
	h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false)
	t.Cleanup(func() { slots.assertReleased(t) })
	account := service.Account{
		ID: 1, Platform: service.PlatformGrok, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Concurrency: 50, GroupIDs: []int64{24},
		Credentials: map[string]any{
			"api_key":       "test-key",
			"model_mapping": map[string]any{"grok-imagine-video-1.5": "vendor-video"},
		},
	}
	repo := grokMediaSlotRepo{openAIImagesFailoverAccountRepo: openAIImagesFailoverAccountRepo{accounts: []service.Account{account}}}
	usage := &grokVideoReceiptUsageRepo{}
	concurrency := service.NewConcurrencyService(slots)
	h.gatewayService = service.NewOpenAIGatewayService(repo, nil, usage, nil, nil, nil, nil, bindings, h.cfg, nil,
		concurrency, service.NewBillingService(h.cfg, nil), nil, nil, upstream, &service.DeferredService{}, nil,
		service.NewGrokTokenProvider(repo, nil), nil, nil, nil, nil, nil)
	upstream.call = func(req *http.Request, accountID int64) (*http.Response, error) {
		require.Equal(t, int64(1), accountID)
		require.Equal(t, "Bearer test-key", req.Header.Get("Authorization"))
		body, contentType := receipt, "application/json"
		if req.Method == http.MethodPost {
			sent, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, "vendor-video", gjson.GetBytes(sent, "model").String())
			require.Equal(t, int64(5), gjson.GetBytes(sent, "duration").Int())
			require.Equal(t, "720p", gjson.GetBytes(sent, "resolution").String())
			body = `{"request_id":"task"}`
		} else if strings.HasSuffix(req.URL.Path, "/content") {
			body, contentType = "video-payload", "video/mp4"
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{contentType}},
			Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	c, w := grokVideoReceiptContext()
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(
		`{"model":"grok-imagine-video-1.5","prompt":"waves","duration":5,"resolution":"720p"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	h.GrokVideoGeneration(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Empty(t, usage.rows)
	pending, err := h.gatewayService.LoadGrokVideoPendingBilling(context.Background(), "task", 10, 20)
	require.NoError(t, err)
	require.NotNil(t, pending)
	require.Equal(t, "grok-imagine-video-1.5", pending.BillingModel)
	require.Equal(t, "vendor-video", pending.UpstreamModel)
	return h, bindings, upstream, usage
}

func grokVideoReceiptLookup(h *OpenAIGatewayHandler, route string) *httptest.ResponseRecorder {
	c, w := grokVideoReceiptContext()
	if route == "content" {
		c.Request.URL.Path += "/content"
		h.GrokVideoContent(c)
	} else {
		h.GrokVideoStatus(c)
	}
	return w
}

func TestGrokVideoCompletionPreservesCreateQuoteThroughUsage(t *testing.T) {
	for _, shape := range []struct{ name, fields string }{
		{"native_done_without_id", `"status":"done","video":{"url":"/v1/videos/task/content","duration":5}`},
		{"native_completed_task_alias", `"task_id":"task","status":"completed","video":{"url":"/v1/videos/task/content","duration":5}`},
		{"compatible_completed", `"id":"task","object":"video","status":"completed","video_url":"https://media.example/clip.mp4","metadata":{"url":"/v1/videos/generations/task/content"}`},
	} {
		for _, model := range []string{"", "vendor-video", "grok-imagine-video"} {
			for _, first := range []string{"status", "content"} {
				t.Run(shape.name+"/model="+model+"/first="+first, func(t *testing.T) {
					modelField := ""
					if model != "" {
						modelField = fmt.Sprintf(`"model":%q,`, model)
					}
					h, bindings, _, usage := newGrokVideoReceiptHandler(t, "{"+modelField+shape.fields+"}")
					routes := []string{first, "content", "status"}
					for _, route := range routes {
						w := grokVideoReceiptLookup(h, route)
						require.Equal(t, http.StatusOK, w.Code, w.Body.String())
						if route == "content" {
							require.Equal(t, "video-payload", w.Body.String())
						}
						require.Len(t, usage.rows, 1, "status and download must settle the same task once")
					}
					row := usage.rows[0]
					require.Equal(t, "grok-video:task", row.RequestID)
					require.Equal(t, "grok-imagine-video-1.5", row.Model)
					require.NotNil(t, row.UpstreamModel)
					require.Equal(t, "vendor-video", *row.UpstreamModel)
					require.Equal(t, 1, row.VideoCount)
					require.NotNil(t, row.VideoDurationSeconds)
					require.Equal(t, 5, *row.VideoDurationSeconds)
					require.NotNil(t, row.VideoResolution)
					require.Equal(t, "720p", *row.VideoResolution)
					require.InDelta(t, 0.45, row.TotalCost, 1e-12)
					require.InDelta(t, 0.45, row.ActualCost, 1e-12)
					require.Equal(t, map[string]bool{"10:20:task": true}, bindings.billed)
				})
			}
		}
	}
}

func TestGrokVideoCompletionRejectsReceiptTaskMismatchBeforeUsage(t *testing.T) {
	for _, status := range []string{"done", "completed"} {
		for _, fields := range []string{
			`"id":"other","video":{"url":"/v1/videos/task/content","duration":5}`,
			`"request_id":"task","task_id":"other","video":{"url":"/v1/videos/task/content","duration":5}`,
			`"id":"task","video":{"id":"other","url":"/v1/videos/task/content","duration":5}`,
			`"id":"task","video":{"url":"/v1/videos/other/content","duration":5}`,
			`"id":"task","video":{"url":"/v1/videos/task/content","duration":5},"metadata":{"url":"/v1/videos/generations/other/content"}`,
			`"id":"other","object":"video","video_url":"https://media.example/clip.mp4","metadata":{"url":"/v1/videos/task/content"}`,
		} {
			for _, route := range []string{"status", "content"} {
				t.Run(status+"/"+fields+"/"+route, func(t *testing.T) {
					h, bindings, upstream, usage := newGrokVideoReceiptHandler(t, fmt.Sprintf(`{"status":%q,%s}`, status, fields))
					w := grokVideoReceiptLookup(h, route)
					require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
					require.Empty(t, usage.rows)
					require.Empty(t, bindings.billed, "reject before claiming billing")
					require.Equal(t, 2, upstream.calls, "one create and one status; never download a mismatched receipt")
				})
			}
		}
	}
}

func TestGrokVideoCompletionRejectsMismatchedResultBeforeClaim(t *testing.T) {
	h, _, bindings, _ := newGrokMediaSlotHandler(t, false, false)
	c, _ := grokVideoReceiptContext()
	key, _ := middleware2.GetAPIKeyFromContext(c)
	result := &service.OpenAIForwardResult{ResponseID: "other", VideoCount: 1, VideoDurationSeconds: 5}
	bill := prepareGrokVideoCompletionBilling(context.Background(), h, zap.NewNop(), key,
		middleware2.AuthSubject{UserID: 10}, "task", result)
	require.Nil(t, bill)
	require.Empty(t, bindings.billed)
}
