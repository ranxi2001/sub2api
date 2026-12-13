//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestNativeSearchObservationDoesNotChangeBillingCommand(t *testing.T) {
	ctx := context.Background()
	a := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 1, Status: StatusActive, Schedulable: true, Credentials: map[string]any{"access_token": "test", "chatgpt_account_id": "test"}}
	key := &APIKey{ID: 3, Group: &Group{SearchPricePer1k: float64Ptr(10), WebSearchPricePerCall: float64Ptr(1)}}
	for _, tc := range []struct {
		output string
		n      int
	}{{"[]", 0}, {`[{"type":"web_search_call","id":"ws_a","status":"completed"}]`, 1}} {
		body := []byte(`{"model":"gpt-5.4","stream":false,"instructions":"fixture","input":"test","tools":[{"type":"web_search"}]}`)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		resp := `{"id":"resp_fixture","model":"gpt-5.4","status":"completed","output":` + tc.output + `,"usage":{"input_tokens":1000,"output_tokens":500}}`
		svc := &OpenAIGatewayService{billingService: newTestBillingService(), httpUpstream: &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(resp))}}}
		res, err := svc.Forward(ctx, c, a, body)
		require.NoError(t, err)
		require.Len(t, upstreamResponseModelObserverFromContext(c).search.measures(), tc.n)
		require.Zero(t, res.SearchCount)
		require.Zero(t, res.WebSearchCalls)
		cost, err := svc.calculateOpenAIRecordUsageCost(ctx, res, key, []string{"claude-sonnet-4"}, 1, 1, 1, 1, UsageTokens{InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens}, "", boolPtr(false), false, time.Time{})
		require.NoError(t, err)
		require.InDelta(t, 0.0105, cost.ActualCost, 1e-9)
		p := &postUsageBillingParams{Cost: cost, User: &User{ID: 1}, APIKey: key, Account: a}
		wallet := buildUsageBillingCommand("fixture", nil, p)
		require.InDelta(t, cost.ActualCost, wallet.BalanceCost, 1e-9)
		p.IsSubscriptionBill = true
		p.Subscription = &UserSubscription{ID: 4}
		sub := buildUsageBillingCommand("fixture", nil, p)
		require.Zero(t, sub.BalanceCost)
		require.InDelta(t, cost.ActualCost, sub.SubscriptionCost, 1e-9)
	}
}
