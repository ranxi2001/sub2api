package service

import (
	"fmt"
	"html"
	"math"
	"sort"
	"strings"
	"time"
)

// Operations alerts have one Chinese presentation and one report snapshot.
// Error-record counts are never used as a request-rate denominator.
func opsAlertDigest(rule *OpsAlertRule, event *OpsAlertEvent, window OpsDashboardFilter, data *OpsErrorInsights) (string, string) {
	var out strings.Builder
	esc := html.EscapeString
	zone := time.FixedZone("北京时间", 8*60*60)
	windowLabel := window.StartTime.In(zone).Format("2006-01-02 15:04") + " — " + window.EndTime.In(zone).Format("2006-01-02 15:04") + "（北京时间）"
	site := ""
	if data != nil {
		site = opsAlertMetadataLabel(data.SiteName)
	}
	fmt.Fprintf(&out, `<p style="margin:0 0 5px;font-weight:700;color:#0f172a">%s</p><p style="margin:0 0 18px;font-size:12px;color:#64748b">%s</p>`, esc(site), esc(windowLabel))
	if event != nil && event.Status == "resolved" {
		_, _ = out.WriteString(`<p style="color:#15803d;font-weight:700">告警已恢复</p>`)
	}
	metric, value, condition := opsAlertDigestMetric(rule, event)
	fmt.Fprintf(&out, `<table role="presentation" style="width:100%%;background:#fff7ed;border:1px solid #fed7aa;border-radius:10px"><tr><td style="padding:16px 20px"><div style="font-size:12px;color:#9a3412">%s</div><div style="font-size:28px;font-weight:700;color:#9a3412;margin:4px 0">%s</div><div style="font-size:12px;color:#64748b">%s</div></td></tr></table>`, esc(metric), esc(value), esc(condition))
	headline := "监控指标异常"
	if rule != nil && rule.Name != "" {
		headline = opsAlertMetadataLabel(rule.Name)
	}
	if data == nil {
		if rule == nil || rule.MetricType == "success_rate" || rule.MetricType == "error_rate" {
			_, _ = out.WriteString(`<p style="margin:20px 0">账号与分组明细暂时不可用，请打开运维错误报表核对。</p>`)
		} else {
			_, _ = out.WriteString(`<p style="margin:20px 0">请在运维监控中查看该指标的变化与相关实例。</p>`)
		}
		return headline, out.String()
	}
	rows := make([]OpsErrorInsightDetail, 0, len(data.Details))
	var observations int64
	for _, row := range data.Details {
		if row.Class == "unknown" {
			observations += row.Count
			continue
		}
		rows = append(rows, row)
	}
	for _, tail := range data.Tails {
		if tail.Key == "unknown" {
			observations += tail.Count
		}
	}
	// Match the current report's priority: actionable records before client
	// rejections, then descending count. Do not mutate the shared component data.
	sort.SliceStable(rows, func(i, j int) bool {
		client := func(class string) bool { return class == "request" || class == "canceled" }
		if client(rows[i].Class) != client(rows[j].Class) {
			return !client(rows[i].Class)
		}
		return rows[i].Count > rows[j].Count
	})
	const maxIssues = 6
	if len(rows) > maxIssues {
		rows = rows[:maxIssues]
	}
	fmt.Fprintf(&out, `<h3 style="font-size:16px;margin:22px 0 6px;color:#0f172a">需要关注的账号与分组</h3><p style="margin:0 0 14px;font-size:12px;color:#64748b">与运维错误报表同源；当前窗口共 %s 条错误记录。</p>`, opsErrorReportCount(data.Total))
	if len(rows) == 0 {
		_, _ = out.WriteString(`<p>当前没有可列出的账号／分组错误明细；请查看完整报表。</p>`)
	}
	for i, row := range rows {
		account := opsAlertDigestEntity(row.AccountName, row.AccountID, "未记录账号")
		group := opsAlertDigestEntity(row.GroupName, row.GroupID, "未记录分组")
		problem, action := opsAlertDigestProblem(row)
		if i == 0 {
			headline = opsReportSafeText(group, 32) + " · " + problem
		}
		fmt.Fprintf(&out, `<table role="presentation" style="width:100%%;margin:10px 0;border:1px solid #e2e8f0;border-radius:10px;table-layout:fixed"><tr><td style="padding:14px 16px;overflow-wrap:anywhere"><div style="font-size:14px;font-weight:700;color:#0f172a">%s</div><div style="margin:5px 0;font-size:12px;color:#475569">分组：%s</div><div style="margin:8px 0;font-size:14px;color:#b42318;font-weight:700">%s <span style="font-size:12px;white-space:nowrap">· %s 条记录</span></div><div style="font-size:12px;color:#475569">%s</div>`, esc(account), esc(group), esc(problem), opsErrorReportCount(row.Count), esc(action))
		if model := opsAlertMetadataLabel(row.Model); model != "" {
			fmt.Fprintf(&out, `<div style="margin-top:6px;font-size:12px;color:#64748b">模型：%s</div>`, esc(model))
		}
		if row.URL != "" {
			fmt.Fprintf(&out, `<div style="margin-top:8px"><a style="font-size:12px;color:#0369a1" href="%s">查看这组错误 →</a></div>`, esc(row.URL))
		}
		_, _ = out.WriteString(`</td></tr></table>`)
	}
	if observations > 0 {
		fmt.Fprintf(&out, `<p style="font-size:12px;color:#64748b">另有 %s 条终态未知／已恢复观察，未列入上面的处理清单。</p>`, opsErrorReportCount(observations))
	}
	if data.ReportURL != "" {
		fmt.Fprintf(&out, `<p style="margin:20px 0"><a href="%s" style="display:inline-block;padding:11px 18px;background:#0f172a;border-radius:7px;color:#fff;text-decoration:none;font-size:13px">打开完整运维报表 →</a></p>`, esc(data.ReportURL))
	}
	_, _ = out.WriteString(`<p style="font-size:11px;line-height:1.7;color:#64748b">最多展示 6 项，数量是错误记录数，不是请求失败率。原因与建议依据已记录的错误；账号和分组名称为当前名称。</p>`)
	return headline, out.String()
}

func opsAlertDigestEntity(name string, id *int64, missing string) string {
	name = opsAlertMetadataLabel(name)
	if name == "" {
		name = missing
	}
	if id != nil {
		name += fmt.Sprintf("（#%d）", *id)
	}
	return name
}

func opsAlertDigestMetric(rule *OpsAlertRule, event *OpsAlertEvent) (label, value, condition string) {
	label, value, condition = "触发指标", "暂无数值", "请查看运维告警规则。"
	if rule == nil {
		return
	}
	labels := map[string]string{"success_rate": "请求成功率", "error_rate": "请求失败率", "upstream_error_rate": "上游错误率", "p99_latency_ms": "P99 响应耗时", "p95_latency_ms": "P95 响应耗时", "cpu_usage_percent": "CPU 使用率", "memory_usage_percent": "内存使用率", "concurrency_queue_depth": "并发排队数", "account_temp_unscheduled_count": "临时不可调度账号数"}
	if translated := labels[rule.MetricType]; translated != "" {
		label = translated
	}
	unit := ""
	if strings.HasSuffix(rule.MetricType, "_rate") || strings.HasSuffix(rule.MetricType, "_percent") {
		unit = "%"
	} else if strings.HasSuffix(rule.MetricType, "_ms") {
		unit = " ms"
	}
	threshold := rule.Threshold
	if event != nil && event.ThresholdValue != nil {
		threshold = *event.ThresholdValue
	}
	condition = fmt.Sprintf("告警条件：%s %s %.2f%s", label, rule.Operator, threshold, unit)
	if event == nil || event.MetricValue == nil || math.IsNaN(*event.MetricValue) || math.IsInf(*event.MetricValue, 0) {
		return
	}
	observed := *event.MetricValue
	if rule.MetricType == "success_rate" {
		label = "请求失败率（告警触发口径）"
		value = fmt.Sprintf("%.2f%%", 100-observed)
		condition += fmt.Sprintf("；本次成功率 %.2f%%", observed)
	} else {
		value = fmt.Sprintf("%.2f%s", observed, unit)
	}
	return
}

// Translate explicit diagnostics, not HTTP statuses into assumed root causes.
// Unrecognized vendor text remains in the linked, redacted source report.
func opsAlertDigestProblem(row OpsErrorInsightDetail) (string, string) {
	reason := strings.ToLower(row.Reason)
	switch {
	case strings.Contains(reason, "account eligibility changed"):
		return "账号可调度状态发生变化", "检查账号调度状态、并发占用和分组绑定。"
	case strings.Contains(reason, "no available accounts") || strings.Contains(reason, "no eligible") || strings.Contains(reason, "no schedulable"):
		return "未选到可用账号", "检查该分组可用账号、模型支持和限流状态。"
	case strings.TrimSpace(reason) == "service temporarily unavailable":
		return "服务暂时不可用", "查看对应记录的故障阶段；尚不能确定具体原因。"
	case strings.Contains(reason, "context_length_exceeded") || strings.Contains(reason, "prompt is too long"):
		return "请求上下文超过限制", "核对客户端上下文长度和目标模型限制。"
	case strings.Contains(reason, "concurrency limit"):
		return "上游并发达到限制", "检查供应账号的并发上限和当前占用。"
	case strings.Contains(reason, "insufficient balance") || strings.Contains(reason, "balance exhausted"):
		return "余额不足", "核对错误所属账号的钱包与 Key 额度，再决定是否充值。"
	case strings.Contains(reason, "quota") && (strings.Contains(reason, "exhausted") || strings.Contains(reason, "exceeded")):
		return "使用额度已达限制", "核对账号套餐或 Key 限额及下一次重置时间。"
	}
	label, _ := opsErrorClassText(row.Class, notificationEmailLocaleChinese)
	action := "打开对应记录，核对具体原因与请求终态。"
	switch row.Class {
	case "provider":
		action = "核对供应账号的额度、凭据和上游返回原因。"
	case "platform":
		action = "检查本站路由、调度和依赖服务。"
	case "request":
		action = "核对客户端参数、模型权限和使用额度。"
	case "canceled":
		action = "核对客户端取消情况；不能据此停用供应账号。"
	case "stream_error":
		action = "核对流内错误和结束事件，HTTP 200 不能证明请求成功。"
	}
	if row.ClientStatus != nil {
		label += fmt.Sprintf(" · HTTP %d", *row.ClientStatus)
	}
	return label, action
}

func previewOpsAlertDigest() (string, string) {
	start := time.Date(2026, 12, 4, 8, 24, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)
	account, group, status := int64(42), int64(7), 503
	value := 90.34
	data := &OpsErrorInsights{SiteName: "示例站点", Total: 122, Details: []OpsErrorInsightDetail{
		{AccountID: &account, AccountName: "示例 GPT 账号", GroupID: &group, GroupName: "GPT 标准组", Model: "gpt-example", Reason: "Account eligibility changed; please retry with complete context", Class: "platform", Count: 100, ClientStatus: &status},
		{GroupID: &group, GroupName: "GPT 标准组", Reason: "Service temporarily unavailable", Class: "platform", Count: 22, ClientStatus: &status},
	}}
	return opsAlertDigest(&OpsAlertRule{MetricType: "success_rate", Operator: "<", Threshold: 95}, &OpsAlertEvent{MetricValue: &value}, OpsDashboardFilter{StartTime: start, EndTime: end}, data)
}
