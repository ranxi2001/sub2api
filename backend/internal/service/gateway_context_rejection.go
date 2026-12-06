package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Inspect deterministic context rejections before retry/cooldown policy. Keep
// the original response available when it is not a recognized request error.
func (s *GatewayService) interceptAnthropicContextRejection(c *gin.Context, account *Account, resp *http.Response) bool {
	if account == nil || account.Platform != PlatformAnthropic || resp == nil || resp.Body == nil ||
		(resp.StatusCode != 400 && resp.StatusCode != 422 && resp.StatusCode != 502) {
		return false
	}
	original := resp.Body
	const limit = 64 * 1024
	body, err := io.ReadAll(io.LimitReader(original, limit+1))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), original), original}
	if err != nil || len(body) > limit || !IsUpstreamContextRejection(resp.StatusCode, body) {
		return false
	}
	_ = resp.Body.Close()
	writeAnthropicContextRejection(c, account, resp.StatusCode, body)
	return true
}

// Keep request rejection policy separate from the administrator's display rule.
// Only allowlisted, sanitized error fields survive; echoed input and arbitrary
// provider response fields are never copied into the client or Ops envelope.
func writeAnthropicContextRejection(c *gin.Context, account *Account, upstreamStatus int, body []byte) {
	const diagnostic = "Input exceeds the model context window. Shorten or compact the conversation and try again."
	upstreamError := gjson.GetBytes(body, "response.error")
	if !upstreamError.IsObject() {
		upstreamError = gjson.GetBytes(body, "error")
	}
	if !upstreamError.IsObject() && gjson.GetBytes(body, "type").String() == "error" {
		upstreamError = gjson.ParseBytes(body)
	}
	upstreamMessage := ""
	if value := upstreamError.Get("message"); value.Type == gjson.String {
		upstreamMessage = sanitizeOpenAIPassthroughClientErrorText(account, value.String())
	}
	if upstreamMessage == "" {
		upstreamMessage = diagnostic
	}
	upstreamFields := gin.H{"message": upstreamMessage}
	for _, key := range []string{"type", "code", "param"} {
		if value := openAIPassthroughClientErrorField(account, upstreamError.Get(key)); value != "" {
			upstreamFields[key] = value
		}
	}
	status, _, message, rule, matched := applyErrorPassthroughRuleWithRule(
		c, account.Platform, upstreamStatus, body, http.StatusBadRequest, "invalid_request_error", diagnostic,
	)
	publicMessage := diagnostic
	fields := gin.H{"type": "invalid_request_error", "code": "context_length_exceeded"}
	if matched {
		if rule.PassthroughBody {
			publicMessage = upstreamMessage
			for key, value := range upstreamFields {
				fields[key] = value
			}
		} else {
			publicMessage = sanitizeOpenAIPassthroughClientErrorText(account, message)
		}
	}
	fields["message"] = publicMessage
	// This evidence is produced by the final context interceptor, separately
	// from any earlier attempt's diagnostics. Preserve it even for custom text.
	detail, _ := json.Marshal(gin.H{"error": upstreamFields})
	c.Set(OpsContextRejectionStatusKey, upstreamStatus)
	c.Set(OpsContextRejectionDetailKey, string(detail))
	setOpsUpstreamError(c, upstreamStatus, upstreamMessage, string(detail))
	MarkOpsRequestScopedError(c, "invalid_request_error")
	MarkResponseCommitted(c)
	payload := gin.H{"type": "error", "error": fields}
	if gatewaySSEStarted(c) {
		MarkOpsStreamErrorValue(c, OpsStreamError{
			ErrType: "invalid_request_error", Code: "context_length_exceeded",
			Message: publicMessage, IntendedStatus: status,
			UpstreamStatus: upstreamStatus, RequestScoped: true,
			SkipMonitoring: matched && rule.SkipMonitoring,
		})
		c.SSEvent("error", payload)
		c.Writer.Flush()
	} else {
		c.JSON(status, payload)
	}
}

func writeGatewayContextRejection(c *gin.Context, upstreamStatus int) {
	_ = writeContextRejection(c, upstreamStatus, false, "", nil)
}

const OpsContextRejectionStatusKey = "ops_context_rejection_status"

// OpsContextRejectionDetailKey contains only the sanitized final error envelope.
const OpsContextRejectionDetailKey = "ops_context_rejection_detail"

func writeContextRejection(c *gin.Context, upstreamStatus int, chat bool, platform string, terminal []byte) error {
	const code = "context_length_exceeded"
	const diagnostic = "Input exceeds the model context window. Shorten or compact the conversation and try again."
	status, errType, message := http.StatusBadRequest, "invalid_request_error", diagnostic
	outcome := errGatewayContextRejection
	if terminal != nil {
		if customStatus, customType, customMessage, matched := applyOpenAIStreamFailedErrorPassthroughRule(c, platform, terminal, extractOpenAISSEErrorMessage(terminal)); matched {
			status, errType = customStatus, customType
			if customMessage != "" {
				message = customMessage
			}
			outcome = fmt.Errorf("passthrough: %w", outcome)
		}
	}
	c.Set(OpsContextRejectionStatusKey, upstreamStatus)
	setOpsUpstreamError(c, upstreamStatus, code+": "+diagnostic, "")
	MarkOpsRequestScopedError(c, "invalid_request_error")
	MarkResponseCommitted(c)
	payload := gin.H{"type": "error", "error": gin.H{"type": errType, "code": code, "message": message}}
	if gatewaySSEStarted(c) {
		MarkOpsStreamErrorValue(c, OpsStreamError{ErrType: "invalid_request_error", Code: code,
			Message: message, IntendedStatus: http.StatusBadRequest, UpstreamStatus: upstreamStatus, RequestScoped: true})
		if chat {
			c.SSEvent("", gin.H{"error": payload["error"]})
			_, _ = io.WriteString(c.Writer, "data: [DONE]\n\n")
		} else {
			c.SSEvent("error", payload)
		}
		c.Writer.Flush()
	} else {
		c.JSON(status, payload)
	}
	return outcome
}

var errGatewayContextRejection = errors.New("request context limit exceeded")
