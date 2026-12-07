package service

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func poolPolicyFixture() *OAuthPoolPolicy {
	return &OAuthPoolPolicy{Scope: "all", CapacityEnabled: true, MetricEnabled: true, CapacityMode: "available", Combination: "any", MinimumSamples: 10, RecoveryAction: "keep", RecoveryAvailable: 1, PauseMinutes: 180, Timezone: "UTC"}
}
func TestOAuthPoolConditionsSeparateUnknownFromHealthy(t *testing.T) {
	p := poolPolicyFixture()
	c := DefaultOpenAIAPIKeyFallbackConfig()
	bad, good := 80., 99.
	for _, tc := range []struct {
		name                            string
		o                               OAuthPoolObservation
		all, strict, trigger, recovered bool
	}{
		{name: "empty", o: OAuthPoolObservation{InventoryOK: true}},
		{name: "failed inventory", o: OAuthPoolObservation{Total: 2}},
		{name: "unavailable OR", o: OAuthPoolObservation{InventoryOK: true, Total: 2}, trigger: true},
		{name: "unavailable AND missing metric", o: OAuthPoolObservation{InventoryOK: true, Total: 2}, all: true},
		{name: "low metric independently", o: OAuthPoolObservation{Metric: &bad, Samples: 10}, trigger: true},
		{name: "insufficient samples", o: OAuthPoolObservation{Metric: &bad, Samples: 9}},
		{name: "both conditions", o: OAuthPoolObservation{InventoryOK: true, Total: 2, Metric: &bad, Samples: 10}, all: true, trigger: true},
		{name: "unknown quota", o: OAuthPoolObservation{InventoryOK: true, Total: 2, Unknown: 1, Exhausted: 1}, strict: true},
		{name: "exhausted quota", o: OAuthPoolObservation{InventoryOK: true, Total: 2, Exhausted: 2}, strict: true, trigger: true},
		{name: "recovery needs current quality", o: OAuthPoolObservation{InventoryOK: true, Total: 2, Available: 2}},
		{name: "healthy", o: OAuthPoolObservation{InventoryOK: true, Total: 2, Available: 2, Metric: &good, Samples: 10}, recovered: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := *p
			if tc.all {
				p.Combination = "all"
			}
			if tc.strict {
				p.CapacityMode = "quota"
			}
			hit, recovery, _ := oauthPoolConditions(p, c, tc.o)
			require.Equal(t, tc.trigger, hit)
			require.Equal(t, tc.recovered, recovery)
		})
	}
}
func TestOAuthPoolLifecycleOwnershipAndObservation(t *testing.T) {
	now := time.Now().UTC()
	cfg := DefaultOAuthAutoConfig()
	cfg.Revision = "one"
	cfg.OpenAIAPIKeyFallback.Enabled = true
	cfg.OpenAIAPIKeyFallback.AccountIDs = []int64{10, 11}
	p := poolPolicyFixture()
	p.MetricEnabled = false
	p.TriggerSeconds = 30
	p.RecoverySeconds = 30
	cfg.OpenAIAPIKeyFallback.PoolPolicy = p
	targets := []*Account{{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, UpdatedAt: now}, {ID: 11, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, UpdatedAt: now}}
	state := &OAuthPoolState{}
	o := OAuthPoolObservation{At: now, InventoryOK: true, Total: 2}
	require.Empty(t, planOAuthPoolCycle(state, cfg, o, targets))
	o.At = now.Add(30 * time.Second)
	actions := planOAuthPoolCycle(state, cfg, o, targets)
	require.Len(t, actions, 1)
	require.Equal(t, int64(10), actions[0].AccountID)
	state.Handled[10] = true
	state.Owned[10] = now // durable executor records successful open
	o.At = now.Add(45 * time.Second)
	require.Empty(t, planOAuthPoolCycle(state, cfg, o, targets), "manual close cannot be reopened during same episode")
	cfg.Revision = "unrelated-save"
	o.At = now.Add(60 * time.Second)
	require.Empty(t, planOAuthPoolCycle(state, cfg, o, targets), "saving unrelated settings must not reset takeover")
	o.Available = 2
	o.At = now.Add(75 * time.Second)
	require.Empty(t, planOAuthPoolCycle(state, cfg, o, targets))
	o.At = now.Add(105 * time.Second)
	require.Empty(t, planOAuthPoolCycle(state, cfg, o, targets), "keep is default")
	require.False(t, state.Active)
	p.RecoveryAction = "pause"
	p.TriggerSeconds = 0
	o.Available = 0
	o.At = now.Add(120 * time.Second)
	planOAuthPoolCycle(state, cfg, o, targets)
	state.Handled[10] = true
	o.Available = 2
	o.At = now.Add(135 * time.Second)
	require.Empty(t, planOAuthPoolCycle(state, cfg, o, targets))
	o.At = now.Add(165 * time.Second)
	actions = planOAuthPoolCycle(state, cfg, o, targets)
	require.Len(t, actions, 1)
	require.Equal(t, "pause", actions[0].Action)
	require.Equal(t, now, actions[0].Expected)
	p.ObserveOnly = true
	o.Available = 0
	o.At = now.Add(180 * time.Second)
	require.Empty(t, planOAuthPoolCycle(state, cfg, o, targets))
	require.False(t, state.Active)
}
func TestOAuthPoolInvalidConfigAndLegacyMerge(t *testing.T) {
	c := DefaultOpenAIAPIKeyFallbackConfig()
	require.Nil(t, c.PoolPolicy)
	p := poolPolicyFixture()
	require.NoError(t, p.Validate())
	c.PoolPolicy = p
	require.NoError(t, json.Unmarshal([]byte(`{"threshold":90}`), &c))
	require.Equal(t, p, c.PoolPolicy)
	require.Error(t, json.Unmarshal([]byte(`{"pool_policy":null}`), &c))
	p.RecoveryAvailable = 0
	require.Error(t, p.Validate())
	p.RecoveryAvailable = 1
	p.Scope = "accounts"
	require.Error(t, p.Validate())
	p.OAuthIDs = []int64{3}
	require.NoError(t, p.Validate())
	require.True(t, p.Includes(&Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeOAuth}))
	require.False(t, p.Includes(&Account{ID: 4, Platform: PlatformOpenAI, Type: AccountTypeOAuth}))
}
