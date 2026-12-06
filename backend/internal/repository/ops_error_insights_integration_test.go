//go:build integration

package repository

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestErrorRequestInsightsHideCollapseAndPagination(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	start := time.Date(2002, 6, 8, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE request_id LIKE 'error-insights-%'")
	})
	insert := func(i int, owner, source, phase, message, model string, upstream *int) {
		_, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{RequestID: fmt.Sprintf("error-insights-%d", i),
			CreatedAt: start.Add(time.Duration(i) * time.Minute), Platform: "openai", ErrorPhase: phase, ErrorType: "billing_error",
			ErrorOwner: owner, ErrorSource: source, StatusCode: 403, UpstreamStatusCode: upstream, ErrorMessage: message, Model: model, Severity: "P3"})
		require.NoError(t, err)
	}
	insert(1, "client", "client_request", "request", service.InsufficientUserBalanceMessage, "model-a", nil)
	insert(2, "client", "client_request", "request", "Insufficient user balance", "model-b", nil)
	upstream := 403
	insert(3, "provider", "upstream_http", "upstream", "Insufficient user balance", "model-a", &upstream)
	insert(4, "client", "client_request", "auth", "Invalid API key", "model-c", nil)
	insert(5, "", "", "request", "Insufficient user balance", "model-c", nil)
	filter := &service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, View: "all", UsageInsights: true, BalanceMode: "hide", Page: 1, PageSize: 1}
	out, err := repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, 3, out.Total, "upstream balance, other 403 and unknown source must remain visible")
	require.EqualValues(t, 3, out.Insights.Total, "aggregate must not count just the page")
	require.Len(t, out.Errors, 1)
	require.Len(t, out.Insights.Accounts, 1)
	require.Empty(t, out.Insights.Accounts[0].Key)
	filter.InsightsOnly = true
	insightsOnly, err := repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, out.Insights, insightsOnly.Insights, "mail and report must use the same aggregation and filter")
	require.Empty(t, insightsOnly.Errors, "aggregate-only reads must not retrieve raw records")
	filter.InsightsOnly = false
	filter.BalanceMode = "collapse"
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, 4, out.Total)
	require.EqualValues(t, 5, out.Insights.Total, "collapse must retain actual chart count")
	filter.Page = 4
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Len(t, out.Errors, 1)
	require.Equal(t, "error-insights-2", out.Errors[0].RequestID)
	require.EqualValues(t, 2, out.Errors[0].CollapsedCount)
	filter.Model = "model-a"
	filter.Page = 1
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, 2, out.Total)
	require.EqualValues(t, 2, out.Insights.Total)
	filter.BalanceMode = ""
	filter.Model = ""
	filter.StatusCodes = []int{403}
	filter.PageSize = 20
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, 5, out.Total)
	for _, row := range out.Errors {
		require.Zero(t, row.CollapsedCount)
	}
	filter.EndTime = &start
	out, err = repo.ListErrorLogs(ctx, filter)
	require.NoError(t, err)
	require.Zero(t, out.Total)
	require.Zero(t, out.Insights.Total)
}

func TestErrorRequestInsightsLongTail(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	start := time.Date(2002, 6, 9, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE request_id LIKE 'error-insights-tail-%'")
	})
	for i := 0; i < 14; i++ {
		_, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{RequestID: fmt.Sprintf("error-insights-tail-%d", i), CreatedAt: start, Platform: "openai", ErrorPhase: "upstream", ErrorType: fmt.Sprintf("type-%02d", i), ErrorOwner: "provider", ErrorSource: "upstream_http", StatusCode: 502, Model: fmt.Sprintf("model-%02d", i), Severity: "P3"})
		require.NoError(t, err)
	}
	out, err := repo.ListErrorLogs(ctx, &service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, View: "all", UsageInsights: true})
	require.NoError(t, err)
	require.EqualValues(t, 14, out.Insights.Total)
	for _, dimension := range []struct {
		prefix  string
		buckets []service.OpsErrorInsightBucket
	}{
		{prefix: "type", buckets: out.Insights.Types},
		{prefix: "model", buckets: out.Insights.Models},
	} {
		require.Len(t, dimension.buckets, 11)
		want := []service.OpsErrorInsightBucket{{Key: "__other__", Label: "__other__", Count: 4}}
		for i := 0; i < 10; i++ {
			key := fmt.Sprintf("%s-%02d", dimension.prefix, i)
			want = append(want, service.OpsErrorInsightBucket{Key: key, Label: key, Count: 1})
		}
		require.ElementsMatch(t, want, dimension.buckets)
	}
}

func TestErrorRequestInsightsEntityLongTail(t *testing.T) {
	for _, tc := range []struct {
		name       string
		assigned   int
		unassigned int
	}{
		{name: "low_count_unassigned", assigned: 11, unassigned: 1},
		{name: "high_count_unassigned", assigned: 11, unassigned: 3},
		{name: "no_unassigned", assigned: 11},
		{name: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client := testEntClient(t)
			repo := NewOpsRepository(integrationDB).(*opsRepository)
			start := time.Date(2002, 6, 10, 0, 0, 0, 0, time.UTC)
			end := start.Add(time.Hour)
			prefix := "error-insights-entities-" + tc.name + "-"
			var accountIDs, groupIDs []int64
			t.Cleanup(func() {
				_, err := integrationDB.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE request_id LIKE $1", prefix+"%")
				require.NoError(t, err)
				for _, id := range accountIDs {
					_, err := integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", id)
					require.NoError(t, err)
				}
				for _, id := range groupIDs {
					_, err := integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", id)
					require.NoError(t, err)
				}
			})
			insert := func(requestID string, accountID, groupID *int64) {
				_, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
					RequestID: prefix + requestID, CreatedAt: start, Platform: "openai",
					AccountID: accountID, GroupID: groupID, ErrorPhase: "upstream", ErrorType: "api_error",
					ErrorOwner: "provider", ErrorSource: "upstream_http", StatusCode: 502, Severity: "P3",
				})
				require.NoError(t, err)
			}
			expected := map[string][]service.OpsErrorInsightBucket{"accounts": {}, "groups": {}}
			for i := 0; i < tc.assigned; i++ {
				account := mustCreateAccount(t, client, &service.Account{Name: fmt.Sprintf("%saccount-%02d", prefix, i), Platform: "openai"})
				accountIDs = append(accountIDs, account.ID)
				group := mustCreateGroup(t, client, &service.Group{Name: fmt.Sprintf("%sgroup-%02d", prefix, i), Platform: "openai"})
				groupIDs = append(groupIDs, group.ID)
				expected["accounts"] = append(expected["accounts"], service.OpsErrorInsightBucket{Key: strconv.FormatInt(account.ID, 10), Label: account.Name, Count: 2})
				expected["groups"] = append(expected["groups"], service.OpsErrorInsightBucket{Key: strconv.FormatInt(group.ID, 10), Label: group.Name, Count: 2})
				// Eleven assigned entities each outrank the low-count NULL bucket.
				for j := 0; j < 2; j++ {
					insert(fmt.Sprintf("%d-%d", i, j), &account.ID, &group.ID)
				}
			}
			for i := 0; i < tc.unassigned; i++ {
				insert(fmt.Sprintf("unassigned-%d", i), nil, nil)
			}
			filter := &service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, View: "all", UsageInsights: true, PageSize: 1}
			out, err := repo.ListErrorLogs(ctx, filter)
			require.NoError(t, err)
			require.NotNil(t, out.Insights)
			total := int64(tc.assigned*2 + tc.unassigned)
			require.EqualValues(t, total, out.Total)
			require.Equal(t, total, out.Insights.Total)
			for name, buckets := range map[string][]service.OpsErrorInsightBucket{"accounts": out.Insights.Accounts, "groups": out.Insights.Groups} {
				t.Run(name, func(t *testing.T) {
					want := expected[name]
					// Tied counts use the textual ID, rather than insertion order.
					sort.Slice(want, func(i, j int) bool { return want[i].Key < want[j].Key })
					if len(want) > 10 {
						want = append(want[:10], service.OpsErrorInsightBucket{Key: "__other__", Label: "__other__", Count: 2})
					}
					if tc.unassigned > 0 {
						want = append(want, service.OpsErrorInsightBucket{Key: "", Label: "", Count: int64(tc.unassigned)})
					}
					require.Len(t, buckets, len(want), "only assigned entities consume the Top 10 slots")
					require.ElementsMatch(t, want, buckets, "unassigned must stay separate from assigned Top 10 and Other")
					var sum int64
					for i, bucket := range buckets {
						sum += bucket.Count
						if i > 0 {
							require.GreaterOrEqual(t, buckets[i-1].Count, bucket.Count)
						}
					}
					require.Equal(t, out.Insights.Total, sum)
				})
			}
			if total == 0 {
				require.Empty(t, out.Errors)
				require.Empty(t, out.Insights.Types)
				require.Empty(t, out.Insights.Models)
			} else {
				require.Len(t, out.Errors, 1, "insights must include errors beyond this page")
				require.Equal(t, []service.OpsErrorInsightBucket{{Key: "api_error", Label: "api_error", Count: total}}, out.Insights.Types)
				require.Equal(t, []service.OpsErrorInsightBucket{{Key: "", Label: "", Count: total}}, out.Insights.Models)
			}
			repeated, err := repo.ListErrorLogs(ctx, filter)
			require.NoError(t, err)
			require.Equal(t, out.Insights, repeated.Insights, "tied buckets must have stable ordering")
		})
	}
}
