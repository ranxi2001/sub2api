//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoAdmissionRejectsMissingTierAndPricesOneGeneration(t *testing.T) {
	unit := .25
	group := &Group{ID: 7, Platform: PlatformOpenAI, ModelPricing: []ChannelModelPricing{{Models: []string{"fixture"}, BillingMode: BillingModeVideo, Intervals: []PricingInterval{{TierLabel: "720p", PerRequestPrice: &unit}}}}}
	key := &APIKey{Group: group, GroupID: &group.ID}
	s := &OpenAIGatewayService{resolver: NewModelPricingResolver(nil, nil)}
	for _, tc := range []struct {
		mode BillingMode
		want float64
	}{{BillingModeVideo, 3.75}, {BillingModePerRequest, .25}} {
		group.ModelPricing[0].BillingMode = tc.mode
		cost, err := s.videoAdmissionCost(context.Background(), key, "fixture", "720p", 15, .8)
		require.NoError(t, err)
		require.Equal(t, tc.want, cost.TotalCost)
		require.InDelta(t, tc.want*.8, cost.ActualCost, 1e-8)
		_, err = s.videoAdmissionCost(context.Background(), key, "fixture", "4k", 15, 1)
		require.ErrorIs(t, err, ErrModelPricingUnavailable)
	}
}

func TestVideoTerminalRequiresUnambiguousProviderReceipt(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"id":"u","status":"cancelled"}`, ""}, {`{"id":"u","status":"cancelled","billable":false}`, "failed"},
		{`{"id":"u","status":"completed","request_id":"trace"}`, "completed"}, {`{"id":"u","status":"completed","data":{"status":"failed"}}`, ""},
		{`{"id":"u","status":"completed","data":{"task_id":"different"}}`, ""}, {`{"id":"x","status":"failed"}`, ""},
	} {
		require.Equal(t, tc.want, videoTerminal([]byte(tc.body), "u"), tc.body)
	}
	require.False(t, videoRejected(503, []byte(`{"error":"timeout"}`)))
	require.False(t, videoRejected(400, []byte(`{"id":"u","error":"partial"}`)))
	require.True(t, videoRejected(422, []byte(`{"error":{"message":"invalid"}}`)))
}
