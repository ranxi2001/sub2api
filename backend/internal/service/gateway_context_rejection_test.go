package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAnthropicContextRejectionStopsBeforeAccountPolicies(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, status := range []int{400, 422, 502} {
			writer := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(writer)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			if stream {
				c.Header("Content-Type", "text/event-stream")
				c.Writer.WriteHeaderNow()
			}
			message := `{"error":{"code":"context_length_exceeded","message":"prompt is too long"}}`
			resp := &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(message))}
			svc := &GatewayService{}
			require.True(t, svc.interceptAnthropicContextRejection(c, &Account{Platform: PlatformAnthropic}, resp))
			require.True(t, IsOpsRequestScopedError(c))
			if stream {
				require.Equal(t, 200, writer.Code)
				marker, ok := GetOpsStreamError(c)
				require.True(t, ok)
				require.True(t, marker.RequestScoped)
				require.Equal(t, 400, marker.IntendedStatus)
			} else {
				require.Equal(t, 400, writer.Code)
				require.Equal(t, "context_length_exceeded", gjson.Get(writer.Body.String(), "error.code").String())
			}
		}
	}
}

func TestAnthropicContextRejectionPassthroughAndEvidence(t *testing.T) {
	const message = "prompt is too long: 215123 tokens > 200000 maximum"
	const body = `{"type":"error","error":{"type":"invalid_request_error","code":"context_too_large","param":"messages","message":"` + message + `"},"input":"must not be copied"}`
	customCode, customMessage := 422, "Shorten the conversation"
	for _, tc := range []struct {
		name    string
		rule    *model.ErrorPassthroughRule
		status  int
		message string
		code    string
		param   string
		skip    bool
	}{
		{name: "no_rule", status: 400, message: "Input exceeds the model context window. Shorten or compact the conversation and try again.", code: "context_length_exceeded"},
		{name: "passthrough", rule: &model.ErrorPassthroughRule{Enabled: true, Platforms: []string{PlatformAnthropic}, ErrorCodes: []int{400, 422, 502}, MatchMode: model.MatchModeAny, PassthroughCode: true, PassthroughBody: true}, message: message, code: "context_too_large", param: "messages"},
		{name: "custom", rule: &model.ErrorPassthroughRule{Enabled: true, Platforms: []string{PlatformAnthropic}, Keywords: []string{"215123"}, MatchMode: model.MatchModeAny, ResponseCode: &customCode, CustomMessage: &customMessage, SkipMonitoring: true}, status: 422, message: customMessage, code: "context_length_exceeded", skip: true},
		{name: "other_platform", rule: &model.ErrorPassthroughRule{Enabled: true, Platforms: []string{PlatformOpenAI}, ErrorCodes: []int{400, 422, 502}, MatchMode: model.MatchModeAny, PassthroughCode: true, PassthroughBody: true}, status: 400, message: "Input exceeds the model context window. Shorten or compact the conversation and try again.", code: "context_length_exceeded"},
	} {
		for _, upstreamStatus := range []int{400, 422, 502} {
			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d/stream_%t", tc.name, upstreamStatus, stream), func(t *testing.T) {
					writer := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(writer)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
					if stream {
						c.Header("Content-Type", "text/event-stream")
						c.Writer.WriteHeaderNow()
					}
					if tc.rule != nil {
						rules := &ErrorPassthroughService{}
						rules.setLocalCache([]*model.ErrorPassthroughRule{tc.rule})
						BindErrorPassthroughService(c, rules)
					}
					account := &Account{ID: 7, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
					resp := &http.Response{StatusCode: upstreamStatus, Body: io.NopCloser(strings.NewReader(body))}
					// Exercise the real HTTP error entry: no rate-limit service is
					// installed, so falling through to account policies would fail.
					result, err := (&GatewayService{}).handleErrorResponse(context.Background(), resp, c, account)
					require.Nil(t, result)
					require.ErrorIs(t, err, errGatewayContextRejection)
					require.True(t, IsOpsRequestScopedError(c))
					require.True(t, IsResponseCommitted(c))
					wantStatus := tc.status
					if wantStatus == 0 {
						wantStatus = upstreamStatus
					}
					payload := strings.TrimSpace(writer.Body.String())
					if stream {
						require.Equal(t, 200, writer.Code)
						require.Equal(t, 1, strings.Count(payload, "event:error"))
						payload = strings.TrimSpace(strings.SplitN(payload, "data:", 2)[1])
						marker, ok := GetOpsStreamError(c)
						require.True(t, ok)
						require.True(t, marker.RequestScoped)
						require.Equal(t, wantStatus, marker.IntendedStatus)
						require.Equal(t, upstreamStatus, marker.UpstreamStatus)
						require.Equal(t, tc.skip, marker.SkipMonitoring)
					} else {
						require.Equal(t, wantStatus, writer.Code)
					}
					require.True(t, gjson.Valid(payload))
					require.Equal(t, tc.message, gjson.Get(payload, "error.message").String())
					require.Equal(t, tc.code, gjson.Get(payload, "error.code").String())
					require.Equal(t, tc.param, gjson.Get(payload, "error.param").String())
					require.Equal(t, "invalid_request_error", gjson.Get(payload, "error.type").String())
					require.Equal(t, message, c.GetString(OpsUpstreamErrorMessageKey))
					detail := c.GetString(OpsContextRejectionDetailKey)
					require.Equal(t, message, gjson.Get(detail, "error.message").String())
					require.Equal(t, "context_too_large", gjson.Get(detail, "error.code").String())
					require.NotContains(t, payload+detail, "must not be copied")
				})
			}
		}
	}
}

func TestAnthropicContextRejectionSanitizesPassthroughFields(t *testing.T) {
	writer := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(writer)
	rules := &ErrorPassthroughService{}
	rules.setLocalCache([]*model.ErrorPassthroughRule{{Enabled: true, Platforms: []string{PlatformAnthropic}, ErrorCodes: []int{400}, MatchMode: model.MatchModeAny, PassthroughCode: true, PassthroughBody: true}})
	BindErrorPassthroughService(c, rules)
	account := &Account{Platform: PlatformAnthropic, Credentials: map[string]any{"api_key": "synthetic-account-secret", "base_url": "https://fixture.invalid"}}
	body := `{"response":{"error":{"type":"context_too_large","code":{"private":"hidden"},"param":["hidden"],"message":"215123 tokens > 200000 maximum at fixture.invalid; synthetic-account-secret; ?access_token=synthetic-query-secret"}},"input":"private input"}`
	resp := &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(body))}
	require.True(t, (&GatewayService{}).interceptAnthropicContextRejection(c, account, resp))
	output := writer.Body.String() + c.GetString(OpsContextRejectionDetailKey)
	for _, secret := range []string{"fixture.invalid", "synthetic-account-secret", "synthetic-query-secret", "private input", "hidden"} {
		require.NotContains(t, output, secret)
	}
	for _, payload := range []string{writer.Body.String(), c.GetString(OpsContextRejectionDetailKey)} {
		require.Contains(t, gjson.Get(payload, "error.message").String(), "215123 tokens > 200000 maximum")
	}
	require.Equal(t, "context_too_large", gjson.Get(writer.Body.String(), "error.type").String())
	require.Equal(t, "context_length_exceeded", gjson.Get(writer.Body.String(), "error.code").String())
	require.False(t, gjson.Get(writer.Body.String(), "error.param").Exists())
}

func TestAnthropicContextInspectionPreservesOtherResponses(t *testing.T) {
	for _, body := range []string{`{"error":{"message":"temporary outage"}}`, strings.Repeat("x", 70000)} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		resp := &http.Response{StatusCode: 502, Body: io.NopCloser(strings.NewReader(body))}
		require.False(t, (&GatewayService{}).interceptAnthropicContextRejection(c, &Account{Platform: PlatformAnthropic}, resp))
		got, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, body, string(got))
		require.NoError(t, resp.Body.Close())
	}
}
