//go:build unit

package service

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func syntheticOpsErrorReport() (*OpsErrorInsights, OpsErrorLogFilter) {
	start := time.Date(2026, 12, 4, 9, 32, 0, 123000000, time.UTC)
	end := start.Add(5 * time.Minute)
	account, group := int64(42), int64(7)
	client, upstream := 502, 429
	data := &OpsErrorInsights{Total: 100, BalanceMode: "collapse", Details: []OpsErrorInsightDetail{
		{Key: strings.Repeat("a", 32), ReasonKey: strings.Repeat("b", 32), AccountID: &account, AccountName: "North pool", GroupID: &group, GroupName: "Primary group", Platform: "openai", Model: "model/a + 漢", ClientStatus: &client, UpstreamStatus: &upstream, Code: "rate_limit_exceeded", CodeSource: "reported_code", Reason: "Concurrency limit of 20 reached; retry after 3 seconds", Class: "provider", Count: 70, FirstSeen: start, LastSeen: end.Add(-time.Second)},
		{Key: strings.Repeat("c", 32), ReasonKey: strings.Repeat("d", 32), AccountID: &account, AccountName: "North pool", GroupID: &group, GroupName: "Primary group", Platform: "openai", Model: "model/a + 漢", ClientStatus: &client, UpstreamStatus: &upstream, Code: "rate_limit_exceeded", CodeSource: "reported_code", Reason: "Monthly quota of 1000 requests exhausted", Class: "provider", Count: 20, FirstSeen: start, LastSeen: end.Add(-time.Second)},
		{Key: strings.Repeat("e", 32), ReasonKey: strings.Repeat("f", 32), Platform: "anthropic", Reason: "No account selected", Class: "unknown", Count: 3, FirstSeen: start, LastSeen: start},
	}, Tails: []OpsErrorInsightBucket{{Key: "unknown", Count: 7}}}
	data.Types = []OpsErrorInsightBucket{{Key: "api_error", Label: "api_error", Count: 90}, {Key: "upstream_error", Label: "upstream_error", Count: 10}}
	data.Accounts = []OpsErrorInsightBucket{{Key: "42", Label: "North pool", Count: 90}, {Count: 10}}
	data.Groups = []OpsErrorInsightBucket{{Key: "7", Label: "Primary group", Count: 90}, {Count: 10}}
	data.Models = []OpsErrorInsightBucket{{Key: "model/a + 漢", Label: "model/a + 漢", Count: 90}, {Count: 10}}
	return data, OpsErrorLogFilter{StartTime: &start, EndTime: &end, UsageInsights: true, View: "all", BalanceMode: "collapse", ReportSiteName: "Isolated East", ReportBaseURL: "https://east.example.invalid"}
}

func TestOpsErrorReportHTMLPlainSMTPAndResendShareSnapshot(t *testing.T) {
	for _, locale := range []string{"en", "zh"} {
		t.Run(locale, func(t *testing.T) {
			data, filter := syntheticOpsErrorReport()
			filter.ReportLocale = locale
			decorateOpsErrorInsights(data, &filter)
			body := opsAlertErrorInsightsHTML(data, OpsDashboardFilter{StartTime: *filter.StartTime, EndTime: *filter.EndTime}, locale)
			require.Contains(t, body, data.DetailsHTML, "page and email use the identical shared renderer")
			tmpl := notificationEmailOfficialTemplates[NotificationEmailEventOpsAlert][locale]
			vars := opsAlertEmailVariables(&OpsAlertRule{Name: "Synthetic rate alert", MetricType: "error_rate", Operator: ">", Threshold: 10}, &OpsAlertEvent{})
			vars["site_name"] = "Isolated East"
			preview, err := renderNotificationEmail(NotificationEmailEventOpsAlert, tmpl.Subject, tmpl.HTML, vars, map[string]string{"platform_summary": body})
			require.NoError(t, err)
			for _, literal := range []string{"North pool", "Primary group", "model/a + 漢", "rate_limit_exceeded", "Concurrency limit of 20", "Monthly quota of 1000", "70.0%", "20.0%", "3.0%", "2026-12-04T09:32:00.123Z"} {
				require.Contains(t, preview.HTML, literal)
				require.Contains(t, preview.Text, literal)
			}
			for _, row := range data.Details {
				require.Contains(t, preview.HTML, html.EscapeString(row.URL))
				require.Contains(t, preview.Text, row.URL)
			}
			first, err := url.Parse(data.Details[0].URL)
			require.NoError(t, err)
			q := first.Query()
			require.Equal(t, "/admin/usage", first.Path)
			require.Equal(t, "model/a + 漢", q.Get("model"))
			require.Equal(t, "2026-12-04T09:37:00.123Z", q.Get("end_date"))
			require.Equal(t, "collapse", q.Get("report_balance_mode"))
			require.Equal(t, "rate_limit_exceeded", q.Get("error_code"))
			require.NotEqual(t, data.Details[0].URL, data.Details[1].URL, "same account/status/code but distinct reliable reasons")
			message, err := buildSMTPMessageAlternative(&SMTPConfig{Host: "smtp.example.invalid", From: "sender@example.invalid"}, "admin@example.invalid", preview.Subject, preview.HTML, preview.Text)
			require.NoError(t, err)
			parsed, err := mail.ReadMessage(strings.NewReader(string(message.data)))
			require.NoError(t, err)
			kind, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
			require.NoError(t, err)
			require.Equal(t, "multipart/alternative", kind)
			reader := multipart.NewReader(parsed.Body, params["boundary"])
			for _, expected := range []struct{ kind, body string }{{"text/plain", preview.Text}, {"text/html", preview.HTML}} {
				part, err := reader.NextPart()
				require.NoError(t, err)
				require.Contains(t, part.Header.Get("Content-Type"), expected.kind)
				decoded, err := io.ReadAll(part)
				require.NoError(t, err)
				require.Equal(t, strings.ReplaceAll(expected.body, "\n", "\r\n"), string(decoded))
			}
			_, err = reader.NextPart()
			require.ErrorIs(t, err, io.EOF)
			sender := NewEmailService(nil, nil)
			calls := 0
			sender.SetResendHTTPTransport(resendRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
				calls++
				var sent resendSendEmailRequest
				decodeErr := json.NewDecoder(request.Body).Decode(&sent)
				require.NoError(t, decodeErr)
				require.Equal(t, preview.HTML, sent.HTML)
				require.Equal(t, preview.Text, sent.Text)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"synthetic-only"}`)), Header: make(http.Header)}, nil
			}))
			require.NoError(t, sender.sendEmailWithResendAlternative(t.Context(), &ResendConfig{APIKey: "synthetic-only", From: "sender@example.invalid"}, "admin@example.invalid", preview.Subject, preview.HTML, preview.Text))
			require.Equal(t, 1, calls)
			// Opt-in synthetic evidence export for the existing remote test runner.
			// No network, real recipients, body captures or production data involved.
			if dir := os.Getenv("OPS_REPORT_EVIDENCE_DIR"); dir != "" {
				require.NoError(t, os.MkdirAll(dir, 0700))
				encoded, err := json.MarshalIndent(data, "", "  ")
				require.NoError(t, err)
				for suffix, content := range map[string][]byte{".html": []byte(preview.HTML), ".txt": []byte(preview.Text), ".subject.txt": []byte(preview.Subject), ".eml": message.data, ".json": encoded} {
					require.NoError(t, os.WriteFile(filepath.Join(dir, "issue1166-"+locale+suffix), content, 0600))
				}
			}
		})
	}
}

func TestOpsErrorReportRedactsMetadataAndRetainsConcreteReasons(t *testing.T) {
	data, filter := syntheticOpsErrorReport()
	data.Details[0].Reason = `Concurrency limit of 20 reached for "PRIVATE QUOTED REQUEST" fixture@example.invalid 192.0.2.9 2001:db8::1 sk-synthetic12345678901234567890; prompt=PRIVATE PROMPT`
	data.Details[0].AccountName = "North fixture@example.invalid"
	data.Details[0].Model = "secret@example.invalid"
	decorateOpsErrorInsights(data, &filter)
	body := opsErrorReportDetailsHTML(data, "en")
	for _, forbidden := range []string{"PRIVATE", "fixture@example.invalid", "192.0.2.9", "2001:db8::1", "sk-synthetic12345678901234567890", "secret@example.invalid"} {
		require.NotContains(t, body, forbidden)
	}
	require.Contains(t, body, "Concurrency limit of 20")
	require.NotContains(t, data.Details[0].URL, "model=")
	require.Contains(t, data.Details[0].URL, "report_key=")
	require.Empty(t, safeOpsReportReason(`{"prompt":"private"}`))
	require.Empty(t, OpsReportMachineCode("sk-synthetic12345678901234567890"))
	require.NotContains(t, safeOpsReportReason("Rate limit; Authorization: Bearer abc"), "abc")
	require.NotContains(t, safeOpsReportReason("Rate limit; Cookie: session=a; private=b"), "private=b")
	for _, bad := range []string{"https://user:pass@example.invalid", "https://example.invalid?token=secret", "https://example.invalid/api/v1", "javascript:alert(1)", ""} {
		filter.ReportBaseURL = bad
		require.Empty(t, opsErrorReportURL(&filter, &data.Details[0]))
	}
	filter.ReportBaseURL = "https://west.example.invalid"
	require.Contains(t, opsErrorReportURL(&filter, &data.Details[0]), "west.example.invalid/admin/usage")
}

func TestOpsErrorReportSMTPDeliveryIncludesTextAndHTML(t *testing.T) {
	server := startNotificationEmailTestSMTPServer(t)
	settings := newNotificationEmailMemorySettingRepo()
	require.NoError(t, settings.SetMultiple(t.Context(), server.settings()))
	sender := NewEmailService(settings, nil)
	data, filter := syntheticOpsErrorReport()
	decorateOpsErrorInsights(data, &filter)
	body := opsErrorReportDetailsHTML(data, "en")
	plain := notificationEmailPlainText(body)
	require.NoError(t, sender.SendEmailAlternative(t.Context(), "admin@example.invalid", "Synthetic operations report", body, plain))
	require.EqualValues(t, 1, server.messageCount())
	message, err := mail.ReadMessage(strings.NewReader(server.lastMessage()))
	require.NoError(t, err)
	kind, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	require.NoError(t, err)
	require.Equal(t, "multipart/alternative", kind)
	reader := multipart.NewReader(message.Body, params["boundary"])
	for _, contentType := range []string{"text/plain", "text/html"} {
		part, err := reader.NextPart()
		require.NoError(t, err)
		require.Contains(t, part.Header.Get("Content-Type"), contentType)
		content, err := io.ReadAll(part)
		require.NoError(t, err)
		require.Contains(t, string(content), "Concurrency limit of 20")
		require.Contains(t, string(content), "70.0%")
		require.Contains(t, string(content), "report_key="+data.Details[0].Key)
	}
	_, err = reader.NextPart()
	require.ErrorIs(t, err, io.EOF)
}

type opsReportDeliveryRepo struct {
	opsRepoMock
	queries, platforms, sent int
	err                      error
}

func (r *opsReportDeliveryRepo) ListErrorLogs(context.Context, *OpsErrorLogFilter) (*OpsErrorLogList, error) {
	r.queries++
	data, _ := syntheticOpsErrorReport()
	return &OpsErrorLogList{Insights: data}, r.err
}
func (r *opsReportDeliveryRepo) GetAlertPlatformStats(context.Context, OpsDashboardFilter) ([]OpsAlertPlatformStats, error) {
	r.platforms++
	return []OpsAlertPlatformStats{{Platform: "openai", Failed: 8, Succeeded: 2, Unknown: 90}}, nil
}
func (r *opsReportDeliveryRepo) UpdateAlertEventEmailSent(context.Context, int64, bool) error {
	r.sent++
	return nil
}

func TestOpsErrorReportDeliveryLazyOnceAndFailurePreservesAlert(t *testing.T) {
	for _, configuredTemplate := range []bool{false, true} {
		for _, queryError := range []error{nil, context.DeadlineExceeded} {
			t.Run(strconv.FormatBool(configuredTemplate)+"/"+strconv.FormatBool(queryError != nil), func(t *testing.T) {
				settings := newNotificationEmailMemorySettingRepo()
				for key, value := range map[string]string{
					SettingKeyOpsEmailNotificationConfig: `{"alert":{"enabled":true,"recipients":["one@example.invalid","two@example.invalid"],"min_severity":"P3","rate_limit_per_hour":100}}`,
					SettingKeyEmailProvider:              "resend", SettingKeyResendAPIKey: "encrypted:synthetic-only", SettingKeySMTPFrom: "sender@example.invalid", SettingKeyFrontendURL: "https://site.example.invalid", SettingKeySiteName: "Synthetic site",
				} {
					require.NoError(t, settings.Set(t.Context(), key, value))
				}
				sender := NewEmailService(settings, nil)
				sender.SetSecretEncryptor(resendTestEncryptor{})
				if configuredTemplate {
					NewNotificationEmailService(settings, sender)
				}
				sends := 0
				sender.SetResendHTTPTransport(resendRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
					sends++
					var payload resendSendEmailRequest
					require.NoError(t, json.NewDecoder(request.Body).Decode(&payload))
					require.Contains(t, payload.HTML, "运维告警")
					require.Contains(t, payload.Text, "运维告警")
					require.NotContains(t, payload.Text, "80.00%")
					if queryError != nil {
						require.Contains(t, payload.Text, "明细暂时不可用")
					} else {
						require.Contains(t, payload.Text, "上游并发达到限制")
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"fixture"}`)), Header: make(http.Header)}, nil
				}))
				repo := &opsReportDeliveryRepo{err: queryError}
				svc := &OpsService{opsRepo: repo, settingRepo: settings}
				evaluator := NewOpsAlertEvaluatorService(svc, repo, sender, nil, nil, nil)
				_, filter := syntheticOpsErrorReport()
				window := OpsDashboardFilter{StartTime: *filter.StartTime, EndTime: *filter.EndTime}
				rule := &OpsAlertRule{Name: "Fixture", MetricType: "error_rate", NotifyEmail: true, Severity: "P1", Operator: ">", Threshold: 10}
				event := &OpsAlertEvent{ID: 1166}
				// Ineligible deliveries never query the report or platform snapshot.
				event.EmailSent = true
				require.False(t, evaluator.maybeSendAlertEmail(t.Context(), nil, rule, event, window))
				require.Zero(t, repo.queries)
				event.EmailSent = false
				rule.NotifyEmail = false
				require.False(t, evaluator.maybeSendAlertEmail(t.Context(), nil, rule, event, window))
				require.Zero(t, repo.queries)
				rule.NotifyEmail = true
				require.True(t, evaluator.maybeSendAlertEmail(t.Context(), nil, rule, event, window))
				require.Equal(t, 2, sends)
				require.Equal(t, 1, repo.queries)
				require.Zero(t, repo.platforms, "email must not query the biased known-outcome subset")
				require.Equal(t, 1, repo.sent)
			})
		}
	}
}

func TestOpsErrorReportDigestKeepsFullWindowDenominatorAndLimitsRows(t *testing.T) {
	data, filter := syntheticOpsErrorReport()
	extra := data.Details[0]
	extra.Key = strings.Repeat("9", 32)
	extra.Count = 6
	extra.Reason = "Fourth group with more records than the unknown observation"
	data.Details = append(data.Details, extra)
	decorateOpsErrorInsights(data, &filter)
	body := opsErrorReportDetailsHTML(data, "en")
	require.Contains(t, body, "70.0%")
	require.Contains(t, body, "6.0%")
	require.NotContains(t, body, "No account selected")
	require.Contains(t, body, "Unknown/recovered observations are neither successes nor failures")
	require.Contains(t, body, html.EscapeString(data.ReportURL))
	require.Equal(t, int64(3), data.Details[len(data.Details)-1].Count, "digest ranking must not reorder the structured report")
	require.Len(t, data.Details, 4)
	require.Contains(t, body, "Top 3 only")
	data.Total = 0
	require.NotContains(t, opsErrorReportDetailsHTML(data, "en"), "NaN")
}
