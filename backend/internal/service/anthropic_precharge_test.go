//go:build unit

package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

const prechargeFixture = `{"type":"error","error":{"type":"new_api_error","message":"预扣费额度失败，用户剩余额度：$0.05，需要预扣费额度：$2.50 (request id: fixture)","code":null,"param":""}}`

func TestAnthropicPrechargeRequiresExplicitRejection(t *testing.T) {
	require.True(t, isAnthropicPrechargeRejection([]byte(prechargeFixture)))
	for _, tc := range []struct{ name, before, after string }{
		{"permission", "new_api_error", "permission_error"},
		{"ambiguous_code", "null", `"permission_denied"`},
		{"wallet_only", "预扣费额度失败", "余额不足"},
		{"reflected_text", "预扣费额度失败", "input contains 预扣费额度失败"},
		{"partial", "需要预扣费额度：$2.50", ""},
		{"session", "(request id: fixture)", "session is blocked after a refusal"},
		{"usage", `"error":{`, `"usage":{},"error":{`},
		{"output", `"param":`, `"output":[],"param":`},
		{"duplicate_error", `"error":{`, `"error":{},"error":{`},
		{"duplicate_message", `"param":`, `"mess\u0061ge":"other","param":`},
		{"trailing_json", "}}", "}}{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Replace(prechargeFixture, tc.before, tc.after, 1)
			require.NotEqual(t, prechargeFixture, body)
			require.False(t, isAnthropicPrechargeRejection([]byte(body)))
		})
	}
}

func TestAnthropicPrechargePassthrough(t *testing.T) {
	compress := func(s string) string {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		_, err := io.WriteString(w, s)
		require.NoError(t, err)
		require.NoError(t, w.Close())
		return buf.String()
	}
	zipped := compress(prechargeFixture)
	oversized := prechargeFixture + strings.Repeat(" ", anthropicForbiddenBodyLimit)
	for _, tc := range []struct {
		name           string
		status         int
		body, encoding string
		reason         GatewayFailureReason
	}{
		{"plain", 403, prechargeFixture, "", AnthropicPrechargeRejectedReason},
		{"gzip", 403, zipped, "gzip", AnthropicPrechargeRejectedReason},
		{"corrupt_gzip", 403, zipped[:len(zipped)-1], "gzip", AnthropicSensitiveForbiddenReason},
		{"inflated_over_limit", 403, compress(oversized), "gzip", AnthropicSensitiveForbiddenReason},
		{"over_limit", 403, oversized, "", AnthropicSensitiveForbiddenReason},
		{"length_mismatch", 403, prechargeFixture, "", AnthropicSensitiveForbiddenReason},
		{"read_error", 403, prechargeFixture, "", AnthropicSensitiveForbiddenReason},
		{"has_usage", 403, strings.Replace(prechargeFixture, `"type":"error"`, `"usage":{}`, 1), "", AnthropicSensitiveForbiddenReason},
		{"duplicate_key", 403, strings.Replace(prechargeFixture, `"param":""`, `"message":"other"`, 1), "", AnthropicSensitiveForbiddenReason},
		{"escaped", 403, `{"error":"\u4f59\u989d\u4e0d\u8db3"}`, "", AnthropicSensitiveForbiddenReason},
		{"balance_only", 403, `{"error":"Insufficient account balance"}`, "", AnthropicSensitiveForbiddenReason},
		{"unknown_encoding", 403, "opaque", "br", ""},
		{"unrelated", 403, `{"error":"ordinary forbidden"}`, "", ""},
		{"gzip_unrelated", 403, compress("denied"), "gzip", ""},
		{"over_limit_unrelated", 403, strings.Repeat("a", anthropicForbiddenBodyLimit+100), "", ""},
		{"rate_limit", 429, prechargeFixture, "", ""},
		{"unavailable", 503, prechargeFixture, "", ""},
		{"stream_frame", 200, "event: error\ndata: " + prechargeFixture + "\n\n", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newRefusalTestCtx(1, nil, refusalBody)
			resp := &http.Response{
				StatusCode: tc.status, ContentLength: int64(len(tc.body)),
				Header: http.Header{"X-Request-Id": {"internal-fixture"}, "Content-Encoding": {tc.encoding}},
				Body:   io.NopCloser(strings.NewReader(tc.body)),
			}
			if tc.name == "length_mismatch" {
				resp.ContentLength++
			}
			if tc.name == "read_error" {
				resp.Body = &streamReadCloser{payload: []byte(tc.body), err: io.ErrUnexpectedEOF}
			}
			svc := &GatewayService{cfg: &config.Config{}, httpUpstream: &anthropicHTTPUpstreamRecorder{resp: resp}}
			account := newAnthropicAPIKeyAccountForTest()
			reservation := &InflightReservation{}
			ctx := WithInflightReservation(context.Background(), reservation)
			result, err := svc.forwardAnthropicAPIKeyPassthrough(ctx, c, account, []byte(refusalBody), "claude-opus-5-5", "claude-opus-5-5", tc.status == 200, time.Now())
			var failure *UpstreamFailoverError
			if tc.reason == "" {
				require.NotErrorAs(t, err, &failure)
				require.Equal(t, tc.status, rec.Code)
				require.Equal(t, tc.body, rec.Body.String())
				require.Equal(t, tc.encoding, rec.Header().Get("Content-Encoding"))
				return
			}
			require.ErrorAs(t, err, &failure)
			require.Nil(t, result)
			require.False(t, c.Writer.Written())
			require.Empty(t, rec.Body.Bytes())
			require.False(t, c.GetBool("anthropic_payload_passthrough"))
			require.False(t, c.GetBool("anthropic_passthrough"))
			require.Equal(t, tc.reason, failure.Reason)
			require.Equal(t, http.StatusForbidden, failure.StatusCode)
			require.Equal(t, tc.reason == AnthropicPrechargeRejectedReason, failure.ShouldRetryNextAccount())
			require.Equal(t, tc.reason == AnthropicSensitiveForbiddenReason, reservation.holdUntilExpiry.Load())
			require.False(t, failure.RetryableOnSameAccount)
			require.Empty(t, failure.ResponseBody)
			require.Empty(t, failure.ResponseHeaders)
			events := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
			require.Len(t, events, 1)
			require.Equal(t, account.ID, events[0].AccountID)
			require.Equal(t, "internal-fixture", events[0].UpstreamRequestID)
			require.Equal(t, string(failure.Reason), events[0].Reason)
		})
	}
}

func TestAnthropicPrechargePreservesRefusalBlock(t *testing.T) {
	svc, _ := newRefusalBlockService(true)
	c, rec := newRefusalTestCtx(1, nil, refusalBody)
	err := svc.interceptAnthropicPassthroughForbidden(context.Background(), c, newAnthropicAPIKeyAccountForTest(), refusal403Resp(), []byte(refusalBody))
	require.ErrorIs(t, err, ErrAnthropicRefusalSessionBlocked)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "session_blocked_after_refusal")
}
