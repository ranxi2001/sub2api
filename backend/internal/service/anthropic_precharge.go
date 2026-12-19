package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	AnthropicPrechargeRejectedReason  GatewayFailureReason = "anthropic_precharge_rejected"
	AnthropicSensitiveForbiddenReason GatewayFailureReason = "anthropic_sensitive_forbidden"
)

// Only an explicit pre-execution refusal justifies another POST. A general
// balance keyword, a permission error or an echoed prompt is not sufficient.
var anthropicPrechargeMessage = regexp.MustCompile(`^预扣费额度失败[,，]\s*用户剩余额度[:：]\s*[$＄]?-?[0-9]+(\.[0-9]+)?[,，]\s*需要预扣费额度[:：]\s*[$＄]?[0-9]+(\.[0-9]+)?(\s*\(request id: [A-Za-z0-9_-]+\))*$`)

func isAnthropicPrechargeRejection(body []byte) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() || hasDuplicateJSONObjectKeys(root) {
		return false
	}
	envelope := root.Map()
	if typ, ok := envelope["type"]; ok && typ.Str == "error" {
		delete(envelope, "type")
	}
	rejection := envelope["error"]
	if len(envelope) != 1 || !rejection.IsObject() || hasDuplicateJSONObjectKeys(rejection) {
		return false
	}
	fields := rejection.Map()
	for key, value := range fields {
		switch key {
		case "type", "message":
		case "code", "param":
			if value.Type != gjson.Null && (value.Type != gjson.String || value.Str != "") {
				return false
			}
		default:
			return false
		}
	}
	return fields["type"].Str == "new_api_error" && anthropicPrechargeMessage.MatchString(fields["message"].Str)
}

// Some relays gzip errors even with Accept-Encoding: identity. Decode only
// the inspection copy and require a complete stream, including its checksum.
func anthropicForbiddenPayload(resp *http.Response, raw []byte, complete bool) ([]byte, bool) {
	complete = complete && (resp.ContentLength <= 0 || int64(len(raw)) == resp.ContentLength)
	switch strings.ToLower(strings.TrimSpace(strings.Join(resp.Header.Values("Content-Encoding"), ","))) {
	case "", "identity":
		return raw, complete
	case "gzip":
		reader, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, false
		}
		defer func() { _ = reader.Close() }()
		body, err := io.ReadAll(io.LimitReader(reader, anthropicForbiddenBodyLimit+1))
		return body, complete && err == nil && len(body) <= anthropicForbiddenBodyLimit
	}
	return nil, false
}

func (s *GatewayService) interceptAnthropicPassthroughForbidden(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, requestBody []byte) error {
	if account.Platform != PlatformAnthropic || account.Type != AccountTypeAPIKey || c == nil || c.Writer.Written() {
		return nil
	}
	raw, complete := peekAnthropicForbiddenBody(resp)
	if complete && IsAnthropicRefusalSessionBlocked(resp.StatusCode, raw) {
		if enabled, _ := s.refusalSessionBlockRuntime(ctx); enabled {
			s.rejectAnthropicRefusalSession(ctx, c, account, resp, requestBody)
			return ErrAnthropicRefusalSessionBlocked
		}
	}

	body, complete := anthropicForbiddenPayload(resp, raw, complete)
	reason, action := AnthropicPrechargeRejectedReason, NextAccountRetry
	kind, message := "failover", "Upstream rejected precharge before execution"
	if !complete || !isAnthropicPrechargeRejection(body) {
		// A sensitive error is not proof that no execution took place. Keep
		// the normal non-2xx reservation policy and never send a second POST.
		// Inspect raw text too: decoding duplicate JSON keys into a map can
		// discard an earlier message that would still be relayed on the wire.
		if _, rawLeak := clientFacingUpstreamErrorMessage(string(body)); !rawLeak {
			if _, decodedLeak := redactClientVisibleErrorBody(body); !decodedLeak {
				return nil
			}
		}
		reason, action = AnthropicSensitiveForbiddenReason, NextAccountStop
		kind, message = "http_error", "Sensitive upstream rejection redacted"
		InflightReservationFromContext(ctx).HoldUntilExpiry()
	}

	// Nothing was relayed. Let the handler apply its switch budget or stop
	// with a safe error. Do not leak the mode into a compatibility attempt.
	c.Set("anthropic_payload_passthrough", false)
	c.Set("anthropic_passthrough", false)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Kind:               kind,
		Passthrough:        true,
		UpstreamStatusCode: resp.StatusCode,
		UpstreamRequestID:  resp.Header.Get("x-request-id"),
		Scope:              string(GatewayFailureScopeAccount),
		Reason:             string(reason),
		Message:            message,
	})
	scheduleOllamaCloudUsageActivity(s.deferredService, account)
	// Keep the upstream wallet and request IDs out of client error rules.
	return &UpstreamFailoverError{
		StatusCode:        resp.StatusCode,
		Reason:            reason,
		Scope:             GatewayFailureScopeAccount,
		NextAccountAction: action,
	}
}
