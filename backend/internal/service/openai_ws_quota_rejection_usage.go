package service

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

func openAIWSQuotaUsageCounter(value gjson.Result) bool {
	if value.Type != gjson.Number {
		return false
	}
	count, err := strconv.ParseInt(value.Raw, 10, strconv.IntSize)
	return err == nil && count >= 0
}

// This evidence gate is local to quota-rejection settlement. The general
// compatibility parser also accepts objects with no observed token counters.
func openAIWSQuotaUsageCountersValid(value gjson.Result, depth int) bool {
	if depth > 64 {
		return false
	}
	valid := true
	value.ForEach(func(key, child gjson.Result) bool {
		if strings.HasSuffix(key.String(), "_tokens") && child.Type != gjson.Null {
			valid = openAIWSQuotaUsageCounter(child)
		} else if child.IsObject() || child.IsArray() {
			valid = openAIWSQuotaUsageCountersValid(child, depth+1)
		}
		return valid
	})
	return valid
}

func openAIWSQuotaUsageObserved(raw []byte) bool {
	// Match the general extractor's first-object precedence. Never validate
	// a lower-priority object and then settle a different empty/invalid one.
	for _, path := range []string{"usage", "response.usage", "data.usage", "data.response.usage"} {
		value := gjson.GetBytes(raw, path)
		if !value.IsObject() {
			continue
		}
		pair := (openAIWSQuotaUsageCounter(value.Get("input_tokens")) && openAIWSQuotaUsageCounter(value.Get("output_tokens"))) ||
			(openAIWSQuotaUsageCounter(value.Get("prompt_tokens")) && openAIWSQuotaUsageCounter(value.Get("completion_tokens")))
		return pair && openAIWSQuotaUsageCountersValid(value, 0)
	}
	return false
}

// A certified refusal may still carry authoritative billable usage. Preserve
// it as a failed attempt, separate from B and from earlier completed turns.
// Missing/invalid counts stay unknown; an explicit valid zero pair is observed.
func openAIWSQuotaRejectionUsageResult(raw []byte, model, upstreamModel string, headers http.Header, started time.Time) *OpenAIForwardResult {
	if !openAIWSQuotaUsageObserved(raw) {
		return nil
	}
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
