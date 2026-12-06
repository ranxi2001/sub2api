//go:build issue1166fixture

// Disposable CI data/export oracle only. The HTTP server is ordinary cmd/server;
// this binary supplies neither authentication nor application API responses.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	_ "github.com/lib/pq"
)

const origin = "http://127.0.0.1:4317"
const model = "model/a + 漢"
const reason = "Concurrency limit of 20 reached; retry after 3 seconds"
const code = "rate_limit_exceeded"

var stage = "input"

type expectation struct {
	Head      string    `json:"head"`
	URL       string    `json:"url"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	AccountID int64     `json:"account_id"`
	GroupID   int64     `json:"group_id"`
	IDs       []int64   `json:"ids"`
	Count     int       `json:"count"`
}

func main() {
	log.SetOutput(io.Discard)
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if os.Getenv("ISSUE1166_ISOLATED") != "1" || len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "isolated issue1166 fixture required")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "issue1166 fixture failed stage="+stage+" (private details withheld)")
		os.Exit(1)
	}
}

func run(mode string) error {
	stage = "database"
	// Only the exact disposable Docker network alias/database are accepted.
	db, err := sql.Open("postgres", "postgres://fixture:fixture@issue1166-pg:5432/issue1166_e2e?sslmode=disable")
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err = db.PingContext(ctx); err != nil {
		return err
	}
	if mode == "verify" {
		return verify(ctx, db)
	}
	if mode != "seed" {
		return errors.New("invalid mode")
	}
	stage = "migrations"
	if err = repository.ApplyMigrations(ctx, db); err != nil {
		return err
	}
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer client.Close()
	users := repository.NewUserRepository(client, db)
	stage = "users"
	password := os.Getenv("ISSUE1166_PASSWORD")
	if len(password) < 24 {
		return errors.New("synthetic secret required")
	}
	for _, role := range []string{service.RoleAdmin, service.RoleUser, service.RoleObserver} {
		user := &service.User{Email: role + "@example.invalid", Role: role, Status: service.StatusActive, Concurrency: 5}
		if err = user.SetPassword(password); err != nil {
			return err
		}
		if err = users.Create(ctx, user); err != nil {
			return err
		}
	}
	settings := repository.NewSettingRepository(client)
	stage = "settings"
	if err = settings.SetMultiple(ctx, map[string]string{
		service.SettingKeyFrontendURL: origin, service.SettingKeySiteName: "Isolated issue1166",
		service.SettingKeyOpsMonitoringEnabled: "true", service.SettingKeyErrorRequestsBalanceMode: "collapse",
		service.SettingKeyTurnstileEnabled: "false", service.SettingKeyTencentCaptchaEnabled: "false",
		service.SettingKeyAliyunCaptchaEnabled: "false", service.SettingKeyLoginAgreementEnabled: "false",
	}); err != nil {
		return err
	}
	stage = "groups"
	group, err := client.Group.Create().SetName("Recorded primary group").SetPlatform("openai").Save(ctx)
	if err != nil {
		return err
	}
	peerGroup, err := client.Group.Create().SetName("Different group").SetPlatform("openai").Save(ctx)
	if err != nil {
		return err
	}
	stage = "accounts"
	account, err := client.Account.Create().SetName("North pool").SetPlatform("openai").SetType("apikey").SetCredentials(map[string]any{}).SetStatus("disabled").SetSchedulable(false).Save(ctx)
	if err != nil {
		return err
	}
	peer, err := client.Account.Create().SetName("North pool").SetPlatform("openai").SetType("apikey").SetCredentials(map[string]any{}).SetStatus("disabled").SetSchedulable(false).Save(ctx)
	if err != nil {
		return err
	}
	start := time.Now().UTC().Truncate(time.Minute).Add(-10 * time.Minute).Add(123 * time.Millisecond)
	end := start.Add(5 * time.Minute)
	want := expectation{Head: os.Getenv("EXPECTED_HEAD_SHA"), Start: start, End: end, AccountID: account.ID, GroupID: group.ID}
	if len(want.Head) != 40 {
		return errors.New("candidate identity missing")
	}
	repo := repository.NewOpsRepository(db)
	stage = "errors"
	insert := func(a, g int64, m, c, r string, at time.Time) (int64, error) {
		clientStatus, upstream := 429, 429
		return repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{AccountID: &a, GroupID: &g, Platform: "openai", Model: m, ErrorPhase: "upstream", ErrorOwner: "provider", ErrorSource: "upstream_http", ErrorType: "api_error", Severity: "P2", ErrorCode: c, ErrorMessage: r, StatusCode: 429, ClientStatusCode: &clientStatus, UpstreamStatusCode: &upstream, CreatedAt: at})
	}
	for _, at := range []time.Time{start, start.Add(time.Minute), end.Add(-time.Microsecond)} {
		id, e := insert(account.ID, group.ID, model, code, reason, at)
		if e != nil {
			return e
		}
		want.IDs = append(want.IDs, id)
	}
	want.Count = len(want.IDs)
	for _, row := range []struct {
		a, g    int64
		m, c, r string
		at      time.Time
	}{
		{account.ID, group.ID, model, code, "Monthly quota exhausted", start},
		{peer.ID, group.ID, model, code, reason, start},
		{account.ID, peerGroup.ID, model, code, reason, start},
		{account.ID, group.ID, "other-model", code, reason, start},
		{account.ID, group.ID, model, "different_code", reason, start},
		{account.ID, group.ID, model, code, reason, start.Add(-time.Microsecond)},
		{account.ID, group.ID, model, code, reason, end},
	} {
		if _, err = insert(row.a, row.g, row.m, row.c, row.r, row.at); err != nil {
			return err
		}
	}
	stage = "shared-report"
	ops := service.NewOpsService(repo, settings, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	defer ops.StopRuntimeSettingsRefresh()
	report, err := ops.GetErrorInsights(ctx, service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, View: "all"})
	if err != nil {
		return err
	}
	for _, row := range report.Details {
		if row.AccountID != nil && *row.AccountID == account.ID && row.GroupID != nil && *row.GroupID == group.ID && row.Model == model && row.Code == code && row.Reason == reason {
			if row.Count != int64(want.Count) {
				return errors.New("report/count disagreement")
			}
			want.URL = row.URL
		}
	}
	if want.URL == "" {
		return errors.New("missing exported group")
	}
	// Capture only the mail transport. All data, templates and delivery rendering
	// are production services. No auth or UsageView HTTP API is intercepted.
	stage = "mail-export"
	if err = settings.SetMultiple(ctx, map[string]string{service.SettingKeyEmailProvider: "resend", service.SettingKeyResendAPIKey: "synthetic-only", service.SettingKeySMTPFrom: "sender@example.invalid"}); err != nil {
		return err
	}
	sender := service.NewEmailService(settings, nil)
	sender.SetSecretEncryptor(fixtureSecret{})
	capture := &capturedMail{}
	sender.SetResendHTTPTransport(capture)
	notification := service.NewNotificationEmailService(settings, sender)
	if err = notification.Send(ctx, service.NotificationEmailSendInput{Event: service.NotificationEmailEventOpsAlert, Locale: "en", RecipientEmail: "admin@example.invalid", RecipientName: "Fixture administrator", Variables: map[string]string{"rule_name": "Synthetic fixed-window alert"}, RawHTMLVariables: map[string]string{"platform_summary": report.DetailsHTML}}); err != nil {
		return err
	}
	if capture.HTML == "" || capture.Text == "" || !strings.Contains(capture.Text, want.URL) {
		return errors.New("mail link missing")
	}
	// The subsequently started full application has no mail configuration.
	for _, key := range []string{service.SettingKeyEmailProvider, service.SettingKeyResendAPIKey, service.SettingKeySMTPFrom} {
		if err = settings.Delete(ctx, key); err != nil {
			return err
		}
	}
	for name, value := range map[string]any{"e2e-expected.json": want, "e2e-report.json": report, "e2e-mail.json": capture} {
		if err = writeJSON(name, value); err != nil {
			return err
		}
	}
	if err = os.WriteFile("/evidence/e2e-mail.html", []byte(capture.HTML), 0600); err != nil {
		return err
	}
	return os.WriteFile("/evidence/e2e-mail.txt", []byte(capture.Text), 0600)
}

type fixtureSecret struct{}

func (fixtureSecret) Encrypt(s string) (string, error) { return s, nil }
func (fixtureSecret) Decrypt(s string) (string, error) {
	if s != "synthetic-only" {
		return "", errors.New("unexpected secret")
	}
	return s, nil
}

type capturedMail struct {
	Subject string `json:"subject"`
	HTML    string `json:"html"`
	Text    string `json:"text"`
}

func (m *capturedMail) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.String() != "https://api.resend.com/emails" {
		return nil, errors.New("unexpected mail endpoint")
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(m); err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"synthetic-captured"}`))}, nil
}
func writeJSON(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join("/evidence", name), append(data, '\n'), 0600)
}

func verify(ctx context.Context, db *sql.DB) error {
	stage = "browser-observation"
	var want expectation
	data, err := os.ReadFile("/evidence/e2e-expected.json")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &want); err != nil {
		return err
	}
	var seen struct {
		Head        string  `json:"head"`
		RequestURL  string  `json:"request_url"`
		IDs         []int64 `json:"ids"`
		Count       int     `json:"count"`
		ReportCount int64   `json:"report_count"`
		Negative    []int   `json:"negative_statuses"`
	}
	data, err = os.ReadFile("/evidence/e2e-browser.json")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &seen); err != nil {
		return err
	}
	if seen.Head != want.Head || seen.Head != os.Getenv("EXPECTED_HEAD_SHA") || seen.Count != want.Count || seen.ReportCount != int64(want.Count) || !reflect.DeepEqual(seen.Negative, []int{401, 403, 403}) {
		return errors.New("browser evidence mismatch")
	}
	request, err := url.Parse(seen.RequestURL)
	if err != nil {
		return err
	}
	link, err := url.Parse(want.URL)
	if err != nil {
		return err
	}
	if request.Path != "/api/v1/admin/ops/errors" {
		return errors.New("wrong production handler")
	}
	for key, values := range link.Query() {
		if key == "tab" {
			continue
		}
		target := key
		if key == "start_date" {
			target = "start_time"
		}
		if key == "end_date" {
			target = "end_time"
		}
		if request.Query().Get(target) != values[0] {
			return errors.New("HTTP filters changed")
		}
	}
	// Independent raw SQL oracle: no report-key/aggregation helper here.
	stage = "database-oracle"
	rows, err := db.QueryContext(ctx, `SELECT id FROM ops_error_logs WHERE account_id=$1 AND group_id=$2 AND platform='openai' AND COALESCE(NULLIF(requested_model,''),model)=$3 AND report_metadata->>'code'=$4 AND error_message=$5 AND status_code=429 AND upstream_status_code=429 AND created_at >= $6 AND created_at < $7 ORDER BY id`, want.AccountID, want.GroupID, model, code, reason, want.Start, want.End)
	if err != nil {
		return err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	sort.Slice(seen.IDs, func(i, j int) bool { return seen.IDs[i] < seen.IDs[j] })
	if !reflect.DeepEqual(ids, want.IDs) || !reflect.DeepEqual(ids, seen.IDs) {
		return errors.New("database IDs disagree with browser/mail")
	}
	return writeJSON("e2e-db.json", map[string]any{"head": seen.Head, "ids": ids, "count": len(ids), "start_inclusive": want.Start, "end_exclusive": want.End, "independent_sql_oracle": true, "negative_statuses": seen.Negative})
}
