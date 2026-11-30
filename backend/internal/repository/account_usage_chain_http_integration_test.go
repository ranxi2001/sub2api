//go:build integration

package repository_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func accountUsageChainRouter(db *sql.DB) *gin.Engine {
	svc := service.NewAccountUsageService(nil, repository.NewUsageLogRepository(nil, db), nil, nil, nil, nil, nil, nil, service.NewUsageCache(), nil, nil)
	h := admin.NewAccountHandler(nil, nil, nil, nil, nil, nil, nil, svc, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.GET("/accounts/:id/today-stats", h.GetTodayStats)
	r.POST("/accounts/today-stats/batch", h.GetBatchTodayStats)
	r.GET("/accounts/:id/stats", h.GetStats)
	return r
}

func accountUsageChainCall(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

// This is a real migrated PostgreSQL -> repository -> service/cache -> admin
// handler oracle. The shared JSON is also rendered by component tests; this is
// deliberately not a browser-to-database or authenticated-router E2E claim.
func TestIssue1100AccountUsageChain(t *testing.T) {
	require.Equal(t, "UTC", timezone.Name(), "the harness fixes both SQL and application windows to UTC")
	db := repository.AccountUsageChainTestDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var account, empty, outsider, user, key int64
	identityBase := time.Now().UnixMicro()
	for i, id := range []*int64{&account, &empty, &outsider} {
		require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO accounts(id,name,platform,type,credentials) VALUES($1,$2,'openai','apikey','{"api_key":"fictional-issue1100"}') RETURNING id`, identityBase+int64(i), fmt.Sprintf("Issue1100 fictional %d", i)).Scan(id))
	}
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash) VALUES('issue1100@example.invalid','fixture') RETURNING id`).Scan(&user))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name) VALUES($1,'fictional-issue1100','fixture') RETURNING id`, user).Scan(&key))
	today := timezone.Today()
	start := today.AddDate(0, 0, -29)
	// Inclusive lower bounds, exclusive upper bound, previous day, and a row
	// outside the modal window. Each row has distinct token and charge totals.
	for i, at := range []time.Time{today, today.Add(-time.Second), start, start.Add(-time.Second), today.AddDate(0, 0, 1)} {
		n := 1 << i
		_, err := db.ExecContext(ctx, `INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,input_tokens,total_cost,actual_cost,account_stats_cost,account_rate_multiplier,created_at) VALUES($1,$2,$3,$4,'fictional-model',$5,$6,$7,$8,0.5,$9)`, user, key, account, fmt.Sprintf("issue1100-%d", i), 100*n, 5*n, 3*n, 4*n, at)
		require.NoError(t, err)
	}
	_, err := db.ExecContext(ctx, `INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,input_tokens,total_cost,actual_cost,created_at) VALUES($1,$2,$3,'issue1100-outsider','fictional-model',99999,99,99,$4)`, user, key, outsider, today)
	require.NoError(t, err)
	path := fmt.Sprintf("/accounts/%d/today-stats", account)
	// A fixed closed portion of the window makes this independent of how soon
	// after midnight CI starts. Pending reads must never establish a zero.
	values, err := repository.NewUsageLogRepository(nil, db).(interface {
		GetAccountListStatsBatch(context.Context, []int64, time.Time, time.Time) (map[int64]*usagestats.AccountStats, error)
	}).GetAccountListStatsBatch(ctx, []int64{account}, start, today.AddDate(0, 0, 1))
	require.ErrorIs(t, err, service.ErrAccountUsageBuilding)
	require.Nil(t, values)
	// Run the actual production worker, rather than fabricating rollup rows or
	// deleting pending markers to make the reader appear ready.
	worker := repository.NewDashboardAggregationRepository(db).(interface {
		RefreshAccountUsageFinancial(context.Context) (bool, error)
	})
	for i := 0; ; i++ {
		require.Less(t, i, 20, "bounded fixture queue must drain")
		more, err := worker.RefreshAccountUsageFinancial(ctx)
		require.NoError(t, err)
		if !more {
			break
		}
	}
	r := accountUsageChainRouter(db)
	w := accountUsageChainCall(r, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var cold struct{ Data service.WindowStats }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &cold))
	require.Equal(t, "loading", cold.Data.LifetimeStatus)
	require.Equal(t, int64(100), cold.Data.Tokens, "today is available before the lifetime cache completes")
	var ready struct{ Data service.WindowStats }
	require.Eventually(t, func() bool {
		w := accountUsageChainCall(r, http.MethodGet, path, "")
		return w.Code == http.StatusOK && json.Unmarshal(w.Body.Bytes(), &ready) == nil && ready.Data.LifetimeStatus == "ready"
	}, 5*time.Second, 20*time.Millisecond)
	var contract struct {
		Today   service.WindowStats
		Summary usagestats.AccountUsageSummary
	}
	raw, err := os.ReadFile("../../../frontend/src/components/account/__tests__/fixtures/issue1100-usage-chain.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &contract))
	ready.Data.UpdatedAt = nil
	ready.Data.LifetimeUpdatedAt = nil
	require.Equal(t, contract.Today, ready.Data)
	// The list's actual batch route retains account identity and has a warm
	// snapshot path. The empty account must remain a confirmed zero.
	body := fmt.Sprintf(`{"account_ids":[%d,%d,%d]}`, account, empty, account)
	for _, cache := range []string{"miss", "hit"} {
		w = accountUsageChainCall(r, http.MethodPost, "/accounts/today-stats/batch", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, cache, w.Header().Get("X-Snapshot-Cache"))
		var batch struct {
			Data struct{ Stats map[int64]service.WindowStats }
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &batch))
		require.Len(t, batch.Data.Stats, 2)
		require.Equal(t, int64(100), batch.Data.Stats[account].Tokens)
		require.Zero(t, batch.Data.Stats[empty].Tokens)
	}
	for _, id := range []int64{account, empty} {
		w = accountUsageChainCall(r, http.MethodGet, fmt.Sprintf("/accounts/%d/stats?days=30", id), "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var modal struct {
			Data usagestats.AccountUsageStatsResponse
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &modal))
		if id == empty {
			require.Empty(t, modal.Data.History)
			require.Zero(t, modal.Data.Summary.TotalRequests)
			require.Zero(t, modal.Data.Summary.TotalTokens)
			continue
		}
		s := modal.Data.Summary
		require.Equal(t, contract.Summary.TotalRequests, s.TotalRequests)
		require.Equal(t, contract.Summary.TotalTokens, s.TotalTokens)
		require.Equal(t, contract.Summary.TotalCost, s.TotalCost)
		require.Equal(t, contract.Summary.TotalUserCost, s.TotalUserCost)
		require.Equal(t, contract.Summary.TotalStandardCost, s.TotalStandardCost)
		require.Len(t, modal.Data.History, 3)
		require.Equal(t, start.Format("2006-01-02"), modal.Data.History[0].Date)
		require.NotNil(t, s.Today)
		require.Equal(t, ready.Data.Tokens, s.Today.Tokens)
		require.Equal(t, ready.Data.Cost, s.Today.Cost)
	}
}

func TestIssue1100AccountUsageReadFailureIsNotEmpty(t *testing.T) {
	// Closing a private pool creates a genuine database transport/read failure
	// without stopping the shared PostgreSQL service or replacing the repository.
	db, err := sql.Open("postgres", "")
	require.NoError(t, err)
	require.NoError(t, db.Close())
	r := accountUsageChainRouter(db)
	for _, path := range []string{"/accounts/11001100/today-stats", "/accounts/11001100/stats?days=30"} {
		w := accountUsageChainCall(r, http.MethodGet, path, "")
		require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), `"total_requests":0`)
		require.NotContains(t, w.Body.String(), `"tokens":0`)
	}
}
