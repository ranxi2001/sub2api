//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsErrorReportGroupsRoundTripAndObservationSemantics(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB)
	client := testEntClient(t)
	a := mustCreateAccount(t, client, &service.Account{Name: "Shared readable name", Platform: "openai"})
	b := mustCreateAccount(t, client, &service.Account{Name: "Shared readable name", Platform: "anthropic"})
	g := mustCreateGroup(t, client, &service.Group{Name: "Recorded group", Platform: "openai"})
	user := mustCreateUser(t, client, &service.User{})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID})
	start := time.Date(2002, 6, 12, 9, 32, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM usage_logs WHERE api_key_id=$1`, key.ID)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM ops_error_logs WHERE request_id LIKE 'issue1166-%'`)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM api_keys WHERE id=$1`, key.ID)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, user.ID)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id IN ($1,$2)`, a.ID, b.ID)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM groups WHERE id=$1`, g.ID)
	})
	sequence := 0
	insert := func(account *int64, platform, reason, kind string, status, upstream int, stream bool, at time.Time) {
		sequence++
		entry := &service.OpsInsertErrorLogInput{RequestID: fmt.Sprintf("issue1166-%d", sequence), AccountID: account, GroupID: &g.ID, Platform: platform, RequestedModel: "", Model: "model/a + 漢", ErrorPhase: "upstream", ErrorOwner: "provider", ErrorSource: "upstream_http", ErrorType: kind, Severity: "P2", ErrorCode: "rate_limit_exceeded", ErrorMessage: reason, StatusCode: status, CreatedAt: at, Stream: stream}
		entry.APIKeyID = &key.ID
		if upstream != 0 {
			entry.UpstreamStatusCode = &upstream
		}
		if stream {
			entry.StreamError = true
			wire := 200
			entry.ClientStatusCode = &wire
		}
		if kind == "invalid_request_error" {
			entry.ErrorPhase = "request"
			entry.ErrorOwner = "client"
			entry.ErrorSource = "client_request"
		}
		_, err := repo.InsertErrorLog(ctx, entry)
		require.NoError(t, err)
	}
	for i := 0; i < 12; i++ {
		insert(&a.ID, "openai", "Concurrency limit of 20 reached", "api_error", 429, 429, false, start)
	}
	for i := 0; i < 7; i++ {
		insert(&a.ID, "openai", "Monthly quota exhausted", "api_error", 429, 429, false, end.Add(-time.Second))
	}
	insert(&b.ID, "anthropic", "Monthly quota exhausted", "api_error", 429, 429, false, start)
	insert(&a.ID, "openai", "Stream terminated with error", "upstream_error", 200, 200, true, start)
	insert(nil, "openai", "Invalid parameter", "invalid_request_error", 400, 0, false, start)
	insert(nil, "openai", "Client canceled", "client_canceled", 499, 0, false, start)
	// An earlier A error retained after recovery is not evidence of a final
	// failure or of the identity of the final successful B account.
	insert(&a.ID, "openai", "Earlier attempt failed; later request recovered", "upstream_error", 200, 503, false, start)
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,created_at,platform,stream) VALUES ($1,$2,$3,$4,$5,'model/a + 漢',$6,'anthropic',false)`, user.ID, key.ID, b.ID, g.ID, fmt.Sprintf("issue1166-%d", sequence), start)
	require.NoError(t, err, "the recovered observation has a real later B success fixture")
	insert(&a.ID, "openai", "Outside exclusive window", "api_error", 429, 429, false, end)
	f := &service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, View: "all", UsageInsights: true, PageSize: 1}
	list, err := repo.ListErrorLogs(ctx, f)
	require.NoError(t, err)
	require.EqualValues(t, 24, list.Insights.Total)
	require.Len(t, list.Errors, 1)
	f.InsightsOnly = true
	only, err := repo.ListErrorLogs(ctx, f)
	require.NoError(t, err)
	require.Equal(t, list.Insights, only.Insights)
	counts := map[string]int64{}
	classes := map[string]int{}
	for _, row := range only.Insights.Details {
		counts[row.Reason] += row.Count
		classes[row.Class]++
		require.False(t, row.FirstSeen.Before(start))
		require.True(t, row.LastSeen.Before(end))
		// Reopening every precise group must find exactly its records/counts,
		// including missing upstream status and the requested_model fallback.
		filter := &service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, View: "all", UsageInsights: true, ReportKey: row.Key, ReasonKey: row.ReasonKey, ErrorCode: row.Code, Model: row.Model, Platform: row.Platform, AccountID: row.AccountID, GroupID: row.GroupID, ClientStatus: row.ClientStatus, UpstreamStatus: row.UpstreamStatus}
		matching, err := repo.ListErrorLogs(ctx, filter)
		require.NoError(t, err)
		require.EqualValues(t, row.Count, matching.Total)
		require.Equal(t, row.Count, matching.Insights.Total)
		if row.Class == "stream_error" {
			require.NotNil(t, row.ClientStatus)
			require.Equal(t, 200, *row.ClientStatus)
		}
		if row.Class == "unknown" {
			require.EqualValues(t, 1, row.Count)
			require.Equal(t, &a.ID, row.AccountID)
		}
	}
	require.EqualValues(t, 12, counts["Concurrency limit of 20 reached"])
	require.EqualValues(t, 8, counts["Monthly quota exhausted"])
	for _, class := range []string{"provider", "request", "canceled", "stream_error", "unknown"} {
		require.Positive(t, classes[class], class)
	}
	// Current names may change/soft-delete; attribution remains the recorded ID.
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET name='Renamed current account', deleted_at=NOW() WHERE id=$1`, a.ID)
	require.NoError(t, err)
	after, err := repo.ListErrorLogs(ctx, f)
	require.NoError(t, err)
	require.Equal(t, only.Insights.Total, after.Insights.Total)
	for _, row := range after.Insights.Details {
		if row.AccountID != nil && *row.AccountID == a.ID {
			require.Equal(t, "Renamed current account", row.AccountName)
		}
	}
}

func TestOpsErrorReportUnknownAndUnassignedDoNotConsumeAssignedSlots(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB)
	start := time.Date(2002, 6, 13, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM ops_error_logs WHERE request_id LIKE 'issue1166-tail-%'`)
	})
	for i := 0; i < 60; i++ {
		id := int64(900000 + i%12)
		status := 502
		var account *int64 = &id
		if i >= 12 && i < 36 {
			account = nil
		}
		if i >= 36 {
			status = 200
		}
		_, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{RequestID: fmt.Sprintf("issue1166-tail-%d", i), AccountID: account, ErrorPhase: "upstream", ErrorType: "api_error", Severity: "P2", StatusCode: status, ErrorMessage: fmt.Sprintf("Reason %d", i%12), Stream: true, CreatedAt: start})
		require.NoError(t, err)
	}
	out, err := repo.ListErrorLogs(ctx, &service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, UsageInsights: true, InsightsOnly: true, View: "all"})
	require.NoError(t, err)
	require.EqualValues(t, 60, out.Insights.Total)
	require.Len(t, out.Insights.Details, 16)
	total := int64(0)
	assigned := 0
	for _, row := range out.Insights.Details {
		total += row.Count
		require.Nil(t, row.ClientStatus, "legacy stream wire status must not be fabricated")
		if row.Class != "unknown" && row.AccountID != nil {
			assigned++
		}
	}
	for _, tail := range out.Insights.Tails {
		total += tail.Count
	}
	require.Equal(t, 10, assigned)
	require.Equal(t, out.Insights.Total, total, "all displayed groups plus section tails conserve the denominator")
	require.Len(t, out.Insights.Tails, 3)
}
