package service

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var opsReportCodePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)
var opsReportQuotedText = regexp.MustCompile("\"[^\"]*\"|'[^']*'|`[^`]*`")
var opsReportPayloadStart = regexp.MustCompile(`(?i)\b(prompt|messages?|request[_ ]?body|input|content|payload)\s*[:=].*`)

// Retain machine codes only, never credential-shaped arbitrary strings.
func OpsReportMachineCode(value string) string {
	if !opsReportCodePattern.MatchString(value) || opsAlertMetadataLabel(value) != value {
		return ""
	}
	return value
}

func safeOpsReportReason(value string) string {
	value = strings.TrimSpace(value)
	// This field is a concise diagnostic, not a vehicle for structured payloads.
	if strings.HasPrefix(value, "{") || strings.HasPrefix(value, "[") {
		return ""
	}
	value = strings.SplitN(value, "\n", 2)[0]
	value = opsReportPayloadStart.ReplaceAllString(value, "[content redacted]")
	value = opsReportQuotedText.ReplaceAllString(value, "[quoted content redacted]")
	// Reuse the metadata redactors, preserving a useful bounded diagnostic
	// (quota amount, concurrency limit, retry delay), rather than a status guess.
	return opsReportSafeText(value, 240)
}

func decorateOpsErrorInsights(out *OpsErrorInsights, filter *OpsErrorLogFilter) {
	if out == nil || filter == nil {
		return
	}
	out.StartTime, out.EndTime = filter.StartTime, filter.EndTime
	out.SiteName = opsAlertMetadataLabel(filter.ReportSiteName)
	out.ReportURL = opsErrorReportURL(filter, nil)
	if origin, err := url.Parse(out.ReportURL); err == nil && origin.Hostname() != "" {
		out.SiteName += " (" + opsAlertMetadataLabel(origin.Hostname()) + ")"
	}
	section := func(row OpsErrorInsightDetail) int {
		if row.Class == "unknown" {
			return 2
		}
		if row.AccountID == nil {
			return 1
		}
		return 0
	}
	// Retain count ranking within each section while keeping large unknown
	// populations after the ten reserved assigned-error rows.
	sort.SliceStable(out.Details, func(i, j int) bool { return section(out.Details[i]) < section(out.Details[j]) })
	for _, buckets := range [][]OpsErrorInsightBucket{out.Types, out.Accounts, out.Groups, out.Models} {
		for i := range buckets {
			buckets[i].Label = opsAlertMetadataLabel(buckets[i].Label)
		}
	}
	for i := range out.Details {
		row := &out.Details[i]
		// Construct exact filters before display redaction; unsafe model/code
		// text is omitted from the URL, while the opaque group key retains scope.
		row.URL = opsErrorReportURL(filter, row)
		row.Platform = opsAlertMetadataLabel(row.Platform)
		row.Model = opsAlertMetadataLabel(row.Model)
		row.AccountName = opsAlertMetadataLabel(row.AccountName)
		row.GroupName = opsAlertMetadataLabel(row.GroupName)
		row.Code = OpsReportMachineCode(row.Code)
		row.Reason = safeOpsReportReason(row.Reason)
	}
	if out.Total > 0 && len(out.Details) > 0 {
		out.DetailsHTML = opsErrorReportDetailsHTML(out, filter.ReportLocale)
	}
}

func opsErrorReportURL(filter *OpsErrorLogFilter, row *OpsErrorInsightDetail) string {
	if filter.StartTime == nil || filter.EndTime == nil {
		return ""
	}
	base, err := url.Parse(strings.TrimSpace(filter.ReportBaseURL))
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return ""
	}
	// The supported SPA route is rooted at /admin/usage. A configured API path
	// is not evidence of a working frontend there; require an origin URL.
	if base.Path != "" && base.Path != "/" {
		return ""
	}
	base.Path = "/admin/usage"
	q := url.Values{"tab": {"errors"}, "start_date": {filter.StartTime.UTC().Format(time.RFC3339Nano)}, "end_date": {filter.EndTime.UTC().Format(time.RFC3339Nano)}}
	mode := filter.BalanceMode
	if mode == "" {
		mode = "all"
	}
	q.Set("report_balance_mode", mode)
	platform, model, groupID := filter.Platform, "", filter.GroupID
	if row != nil {
		q.Set("report_key", row.Key)
		q.Set("reason_key", row.ReasonKey)
		if row.AccountID != nil && *row.AccountID > 0 {
			q.Set("account_id", strconv.FormatInt(*row.AccountID, 10))
		}
		platform, model, groupID = row.Platform, row.Model, row.GroupID
		if code := OpsReportMachineCode(row.Code); code != "" {
			q.Set("error_code", code)
		}
		if row.ClientStatus != nil {
			q.Set("client_status", strconv.Itoa(*row.ClientStatus))
		} else {
			q.Set("client_status", "0")
		}
		if row.UpstreamStatus != nil {
			q.Set("upstream_status", strconv.Itoa(*row.UpstreamStatus))
		} else {
			q.Set("upstream_status", "0")
		}
	}
	if groupID != nil && *groupID > 0 {
		q.Set("group_id", strconv.FormatInt(*groupID, 10))
	}
	if platform != "" && opsAlertMetadataLabel(platform) == platform {
		q.Set("platform", platform)
	}
	if model != "" && opsAlertMetadataLabel(model) == model {
		q.Set("model", model)
	}
	base.RawQuery = q.Encode()
	return base.String()
}

func opsErrorClassText(class, locale string) (label, hint string) {
	zh := normalizeNotificationLocale(locale) == notificationEmailLocaleChinese
	switch class {
	case "canceled":
		if zh {
			return "客户取消", "先核对客户端取消；不能据此停用供应账号。"
		}
		return "Client cancellation", "Review client cancellation; this alone does not justify disabling an account."
	case "request":
		if zh {
			return "请求/校验/本地额度", "核对请求参数、上下文或用户额度；不据此归责供应商。"
		}
		return "Request / validation / local quota", "Check parameters, context and user quota before attributing a provider fault."
	case "unknown":
		if zh {
			return "终态未知/已恢复观察", "既非成功也非失败；先核对请求终态，不能将早期尝试归为最终失败。"
		}
		return "Unknown / recovered observation", "Neither success nor failure; verify final outcome before attributing an earlier attempt."
	case "stream_error":
		if zh {
			return "流内语义错误", "HTTP 200 不证明成功；核对流内错误及终态。"
		}
		return "In-stream semantic error", "HTTP 200 does not establish success; review the stream error and final outcome."
	case "provider":
		if zh {
			return "供应账号错误记录", "核对上游返回原因、额度及凭据；根因待核，不自动停号。"
		}
		return "Provider error record", "Check the reported reason, quota and credentials; root cause requires review, not automatic suspension."
	default:
		if zh {
			return "平台/路由错误", "核对平台与路由；无账号记录可能尚未进入账号选择。"
		}
		return "Platform / routing error", "Review platform/routing; an unassigned record may precede account selection."
	}
}
