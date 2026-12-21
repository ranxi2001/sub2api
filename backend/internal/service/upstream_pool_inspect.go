package service

import (
	"context"
	"fmt"
	"golang.org/x/sync/errgroup"
	"strings"
)

type PoolInspection struct {
	Groups      []PoolObservedGroup `json:"observed_groups,omitempty"`
	Index       int                 `json:"index"`
	Status      string              `json:"status"`
	Detail      string              `json:"detail"`
	RemoteGroup string              `json:"remote_group,omitempty"`
	Rate        *float64            `json:"observed_rate,omitempty"`
	Models      []string            `json:"observed_models,omitempty"`
}

// InspectPool is deliberately read-only. Never send a saved credential to a
// base URL received from this request. Resolve existing accounts by ID.
func (s *UpstreamBillingProbeService) InspectPool(ctx context.Context, p *UpstreamPool, metadata map[string]PoolRemoteGroup) ([]PoolInspection, error) {
	out := make([]PoolInspection, len(p.Lines))
	keys := map[string]bool{}
	var local map[[32]byte]int64
	if p.hasNewLines() && s.db != nil {
		var err error
		local, err = poolLocalKeys(ctx, s.db, p.BaseURL)
		if err != nil {
			return nil, err
		}
	}
	var jobs errgroup.Group
	jobs.SetLimit(4)
	for i, line := range p.Lines {
		if err := ctx.Err(); err != nil {
			_ = jobs.Wait()
			return nil, err
		}
		var a *Account
		if line.AccountID > 0 {
			var err error
			a, err = s.accountRepo.GetByID(ctx, line.AccountID)
			if err != nil || a == nil || !supportedPoolLine(a, p) || a.getExtraInt("upstream_pool_id") > 0 && int64(a.getExtraInt("upstream_pool_id")) != p.ID {
				out[i] = PoolInspection{Index: i, Status: "conflict", Detail: "已有账号绑定、平台或地址不匹配"}
				continue
			}
		} else {
			kind := AccountTypeAPIKey
			if line.Platform == PlatformGateway {
				kind = AccountTypeGateway
			}
			a = &Account{Type: kind, Platform: line.Platform, Concurrency: line.Concurrency, Credentials: map[string]any{"base_url": p.BaseURL, "api_key": line.Secret, GatewayUpstreamKindCredentialKey: p.Kind}}
		}
		key := a.GetCredential("api_key")
		if key == "" || len(key) > 4096 || strings.ContainsAny(key, "\r\n") || keys[key] {
			out[i] = PoolInspection{Index: i, Status: "conflict", Detail: "重复或无效的 API Key"}
			continue
		}
		if id := existingPoolKey(local, key); line.AccountID == 0 && id > 0 {
			out[i] = PoolInspection{Index: i, Status: "conflict", Detail: fmt.Sprintf("已有账号 #%d 使用此 Key，请改为关联", id)}
			continue
		}
		keys[key] = true
		jobs.Go(func() error {
			// Discard observations supplied by the editor. An unavailable remote
			// must not make an old or user-entered price look newly verified.
			line.ObservedRate = nil
			line.ObservedModels = nil
			line.ObservedGroups = nil
			status, detail := s.syncPoolLine(ctx, p, &line, a, metadata, s.now().UTC())
			out[i] = PoolInspection{Index: i, Status: status, Detail: detail, RemoteGroup: line.RemoteGroup, Rate: line.ObservedRate, Models: line.ObservedModels, Groups: line.ObservedGroups}
			return nil
		})
	}
	if err := jobs.Wait(); err != nil {
		return nil, err
	}
	return out, ctx.Err()
}
