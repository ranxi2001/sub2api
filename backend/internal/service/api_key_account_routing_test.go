//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyAccountRouting(t *testing.T) {
	base, group := issue1081RoutingContext(t, true, []int64{1})
	accounts := []Account{issue1081RoutingAccount(10, 1, 1), issue1081RoutingAccount(20, 1, 2), issue1081RoutingAccount(30, 1, 3)}
	for _, tc := range []struct {
		name    string
		allowed []int64
		exclude map[int64]struct{}
		want    int64
	}{
		{"default", nil, nil, 10},
		{"cleared", []int64{}, nil, 10},
		{"override sticky", []int64{30}, nil, 30},
		{"retry within selection", []int64{30, 20}, map[int64]struct{}{20: {}}, 30},
		{"exhausted", []int64{20, 30}, map[int64]struct{}{20: {}, 30: {}}, 0},
		{"deleted", []int64{99}, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithAPIKeyGroupConstraint(base, &APIKey{AllowedAccountIDs: tc.allowed})
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			repo := newGroupAwareMockRepo(accounts)
			slots := &mockConcurrencyCache{}
			svc := &GatewayService{accountRepo: repo, groupRepo: &mockGroupRepoForGateway{groups: map[int64]*Group{1: group}}, cfg: cfg, cache: &mockGatewayCacheForPlatform{sessionBindings: map[string]int64{"sticky": 10}}, concurrencyService: NewConcurrencyService(slots)}
			selected, err := svc.SelectAccountWithLoadAwareness(ctx, &group.ID, "sticky", issue1081RoutingModel, tc.exclude, "", 0)
			if tc.want == 0 {
				require.Error(t, err)
				require.Nil(t, selected)
				require.Zero(t, slots.acquireAccountCalls)
			} else {
				require.NoError(t, err)
				require.NotNil(t, selected)
				if selected.ReleaseFunc != nil {
					selected.ReleaseFunc()
				}
				require.Equal(t, tc.want, selected.Account.ID)
			}
			acquired := []int64{}
			openai := &OpenAIGatewayService{accountRepo: schedulerGroupAwareOpenAIAccountRepo{schedulerTestOpenAIAccountRepo{accounts: accounts}}, cache: &schedulerTestGatewayCache{sessionBindings: map[string]int64{"sticky": 10}}, cfg: cfg, concurrencyService: NewConcurrencyService(&schedulerTestConcurrencyCache{acquiredIDs: &acquired})}
			result, err := openai.SelectAccountWithLoadAwareness(ctx, &group.ID, "sticky", issue1081RoutingModel, tc.exclude)
			if tc.want == 0 {
				require.Error(t, err)
				require.Nil(t, result)
				require.Empty(t, acquired)
			} else {
				require.NoError(t, err)
				require.NotNil(t, result)
				if result.ReleaseFunc != nil {
					result.ReleaseFunc()
				}
				require.Equal(t, tc.want, result.Account.ID)
			}
		})
	}
}

func TestAPIKeyAccountScopeIntersectsGroup(t *testing.T) {
	ctx, _ := issue1081RoutingContext(t, false, []int64{1, 2})
	shared := []Account{issue1081RoutingAccount(10, 1, 1), issue1081RoutingAccount(20, 2, 2), issue1081RoutingAccount(30, 1, 3)}
	key := &APIKey{AllowedAccountIDs: []int64{30, 20}}
	ctx = WithAPIKeyGroupConstraint(ctx, key)
	require.Equal(t, []int64{30, 20}, key.AllowedAccountIDs)
	key.AllowedAccountIDs[0] = 10
	ctx = WithAPIKeyGroupConstraint(ctx, &APIKey{})
	filtered := filterAPIKeyGroupAccounts(ctx, shared)
	require.Len(t, filtered, 1)
	require.Equal(t, int64(30), filtered[0].ID)
	require.Equal(t, int64(10), shared[0].ID)
	require.Len(t, filterAPIKeyGroupAccounts(context.Background(), shared), 3)
}

func TestAPIKeyAccountScopeDiagnosisAndProbe(t *testing.T) {
	base, group := issue1081RoutingContext(t, true, []int64{1})
	accounts := []Account{issue1081RoutingAccount(10, 1, 1)}
	svc := &GatewayService{accountRepo: newGroupAwareMockRepo(accounts), cfg: &config.Config{RunMode: config.RunModeSimple}}
	for _, id := range []int64{10, 20, 10} {
		ctx := WithAPIKeyGroupConstraint(base, &APIKey{AllowedAccountIDs: []int64{id}})
		diag := svc.DiagnoseModelAvailabilityForPlatform(ctx, &group.ID, issue1081RoutingModel, PlatformOpenAI)
		require.Equal(t, id == 10, diag.HasAccountsInPool)
		probe, err := svc.ProbeAPIKeyGroup(ctx, group, issue1081RoutingModel, "token")
		require.NoError(t, err)
		require.Equal(t, id == 10, probe.Available)
	}
}

func TestAPIKeyAccountScopePreviousResponse(t *testing.T) {
	ctx := WithAPIKeyGroupConstraint(context.Background(), &APIKey{AllowedAccountIDs: []int64{20}})
	groupID := int64(1)
	accounts := []Account{issue1081RoutingAccount(10, 1, 1), issue1081RoutingAccount(20, 1, 2)}
	cache := &schedulerTestGatewayCache{}
	store := NewOpenAIWSStateStore(cache)
	require.NoError(t, store.BindResponseAccount(ctx, groupID, "resp_previous", 10, time.Hour))
	acquired := []int64{}
	svc := &OpenAIGatewayService{accountRepo: schedulerGroupAwareOpenAIAccountRepo{schedulerTestOpenAIAccountRepo{accounts: accounts}}, cache: cache, cfg: &config.Config{RunMode: config.RunModeSimple}, openaiWSStateStore: store, concurrencyService: NewConcurrencyService(&schedulerTestConcurrencyCache{acquiredIDs: &acquired})}
	result, _, err := svc.SelectAccountWithSchedulerForCapability(ctx, &groupID, "resp_previous", "", issue1081RoutingModel, nil, OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityResponses, false, true, true)
	require.Error(t, err)
	require.Nil(t, result)
	require.Empty(t, acquired)
	owner, err := store.GetResponseAccount(ctx, groupID, "resp_previous")
	require.NoError(t, err)
	require.Equal(t, int64(10), owner)
}
