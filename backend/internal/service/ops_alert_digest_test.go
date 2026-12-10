//go:build unit

package service

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpsAlertDigestUsesTriggerRateAndCurrentReport(t *testing.T) {
	data, filter := syntheticOpsErrorReport()
	filter.ReportLocale = "zh"
	filter.ReportSiteName = "示例 RPM 站"
	for i := range data.Details {
		if data.Details[i].AccountID != nil {
			data.Details[i].AccountName = "示例 GPT 账号"
			data.Details[i].GroupName = "GPT 标准组"
		}
	}
	decorateOpsErrorInsights(data, &filter)
	value := 90.34
	rule := &OpsAlertRule{Name: "成功率过低", Severity: "P0", MetricType: "success_rate", Operator: "<", Threshold: 95}
	event := &OpsAlertEvent{MetricValue: &value, FiredAt: *filter.EndTime}
	window := OpsDashboardFilter{StartTime: *filter.StartTime, EndTime: *filter.EndTime}
	headline, body := opsAlertDigest(rule, event, window, data)
	require.Contains(t, body, "9.66%")
	require.Contains(t, body, "本次成功率 90.34%")
	require.Contains(t, body, "示例 GPT 账号（#42）")
	require.Contains(t, body, "分组：GPT 标准组（#7）")
	require.Contains(t, body, "上游并发达到限制")
	require.Contains(t, body, "使用额度已达限制")
	require.Contains(t, body, "70 条记录")
	require.Contains(t, body, "20 条记录")
	require.Contains(t, body, "10 条终态未知／已恢复观察")
	require.NotContains(t, body, "95.65%")
	require.NotContains(t, body, "Error rate")
	require.NotContains(t, body, "No account selected")
	require.Contains(t, body, "2026-12-04 17:32")
	require.Contains(t, body, "北京时间")
	require.Contains(t, body, html.EscapeString(data.Details[0].URL))
	require.Contains(t, body, html.EscapeString(data.ReportURL))
	require.Contains(t, headline, "GPT 标准组")
	require.Equal(t, int64(100), data.Total)
	require.Len(t, data.Details, 3)
	tmpl := notificationEmailOfficialTemplates[NotificationEmailEventOpsAlert]["zh"]
	vars := opsAlertEmailVariables(rule, event)
	vars["site_name"], vars["platform_headline"] = "示例站点", headline
	preview, err := renderNotificationEmail(NotificationEmailEventOpsAlert, tmpl.Subject, tmpl.HTML, vars, map[string]string{"platform_summary": body})
	require.NoError(t, err)
	require.Contains(t, preview.Subject, "运维告警")
	require.Contains(t, preview.Text, "9.66%")
	require.NotContains(t, preview.Text, "Trigger details")
	require.NotContains(t, preview.Text, "This email was sent")
	if dir := os.Getenv("OPS_ALERT_EVIDENCE_DIR"); dir != "" {
		require.NoError(t, os.MkdirAll(dir, 0700))
		// Capture the actual previous renderers with synthetic data for comparison.
		legacy := opsAlertPlatformResult{available: true, rows: []OpsAlertPlatformStats{{Platform: "openai", Succeeded: 1, Failed: 22, Unknown: 406}}}
		_, legacyTable := legacy.summary(rule, window, "en")
		legacyHTML := notificationEmailCard("#9a3412", "Operations alert", legacyTable+opsAlertErrorInsightsHTML(data, window, "en")+buildOpsAlertEmailBody(rule, event))
		legacyHTML = strings.ReplaceAll(legacyHTML, "{{site_name}}", "Synthetic site")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "ops-alert-before.html"), []byte(legacyHTML), 0600))
		for suffix, value := range map[string]string{".html": preview.HTML, ".txt": preview.Text, ".subject.txt": preview.Subject} {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "ops-alert-digest"+suffix), []byte(value), 0600))
		}
	}
}

func TestOpsAlertDigestPrioritizesIssuesWithoutInventingRates(t *testing.T) {
	data, filter := syntheticOpsErrorReport()
	data.Details[2].Count = 10000 // Recovered observations must not displace actual issues.
	for i := int64(0); i < 8; i++ {
		id := 100 + i
		data.Details = append(data.Details, OpsErrorInsightDetail{AccountID: &id, AccountName: "其他账号", GroupName: "其他分组", Class: "provider", Count: i + 1})
	}
	before := append([]OpsErrorInsightDetail(nil), data.Details...)
	_, body := opsAlertDigest(nil, nil, OpsDashboardFilter{StartTime: *filter.StartTime, EndTime: *filter.EndTime}, data)
	require.Equal(t, before, data.Details)
	require.Equal(t, 6, strings.Count(body, "条记录</span>"))
	require.Contains(t, body, "暂无数值")
	require.NotContains(t, body, "NaN")
	require.NotContains(t, body, "10000 条记录")
	_, unavailable := opsAlertDigest(nil, nil, OpsDashboardFilter{}, nil)
	require.Contains(t, unavailable, "明细暂时不可用")
	require.NotContains(t, unavailable, "正常")
}

func TestOpsAlertDigestEscapesMetadataAndDoesNotExposeRawReason(t *testing.T) {
	id := int64(7)
	data := &OpsErrorInsights{Total: 1, Details: []OpsErrorInsightDetail{{AccountID: &id, AccountName: `<img src=x> private@example.invalid`, GroupName: "token=supersecret", Reason: "prompt=PRIVATE CONTENT Authorization: Bearer private", Class: "provider", Count: 1}}}
	_, body := opsAlertDigest(nil, nil, OpsDashboardFilter{}, data)
	for _, forbidden := range []string{"<img", "private@example.invalid", "supersecret", "PRIVATE CONTENT", "Bearer private"} {
		require.NotContains(t, body, forbidden)
	}
	require.Contains(t, body, "&lt;img")
	require.Contains(t, body, "供应账号错误记录")
}

func TestOpsAlertDeliveryIgnoresEnglishRecipientLocale(t *testing.T) {
	settings := newNotificationEmailMemorySettingRepo()
	for key, value := range map[string]string{
		SettingKeyEmailProvider: "resend", SettingKeyResendAPIKey: "encrypted:synthetic-only", SettingKeySMTPFrom: "sender@example.invalid",
		notificationEmailTemplateKey(NotificationEmailEventOpsAlert, "en"): `{"subject":"ENGLISH OVERRIDE","html":"<p>ENGLISH OVERRIDE</p>"}`,
	} {
		require.NoError(t, settings.Set(t.Context(), key, value))
	}
	sender := NewEmailService(settings, nil)
	sender.SetSecretEncryptor(resendTestEncryptor{})
	notification := NewNotificationEmailService(settings, sender)
	notification.RememberRecipientLocale(t.Context(), 0, "admin@example.invalid", "en-US")
	count := 0
	sender.SetResendHTTPTransport(resendRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		count++
		var payload resendSendEmailRequest
		require.NoError(t, json.NewDecoder(request.Body).Decode(&payload))
		require.Contains(t, payload.Subject, "运维告警")
		require.Contains(t, payload.Text, "需要关注的账号与分组")
		require.NotContains(t, payload.HTML, "ENGLISH OVERRIDE")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"fixture"}`)), Header: make(http.Header)}, nil
	}))
	headline, body := previewOpsAlertDigest()
	require.NoError(t, notification.Send(t.Context(), NotificationEmailSendInput{Event: NotificationEmailEventOpsAlert, Locale: "en", RecipientEmail: "admin@example.invalid", Variables: map[string]string{"platform_headline": headline}, RawHTMLVariables: map[string]string{"platform_summary": body}}))
	require.Equal(t, 1, count)
}

func TestOpsAlertPreviewUsesChineseDigest(t *testing.T) {
	settings := newNotificationEmailMemorySettingRepo()
	require.NoError(t, settings.Set(t.Context(), notificationEmailTemplateKey(NotificationEmailEventOpsAlert, "en"), `{"subject":"OLD ENGLISH","html":"<p>OLD ENGLISH</p>"}`))
	notification := NewNotificationEmailService(settings, nil)
	for _, locale := range []string{"en", "zh"} {
		preview, err := notification.PreviewTemplate(t.Context(), NotificationEmailPreviewInput{Event: NotificationEmailEventOpsAlert, Locale: locale})
		require.NoError(t, err)
		require.Contains(t, preview.HTML, "需要关注的账号与分组")
		require.Contains(t, preview.HTML, "9.66%")
		require.NotContains(t, preview.HTML, "Unknown")
		require.NotContains(t, preview.HTML, "OLD ENGLISH")
	}
	_, body := opsAlertDigest(&OpsAlertRule{MetricType: "cpu_usage_percent", Operator: ">", Threshold: 80}, &OpsAlertEvent{}, OpsDashboardFilter{StartTime: time.Unix(1, 0), EndTime: time.Unix(61, 0)}, nil)
	require.Contains(t, body, "CPU 使用率")
	require.NotContains(t, body, "请求失败率")
}
