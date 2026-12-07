package service

import (
	"context"
	"fmt"
	"html"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const opsOAuthCapacityFreshness = 15 * time.Minute

// These are account-record counts, not interchangeable units of token capacity.
// A snapshot is built only by the notification worker, never by the request path.
type accountOpsOAuthCapacity struct {
	Scope, Unavailable string
	At                 time.Time
	Stats              opsOAuthCapacityStats
	Groups             []opsOAuthCapacityGroup
}

type opsOAuthCapacityStats struct {
	Total, Available, Blocked, Unknown, Exhausted, Low int
	ResetHour, ResetDay, ResetUnknown                  int
	Mean, Median                                       float64
	Oldest, NextReset                                  *time.Time
}

type opsOAuthCapacityGroup struct {
	Name  string
	Stats opsOAuthCapacityStats
}

type opsOAuthCapacityAccount struct {
	Account   *Account
	Remaining *float64
	Observed  *time.Time
	Reset     *time.Time
	Available bool
}

func (s *AccountOpsService) loadOAuthCapacity(ctx context.Context, e *AccountOpsEvent) *accountOpsOAuthCapacity {
	if e.Kind != "weekly_quota" && (e.Kind != "quota_threshold" || e.Details == nil || e.Details.Window != "7d") {
		return nil
	}
	result := &accountOpsOAuthCapacity{At: time.Now(), Unavailable: "账号池统计暂不可用；保留原始告警，请检查用量采集。"}
	if s.accounts == nil {
		return result
	}
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	trigger, err := s.accounts.GetByID(query, e.AccountID)
	if err != nil || trigger == nil {
		return result
	}
	if trigger.Type != AccountTypeOAuth || (trigger.Platform != PlatformOpenAI && trigger.Platform != PlatformAnthropic) {
		return nil
	}
	// Full hydration supplies the same saved account/proxy state used by
	// IsSchedulable. Do not use the threshold-only projection here.
	accounts, err := s.accounts.ListAllWithFilters(query, trigger.Platform, AccountTypeOAuth, "", "", 0, "")
	if err != nil {
		return result // Partial data is never a complete pool.
	}
	result.At = time.Now()
	parents := make(map[int64]*Account, len(accounts))
	for i := range accounts {
		parents[accounts[i].ID] = &accounts[i]
	}
	// Use one list snapshot for both the trigger and the rest of the pool.
	if current := parents[e.AccountID]; current != nil && current.Type == AccountTypeOAuth && current.Platform == trigger.Platform {
		trigger = current
	} else {
		return result
	}
	result.Scope = "本站 · " + trigger.Platform + " OAuth · " + trigger.QuotaDimensionOrDefault() + " 周额度"
	seen := make(map[int64]bool, len(accounts))
	pool := make([]opsOAuthCapacityAccount, 0, len(accounts))
	for i := range accounts {
		a := &accounts[i]
		if seen[a.ID] || a.Type != AccountTypeOAuth || a.Platform != trigger.Platform || a.QuotaDimensionOrDefault() != trigger.QuotaDimensionOrDefault() {
			continue
		}
		seen[a.ID] = true
		item := s.oauthCapacityAccount(query, a, e, result.At)
		if a.IsShadow() {
			parent := parents[*a.ParentAccountID]
			if parent == nil || !parent.IsCredentialUsableForShadow() || parent.ValidateInitialProxy() != nil {
				item.Available = false
			}
		}
		pool = append(pool, item)
	}
	result.Unavailable = ""
	result.Stats = summarizeOAuthCapacity(pool, result.At)
	groupNames := make(map[int64]string)
	for _, id := range trigger.GroupIDs {
		groupNames[id] = fmt.Sprintf("分组 #%d", id)
	}
	for _, g := range trigger.Groups {
		if g != nil {
			groupNames[g.ID] = g.Name
		}
	}
	ids := make([]int64, 0, len(groupNames))
	for id := range groupNames {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		members := make([]opsOAuthCapacityAccount, 0)
		for _, item := range pool {
			for _, groupID := range item.Account.GroupIDs {
				if groupID == id {
					members = append(members, item)
					break
				}
			}
		}
		result.Groups = append(result.Groups, opsOAuthCapacityGroup{Name: groupNames[id], Stats: summarizeOAuthCapacity(members, result.At)})
	}
	return result
}

func (s *AccountOpsService) oauthCapacityAccount(ctx context.Context, a *Account, e *AccountOpsEvent, now time.Time) opsOAuthCapacityAccount {
	item := opsOAuthCapacityAccount{Account: a}
	var weekly AccountOpsUsageWindow
	if a.Platform == PlatformOpenAI {
		weekly = opsCodexCapacityWindow(a, now)
	} else {
		for _, w := range s.usageWindows(ctx, a, now) {
			if w.Window == "7d" {
				weekly = w
				break
			}
		}
	}
	if weekly.Status == "ok" && weekly.UsedPercent != nil {
		remaining := math.Max(0, 100-*weekly.UsedPercent)
		item.Remaining, item.Observed, item.Reset = &remaining, weekly.ObservedAt, weekly.ResetsAt
	}
	// A just-observed failure must not leave the triggering account counted as
	// available while its asynchronous usage snapshot still predates the 429.
	if e.Kind == "weekly_quota" && e.AccountID == a.ID &&
		(e.Signal == "codex_weekly_header" || e.Signal == "anthropic_weekly_header") &&
		!e.LastSeen.IsZero() && !e.LastSeen.After(now) && now.Sub(e.LastSeen) <= opsOAuthCapacityFreshness &&
		(item.Observed == nil || !item.Observed.After(e.LastSeen)) {
		zero := 0.0
		item.Remaining, item.Observed = &zero, &e.LastSeen
	}
	item.Available = item.Remaining != nil && *item.Remaining > 0 && a.IsSchedulable() && a.Concurrency > 0
	// Short-window exhaustion cannot be advertised as usable weekly reserve.
	if a.Platform == PlatformOpenAI {
		if used, ok := resolveOpenAIQuotaUtilization(a.Extra, "5h", now); ok && used >= 1 {
			item.Available = false
		}
	} else {
		for _, w := range s.usageWindows(ctx, a, now) {
			if w.Window == "5h" && w.Status == "ok" && w.UsedPercent != nil && *w.UsedPercent >= 100 {
				item.Available = false
			}
		}
	}
	return item
}

func opsCodexCapacityWindow(a *Account, now time.Time) AccountOpsUsageWindow {
	w := AccountOpsUsageWindow{Window: "7d", Status: "unknown"}
	used, valid := openAI429WeeklyUsage(a, nil, now)
	if !valid {
		return w
	}
	extra := a.Extra
	observed := codexUpdatesTime(extra)
	var reset *time.Time
	if evidence, ok := extra[openAI429WeeklyEvidenceKey].(map[string]any); ok {
		if at := opsTime(evidence["observed_at"]); at != nil {
			observed = *at
		}
		reset = opsTime(evidence["reset_at"])
		if reset == nil {
			reset = opsCapacityRelativeReset(evidence["reset_after_seconds"], observed)
		}
	} else {
		if versions, ok := extra[CodexUsageFieldVersionsKey].(map[string]any); ok {
			stamp, _ := strconv.ParseInt(fmt.Sprint(versions["codex_7d_used_percent"]), 10, 64)
			observed = time.Unix(0, stamp)
		}
		reset = opsTime(extra["codex_7d_reset_at"])
		if reset == nil {
			anchor := observed
			if versions, ok := extra[CodexUsageFieldVersionsKey].(map[string]any); ok {
				stamp, _ := strconv.ParseInt(fmt.Sprint(versions["codex_7d_reset_after_seconds"]), 10, 64)
				anchor = time.Unix(0, stamp)
			}
			reset = opsCapacityRelativeReset(extra["codex_7d_reset_after_seconds"], anchor)
		}
	}
	// Known usage without a reset can still contribute to the distribution;
	// its recovery time remains explicitly unknown.
	if observed.IsZero() || observed.After(now) || now.Sub(observed) > opsOAuthCapacityFreshness || (reset != nil && !reset.After(now)) {
		return w
	}
	w.Status, w.UsedPercent, w.ObservedAt, w.ResetsAt = "ok", &used, &observed, reset
	return w
}

func opsCapacityRelativeReset(value any, observed time.Time) *time.Time {
	seconds, err := strconv.ParseInt(fmt.Sprint(value), 10, 64)
	if err != nil || seconds <= 0 || seconds > 7*24*60*60 || observed.IsZero() {
		return nil
	}
	reset := observed.Add(time.Duration(seconds) * time.Second)
	return &reset
}

func summarizeOAuthCapacity(pool []opsOAuthCapacityAccount, now time.Time) opsOAuthCapacityStats {
	stats := opsOAuthCapacityStats{Total: len(pool)}
	remaining := make([]float64, 0, len(pool))
	for _, item := range pool {
		if item.Remaining == nil {
			stats.Unknown++
			continue
		}
		r := *item.Remaining
		remaining = append(remaining, r)
		stats.Mean += r
		if item.Observed != nil && (stats.Oldest == nil || item.Observed.Before(*stats.Oldest)) {
			stats.Oldest = item.Observed
		}
		switch {
		case r == 0:
			stats.Exhausted++
			if item.Reset == nil || !item.Reset.After(now) {
				stats.ResetUnknown++
				continue
			}
			if stats.NextReset == nil || item.Reset.Before(*stats.NextReset) {
				stats.NextReset = item.Reset
			}
			if !item.Reset.After(now.Add(time.Hour)) {
				stats.ResetHour++
			}
			if !item.Reset.After(now.Add(24 * time.Hour)) {
				stats.ResetDay++
			}
		case item.Available:
			stats.Available++
			if r <= 20 {
				stats.Low++
			}
		default:
			stats.Blocked++
		}
	}
	if n := len(remaining); n > 0 {
		sort.Float64s(remaining)
		stats.Mean /= float64(n)
		stats.Median = (remaining[(n-1)/2] + remaining[n/2]) / 2
	}
	return stats
}

func (c *accountOpsOAuthCapacity) html(zone *time.Location) string {
	if c.Unavailable != "" {
		return "<h2>OAuth 账号池概览</h2><p>" + html.EscapeString(c.Unavailable) + "</p>"
	}
	s := c.Stats
	conclusion := "请结合当前流量与下次重置时间判断是否需要补充账号。"
	if s.Available == 0 {
		conclusion = "当前没有确认可用的 OAuth 账号，请优先核查备用账号与调度状态。"
	} else if s.Low*2 >= s.Available {
		conclusion = "至少一半可用账号的周剩余额度不超过 20%，建议准备备用账号。"
	}
	if s.Unknown > 0 {
		conclusion += "存在额度未知账号，不能据此确认账号池充足。"
	}
	var b strings.Builder
	_, _ = b.WriteString(`<div style="font-family:Arial,sans-serif;max-width:720px;color:#172033"><h2>OAuth 账号池概览</h2><p>`)
	_, _ = b.WriteString(html.EscapeString(c.Scope))
	_, _ = b.WriteString("</p><p><strong>" + html.EscapeString(conclusion) + "</strong></p>")
	rows := [][2]string{
		{"剩余可用 OAuth 账号", fmt.Sprintf("%d / %d 个（周剩余 > 0 且账号状态允许调度）", s.Available, s.Total)},
		{"周剩余额度平均值 / 中位数", opsCapacityPercentiles(s)},
		{"可用账号中低余量", fmt.Sprintf("%d 个（0 < 周剩余 ≤ 20%%）", s.Low)},
		{"已耗尽 / 有余量但不可用 / 额度未知", fmt.Sprintf("%d / %d / %d 个", s.Exhausted, s.Blocked, s.Unknown)},
		{"有效周额度样本", fmt.Sprintf("%d / %d 个；%s", s.Total-s.Unknown, s.Total, opsCapacityCoverage(s))},
		{"耗尽账号预计重置", fmt.Sprintf("1 小时内 %d 个 / 24 小时内 %d 个；重置时间未知 %d 个", s.ResetHour, s.ResetDay, s.ResetUnknown)},
		{"最近一次预计重置", opsCapacityTime(s.NextReset, zone)},
		{"统计时间", c.At.In(zone).Format("2006-01-02 15:04:05 MST")},
		{"最早有效样本", opsCapacityTime(s.Oldest, zone)},
	}
	_, _ = b.WriteString(`<table style="width:100%;border-collapse:collapse">`)
	for _, row := range rows {
		_, _ = b.WriteString(`<tr><th style="text-align:left;padding:10px;border-bottom:1px solid #e2e8f0">` + html.EscapeString(row[0]) + `</th><td style="padding:10px;border-bottom:1px solid #e2e8f0">` + html.EscapeString(row[1]) + "</td></tr>")
	}
	_, _ = b.WriteString("</table>")
	if len(c.Groups) > 0 {
		_, _ = b.WriteString("<h3>触发账号所属业务分组</h3><ul>")
		for _, group := range c.Groups {
			g := group.Stats
			_, _ = b.WriteString("<li>" + html.EscapeString(group.Name) + fmt.Sprintf("：可用 %d/%d 个；周剩余均值 / 中位数 %s；未知 %d 个</li>", g.Available, g.Total, opsCapacityPercentiles(g), g.Unknown))
		}
		_, _ = b.WriteString("</ul><p>分组可以重叠，账号数不可相加；这里只统计分组内同平台、同额度类型账号。</p>")
	}
	_, _ = b.WriteString("<p style=\"font-size:13px;color:#526177\">均值和中位数按有效账号等权计算，包含已耗尽和有余量但不可用账号；未知数据不计入。有效样本最多保留 15 分钟，已越过重置时间的旧样本不视为恢复。可用数依据已保存的账号状态和已知短窗口限制，不包含实时并发、模型路由或全局调度策略判定。不同套餐额度不可等量换算。预计重置不保证届时可调度，24 小时计数包含 1 小时计数。</p></div><hr>")
	return b.String()
}

func opsCapacityPercentiles(s opsOAuthCapacityStats) string {
	if s.Total == s.Unknown {
		return "未知 / 未知（无有效样本）"
	}
	return fmt.Sprintf("%.1f%% / %.1f%%", s.Mean, s.Median)
}

func opsCapacityCoverage(s opsOAuthCapacityStats) string {
	if s.Total == 0 {
		return "覆盖率不适用"
	}
	return fmt.Sprintf("覆盖率 %.1f%%", 100*float64(s.Total-s.Unknown)/float64(s.Total))
}

func opsCapacityTime(at *time.Time, zone *time.Location) string {
	if at == nil {
		return "未知 / 暂无有效数据"
	}
	return at.In(zone).Format("2006-01-02 15:04:05 MST")
}
