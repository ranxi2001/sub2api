//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBufferedAnthropicEmptyStreamPreservesWaiver(t *testing.T) {
	for _, endpoint := range []string{"chat", "responses"} {
		t.Run(endpoint, func(t *testing.T) {
			wire := "event: message_start\ndata: " + `{"type":"message_start","message":{"id":"fixture","role":"assistant","model":"claude-sonnet-4","content":[],"usage":{"input_tokens":1635,"output_tokens":7500}}}` + "\n\n" +
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
			response := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(wire))}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			svc := &GatewayService{}
			var result *ForwardResult
			var err error
			if endpoint == "chat" {
				result, err = svc.handleCCBufferedFromAnthropic(response, c, "claude-sonnet-4", "claude-sonnet-4", nil, time.Now())
			} else {
				result, err = svc.handleResponsesBufferedStreamingResponse(response, c, "claude-sonnet-4", "claude-sonnet-4", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
			}
			require.ErrorIs(t, err, errAnthropicEmptyStream)
			require.NotNil(t, result)
			require.True(t, result.emptyStreamChargeWaived)
			require.Equal(t, 7500, result.Usage.OutputTokens)
		})
	}
}

func TestEmptyStreamWaiverRequiresCompletedSemanticAbsence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state anthropicCompatStream
		waive bool
	}{
		{"empty-complete", anthropicCompatStream{sawMessageStart: true, sawTerminal: true}, true},
		{"missing-start-with-content", anthropicCompatStream{sawTerminal: true, semanticContent: true}, false},
		{"missing-terminal", anthropicCompatStream{sawMessageStart: true}, false},
		{"client-disconnect", anthropicCompatStream{sawMessageStart: true, sawTerminal: true, clientDisconnected: true}, false},
		{"read-error", anthropicCompatStream{sawMessageStart: true, sawTerminal: true, readErr: errors.New("fixture read error")}, false},
		{"upstream-error", anthropicCompatStream{sawMessageStart: true, sawTerminal: true, upstreamErrType: "overloaded_error"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := tc.state.failure()
			require.NotNil(t, failure)
			require.Equal(t, tc.waive, errors.Is(failure.err, errAnthropicEmptyStream))
		})
	}
}

func TestEmptyStreamWaiverPreservesAccountCostAndAllCustomerQuotas(t *testing.T) {
	for _, subscription := range []bool{false, true} {
		name := "wallet"
		if subscription {
			name = "subscription"
		}
		t.Run(name, func(t *testing.T) {
			usageRepo := &openAIRecordUsageLogRepoStub{}
			billingRepo := &openAIRecordUsageBillingRepoStub{result: &UsageBillingApplyResult{Applied: true}}
			svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{})
			gid := int64(9)
			group := &Group{ID: gid, Platform: PlatformAnthropic, RateMultiplier: .95}
			if subscription {
				group.SubscriptionType = SubscriptionTypeSubscription
			}
			result := &ForwardResult{RequestID: "empty-stream-fixture", Model: "claude-sonnet-4", Usage: ClaudeUsage{InputTokens: 1635, OutputTokens: 7500},
				emptyStreamChargeWaived: true, ProbePenaltyEligible: true}
			account := &Account{ID: 701, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: map[string]any{
				AccountProbePenaltyExtraKey: map[string]any{"enabled": true, "minimum_charge": 1.0}, "quota_limit": 100.}}
			err := svc.RecordUsage(context.Background(), &RecordUsageInput{Result: result,
				APIKey: &APIKey{ID: 501, GroupID: &gid, Group: group, Quota: 100, RateLimit5h: 100},
				User:   &User{ID: 601}, Account: account, Subscription: &UserSubscription{ID: 17}, APIKeyService: &openAIRecordUsageAPIKeyQuotaStub{}})
			require.NoError(t, err)
			cmd := billingRepo.lastCmd
			require.NotNil(t, cmd)
			require.Zero(t, cmd.BalanceCost)
			require.Zero(t, cmd.SubscriptionCost)
			require.Zero(t, cmd.APIKeyQuotaCost)
			require.Zero(t, cmd.APIKeyRateLimitCost)
			require.Zero(t, cmd.PlatformQuotaCost)
			require.Zero(t, usageRepo.lastLog.ActualCost)
			require.Greater(t, cmd.AccountQuotaCost, 0.0)
			require.Equal(t, usageRepo.lastLog.TotalCost, cmd.AccountQuotaCost)
			require.Equal(t, 7500, usageRepo.lastLog.OutputTokens)
			require.Nil(t, result.ProbePenalty)
		})
	}
}
