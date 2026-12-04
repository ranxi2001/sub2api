package service

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
)

// A single report snapshot is shared across recipients/locales. Errors never
// suppress the original platform alert, and no raw error records are fetched.
func newOpsAlertErrorInsightsLoader(ctx context.Context, svc *OpsService, window OpsDashboardFilter) func() *OpsErrorInsights {
	return sync.OnceValue(func() *OpsErrorInsights {
		// The Errors-tab reader cannot express this internal dashboard scope.
		// Do not silently broaden it to all accounts.
		if svc == nil || window.OpenAIOAuthOnly {
			return nil
		}
		queryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		start, end := window.StartTime.UTC(), window.EndTime.UTC()
		insights, err := svc.GetErrorInsights(queryCtx, OpsErrorLogFilter{
			StartTime: &start, EndTime: &end, Platform: window.Platform, GroupID: window.GroupID, View: "all",
		})
		if err != nil {
			return nil
		}
		return insights
	})
}

var opsAlertMetadataPrivatePatterns = []*regexp.Regexp{
	regexp.MustCompile(`[^\s<>]*@[^\s<>]+`),
	regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`),
	regexp.MustCompile(`(?i)(?:[0-9a-f]{0,4}:){2,}[0-9a-f:.]*(?:%[a-z0-9_-]+)?`),
}

var opsReportAuthValue = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[^\s,;]+`)
var opsReportAuthHeader = regexp.MustCompile(`(?i)\b(?:authorization|cookie|set-cookie)\s*[:=].*`)

// For display metadata only, never error bodies, prompts or request payloads.
func opsAlertMetadataLabel(value string) string {
	return opsReportSafeText(value, 80)
}

func opsReportSafeText(value string, limit int) string {
	value = opsReportAuthValue.ReplaceAllString(value, "[redacted]")
	value = opsReportAuthHeader.ReplaceAllString(value, "[redacted]")
	value = logredact.RedactText(value, "api_key", "authorization", "cookie", "secret", "token")
	value = strings.ReplaceAll(redactContentModerationSecrets(value), "[已脱敏]", "[redacted]")
	for _, pattern := range opsAlertMetadataPrivatePatterns {
		value = pattern.ReplaceAllString(value, "[redacted]")
	}
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) > limit {
		value = string(runes[:limit]) + "…"
	}
	return value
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
