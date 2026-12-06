package service

import (
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
)

func opsErrorReportDetailsHTML(data *OpsErrorInsights, locale string) string {
	tr := func(en, zh string) string {
		if normalizeNotificationLocale(locale) == notificationEmailLocaleChinese {
			return zh
		}
		return en
	}
	var out strings.Builder
	if data.StartTime != nil && data.EndTime != nil {
		fmt.Fprintf(&out, "<p>[%s, %s) UTC</p>", data.StartTime.UTC().Format(time.RFC3339Nano), data.EndTime.UTC().Format(time.RFC3339Nano))
	}
	fmt.Fprintf(&out, "<p>"+tr("%d error-record samples; percentages are shares of these records, NOT request failure rates. Independent request totals and physical-attempt counts are unavailable in this report. Do not add these counts to platform outcomes.", "%d 条错误记录样本；占比是记录分布，不是请求失败率。本报表不提供独立请求总量或物理尝试次数，不能与平台终态计数相加。")+"</p>", data.Total)
	_, _ = out.WriteString("<p>" + tr("Top 10 assigned known-error groups, plus up to 3 unassigned and 3 unknown groups, ranked by count. Unknown/recovered observations are neither successes nor failures. Names are current metadata joined to recorded account/group IDs; historical supplier attribution is unknown.", "按次数列出前 10 个已归属已知错误组，另列最多 3 个无归属组及 3 个未知组。未知/已恢复观察既非成功也非失败。名称为记录的账号/分组 ID 对应的当前元数据；历史供应商归属未知。") + "</p>")
	switch data.BalanceMode {
	case "hide":
		_, _ = out.WriteString("<p>" + tr("Local user-balance rejections are hidden, matching the report setting.", "与报表设置一致，隐藏本站用户余额不足记录。") + "</p>")
	case "collapse":
		_, _ = out.WriteString("<p>" + tr("Counts include records before visual balance-error collapse.", "计数包含余额错误在界面折叠前的全部记录。") + "</p>")
	}
	if len(data.Types) > 0 {
		_, _ = out.WriteString("<p>" + tr("Error types (record counts): ", "错误类型（记录数）："))
		for i, bucket := range data.Types {
			if i > 0 {
				_, _ = out.WriteString("; ")
			}
			label := bucket.Label
			switch bucket.Key {
			case "__other__":
				label = tr("Other", "其他")
			case "":
				label = tr("Not recorded", "未记录")
			}
			fmt.Fprintf(&out, "%s: %d", html.EscapeString(label), bucket.Count)
		}
		_, _ = out.WriteString("</p>")
	}
	_, _ = out.WriteString(`<table cellspacing="0" cellpadding="5" style="border-collapse:collapse;font-size:12px"><thead><tr>`)
	for _, header := range []string{tr("Platform / group / account", "平台 / 分组 / 账号"), tr("Model", "模型"), tr("Client / upstream HTTP", "客户端 / 上游 HTTP"), tr("Code / reported reason", "错误码 / 返回原因"), tr("Count / share", "次数 / 占比"), tr("First / last (UTC)", "首次 / 最近（UTC）"), tr("Review", "核对入口")} {
		fmt.Fprintf(&out, "<th>%s</th>", header)
	}
	_, _ = out.WriteString("</tr></thead><tbody>")
	status := func(code *int) string {
		if code == nil {
			return tr("Not recorded / N/A", "未记录 / 不适用")
		}
		return strconv.Itoa(*code)
	}
	name := func(label string, id *int64, missing string) string {
		if label == "" {
			label = missing
		}
		if id != nil {
			label += fmt.Sprintf(" (#%d)", *id)
		}
		return html.EscapeString(label)
	}
	for _, row := range data.Details {
		class, hint := opsErrorClassText(row.Class, locale)
		reason := row.Reason
		if reason == "" {
			reason = tr("Safe reason not recorded; root cause requires review", "未记录可安全展示的原因；根因待核")
		}
		code := row.Code
		if code == "" {
			code = tr("Not recorded", "未记录")
		}
		if row.CodeSource == "record_type" {
			code += " (" + tr("record type; business code not recorded", "记录类型；未记录业务错误码") + ")"
		}
		platform := row.Platform
		if platform == "" {
			platform = tr("Unknown platform", "未知平台")
		}
		model := row.Model
		if model == "" {
			model = tr("Not recorded", "未记录")
		}
		fmt.Fprintf(&out, "<tr><td>%s<br>%s<br>%s</td><td>%s</td><td>%s / %s</td><td>%s<br>%s<br>%s</td><td>%d / %.1f%%", html.EscapeString(platform), name(row.GroupName, row.GroupID, tr("Unassigned group", "无分组归属")), name(row.AccountName, row.AccountID, tr("Account name unavailable / unassigned", "账号名称不可用 / 无归属")), html.EscapeString(model), status(row.ClientStatus), status(row.UpstreamStatus), html.EscapeString(code), html.EscapeString(class), html.EscapeString(reason), row.Count, 100*float64(row.Count)/float64(data.Total))
		if row.Count < 5 {
			_, _ = out.WriteString("<br>" + tr("Low sample count", "样本较少"))
		}
		fmt.Fprintf(&out, "</td><td>%s<br>%s</td><td>", row.FirstSeen.UTC().Format(time.RFC3339Nano), row.LastSeen.UTC().Format(time.RFC3339Nano))
		if row.URL != "" {
			fmt.Fprintf(&out, `<a href="%s">%s</a><br>`, html.EscapeString(row.URL), tr("Matching error records", "对应错误记录"))
		} else {
			_, _ = out.WriteString(tr("Frontend URL unavailable", "前端地址不可用"))
		}
		_, _ = out.WriteString(html.EscapeString(hint) + "</td></tr>")
	}
	_, _ = out.WriteString("</tbody></table>")
	for _, tail := range data.Tails {
		fmt.Fprintf(&out, "<p>%s: %s — %d</p>", tr("Remaining records outside displayed groups", "未显示分组中的剩余记录"), html.EscapeString(opsErrorTailLabel(tail.Key, locale)), tail.Count)
	}
	if data.ReportURL != "" {
		fmt.Fprintf(&out, `<p><a href="%s">%s</a></p>`, html.EscapeString(data.ReportURL), tr("All records in this fixed window (admin login required)", "此固定时间窗的全部记录（需管理员登录）"))
	}
	_, _ = out.WriteString("<p>" + tr("Reported reasons are redacted and truncated, not confirmed root causes. Missing legacy stream HTTP status is not reconstructed. Account IDs identify recorded attribution, not the final successful account. Links retain this UTC [start,end) window and balance scope; retention, late arrivals or renamed metadata can change a later view. The mail snapshot is not a live request-outcome reconciliation.", "返回原因经过脱敏截断，不代表已证实根因。不重建历史流式 HTTP 状态。账号 ID 表示记录归属，不表示最终成功账号。链接保留此 UTC [start,end) 时间窗及余额筛选；保留期、迟到记录或名称变更可能影响后续查看。邮件快照不是实时请求终态对账。") + "</p>")
	return out.String()
}

func opsErrorTailLabel(key, locale string) string {
	zh := normalizeNotificationLocale(locale) == notificationEmailLocaleChinese
	switch key {
	case "unknown":
		if zh {
			return "未知/已恢复观察"
		}
		return "unknown / recovered observations"
	case "unassigned":
		if zh {
			return "无账号归属"
		}
		return "unassigned accounts"
	default:
		if zh {
			return "已归属错误"
		}
		return "assigned errors"
	}
}
