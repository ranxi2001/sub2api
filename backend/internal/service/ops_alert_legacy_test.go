//go:build unit

package service

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// Retained only for baseline render fixtures and report compatibility tests.
// The production alert path must not use these legacy subset statistics.
type opsAlertPlatformResult struct {
	rows      []OpsAlertPlatformStats
	available bool
}

func (r opsAlertPlatformResult) summary(rule *OpsAlertRule, filter OpsDashboardFilter, locale string) (headline, body string) {
	tr := func(en, zh string) string {
		if locale == notificationEmailLocaleChinese {
			return zh
		}
		return en
	}
	window := fmt.Sprintf("[%s, %s) UTC", filter.StartTime.UTC().Format(time.DateTime), filter.EndTime.UTC().Format(time.DateTime))
	if !r.available {
		return "", "<h3>" + tr("Platform statistics unavailable", "平台统计不可用") + "</h3><p>" + window + "</p>"
	}
	if len(r.rows) == 0 {
		return "", "<h3>" + tr("Platform health: no samples", "平台健康状态：无样本") + "</h3><p>" + window + "</p>"
	}
	// A display threshold only. Rule evaluation and notification cadence do not use it.
	const minSamples = 5
	var alerts []string
	var alertsHTML, otherHTML strings.Builder
	var total OpsAlertPlatformStats
	for _, row := range r.rows {
		n := row.Succeeded + row.Failed
		label := ChannelMonitorV2PlatformLabel(row.Platform)
		switch row.Platform {
		case PlatformOpenAI:
			label = "GPT/OpenAI"
		case PlatformAnthropic:
			label = "Claude/Anthropic"
		case "":
			label = tr("Unknown platform", "未知平台")
		}
		status := tr("Within threshold", "正常")
		rate := "—"
		if n > 0 {
			rate = fmt.Sprintf("%.2f%%", 100*float64(row.Failed)/float64(n))
		}
		abnormal := false
		switch {
		case n == 0 && row.Unknown == 0:
			status = tr("No samples", "无样本")
		case n == 0:
			status = tr("Unknown outcome", "终态未知")
		case n < minSamples:
			status = tr("Insufficient samples", "样本不足")
		default:
			numerator := row.Failed
			if rule.MetricType == "success_rate" {
				numerator = row.Succeeded
			}
			if compareMetric(100*float64(numerator)/float64(n), rule.Operator, rule.Threshold) {
				status = tr("Abnormal", "异常")
				alerts = append(alerts, label)
				abnormal = true
			} else if row.Unknown > 0 {
				status = tr("Known outcomes within threshold", "已知样本未达阈值")
			}
		}
		dest := &otherHTML
		color := "#475569"
		if abnormal {
			dest = &alertsHTML
			color = "#b42318"
		}
		fmt.Fprintf(dest, `<tr><th scope="row" align="left">%s</th><td style="color:%s"><strong>%s</strong></td><td>%d</td><td>%d</td><td>%s</td><td>%d</td></tr>`,
			html.EscapeString(label), color, status, n, row.Failed, rate, row.Unknown)
		total.Succeeded += row.Succeeded
		total.Failed += row.Failed
		total.Unknown += row.Unknown
	}
	title := tr("Platform health", "平台健康状态")
	if len(alerts) > 0 {
		headline = tr("Abnormal: ", "异常平台：") + strings.Join(alerts, ", ")
		title = headline
	}
	var out strings.Builder
	fmt.Fprintf(&out, `<h3 style="margin:8px 0">%s</h3><p style="font-size:13px">%s</p><table cellspacing="0" cellpadding="5" style="width:100%%;border-collapse:collapse;font-size:13px;text-align:left"><thead><tr style="background:#eef2f6">`, html.EscapeString(title), window)
	for _, header := range []string{tr("Platform", "平台"), tr("Status", "状态"), tr("Counted", "请求"), tr("Failed", "失败"), tr("Error rate", "错误率"), tr("Unknown", "终态未知")} {
		fmt.Fprintf(&out, `<th scope="col">%s</th>`, header)
	}
	_, _ = out.WriteString("</tr></thead><tbody>")
	_, _ = out.WriteString(alertsHTML.String())
	_, _ = out.WriteString(otherHTML.String())
	_, _ = out.WriteString("</tbody></table>")
	fmt.Fprintf(&out, "<p>"+tr("Total: %d failed / %d known requests, %d unknown.", "合计：失败 %d / 已知终态 %d，另有 %d 个终态未知。")+"</p>", total.Failed, total.Succeeded+total.Failed, total.Unknown)
	fmt.Fprintf(&out, "<p>"+tr("Threshold: %s %s %g%% with at least %d known requests per platform.", "判定条件：%s %s %g%%，每个平台至少 %d 个已知终态请求。")+"</p>", html.EscapeString(rule.MetricType), html.EscapeString(rule.Operator), rule.Threshold, minSamples)
	_, _ = out.WriteString("<p>" + tr("Counted = successes + final failures, including in-stream failures. Unknown outcomes, business limits and client cancellations are excluded. Attribution uses the recorded usage platform, then the selected account or logged routing platform. The trigger uses the existing SLA overview.", "计入请求为成功和最终失败之和，含流内失败。终态未知、业务限制及客户端取消不计入分母。跨协议按用量记录的平台归属，缺失时依次取所选账号平台和错误日志的路由平台。触发值沿用原 SLA 总览。") + "</p>")
	return headline, out.String()
}

// Presentation only: counts, ranking, unassigned and tail buckets come directly
// from the same OpsErrorInsights object consumed by ErrorRequestInsights.vue.
func opsAlertErrorInsightsHTML(insights *OpsErrorInsights, window OpsDashboardFilter, locale string) string {
	tr := func(en, zh string) string {
		if normalizeNotificationLocale(locale) == notificationEmailLocaleChinese {
			return zh
		}
		return en
	}
	var out strings.Builder
	_, _ = out.WriteString("<h3>" + tr("Error records by account", "按账号统计错误记录") + "</h3>")
	fmt.Fprintf(&out, "<p>[%s, %s) UTC</p>", window.StartTime.UTC().Format(time.RFC3339Nano), window.EndTime.UTC().Format(time.RFC3339Nano))
	if insights == nil {
		_, _ = out.WriteString("<p>" + tr("Error report unavailable; account attribution requires review.", "错误报表不可用；账号归因待核。") + "</p>")
		return out.String()
	}
	fmt.Fprintf(&out, "<p>%s: %s</p>", tr("Site", "站点"), html.EscapeString(insights.SiteName))
	if insights.Total > 0 && len(insights.Details) > 0 {
		_, _ = out.WriteString(opsErrorReportDetailsHTML(insights, locale))
		return out.String()
	}
	if insights.Total == 0 {
		_, _ = out.WriteString("<p>" + tr("No matching error records. This does not establish account health.", "无匹配错误记录，不能据此认定账号健康。") + "</p>")
		return out.String()
	}
	fmt.Fprintf(&out, "<p>"+tr("Error samples: %d. Shares below are shares of error records, NOT request failure rates.", "错误样本：%d。以下占比为错误记录分布，不是请求失败率。")+"</p>", insights.Total)
	_, _ = out.WriteString("<p>" + tr("Same filters and balance setting as the Errors report; account names are current metadata. Historical supplier attribution is unknown. These are error records, not physical-attempt counts or final business outcomes; do not add them to platform totals.", "沿用错误记录报表的筛选和余额设置；账号名称为当前元数据，历史供应商归属未知。此处为错误记录数，不是物理尝试数或最终业务结果，不能与平台总览相加。") + "</p>")
	switch insights.BalanceMode {
	case "hide":
		_, _ = out.WriteString("<p>" + tr("Local user-balance errors are hidden, as in the report.", "与报表一致，隐藏本站用户余额不足记录。") + "</p>")
	case "collapse":
		_, _ = out.WriteString("<p>" + tr("Counts include all samples before visual collapse of local user-balance errors.", "计数包含本站用户余额不足记录在界面折叠前的全部样本。") + "</p>")
	}
	_, _ = out.WriteString(`<table cellspacing="0" cellpadding="5"><thead><tr>`)
	for _, header := range []string{tr("Account (current name; ID)", "账号（当前名称；编号）"), tr("Error records", "错误记录"), tr("Share of error samples", "错误样本占比")} {
		fmt.Fprintf(&out, "<th>%s</th>", header)
	}
	_, _ = out.WriteString("</tr></thead><tbody>")
	for _, bucket := range insights.Accounts {
		label := opsAlertMetadataLabel(bucket.Label)
		switch bucket.Key {
		case "":
			label = tr("Unassigned account", "无账号归属")
		case "__other__":
			label = tr("Other accounts (outside Top 10)", "其他账号（前 10 名以外）")
		default:
			if label == "" || label == bucket.Key {
				label = tr("Account name unavailable", "账号名称不可用")
			}
			label += " (#" + opsAlertMetadataLabel(bucket.Key) + ")"
		}
		fmt.Fprintf(&out, "<tr><td>%s</td><td>%d</td><td>%.1f%%</td></tr>", html.EscapeString(label), bucket.Count, 100*float64(bucket.Count)/float64(insights.Total))
	}
	_, _ = out.WriteString("</tbody></table><p>" + tr("Top 10 assigned accounts ranked by error-record count; unassigned and remaining counts are separate. Review the error report before taking action on an account.", "按错误记录数列出前 10 个已归属账号；无归属与剩余数量单列。处置账号前请核对错误报表。") + "</p>")
	return out.String()
}

func buildOpsAlertEmailBody(rule *OpsAlertRule, event *OpsAlertEvent) string {
	if rule == nil || event == nil {
		return ""
	}
	metric := strings.TrimSpace(rule.MetricType)
	value := "-"
	threshold := fmt.Sprintf("%.2f", rule.Threshold)
	if event.MetricValue != nil {
		value = fmt.Sprintf("%.2f", *event.MetricValue)
	}
	if event.ThresholdValue != nil {
		threshold = fmt.Sprintf("%.2f", *event.ThresholdValue)
	}
	return fmt.Sprintf(`
<h2>Ops Alert</h2>
<p><b>Rule</b>: %s</p>
<p><b>Severity</b>: %s</p>
<p><b>Status</b>: %s</p>
<p><b>Metric</b>: %s %s %s</p>
<p><b>Fired at</b>: %s</p>
<p><b>Description</b>: %s</p>
`,
		htmlEscape(rule.Name),
		htmlEscape(rule.Severity),
		htmlEscape(event.Status),
		htmlEscape(metric),
		htmlEscape(rule.Operator),
		htmlEscape(fmt.Sprintf("%s (threshold %s)", value, threshold)),
		event.FiredAt.Format(time.RFC3339),
		htmlEscape(event.Description),
	)
}
