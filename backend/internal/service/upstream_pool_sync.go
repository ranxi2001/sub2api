package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"golang.org/x/sync/errgroup"
)

type PoolRemoteGroup struct {
	ID, Name, Description, Source string
	Mixed, DefaultGroup           bool
	RateAt                        *time.Time
	Rate                          *float64
	Available                     bool
}

func poolHistory(events []PoolEvent, event PoolEvent) []PoolEvent {
	if len(events) > 19 {
		events = events[:19]
	}
	return append([]PoolEvent{event}, events...)
}
func poolModels(body []byte) ([]string, bool) {
	var data struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &data) != nil || data.Data == nil || len(data.Data) > 4096 {
		return nil, false
	}
	models := []string{}
	for _, v := range data.Data {
		m := strings.TrimSpace(v.ID)
		if len(m) > 0 && len(m) <= 180 && !strings.ContainsAny(m, "\x00\r\n") {
			models = append(models, m)
		}
	}
	slices.Sort(models)
	return slices.Compact(models), len(models) > 0
}

func poolGroupSnapshot(l *UpstreamLine, g PoolRemoteGroup, now time.Time, description string) (string, string) {
	if !g.Available {
		return "unavailable", "远端令牌不可用，保留原有绑定，等待核实"
	}
	if l.RemoteID != "" && g.ID != "" && l.RemoteID != g.ID {
		return "changed", "远端分组标识已变化，请复核绑定"
	}
	if g.Mixed || g.ID == "auto" || g.Name == "auto" {
		l.ObservedRate = nil
		return "mixed", "上游自动选组或跨组重试，不能确定实际采购倍率"
	}
	changes := []string{}
	l.DefaultGroup = g.DefaultGroup
	if description == "" {
		description = g.Description
	}
	if len(description) > 2048 {
		description = ""
	}
	if g.ID != "" {
		l.RemoteID = g.ID
	}
	if g.Name != "" && l.RemoteGroup != g.Name {
		changes = append(changes, fmt.Sprintf("分组 %s → %s", l.RemoteGroup, g.Name))
		l.RemoteGroup = g.Name
	}
	if description != "" && l.RemoteDescription != description {
		l.RemoteDescription = description
		changes = append(changes, "更新远端备注")
	}
	if g.Rate != nil && newAPIFinite(*g.Rate) && *g.Rate >= 0 && *g.Rate <= 1e6 {
		if l.ObservedRate == nil {
			changes = append(changes, fmt.Sprintf("观察倍率 %.6g", *g.Rate))
		} else if *l.ObservedRate != *g.Rate {
			changes = append(changes, fmt.Sprintf("观察倍率 %.6g → %.6g", *l.ObservedRate, *g.Rate))
		}
		l.ObservedRate = g.Rate
		l.RateSource = g.Source
		l.RateAt = &now
		if g.RateAt != nil {
			l.RateAt = g.RateAt
		}
	} else {
		return "partial", "未获取有效倍率，原读数仅供参考"
	}
	if len(changes) == 0 {
		return "ok", "分组及报价无变化"
	}
	return "ok", strings.Join(changes, " · ")
}

func (s *UpstreamBillingProbeService) syncPoolLine(ctx context.Context, p *UpstreamPool, l *UpstreamLine, a *Account, metadata map[string]PoolRemoteGroup, now time.Time) (string, string) {
	if !supportedPoolLine(a, p) {
		return "changed", "账号凭据类型或地址已改变"
	}
	target, base, err := s.billingProbeTarget(a)
	if err != nil {
		return "unavailable", "上游地址或代理不可用"
	}
	get := func(url string) []byte {
		reply := s.fetchUpstreamProbeBody(ctx, a, target, url, 2<<20, upstreamBillingProbeRequestTimeout)
		if reply.failure != "" || reply.statusCode != 200 {
			return nil
		}
		return reply.body
	}
	models, ok := poolModels(get(buildOpenAIEndpointURL(base, "/v1/models")))
	if ok {
		l.ObservedModels = models
	}
	var remote PoolRemoteGroup
	if l.ProviderKeyID != "" {
		var found bool
		remote, found = metadata[l.ProviderKeyID]
		if !found {
			return "unavailable", "未找到已绑定的服务商 Key，保留原有读数"
		}
		if !remote.Available || l.RemoteID != "" && remote.ID != "" && remote.ID != l.RemoteID {
			return poolGroupSnapshot(l, remote, now, "")
		}
	}
	desc := ""
	if p.Kind == "sub2api" {
		body := get(upstreamBillingProbeURL(base, true))
		if data, e := parseUpstreamBillingProbeResponse(body); e == nil {
			if data["billing_mode"] == "multi_group" {
				groups, _ := data["groups"].([]map[string]any)
				l.ObservedGroups = nil
				for _, g := range groups {
					var entry PoolObservedGroup
					entry.ID, _ = g["group_id"].(int64)
					entry.Name, _ = g["group_name"].(string)
					entry.Status, _ = g["status"].(string)
					entry.Platform, _ = g["platform"].(string)
					entry.Rate, _ = g["effective_rate_multiplier"].(float64)
					if strings.ContainsAny(entry.Name+entry.Platform, "\x00\r\n") {
						continue
					}
					l.ObservedGroups = append(l.ObservedGroups, entry)
				}
				l.ObservedRate = nil
				l.RateAt = nil
				l.RateSource = ""
				return "mixed", "该 Key 声明多个上游分组，未套用单一倍率"
			}
			l.ObservedGroups = nil
			if gid := gjson.GetBytes(body, "group_id"); gid.Type == gjson.Number || gid.Type == gjson.String {
				if id, err := strconv.ParseInt(gid.String(), 10, 64); err == nil && id > 0 {
					stable := strconv.FormatInt(id, 10)
					if remote.ID != "" && remote.ID != stable {
						return "changed", "计费声明与服务商分组 ID 不一致"
					}
					remote.ID = stable
				}
			}
			info := upstreamBillingGroupInfo(body)
			if info.Name != "" {
				remote.Name = info.Name
			}
			desc = info.Description
			if rate, valid := upstreamBillingRateAt(data, now); valid {
				remote.Rate = &rate
				remote.Source = "sub2api_billing"
				// A dated declaration cannot gain a new lifetime by being replayed.
				if raw, ok := data["observed_at"].(string); ok {
					if seen, e := time.Parse(time.RFC3339Nano, raw); e == nil && seen.Before(now) {
						remote.RateAt = &seen
					}
				}
				if data["peak_rate_enabled"] == true {
					remote.Source = "sub2api_peak"
				}
			}
			remote.Available = true
		} else if l.ProviderKeyID == "" {
			return "unavailable", "未获取有效的 Sub2API 计费声明"
		}
	} else if l.ProviderKeyID == "" {
		// A manually typed group name cannot prove a token's billing group.
		snap := a.Extra[UpstreamBillingProbeExtraKey]
		raw, _ := json.Marshal(snap)
		var snapshot UpstreamBillingProbeSnapshot
		if json.Unmarshal(raw, &snapshot) != nil || snapshot.Status != UpstreamBillingProbeStatusOK || snapshot.Data["provider"] != "new_api" || snapshot.ReceivedAt == nil || now.Before(*snapshot.ReceivedAt) || now.Sub(*snapshot.ReceivedAt) > 30*time.Minute {
			return "unverified", "需要服务商 Key 绑定或有效 New API 计费快照"
		}
		remote.Name, _ = snapshot.Data["group"].(string)
		remote.ID = remote.Name
		remote.Source = "new_api_snapshot"
		remote.RateAt = snapshot.ReceivedAt
		if rate, valid := resolveAccountExtraNumber(snapshot.Data, "group_rate_multiplier"); valid {
			remote.Rate = &rate
		}
		remote.Available = true
	}
	status, detail := poolGroupSnapshot(l, remote, now, desc)
	if !ok && status == "ok" {
		return "partial", detail + " · 模型清单未更新"
	}
	return status, detail
}
func (s *UpstreamBillingProbeService) SyncPool(ctx context.Context, p *UpstreamPool, metadata map[string]PoolRemoteGroup) error {
	now := s.now().UTC()
	ids := make([]int64, len(p.Lines))
	for i, l := range p.Lines {
		ids[i] = l.AccountID
	}
	loaded, err := s.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		return err
	}
	accounts := make(map[int64]*Account, len(loaded))
	for _, a := range loaded {
		accounts[a.ID] = a
	}
	var jobs errgroup.Group
	jobs.SetLimit(4)
	for i := range p.Lines {
		l := &p.Lines[i]
		jobs.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			a := accounts[l.AccountID]
			status, detail := "unavailable", "账号不可用"
			if a != nil {
				status, detail = s.syncPoolLine(ctx, p, l, a, metadata, now)
			}
			l.SyncStatus = status
			if len(l.SyncHistory) == 0 || l.SyncHistory[0].Detail != detail || l.SyncHistory[0].Status != status {
				l.SyncHistory = poolHistory(l.SyncHistory, PoolEvent{now, status, detail})
			}
			return ctx.Err()
		})
	}
	if err = jobs.Wait(); err != nil {
		return err
	}
	p.LastSync = &now
	return s.writePool(ctx, p, func(c context.Context, repo poolRepo) error {
		if !p.UseGroupRate {
			return nil
		}
		for i := range p.Lines {
			l := &p.Lines[i]
			if a := accounts[l.AccountID]; a != nil {
				if err := repo.SetUpstreamPoolQuote(c, a.ID, p.ID, l.quote()); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

type PoolPreview struct {
	Evidence  *UpstreamCostDecision `json:"evidence,omitempty"`
	AccountID int64                 `json:"account_id"`
	Name      string                `json:"name"`
	Reason    string                `json:"reason"`
	Cost      *float64              `json:"cost,omitempty"`
	Eligible  bool                  `json:"eligible"`
}

func (s *UpstreamBillingProbeService) PreviewPool(ctx context.Context, p *UpstreamPool, group int64, model, effort, endpoint string, slots *ConcurrencyService, gateway *OpenAIGatewayService) ([]PoolPreview, error) {
	if endpoint == "" {
		endpoint = "/v1/responses"
	}
	if endpoint != "/v1/responses" && endpoint != "/v1/chat/completions" {
		return nil, poolInvalid("预检仅支持 Responses 和 Chat Completions")
	}
	var stats *openAIAccountRuntimeStats
	if gateway != nil {
		gateway.initOpenAIAccountScheduler()
		stats = gateway.openaiAccountStats
	}
	model = strings.TrimSpace(model)
	effort = strings.ToLower(strings.TrimSpace(effort))
	if effort == "disabled" {
		effort = "persistent"
	}
	ctx = context.WithValue(ctx, upstreamEffectiveEffortKey{}, effort)
	now := s.now().UTC()
	if err := s.PopulatePool(ctx, p, slots); err != nil {
		return nil, err
	}
	result := []PoolPreview{}
	used := 0
	for _, l := range p.Lines {
		used += l.InUse
	}
	if p.InUse != nil {
		used = *p.InUse
	}
	for _, l := range p.Lines {
		row := PoolPreview{AccountID: l.AccountID, Name: l.Name}
		a, err := s.accountRepo.GetByID(ctx, l.AccountID)
		if err == nil && a != nil && a.Platform == PlatformOpenAI {
			ev := upstreamCostEvidence(stats, ctx, a, &group, model, endpoint, now)
			row.Evidence = &ev
			row.Cost = ev.Cost
		}
		switch {
		case err != nil || !supportedPoolLine(a, p) || int64(a.getExtraInt("upstream_pool_id")) != p.ID:
			row.Reason = "账号不可用或绑定已变化"
		case a.Platform != PlatformOpenAI:
			row.Reason = "该协议不参与 OpenAI 调度"
		case !slices.Contains(a.GroupIDs, group):
			row.Reason = "不属于所选本站分组"
		case !a.IsSchedulable():
			row.Reason = "账号不可调度"
		case !a.IsModelSupported(model) || !a.IsModelAllowedInGroup(&group, model):
			row.Reason = "未支持该模型"
		case a.IsQualityModelIsolated(model) || a.hasQualityModelCooldown(model) || UpstreamCapabilityBlocked(a, &group, model, endpoint, effort):
			row.Reason = "质量或能力隔离"
		case p.InUse == nil:
			row.Reason = "无法确认共享并发"
		case used >= p.Concurrency:
			row.Reason = "共享并发已满"
		case l.Concurrency > 0 && l.InUse >= l.Concurrency:
			row.Reason = "线路已满"
		default:
			row.Eligible = true
			switch {
			case !p.CostFirst:
				row.Reason = "未开启成本优先"
			case row.Evidence.Degraded:
				row.Reason = "成功率或首字延迟未达标"
			case !row.Evidence.QualityReady:
				row.Reason = "该分组、模型、端点和模式的样本不足"
			case row.Cost == nil:
				row.Reason = "未获得可比较的成本"
			default:
				row.Reason = "达到成本比较条件"
			}
		}
		result = append(result, row)
	}
	return result, nil
}

type poolRunner func(context.Context, *UpstreamPool, int64, string) error

func (s *UpstreamBillingProbeService) StartPoolJobs(run poolRunner) {
	s.mu.Lock()
	if !s.started || s.stopped || s.poolStarted || s.db == nil {
		s.mu.Unlock()
		return
	}
	s.poolStarted = true
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-s.parentCtx.Done():
				return
			case <-ticker.C:
				s.runPoolJobs(s.parentCtx, run)
			}
		}
	}()
}
func (s *UpstreamBillingProbeService) runPoolJobs(ctx context.Context, run poolRunner) {
	release, ok, err := s.tryAcquireLeaderLock(ctx, "sub2api:upstream-pool-jobs")
	if err != nil || !ok {
		return
	}
	defer release()
	pools, err := s.Pools(ctx, 0)
	if err != nil {
		slog.Warn("upstream_pool_list_failed")
		return
	}
	now := s.now().UTC()
	for i := range pools {
		p := &pools[i]
		if ctx.Err() != nil {
			return
		}
		if p.AutoSync && (p.LastSync == nil || now.Sub(*p.LastSync) >= 15*time.Minute) {
			if err := run(ctx, p, 0, "sync"); err != nil {
				slog.Warn("upstream_pool_sync_failed", "pool_id", p.ID)
				// Sync can modify in-memory observations before a revision
				// conflict. Never persist those values with a later check.
				fresh, e := s.Pool(ctx, p.ID)
				if e != nil {
					continue
				}
				p = fresh
			}
		}
		for j := range p.Lines {
			l := &p.Lines[j]
			r := l.Rule
			if r == nil {
				continue
			}
			for _, action := range []string{"probe", "trace"} {
				if action == "probe" && (!r.Enabled || l.Health.NextAt != nil && l.Health.NextAt.After(now)) {
					continue
				}
				if action == "trace" && (!r.TraceEnabled || l.Health.NextTrace != nil && l.Health.NextTrace.After(now)) {
					continue
				}
				if err := run(ctx, p, l.AccountID, action); err != nil {
					slog.Debug("upstream_pool_check_skipped", "pool_id", p.ID, "account_id", l.AccountID, "action", action)
				}
			}
		}
	}
}
