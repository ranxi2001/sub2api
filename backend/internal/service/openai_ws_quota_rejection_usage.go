package service

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

// A certified refusal may still carry authoritative billable usage. Preserve
// it as a failed attempt, separate from B and from earlier completed turns.
// Missing usage stays unknown: it must not create a zero-usage result.
func openAIWSQuotaRejectionUsageResult(raw []byte, model, upstreamModel string, headers http.Header, started time.Time) *OpenAIForwardResult {
	usage, observed := extractOpenAIUsageFromJSONBytes(raw)
	if !observed {
		return nil
	}
	requestID := gjson.GetBytes(raw, "response.id").String()
	if requestID == "" {
		requestID = gjson.GetBytes(raw, "response_id").String()
	}
	if requestID == "" {
		requestID = "ws_quota_" + uuid.NewString()
	}
	var duration time.Duration
	if !started.IsZero() {
		duration = time.Since(started)
	}
	return &OpenAIForwardResult{
		RequestID: requestID, Usage: usage, ObservedUsageOnError: true,
		Model: model, UpstreamModel: openAIWSDifferentModel(model, upstreamModel),
		Stream: true, OpenAIWSMode: true, UpstreamProtocol: "ws",
		UpstreamTerminalEvent: "response.failed", ResponseHeaders: cloneHeader(headers), Duration: duration,
	}
}
