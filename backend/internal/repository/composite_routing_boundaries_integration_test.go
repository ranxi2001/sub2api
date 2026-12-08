//go:build integration

package repository

import (
	"time"

	"github.com/Wei-Shaw/sub2api/ent/accountgroup"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Use the suite's real, rollback-scoped repositories, including the explicit
// platform filter in ListModelAvailabilityCandidates. No ownership/probe fake
// can hide an omitted platform or bypass account_groups.allowed_models here.
func (s *AccountRepoSuite) compositeRoutingGateway() (*service.GatewayService, *service.CompositeRouteResolver) {
	groups := newGroupRepositoryWithSQL(s.client, s.repo.sql)
	resolver := service.NewCompositeRouteResolver(nil)
	gateway := service.NewGatewayService(
		s.repo, groups, nil, nil, nil, nil, nil, nil,
		&config.Config{RunMode: config.RunModeStandard}, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, resolver, nil, nil,
	)
	return gateway, resolver
}

func (s *AccountRepoSuite) TestCompositeOwnershipIncludesForkPlatformsThroughRepository() {
	for _, platform := range []string{
		service.PlatformCommandCode, service.PlatformCline, service.PlatformMistral,
		service.PlatformQwen, service.PlatformMiMo, service.PlatformDoubao, service.PlatformHunyuan,
	} {
		s.Run(platform, func() {
			t := s.T()
			group := mustCreateGroup(t, s.client, &service.Group{Name: "ownership-" + platform, Platform: service.PlatformComposite})
			other := mustCreateGroup(t, s.client, &service.Group{Name: "other-" + platform, Platform: service.PlatformComposite})
			alias := "private-team-" + platform
			create := func(provider string, groupID int64, schedulable bool) *service.Account {
				account := &service.Account{
					Name: "ownership-" + provider, Platform: provider, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: schedulable, Concurrency: 2,
					Credentials: map[string]any{"model_mapping": map[string]any{alias: "provider-model"}},
				}
				require.NoError(t, s.repo.CreateWithAccountGroups(s.ctx, account, []service.AccountGroup{{GroupID: groupID}}))
				return account
			}
			owner := create(platform, group.ID, true)
			create(service.PlatformKimi, group.ID, false)
			create(service.PlatformOpenAI, other.ID, true)
			gateway, resolver := s.compositeRoutingGateway()
			assertSingle := func() {
				gateway.InvalidateAvailableModelsCache(&group.ID, "")
				decision, err := resolver.Resolve(s.ctx, group.ID, alias, service.CompositeRouteEndpointResponses)
				require.NoError(t, err)
				require.True(t, decision.Matched)
				require.Equal(t, service.CompositeRouteSourceAccount, decision.Source)
				require.Equal(t, platform, decision.TargetPlatform)
				require.Equal(t, alias, decision.UpstreamModel)
				require.Empty(t, decision.CandidatePlatforms)
			}
			assertSingle()
			require.NoError(t, s.repo.SetRateLimited(s.ctx, owner.ID, time.Now().Add(time.Hour)))
			assertSingle() // Force a fresh SQL query; a cached decision is insufficient.

			peer := create(service.PlatformOpenAI, group.ID, true)
			assertPool := func() {
				gateway.InvalidateAvailableModelsCache(&group.ID, "")
				decision, err := resolver.Resolve(s.ctx, group.ID, alias, service.CompositeRouteEndpointResponses)
				require.NoError(t, err)
				require.True(t, decision.Matched)
				require.Equal(t, service.CompositeRouteSourceAccountPool, decision.Source)
				require.Equal(t, service.CompositeClaimExplicit, decision.RequiredClaimStrength)
				require.ElementsMatch(t, []string{platform, service.PlatformOpenAI}, decision.CandidatePlatforms)
				require.Empty(t, decision.TargetPlatform)
				require.Empty(t, decision.UpstreamModel)
			}
			assertPool()
			require.NoError(t, s.repo.SetRateLimited(s.ctx, peer.ID, time.Now().Add(time.Hour)))
			assertPool()
		})
	}
}

func (s *AccountRepoSuite) TestCompositeMultiGroupProbeMatchesSchedulerEligibility() {
	const model, otherModel = "team-private-model", "team-other-model"
	for _, scenario := range []string{"group-model-restriction", "mapped-model-rate-limit", "claim-tier"} {
		s.Run(scenario, func() {
			t := s.T()
			groups := newGroupRepositoryWithSQL(s.client, s.repo.sql)
			cheap := mustCreateGroup(t, s.client, &service.Group{Name: "cheap-" + scenario, Platform: service.PlatformComposite, RateMultiplier: 0.1})
			healthy := mustCreateGroup(t, s.client, &service.Group{Name: "healthy-" + scenario, Platform: service.PlatformComposite, RateMultiplier: 1})
			create := func(platform string, groupID int64, wildcard bool) *service.Account {
				mapping := map[string]any{model: "provider-primary-" + platform, otherModel: "provider-other-" + platform}
				if wildcard {
					mapping = map[string]any{"team-*": "provider-catchall"}
				}
				account := &service.Account{
					Name: scenario + "-" + platform, Platform: platform, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Concurrency: 2,
					Credentials: map[string]any{"api_key": "synthetic-only", "model_mapping": mapping},
				}
				binding := service.AccountGroup{GroupID: groupID}
				if groupID == cheap.ID && !wildcard && scenario != "mapped-model-rate-limit" {
					binding.AllowedModels = []string{otherModel}
				}
				require.NoError(t, s.repo.CreateWithAccountGroups(s.ctx, account, []service.AccountGroup{binding}))
				if groupID == cheap.ID && scenario == "mapped-model-rate-limit" {
					// Persist only the mapped upstream model's cooldown. The other
					// public model remains healthy on the very same account.
					require.NoError(t, s.repo.SetModelRateLimit(s.ctx, account.ID, "provider-primary-"+platform, time.Now().Add(time.Hour)))
				}
				return account
			}
			first := create(service.PlatformOpenAI, cheap.ID, false)
			second := create(service.PlatformKimi, cheap.ID, false)
			if scenario == "claim-tier" {
				create(service.PlatformOpenAI, cheap.ID, true)
			}
			fallback := create(service.PlatformOpenAI, healthy.ID, false)
			gateway, resolver := s.compositeRoutingGateway()
			decision, err := resolver.Resolve(s.ctx, cheap.ID, model, service.CompositeRouteEndpointAny)
			require.NoError(t, err)
			require.Equal(t, service.CompositeRouteSourceAccountPool, decision.Source)
			require.Equal(t, service.CompositeClaimExplicit, decision.RequiredClaimStrength)
			require.ElementsMatch(t, []string{service.PlatformOpenAI, service.PlatformKimi}, decision.CandidatePlatforms)
			require.Empty(t, decision.UpstreamModel)

			user := mustCreateUser(t, s.client, &service.User{Email: scenario + "@example.invalid", Balance: 10})
			keys := newAPIKeyRepositoryWithSQL(s.client, s.repo.sql)
			key := &service.APIKey{Name: "composite route fixture", UserID: user.ID, Key: "sk-composite-" + scenario, Status: service.StatusActive,
				GroupID: &cheap.ID, GroupIDs: []int64{cheap.ID, healthy.ID}}
			require.NoError(t, keys.Create(s.ctx, key))
			keyService := service.NewAPIKeyService(keys, newUserRepositoryWithSQL(s.client, s.repo.sql), groups, nil, nil, nil, &config.Config{})
			settings := NewSettingRepository(s.client)
			require.NoError(t, settings.Set(s.ctx, service.SettingKeyAPIKeyMultiGroupEnabled, "true"))
			require.NoError(t, settings.Set(s.ctx, service.SettingKeyAPIKeyGroupQualityRoutingEnabled, "false"))
			keyService.SetGroupPolicy(service.NewSettingService(settings, nil))
			keyService.SetGroupRouter(gateway)
			// Read real persisted authentication bindings before entering the same
			// SelectRequestGroup service used by authentication middleware.
			auth, err := keyService.GetByKeyUncached(s.ctx, key.Key)
			require.NoError(t, err)
			require.Equal(t, []int64{cheap.ID, healthy.ID}, auth.ConfiguredGroupIDs())
			require.False(t, auth.Group.ProfitControlEnabled)
			selected, err := keyService.SelectRequestGroup(s.ctx, auth, []string{model}, "token", nil, nil, true)
			require.NoError(t, err)
			require.Equal(t, healthy.ID, *selected.GroupID, "an idle cheap group cannot serve this model")
			account, err := gateway.SelectAccountForModel(s.ctx, selected.GroupID, "", model)
			require.NoError(t, err)
			require.Equal(t, fallback.ID, account.ID)
			_, err = gateway.SelectAccountForModel(s.ctx, &cheap.ID, "", model)
			require.ErrorIs(t, err, service.ErrNoAvailableAccounts, "probe must agree with the actual scheduler")

			// Healthy-model control: rejecting one model must not disable the group.
			selected, err = keyService.SelectRequestGroup(s.ctx, auth, []string{otherModel}, "token", nil, nil, true)
			require.NoError(t, err)
			require.Equal(t, cheap.ID, *selected.GroupID)
			account, err = gateway.SelectAccountForModel(s.ctx, selected.GroupID, "", otherModel)
			require.NoError(t, err)
			require.Contains(t, []int64{first.ID, second.ID}, account.ID)
			if scenario != "mapped-model-rate-limit" {
				// Removing the real group restriction restores cheaper-group routing.
				require.NoError(t, s.client.AccountGroup.Update().Where(accountgroup.GroupIDEQ(cheap.ID)).SetAllowedModels([]string{model, otherModel}).Exec(s.ctx))
				selected, err = keyService.SelectRequestGroup(s.ctx, auth, []string{model}, "token", nil, nil, true)
				require.NoError(t, err)
				require.Equal(t, cheap.ID, *selected.GroupID)
				account, err = gateway.SelectAccountForModel(s.ctx, selected.GroupID, "", model)
				require.NoError(t, err)
				require.Contains(t, []int64{first.ID, second.ID}, account.ID, "wildcard claims cannot displace explicit claims")
			}
			require.Equal(t, cheap.ID, *auth.GroupID, "request selection must preserve the authentication snapshot")
		})
	}
}
