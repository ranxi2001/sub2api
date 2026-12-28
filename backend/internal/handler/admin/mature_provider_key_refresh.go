package admin

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"golang.org/x/sync/errgroup"
)

func (h *ChannelHandler) refreshKeyMatureProvider(ctx context.Context, repository service.MatureProviderRepository, provider *service.MatureProvider, revision int64) (*service.MatureProvider, error) {
	if revision > 0 && revision != provider.Revision {
		return nil, service.ErrMatureProviderConflict
	}
	deps := h.providerKeyAccess.Load()
	writer, ok := repository.(service.ProviderKeyRefreshRepository)
	if deps == nil || !ok {
		return nil, infraerrors.ServiceUnavailable("PROVIDER_UNAVAILABLE", "Upstream queries are unavailable")
	}
	targets, err := deps.members.ListProviderRefreshTargets(ctx, provider.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(targets))
	for i, target := range targets {
		ids[i] = target.AccountID
	}
	accounts, err := getProviderAccounts(ctx, deps.accounts, ids)
	if err != nil {
		return nil, err
	}
	// Leave time for the final short write even if remote requests time out.
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	site := deps.probe.InspectProviderSite(probeCtx, provider.BaseURL)
	if len(targets) > 0 && site.FailureReason == service.ProviderProbeUnreachable {
		first := accounts[targets[0].AccountID]
		if first != nil && first.Proxy != nil {
			fallback := deps.probe.InspectProviderSiteForAccount(probeCtx, provider.BaseURL, first)
			if fallback.FailureReason == "" {
				site = fallback
			}
		}
	}
	probe := func(target service.ProviderRefreshTarget) service.ProviderKeyObservation {
		account := accounts[target.AccountID]
		if account == nil {
			return service.ProviderKeyObservation{}
		}
		input := service.ProviderKeyProbeInput{}
		// The saved choice belongs to the original key and address. Compare
		// against the account used for the actual probe, after it was loaded.
		if target.ChoiceKeyDigest != "" && target.ChoiceKeyDigest == service.ProviderAccountKeyDigest(account) {
			input.ChosenGroup, input.ChosenRate = target.ChosenGroup, target.ChosenRate
		}
		return deps.probe.InspectProviderKey(probeCtx, site, account, input)
	}

	observations := make([]service.ProviderKeyObservation, len(targets))
	start := 0
	if len(targets) > 0 && site.FailureReason == service.ProviderProbeUnreachable {
		observations[0] = probe(targets[0])
		start = 1
		if observations[0].FailureReason == service.ProviderProbeUnreachable {
			targets = targets[:1]
		}
	}
	var work errgroup.Group
	work.SetLimit(providerProbeWorkers)
	for i := start; i < len(targets); i++ {
		if probeCtx.Err() != nil {
			break
		}
		work.Go(func() error {
			observations[i] = probe(targets[i])
			return nil
		})
	}
	_ = work.Wait()

	stored := make(map[int64]service.ProviderKeyObservation, len(targets))
	failure := site.FailureReason
	for i, target := range targets {
		observation := observations[i]
		if observation.KeyDigest == "" {
			continue
		}
		stored[target.AccountID] = observation
		if failure == "" {
			failure = observation.FailureReason
		}
	}
	siteType := site.SiteType
	if site.FailureReason == service.ProviderProbeUnreachable || site.FailureReason == service.ProviderProbeAddressBlocked {
		siteType = provider.SiteType
	}
	return writer.SaveProviderKeyRefresh(ctx, provider, siteType, stored, failure)
}
