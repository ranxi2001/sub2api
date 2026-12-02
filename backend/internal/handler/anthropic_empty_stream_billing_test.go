//go:build unit

package handler

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func emptyBillingStream(content string) string {
	return "event: message_start\ndata: " +
		`{"type":"message_start","message":{"id":"msg_empty_fixture","type":"message","role":"assistant","model":"claude-sonnet-4.5","content":[],"usage":{"input_tokens":1635,"output_tokens":0}}}` + "\n\n" +
		strings.Repeat("event: ping\ndata: {\"type\":\"ping\"}\n\n", 23) + content +
		"event: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7500}}` + "\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
}

func TestAnthropicEmptyStreamDoesNotChargeCustomer(t *testing.T) {
	for _, endpoint := range []string{"messages", "chat/completions", "responses"} {
		for _, penalty := range []bool{false, true} {
			name := endpoint
			if penalty {
				name += "/minimum-charge"
			}
			t.Run(name, func(t *testing.T) {
				repo := &probeHandlerBilling{}
				run := runCompatStreamUsageHandlerWithDelivery(t, endpoint, emptyBillingStream(""), true, repo, "",
					map[string]any{service.AccountProbePenaltyExtraKey: map[string]any{"enabled": penalty, "minimum_charge": 1.0}})
				require.Equal(t, 1, run.upstream.calls, "an already-started request must not be replayed")
				require.Contains(t, run.rec.Body.String(), "without semantic content")
				require.NotContains(t, run.rec.Body.String(), `"usage_kind":"billing_equivalent"`)
				require.NotNil(t, repo.event, "failed metering must remain durable")
				require.True(t, repo.applied)
				require.Zero(t, repo.event.Command.BalanceCost)
				require.Zero(t, repo.event.Usage.ActualCost)
				require.Equal(t, 1635, repo.event.Usage.InputTokens)
				require.Equal(t, 7500, repo.event.Usage.OutputTokens)
				require.Greater(t, repo.event.Usage.TotalCost, 0.0, "supplier accounting retains reported usage")
				require.Nil(t, repo.event.Usage.CustomerCostDetails, "no minimum-charge receipt on failure")
			})
		}
	}
}

func TestAnthropicSemanticContentStillCharges(t *testing.T) {
	for _, tc := range []struct{ name, block string }{
		{"text", `{"type":"text","text":"delivered"}`},
		{"thinking", `{"type":"thinking","thinking":"delivered reasoning"}`},
		{"tool", `{"type":"tool_use","id":"tool_fixture","name":"fixture_tool","input":{}}`},
	} {
		for _, endpoint := range []string{"messages", "chat/completions", "responses"} {
			t.Run(endpoint+"/"+tc.name, func(t *testing.T) {
				content := "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":" + tc.block + "}\n\n" +
					"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"
				repo := &probeHandlerBilling{}
				run := runCompatStreamUsageHandlerWithDelivery(t, endpoint, emptyBillingStream(content), true, repo, "")
				require.NotContains(t, run.rec.Body.String(), "without semantic content")
				require.NotNil(t, repo.event)
				require.Greater(t, repo.event.Command.BalanceCost, 0.0)
			})
		}
	}
}
