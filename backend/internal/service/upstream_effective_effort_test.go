package service

import (
	"context"
	"testing"
)

func TestUpstreamEffectiveEffort(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"}}`, "persistent"},
		{`{"model":"gpt-6.3-astra","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`, "persistent"},
		{`{"model":"gpt-6.3-astra","reasoning":{"effort":"low"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}}]}`, "persistent"},
		{`{"model":"gpt-6.3-astra","reasoning":{"effort":"high"}}`, "high"},
		{`{"model":"gpt-6.3-astra"}`, ""},
	} {
		ctx := WithUpstreamEffectiveEffort(context.Background(), []byte(tc.body))
		if got, _ := ctx.Value(upstreamEffectiveEffortKey{}).(string); got != tc.want {
			t.Fatalf("%s: got %q want %q", tc.body, got, tc.want)
		}
	}
}

func TestUpstreamSchedulingCapabilityBlocked(t *testing.T) {
	group := int64(12)
	account := &Account{Extra: map[string]any{"upstream_capability_hold": map[string]any{"model": "gpt-6.3-astra", "mode": "persistent", "groups": map[string]any{"12": true}}}}
	ctx := WithUpstreamEffectiveEffort(context.Background(), []byte(`{"reasoning":{"effort":"disabled"}}`))
	if !upstreamSchedulingCapabilityBlocked(ctx, account, &group, "gpt-6.3-astra", "/v1/responses") {
		t.Fatal("persistent hold was not applied")
	}
	ctx = WithUpstreamEffectiveEffort(context.Background(), []byte(`{"reasoning":{"effort":"high"}}`))
	if upstreamSchedulingCapabilityBlocked(ctx, account, &group, "gpt-6.3-astra", "/v1/responses") {
		t.Fatal("ordinary mode was blocked")
	}
}
