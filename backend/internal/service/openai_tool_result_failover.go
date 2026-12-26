package service

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	OpenAIToolResultDeliveryUnknown GatewayFailureReason = "tool_result_delivery_unknown"
	OpenAIToolResultRouteBound      GatewayFailureReason = "tool_result_route_bound"
	OpenAIToolResultPoolRejected    GatewayFailureReason = "tool_result_pool_rejected"
)

// A generic relay 502 can follow execution. Never infer that the POST was
// rejected before dispatch from the status, a missing first token, or text
// alone. Only the complete, unambiguous pool refusal can allow a new attempt.
func openAIToolResultPoolRefusal(body []byte) bool {
	if len(body) == 0 || len(body) > 32*1024 || !openAIEncryptedJSONUnambiguous(body) {
		return false
	}
	root := gjson.ParseBytes(body).Map()
	detail := root["error"].Map()
	if detail["code"].Str != "no_available_accounts" || detail["type"].Str != "upstream_error" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(detail["message"].Str)) {
	case "no available accounts", "no available accounts for this request", "no available accounts for this request. please retry later.":
	default:
		return false
	}
	// Reject siblings such as usage/output, nested provider state, or echoed input.
	for _, obj := range []map[string]gjson.Result{root, detail} {
		if id, ok := obj["request_id"]; ok {
			if id.Type != gjson.String {
				return false
			}
			delete(obj, "request_id")
		}
	}
	return len(root) == 1 && len(detail) == 3
}

// An account-bound item_reference is not the original tool call. Require the
// full call/result pairs in the frozen source and reject provider-owned state.
func openAIToolResultHistoryPortable(body []byte) bool {
	if openAI409HasProviderState(body) || !openAIWSReplaySourceSelfContained(body) {
		return false
	}
	items := gjson.GetBytes(body, "input").Array()
	counts, invalid := inspectOpenAIWSCompletedToolInput(items)
	if invalid != "" || counts.pairs == 0 {
		return false
	}
	calls := make(map[string]bool, counts.pairs)
	for _, item := range items {
		switch item.Get("type").Str {
		case "message", "agent_message", "reasoning", "compaction":
		case "":
			if item.Get("role").Str == "" {
				return false
			}
		case "function_call", "custom_tool_call", "tool_search_call":
			id := item.Get("call_id").Str
			if strings.TrimSpace(id) == "" {
				return false
			}
			calls[id] = true
		case "function_call_output", "custom_tool_call_output", "tool_search_output":
			if !calls[item.Get("call_id").Str] {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func openAIToolResultHTTPDecision(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, body []byte, complete bool, attempts int) GatewayFailureReason {
	r := openAIAgentRecoveryFromContext(ctx)
	if r == nil || !r.toolResult || (r.previousResponseID == "" && !OpenAIAgentToolResultContinuation(ctx)) ||
		account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey ||
		GetOpenAIClientTransport(c) != OpenAIClientTransportHTTP || isControlledExperiment(ctx) {
		return ""
	}
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusBadGateway, http.StatusServiceUnavailable:
	default:
		return ""
	}
	// Native compaction and other protected requests without a usable
	// receipt can report a terminal 502, never authorize another send.
	canRestore := !r.disallowLearning && !r.nativeCompaction && !r.omittedHistory && !r.omitted400History && r.delivery != nil
	if !canRestore && (resp.StatusCode != http.StatusBadGateway || !OpenAIAgentToolResultContinuation(ctx) ||
		isOpenAIRequestScopedCapacityResponse(resp.StatusCode, resp.Header, body) ||
		isOpenAIHTTPUpstreamAccessStateError(resp.StatusCode, "", body)) {
		return ""
	}
	if complete && (resp.ContentLength <= 0 || resp.ContentLength == int64(len(body))) && openAIToolResultPoolRefusal(body) {
		if canRestore && attempts == 1 && r.disableOwnerBinding && r.previousResponseID == "" && ctx.Err() == nil &&
			!c.Writer.Written() && !IsResponseCommitted(c) && openAIToolResultHistoryPortable(r.replaySource) {
			return OpenAIToolResultPoolRejected
		}
		return OpenAIToolResultRouteBound
	}
	if resp.StatusCode == http.StatusBadGateway {
		return OpenAIToolResultDeliveryUnknown
	}
	return ""
}

// Called only for a real HTTP response from the native Responses endpoint.
// Never infer anything about delivery from a transport or SSE failure.
func (s *OpenAIGatewayService) applyOpenAIToolResultHTTPDecision(ctx context.Context, c *gin.Context, account *Account, model string, failure *UpstreamFailoverError, decision GatewayFailureReason) {
	// The pool fast path skipped model backoff to preserve same-account
	// retries. A protected tool result cannot spend that budget. Count the
	// terminal failure once, without making it an account-wide health strike.
	if decision == OpenAIToolResultDeliveryUnknown && failure.StatusCode == http.StatusBadGateway &&
		failure.RetryableOnSameAccount && !failure.RequestScopedTransient && failure.Reason == "" &&
		account.IsPoolMode() && account.IsPoolModeRetryableStatus(failure.StatusCode) {
		failure.Scope = GatewayFailureScopeRequest
		if ctx.Err() == nil && !c.Writer.Written() && !IsResponseCommitted(c) {
			s.recordOpenAIAccountModelTransientFailure(account, model, time.Now())
		}
	}
	failure.Reason = decision
	failure.RetryableOnSameAccount = false
	failure.NextAccountAction = NextAccountStop
	if decision == OpenAIToolResultPoolRejected {
		failure.NextAccountAction = NextAccountRetry
		failure.Scope = GatewayFailureScopeAccount
	}
}
