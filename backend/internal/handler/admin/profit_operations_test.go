package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type rechargeHTTPRepo struct {
	service.ChannelRepository
	service.UpstreamChannelRepository
	filter service.FundsLedgerFilter
	err    error
}

func (repo *rechargeHTTPRepo) ReadFundsLedger(ctx context.Context, filter service.FundsLedgerFilter) (*service.FundsLedgerSnapshot, error) {
	if _, bounded := ctx.Deadline(); !bounded {
		return nil, errors.New("missing deadline")
	}
	repo.filter = filter
	return &service.FundsLedgerSnapshot{Summary: service.FundsLedgerSummary{Profit: "-5"}, Rows: &[]service.RechargeRow{{ChannelID: filter.CostChannelID, Cost: "5", Profit: "-5"}}}, repo.err
}

func TestRechargeSummaryHTTP(t *testing.T) {
	repo := &rechargeHTTPRepo{}
	handler := NewChannelHandler(service.NewChannelService(repo, nil, nil, nil, nil), nil, nil)
	router := gin.New()
	router.GET("/summary", handler.RechargeSummary)
	get := func(query string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest("GET", "/summary?"+query, nil))
		return out
	}
	const dates = "from=2026-01-01T00:00:00Z&until=2026-01-02T00:00:00Z"
	for _, query := range []string{"", "from=invalid&until=invalid", dates + "&cost_page=0", dates + "&cost_channel_id=invalid", "from=2026-01-01T00:00:00Z&until=2026-04-01T00:00:00Z"} {
		require.Equal(t, 400, get(query).Code)
	}
	require.Zero(t, repo.filter)
	out := get(dates + "&cost_channel_id=manual-fixture1&cost_page=2")
	require.Equal(t, 200, out.Code)
	require.Equal(t, "no-store", out.Header().Get("Cache-Control"))
	require.True(t, repo.filter.Breakdown)
	require.Equal(t, 2, repo.filter.CostPage)
	require.Contains(t, out.Body.String(), `"channel_id":"manual-fixture1"`)
	repo.err = fmt.Errorf("sensitive: %w", context.DeadlineExceeded)
	out = get(dates)
	require.Equal(t, 504, out.Code)
	require.NotContains(t, out.Body.String(), "sensitive")
	require.NotContains(t, out.Body.String(), `"summary"`)
}

func TestProfitOperationsHTTPValidation(t *testing.T) {
	h := NewChannelHandler(nil, nil, nil)
	r := gin.New()
	r.GET("/upstream", h.ProfitOperations)
	for _, q := range []string{"", "?from=invalid&until=invalid", "?from=2026-01-01T00:00:00Z&until=2026-04-01T00:00:00Z"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/upstream"+q, nil))
		require.Equal(t, 400, w.Code, "reject invalid input before repository")
		require.Contains(t, w.Body.String(), "UPSTREAM_OPERATIONS_VALIDATION", "independent analytics must not report model-channel membership errors")
	}
}

type profitHTTPRepo struct {
	service.ChannelRepository
	filter service.UpstreamOperationsFilter
	err    error
}

func (r *profitHTTPRepo) ReadProfitOperations(_ context.Context, f service.UpstreamOperationsFilter) (*service.ProfitOperationsSnapshot, error) {
	r.filter = f
	return &service.ProfitOperationsSnapshot{UpstreamOperationsSnapshot: service.UpstreamOperationsSnapshot{Scope: f, Usage: json.RawMessage(`{"summary":{"requests":2},"rows":[],"total":0}`)}}, r.err
}
func TestProfitOperationsHTTPIndependentScopesAndSafeFailure(t *testing.T) {
	repo := &profitHTTPRepo{}
	h := NewChannelHandler(service.NewChannelService(repo, nil, nil, nil, nil), nil, nil)
	r := gin.New()
	r.GET("/upstream", h.ProfitOperations)
	path := "/upstream?refresh_report=1&from=2026-10-01T00:00:00Z&until=2026-10-02T00:00:00Z&account_id=42&dimension=model&model_scope=upstream&sort=estimated_profit&direction=asc"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	require.Equal(t, 200, w.Code)
	require.Equal(t, int64(42), repo.filter.AccountID)
	require.Equal(t, "model", repo.filter.Dimension)
	require.Contains(t, w.Body.String(), `"requests":2`)
	repo.err = errors.New("sensitive raw SQL credentials token")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	require.Equal(t, 500, w.Code)
	require.Contains(t, w.Body.String(), `"reason":"PROFIT_OPERATIONS_QUERY_FAILED"`)
	require.NotContains(t, w.Body.String(), "sensitive")
	require.NotContains(t, w.Body.String(), `"requests":0`)
	repo.err = fmt.Errorf("sensitive driver details: %w", context.DeadlineExceeded)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	require.Equal(t, 504, w.Code)
	require.Contains(t, w.Body.String(), `"reason":"PROFIT_OPERATIONS_TIMEOUT"`)
	require.NotContains(t, w.Body.String(), "sensitive")
	require.NotContains(t, w.Body.String(), `"requests":0`)
	require.NotContains(t, w.Body.String(), `"summary"`, "timeouts cannot return a partial financial snapshot")
}
