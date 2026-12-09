//go:build unit

package service

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type poolWeightSelectionCache struct {
	schedulerTestGatewayCache
	boundIDs []int64
}

func (c *poolWeightSelectionCache) SetSessionAccountID(ctx context.Context, groupID int64, sessionHash string, accountID int64, ttl time.Duration) error {
	c.boundIDs = append(c.boundIDs, accountID)
	return c.schedulerTestGatewayCache.SetSessionAccountID(ctx, groupID, sessionHash, accountID, ttl)
}

func newPoolWeightSelectionService(t *testing.T, concurrency schedulerTestConcurrencyCache) (*OpenAIGatewayService, []Account, *poolWeightSelectionCache) {
	t.Helper()
	// These settings are global in the existing fixture; keep these tests serial
	// and restore the exact prior state rather than leaking settings to other tests.
	previous, _ := openAIAdvancedSchedulerSettingCache.Load().(*cachedOpenAIAdvancedSchedulerSetting)
	t.Cleanup(func() { openAIAdvancedSchedulerSettingCache.Store(previous) })
	openAIAdvancedSchedulerSettingCache.Store(&cachedOpenAIAdvancedSchedulerSetting{expiresAt: math.MaxInt64})
	accounts := []Account{
		{ID: 125501, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 10, GroupIDs: []int64{1255}, Extra: map[string]any{OpenAIPoolWeightExtraKey: 1}},
		{ID: 125502, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 10, GroupIDs: []int64{1255}, Extra: map[string]any{OpenAIPoolWeightExtraKey: 3}},
	}
	// Distinct loads prevent the existing equal-sort-group shuffle from deciding
	// the result, so deleting the weighted production call deterministically fails.
	if concurrency.loadMap == nil {
		concurrency.loadMap = map[int64]*AccountLoadInfo{
			125501: {AccountID: 125501, LoadRate: 0},
			125502: {AccountID: 125502, LoadRate: 20},
		}
	}
	cfg := newSchedulerTestOpenAIWSV2Config()
	cfg.Gateway.Scheduling.LoadBatchEnabled = true
	cache := &poolWeightSelectionCache{}
	svc := &OpenAIGatewayService{
		accountRepo:        stubOpenAIAccountRepo{accounts: accounts},
		cache:              cache,
		cfg:                cfg,
		concurrencyService: NewConcurrencyService(concurrency),
	}
	return svc, accounts, cache
}

func requirePoolWeightSelection(t *testing.T, selection *AccountSelectionResult, err error, want int64) {
	t.Helper()
	require.NoError(t, err)
	require.NotNil(t, selection)
	if selection.ReleaseFunc != nil {
		t.Cleanup(selection.ReleaseFunc)
	}
	require.NotNil(t, selection.Account)
	require.True(t, selection.Acquired)
	require.Nil(t, selection.WaitPlan)
	require.Equal(t, want, selection.Account.ID)
}

func TestOpenAIPoolWeightSelection_ProductionEntryUsesEveryShare(t *testing.T) {
	for slot, want := range []int64{125501, 125502, 125502, 125502} {
		t.Run(string(rune('0'+slot)), func(t *testing.T) {
			attempted := []int64{}
			svc, _, _ := newPoolWeightSelectionService(t, schedulerTestConcurrencyCache{acquiredIDs: &attempted})
			draws := 0
			ctx := context.WithValue(context.Background(), openAIPoolWeightDrawKey{}, func(total int) int {
				draws++
				require.Equal(t, 4, total)
				return slot
			})
			groupID := int64(1255)
			selection, decision, err := svc.SelectAccountWithScheduler(ctx, &groupID, "", "", "gpt-5.1", nil, OpenAIUpstreamTransportAny, false)
			requirePoolWeightSelection(t, selection, err, want)
			require.Equal(t, 1, draws, "the production load-aware entry must consume the weighted draw")
			require.Equal(t, []int64{want}, attempted)
			require.Equal(t, openAIAccountScheduleLayerLoadBalance, decision.Layer)
			require.Equal(t, want, decision.SelectedAccountID)
		})
	}
}

func TestOpenAIPoolWeightSelection_RefusedSlotPreservesFallbackOrderAndBinding(t *testing.T) {
	attempted, released := []int64{}, []int64{}
	svc, accounts, cache := newPoolWeightSelectionService(t, schedulerTestConcurrencyCache{
		acquiredIDs: &attempted, releasedIDs: &released,
		acquireResults: map[int64]bool{125503: false, 125501: false, 125502: true},
		loadMap: map[int64]*AccountLoadInfo{
			125501: {AccountID: 125501, LoadRate: 0},
			125502: {AccountID: 125502, LoadRate: 20},
			125503: {AccountID: 125503, LoadRate: 40},
		},
	})
	accounts[1].Extra[OpenAIPoolWeightExtraKey] = 1
	third := accounts[1]
	third.ID, third.Extra = 125503, map[string]any{OpenAIPoolWeightExtraKey: 3}
	svc.accountRepo = stubOpenAIAccountRepo{accounts: append(accounts, third)}
	draws := 0
	ctx := context.WithValue(context.Background(), openAIPoolWeightDrawKey{}, func(total int) int {
		draws++
		require.Equal(t, 5, total)
		return 4 // Promote the last candidate, then keep the original first/second order.
	})
	groupID := int64(1255)
	selection, err := svc.SelectAccountWithLoadAwareness(ctx, &groupID, "slot-race", "gpt-5.1", nil)
	t.Cleanup(func() {
		if selection != nil && selection.ReleaseFunc != nil {
			selection.ReleaseFunc()
		}
		require.Equal(t, []int64{125502}, released, "the successful slot is released once at test cleanup")
	})
	require.NoError(t, err)
	require.NotNil(t, selection)
	require.NotNil(t, selection.Account)
	require.True(t, selection.Acquired)
	require.Nil(t, selection.WaitPlan)
	require.Equal(t, int64(125502), selection.Account.ID)
	require.Equal(t, 1, draws)
	require.Equal(t, []int64{125503, 125501, 125502}, attempted)
	require.Equal(t, []int64{125502}, cache.boundIDs, "only the acquired candidate may publish sticky ownership")
	require.Equal(t, int64(125502), cache.sessionBindings[svc.openAISessionCacheKey("slot-race")])
	require.Empty(t, released, "refused slots were never owned")
}

func TestOpenAIPoolWeightSelection_ProtectsEligibilityPriorityLoadAndHealth(t *testing.T) {
	for _, branch := range []string{"excluded", "unschedulable", "priority", "load80", "feedback"} {
		t.Run(branch, func(t *testing.T) {
			attempted := []int64{}
			loads := map[int64]*AccountLoadInfo{
				125501: {AccountID: 125501, LoadRate: 0},
				125502: {AccountID: 125502, LoadRate: 20},
			}
			svc, accounts, _ := newPoolWeightSelectionService(t, schedulerTestConcurrencyCache{acquiredIDs: &attempted, loadMap: loads})
			accounts[1].Extra[OpenAIPoolWeightExtraKey] = 10
			var excluded map[int64]struct{}
			ctx := context.Background()
			switch branch {
			case "excluded":
				excluded = map[int64]struct{}{125502: {}}
			case "unschedulable":
				accounts[1].Schedulable = false
			case "priority":
				accounts[1].Priority = 1
			case "load80":
				loads[125502].LoadRate = 80
			case "feedback":
				ctx = WithPrioritySchedulingObservation(ctx, nil, "gpt-5.1", "/v1/responses")
				svc.initOpenAIAccountScheduler()
				key := priorityAttemptKey{accountID: 125502, model: "gpt-5.1", endpoint: "/v1/responses", groupID: 1255, hasGroup: true}
				for range 5 {
					svc.openaiAccountStats.attempts.report(key, false, time.Now())
				}
				groupID := int64(1255)
				require.Positive(t, svc.defaultFeedbackPenalty(ctx, &groupID, "gpt-5.1", 125502))
			}
			ctx = context.WithValue(ctx, openAIPoolWeightDrawKey{}, func(int) int {
				t.Fatal("an ineligible weighted peer must not trigger a draw")
				return 0
			})
			groupID := int64(1255)
			selection, err := svc.SelectAccountWithLoadAwareness(ctx, &groupID, "", "gpt-5.1", excluded)
			requirePoolWeightSelection(t, selection, err, 125501)
			require.Equal(t, []int64{125501}, attempted)
		})
	}
}

func TestOpenAIPoolWeightSelection_ProtectsExistingSchedulingPolicies(t *testing.T) {
	for _, branch := range []string{"sticky", "compact", "distinct_low_rate", "composite", "non_token_cost", "advanced"} {
		t.Run(branch, func(t *testing.T) {
			attempted := []int64{}
			loads := map[int64]*AccountLoadInfo{
				125501: {AccountID: 125501, LoadRate: 0},
				125502: {AccountID: 125502, LoadRate: 20},
			}
			svc, accounts, cache := newPoolWeightSelectionService(t, schedulerTestConcurrencyCache{acquiredIDs: &attempted, loadMap: loads})
			accounts[1].Extra[OpenAIPoolWeightExtraKey] = 10
			ctx := context.WithValue(context.Background(), openAIPoolWeightDrawKey{}, func(int) int {
				t.Fatal("pool shares must not override this scheduling policy")
				return 0
			})
			session := ""
			requireCompact, useTokenCost := false, true
			want := int64(125501)
			switch branch {
			case "sticky":
				// The heavily weighted peer also has better priority, but ownership wins.
				accounts[1].Priority = -1
				session = "existing-owner"
				cache.sessionBindings = map[string]int64{svc.openAISessionCacheKey(session): 125501}
			case "compact":
				// Compact support outranks both load and the unknown peer's larger share.
				accounts[1].Extra[OpenAIPoolWeightExtraKey] = 1
				accounts[0].Extra[OpenAIPoolWeightExtraKey] = 10
				accounts[1].Extra["openai_compact_supported"] = true
				requireCompact, want = true, 125502
			case "distinct_low_rate":
				accounts[0].RateMultiplier, accounts[1].RateMultiplier = floatPtr(0.1), floatPtr(1)
				// Both peers remain healthy and same-priority: removing the rate
				// guard would trigger a draw, while ordinary load favors the expensive peer.
				loads[125501].LoadRate = 40
				openAIAdvancedSchedulerSettingCache.Store(&cachedOpenAIAdvancedSchedulerSetting{lowUpstreamRatePriorityEnabled: true, expiresAt: math.MaxInt64})
			case "composite":
				ctx = WithCompositeCandidatePlatforms(ctx, []string{PlatformOpenAI, PlatformDeepseek})
			case "non_token_cost":
				useTokenCost = false
			case "advanced":
				openAIAdvancedSchedulerSettingCache.Store(&cachedOpenAIAdvancedSchedulerSetting{enabled: true, expiresAt: math.MaxInt64})
				svc.cfg.Gateway.OpenAIWS.LBTopK = 1
				svc.cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
				accounts[1].Priority = 10
			}
			groupID := int64(1255)
			selection, decision, err := svc.SelectAccountWithSchedulerForCapability(ctx, &groupID, "", session, "gpt-5.1", nil, OpenAIUpstreamTransportAny, "", requireCompact, false, useTokenCost)
			requirePoolWeightSelection(t, selection, err, want)
			require.Equal(t, []int64{want}, attempted)
			require.Equal(t, branch == "sticky", decision.StickySessionHit)
			if branch == "sticky" {
				require.Equal(t, openAIAccountScheduleLayerSessionSticky, decision.Layer)
				require.Empty(t, cache.boundIDs, "a sticky hit refreshes TTL without replacing ownership")
			}
		})
	}
}

func TestOpenAIPoolWeightSelection_ProtectsPreviousResponseOwner(t *testing.T) {
	attempted := []int64{}
	svc, accounts, _ := newPoolWeightSelectionService(t, schedulerTestConcurrencyCache{acquiredIDs: &attempted})
	accounts[0].Extra[OpenAIPoolWeightExtraKey] = 10
	for i := range accounts {
		accounts[i].Extra["openai_apikey_responses_websockets_v2_enabled"] = true
	}
	accounts[1].Priority = 10
	ctx := context.WithValue(context.Background(), openAIPoolWeightDrawKey{}, func(int) int {
		t.Fatal("a previous-response owner must be resolved before pool shares")
		return 0
	})
	groupID := int64(1255)
	require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(ctx, groupID, "resp_pool_weight_owner", 125502, time.Hour))
	selection, decision, err := svc.SelectAccountWithSchedulerForCapability(ctx, &groupID, "resp_pool_weight_owner", "", "gpt-5.1", nil, OpenAIUpstreamTransportResponsesWebsocketV2Ingress, OpenAIEndpointCapabilityChatCompletions, false, true, true)
	requirePoolWeightSelection(t, selection, err, 125502)
	require.Equal(t, []int64{125502}, attempted)
	require.Equal(t, openAIAccountScheduleLayerPreviousResponse, decision.Layer)
	require.True(t, decision.StickyPreviousHit)
	require.False(t, decision.StickySessionHit)
}
