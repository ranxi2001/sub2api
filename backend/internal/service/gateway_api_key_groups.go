package service

import (
	"context"
	"math"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
)

type codexVideoGroupProbe struct{}

// WithCodexVideoGroupProbe narrows a Files or Responses probe without
// changing the original request's billing kind.
func WithCodexVideoGroupProbe(ctx context.Context) context.Context {
	return context.WithValue(ctx, codexVideoGroupProbe{}, true)
}

// GatewayGroupRouter shares the OpenAI scheduler's bridge policy and tool
// cache. Embedding preserves the ordinary group binding cache.
type GatewayGroupRouter struct {
	*GatewayService
	OpenAI *OpenAIGatewayService
}

func (r GatewayGroupRouter) ProbeAPIKeyGroup(ctx context.Context, group *Group, model, kind string) (APIKeyGroupAvailability, error) {
	if video, _ := ctx.Value(codexVideoGroupProbe{}).(bool); video {
		if r.OpenAI == nil || group == nil || (group.Platform != PlatformOpenAI && group.Platform != PlatformComposite) {
			return APIKeyGroupAvailability{}, nil
		}
		ctx = r.OpenAI.withOpenAIVideoSchedulingChannelContext(ctx, &group.ID)
		ctx = WithRequestStreamMode(ctx, RequestStreamModeNonStream)
	}
	var cooldown *OpenAIGatewayService
	if kind == "token" && group != nil && group.Platform == PlatformOpenAI && APIKeyGroupFailoverFromContext(ctx).Active() {
		cooldown = r.OpenAI
	}
	return r.GatewayService.probeAPIKeyGroup(ctx, group, model, kind, cooldown)
}

// ProbeAPIKeyGroup checks scheduler eligibility without reserving slots,
// registering sessions, setting account errors, or binding sticky accounts.
func (s *GatewayService) ProbeAPIKeyGroup(ctx context.Context, group *Group, model, kind string) (APIKeyGroupAvailability, error) {
	return s.probeAPIKeyGroup(ctx, group, model, kind, nil)
}

func (s *GatewayService) probeAPIKeyGroup(ctx context.Context, group *Group, model, kind string, cooldown *OpenAIGatewayService) (APIKeyGroupAvailability, error) {
	if primary, restricted := primaryOnlyGroupFromContext(ctx); restricted && (group == nil || group.ID != primary) {
		return APIKeyGroupAvailability{}, nil
	}
	ctx = s.withGroupContext(ctx, group)
	platform, forced := PlatformDeepseek, true
	var fileOwner int64
	capability := OpenAIEndpointCapabilityDeepseekTools
	video, _ := ctx.Value(codexVideoGroupProbe{}).(bool)
	if video && kind == DeepseekToolsGroupKind {
		// Staging has no model or upstream Files owner.
		platform = PlatformOpenAI
	} else if kind == DeepseekToolsGroupKind {
		probe, _ := ctx.Value(openAIFileProbe{}).(bool)
		if probe && group != nil && group.Platform == PlatformOpenAI {
			platform = PlatformOpenAI
			capability = OpenAIEndpointCapabilityFiles
			ctx = WithOpenAIFileScope(ctx)
		} else if group == nil || group.Platform != PlatformDeepseek && group.Platform != PlatformComposite {
			return APIKeyGroupAvailability{}, nil
		}
		if fileID, ok := ctx.Value(deepseekGroupFileKey{}).(string); ok {
			userID, _ := ctx.Value(ctxkey.UserID).(int64)
			binding, err := lookupDeepseekFileBinding(ctx, s.cache, userID, []string{fileID})
			if err != nil {
				return APIKeyGroupAvailability{}, err
			}
			fileOwner = binding.accountID
		}
	} else {
		var err error
		ctx, platform, forced, err = s.resolvePlatform(ctx, &group.ID, group, model)
		if err != nil {
			return APIKeyGroupAvailability{}, nil
		}
		if group.Platform == PlatformComposite {
			decision, ok, err := s.resolveCompositeRouteDecision(ctx, group, model, CompositeRouteEndpointAny)
			if err != nil {
				return APIKeyGroupAvailability{}, err
			}
			if !ok {
				return APIKeyGroupAvailability{}, nil
			}
			// Pools retain the public model; each candidate applies its own mapping.
			if !isCompositePoolDecision(decision) {
				model = decision.UpstreamModel
			}
			ctx = WithCompositeRouteDecision(ctx, decision)
		}
	}
	if kind == "token" {
		ctx, _ = WithGatewayTokenRequestPricing(ctx)
		ctx = s.withGatewayProfitControlGate(ctx, &group.ID)
	}
	if s.checkChannelPricingRestriction(ctx, &group.ID, model) {
		return APIKeyGroupAvailability{}, nil
	}
	// Eligibility above uses the public model. Both OpenAI handlers select
	// accounts and apply live cooldowns using the group's channel mapping.
	if cooldown != nil {
		mapping, _ := cooldown.ResolveChannelMappingAndRestrict(ctx, &group.ID, model)
		if mapped := strings.TrimSpace(mapping.MappedModel); mapping.Mapped && mapped != "" {
			model = mapped
		}
	}
	accounts, _, err := s.listSchedulableAccounts(ctx, &group.ID, platform, forced)
	if err != nil {
		return APIKeyGroupAvailability{}, err
	}
	ctx = s.withWindowCostPrefetch(ctx, accounts)
	ctx = s.withRPMPrefetch(ctx, accounts)
	eligible := make([]AccountWithConcurrency, 0, len(accounts))
	for i := range accounts {
		account := &accounts[i]
		// The ordinary scheduling snapshot lacks the live account+model
		// cooldown. Check the same model key as final selection, without
		// clearing or updating account-level runtime blocks in a probe.
		if cooldown != nil && cooldown.isOpenAIAccountModelRuntimeBlocked(account, model) {
			continue
		}
		if video {
			if !account.matchesSchedulingGroup(&group.ID) || !isOpenAICompatibleAccountEligibleForRequestBeforeProfit(
				ctx, account, &group.ID, PlatformOpenAI, model, false, OpenAIEndpointCapabilityCodexVideoRead,
			) {
				continue
			}
		} else if kind == DeepseekToolsGroupKind && (!account.SupportsOpenAIEndpointCapability(capability) ||
			!account.matchesSchedulingGroup(&group.ID) || (fileOwner != 0 && fileOwner != account.ID)) {
			continue
		}
		if !s.isAccountSchedulableForSelection(account) || !s.isGatewayAccountProfitEligible(ctx, account) ||
			(group.RequirePrivacySet && !account.IsPrivacySet()) ||
			(model != "" && !s.gatewaySchedulingModelSupported(ctx, account, model, &group.ID)) ||
			!s.isAccountSchedulableForModelSelection(ctx, account, model) ||
			!s.isAccountSchedulableForQuota(account) ||
			!s.isAccountSchedulableForWindowCost(ctx, account, false) ||
			!s.isAccountSchedulableForRPM(ctx, account, false) ||
			s.isUpstreamModelRestrictedByChannel(ctx, group.ID, account, model) {
			continue
		}
		eligible = append(eligible, AccountWithConcurrency{ID: account.ID, MaxConcurrency: account.Concurrency})
	}
	if len(eligible) == 0 {
		return APIKeyGroupAvailability{}, nil
	}
	if s.concurrencyService == nil {
		return APIKeyGroupAvailability{Available: true}, nil
	}
	loads, err := s.concurrencyService.GetAccountsLoadBatch(ctx, eligible)
	if err != nil {
		return APIKeyGroupAvailability{}, err
	}
	minLoad := math.Inf(1)
	for _, account := range eligible {
		if account.MaxConcurrency <= 0 {
			return APIKeyGroupAvailability{Available: true}, nil
		}
		load, ok := loads[account.ID]
		if !ok || load == nil {
			continue
		}
		ratio := float64(load.CurrentConcurrency) / float64(account.MaxConcurrency)
		if ratio < minLoad {
			minLoad = ratio
		}
	}
	if math.IsInf(minLoad, 1) {
		return APIKeyGroupAvailability{}, nil
	}
	return APIKeyGroupAvailability{Available: true, Busy: minLoad >= 1, Load: minLoad}, nil
}
