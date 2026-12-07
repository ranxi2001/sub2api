package service

import (
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The email is a digest. Exact-window links lead to the complete admin report.
// Only observed record counts are summarized; no request-failure rate or root
// cause is inferred from status codes or truncated provider messages.
func opsErrorReportDetailsHTML(data *OpsErrorInsights, locale string) string {
	tr := func(en, zh string) string {
		if normalizeNotificationLocale(locale) == notificationEmailLocaleChinese {
			return zh
		}
		return en
	}
	esc := html.EscapeString
	share := func(count int64) float64 {
		if data.Total <= 0 {
			return 0
		}
		return 100 * float64(count) / float64(data.Total)
	}
	var out strings.Builder
	_, _ = out.WriteString(`<div style="max-width:720px;margin:16px auto;font-family:Arial,sans-serif;color:#1e293b;line-height:1.6">`)
	fmt.Fprintf(&out, `<div style="padding:20px 24px;background:#f0fdfa;border:1px solid #ccfbf1;border-radius:12px"><p style="margin:0;font-size:12px;color:#0f766e">%s</p><p style="margin:4px 0 8px;font-size:28px;font-weight:700">%s <span style="font-size:13px;font-weight:400;color:#64748b">%s</span></p>`, tr("ERROR RECORD DIGEST", "错误记录摘要"), opsErrorReportCount(data.Total), tr("records in this window", "条 · 当前时间窗"))
	for _, item := range []struct {
		label   string
		buckets []OpsErrorInsightBucket
	}{
		{tr("Leading error", "集中错误"), data.Types}, {tr("Leading account", "主要账号"), data.Accounts},
	} {
		var top *OpsErrorInsightBucket
		for i := range item.buckets {
			bucket := &item.buckets[i]
			if bucket.Key != "__other__" && (top == nil || bucket.Count > top.Count) {
				top = bucket
			}
		}
		if top == nil {
			continue
		}
		label := top.Label
		if item.label == tr("Leading error", "集中错误") {
			label = opsErrorReportTypeLabel(top.Key, label, locale)
		}
		if top.Key == "" {
			label = tr("Not recorded / unassigned", "未记录 / 无归属")
		}
		fmt.Fprintf(&out, `<p style="margin:4px 0;font-size:13px;overflow-wrap:anywhere"><span style="color:#64748b">%s</span> · <strong>%s</strong> · %s / %.1f%%</p>`, item.label, esc(label), opsErrorReportCount(top.Count), share(top.Count))
	}
	_, _ = out.WriteString(`</div>`)
	fmt.Fprintf(&out, `<p style="margin:10px 0 18px;font-size:12px;color:#64748b">%s</p>`, tr("Shares describe error records, not request failure rates. Unknown/recovered observations are neither successes nor failures.", "占比为错误记录分布，不是请求失败率。未知 / 已恢复观察既非成功也非失败。"))
	rows := append([]OpsErrorInsightDetail(nil), data.Details...)
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Count > rows[j].Count })
	if len(rows) > 3 {
		rows = rows[:3]
	}
	fmt.Fprintf(&out, `<p style="margin:0 0 8px;font-size:14px;font-weight:700">%s</p>`, tr("Top 3 recorded issues", "重点错误 · 记录最多的 3 项"))
	for _, row := range rows {
		class, hint := opsErrorClassText(row.Class, locale)
		code := row.Code
		if code == "" {
			code = tr("Not recorded", "未记录")
		}
		if row.CodeSource == "record_type" {
			code += tr(" (record type)", "（记录类型）")
		}
		account := row.AccountName
		if account == "" {
			account = tr("Account unavailable / unassigned", "账号名称不可用 / 无归属")
		}
		if row.AccountID != nil {
			account += fmt.Sprintf(" (#%d)", *row.AccountID)
		}
		status := func(value *int) string {
			if value == nil {
				return "—"
			}
			return strconv.Itoa(*value)
		}
		reason := row.Reason
		if reason == "" {
			reason = tr("Safe reason not recorded; review required", "未记录可安全展示的原因；根因待核")
		}
		fmt.Fprintf(&out, `<div style="padding:14px 0;border-bottom:1px solid #e2e8f0;overflow-wrap:anywhere"><p style="margin:0;font-size:13px"><strong>%s</strong> <span style="color:#0f766e;font-weight:700"> · %s / %.1f%%</span></p>`, esc(code), opsErrorReportCount(row.Count), share(row.Count))
		fmt.Fprintf(&out, `<p style="margin:5px 0;font-size:12px;color:#64748b">%s · %s · %s · %s · HTTP %s / %s</p>`, esc(account), esc(row.GroupName), esc(row.Model), esc(row.Platform), status(row.ClientStatus), status(row.UpstreamStatus))
		fmt.Fprintf(&out, `<p style="margin:5px 0;font-size:13px">%s</p><p style="margin:5px 0;font-size:12px;color:#64748b">%s · %s</p>`, esc(reason), esc(class), esc(hint))
		if row.URL != "" {
			fmt.Fprintf(&out, `<a href="%s" style="font-size:12px;color:#0f766e;text-decoration:none">%s →</a>`, esc(row.URL), tr("View matching records", "查看对应记录"))
		}
		_, _ = out.WriteString(`</div>`)
	}
	if data.ReportURL != "" {
		fmt.Fprintf(&out, `<p style="margin:20px 0"><a href="%s" style="display:inline-block;padding:10px 18px;border-radius:8px;background:#0f766e;color:#fff;font-size:13px;text-decoration:none">%s →</a></p>`, esc(data.ReportURL), tr("Open full report", "查看完整报表"))
	}
	fmt.Fprintf(&out, `<p style="font-size:11px;color:#94a3b8;margin:8px 0">%s</p>`, tr("Top 3 only; additional groups, distributions and first/last timestamps are in the full report. Reasons are redacted, not confirmed root causes. Names are current metadata; historical supplier attribution is unknown. HTTP: client / upstream; — means not recorded / N/A.", "此处仅展示前三项，其余分组、分布及首次 / 最近时间见完整报表。原因已脱敏，不代表已证实根因；名称为当前元数据，历史供应商归属未知。HTTP 为客户端 / 上游；— 表示未记录或不适用。"))
	switch data.BalanceMode {
	case "hide":
		fmt.Fprintf(&out, `<p style="font-size:11px;color:#94a3b8;margin:4px 0">%s</p>`, tr("Local user-balance rejections are hidden.", "已隐藏本站用户余额不足记录。"))
	case "collapse":
		fmt.Fprintf(&out, `<p style="font-size:11px;color:#94a3b8;margin:4px 0">%s</p>`, tr("Counts include records before visual balance-error collapse.", "计数包含余额错误折叠前的全部记录。"))
	}
	if data.StartTime != nil && data.EndTime != nil {
		fmt.Fprintf(&out, `<p style="font-size:11px;color:#94a3b8;margin:4px 0;overflow-wrap:anywhere">[%s, %s) UTC</p>`, data.StartTime.UTC().Format(time.RFC3339Nano), data.EndTime.UTC().Format(time.RFC3339Nano))
	}
	_, _ = out.WriteString(`</div>`)
	return out.String()
}

func opsErrorReportCount(value int64) string {
	s := strconv.FormatInt(value, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func opsErrorReportTypeLabel(key, fallback, locale string) string {
	labels := map[string][2]string{
		"upstream_error":            {"Upstream error", "上游返回错误"},
		"model_not_found":           {"Model unavailable", "模型不可用"},
		"api_error":                 {"API error", "接口错误"},
		"invalid_request_error":     {"Invalid request", "请求参数错误"},
		"rate_limit_error":          {"Rate limited", "请求受限"},
		"service_unavailable":       {"Service unavailable", "服务暂不可用"},
		"service_unavailable_error": {"Service unavailable", "服务暂不可用"},
		"permission_error":          {"Permission denied", "权限不足"},
		"transport_error":           {"Transport error", "传输中断"},
	}
	if labels, ok := labels[key]; ok {
		if normalizeNotificationLocale(locale) == notificationEmailLocaleChinese {
			return labels[1] + " · " + key
		}
		return labels[0] + " · " + key
	}
	return fallback
}
