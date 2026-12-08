package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type usageBudgetRepo struct {
	service.UsageLogRepository
	before func(context.Context, string) error
	calls  []string
}

func (r *usageBudgetRepo) check(ctx context.Context, stage string) error {
	r.calls = append(r.calls, stage)
	if r.before != nil {
		return r.before(ctx, stage)
	}
	return nil
}

func (r *usageBudgetRepo) GetAPIKeyDashboardStats(ctx context.Context, _ int64) (*usagestats.UserDashboardStats, error) {
	if err := r.check(ctx, "dashboard"); err != nil {
		return nil, err
	}
	return &usagestats.UserDashboardStats{TotalRequests: 7}, nil
}

func (r *usageBudgetRepo) GetUsageTrendWithFilters(ctx context.Context, _, _ time.Time, _ string,
	_, _, _, _ int64, _ string, _ *int16, _ *bool, _ *int8) ([]usagestats.TrendDataPoint, error) {
	if err := r.check(ctx, "daily"); err != nil {
		return nil, err
	}
	return []usagestats.TrendDataPoint{{Date: "2026-01-01", Requests: 2}}, nil
}

func (r *usageBudgetRepo) GetModelStatsWithFilters(ctx context.Context, _, _ time.Time,
	_, _, _, _ int64, _ *int16, _ *bool, _ *int8) ([]usagestats.ModelStat, error) {
	if err := r.check(ctx, "models"); err != nil {
		return nil, err
	}
	return []usagestats.ModelStat{{Model: "fixture-model"}}, nil
}

type usageBudgetUsers struct {
	service.UserRepository
	read bool
	err  error
	get  func(context.Context) error
}

func (r *usageBudgetUsers) GetByID(ctx context.Context, id int64) (*service.User, error) {
	r.read = true
	if r.get != nil {
		if err := r.get(ctx); err != nil {
			return nil, err
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	return &service.User{ID: id, Balance: 42.5}, nil
}

func (*usageBudgetUsers) GetUserAvatar(context.Context, int64) (*service.UserAvatar, error) {
	return nil, nil
}

func usageBudgetContext(t *testing.T, ctx context.Context, key *service.APIKey) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage", nil).WithContext(ctx)
	c.Set(string(middleware.ContextKeyAPIKey), key)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
	return c, w
}

func TestUsageStatisticsDeadlinePreservesWallet(t *testing.T) {
	for i, blocked := range []string{"dashboard", "daily", "models"} {
		t.Run(blocked, func(t *testing.T) {
			users := &usageBudgetUsers{}
			var deadline time.Time
			repo := &usageBudgetRepo{before: func(ctx context.Context, stage string) error {
				require.True(t, users.read, "live wallet must be read before any statistics")
				d, ok := ctx.Deadline()
				require.True(t, ok, "every optional query needs a bounded context")
				if deadline.IsZero() {
					deadline = d
				} else {
					require.Equal(t, deadline, d, "queries share one budget, not one budget each")
				}
				if stage == blocked {
					<-ctx.Done()
					return ctx.Err()
				}
				return nil
			}}
			h := &GatewayHandler{
				userService:  service.NewUserService(users, nil, nil, nil),
				usageService: service.NewUsageService(repo, nil, nil, nil),
			}
			// Stale auth data must not replace the fresh wallet read.
			key := &service.APIKey{ID: 7, User: &service.User{Balance: 1}}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c, w := usageBudgetContext(t, ctx, key)
			started := time.Now()
			h.Usage(c)
			require.Less(t, time.Since(started), 3*time.Second)
			require.NoError(t, ctx.Err(), "statistics expiry must not cancel the request")
			require.Equal(t, http.StatusOK, w.Code)
			var body map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			require.Equal(t, 42.5, body["balance"])
			require.Equal(t, 42.5, body["remaining"])
			require.Equal(t, "unrestricted", body["mode"])
			require.Len(t, repo.calls, i+1, "do not start queries after budget exhaustion")
			require.NotContains(t, body, []string{"usage", "daily_usage", "model_stats"}[i])
			if i > 0 {
				require.Contains(t, body, "usage", "keep statistics already completed")
			}
		})
	}
}

func TestUsageFastStatisticsPreserveQuotaResponse(t *testing.T) {
	repo := &usageBudgetRepo{}
	h := &GatewayHandler{usageService: service.NewUsageService(repo, nil, nil, nil)}
	c, w := usageBudgetContext(t, context.Background(), &service.APIKey{
		ID: 7, Status: service.StatusAPIKeyActive, Quota: 10, QuotaUsed: 3,
	})
	h.Usage(c)
	require.Equal(t, http.StatusOK, w.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, "quota_limited", body["mode"])
	require.Equal(t, float64(7), body["remaining"])
	for _, field := range []string{"quota", "usage", "daily_usage", "model_stats"} {
		require.Contains(t, body, field)
	}
}

func TestUsageCanceledRequestDoesNotBecomeUserLookupFailure(t *testing.T) {
	for _, stage := range []string{"before", "wallet", "statistics"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			users := &usageBudgetUsers{get: func(ctx context.Context) error {
				if stage == "wallet" {
					cancel()
				}
				return ctx.Err()
			}}
			repo := &usageBudgetRepo{before: func(ctx context.Context, _ string) error {
				cancel()
				return ctx.Err()
			}}
			h := &GatewayHandler{userService: service.NewUserService(users, nil, nil, nil),
				usageService: service.NewUsageService(repo, nil, nil, nil)}
			if stage == "before" {
				cancel()
			}
			c, w := usageBudgetContext(t, ctx, &service.APIKey{ID: 7})
			h.Usage(c)
			require.Empty(t, w.Body.String())
			require.False(t, c.Writer.Written())
			failures := service.GetOpsStreamErrors(c)
			require.Len(t, failures, 1)
			require.Equal(t, service.OpsClientCanceledCode, failures[0].Code)
			require.True(t, failures[0].RequestScoped)
		})
	}
}

func TestUsageRealWalletFailureStillReturnsError(t *testing.T) {
	users := &usageBudgetUsers{err: errors.New("database unavailable")}
	repo := &usageBudgetRepo{}
	h := &GatewayHandler{userService: service.NewUserService(users, nil, nil, nil),
		usageService: service.NewUsageService(repo, nil, nil, nil)}
	c, w := usageBudgetContext(t, context.Background(), &service.APIKey{ID: 7})
	h.Usage(c)
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.Contains(t, w.Body.String(), "Failed to get user info")
	require.Empty(t, repo.calls)
}

func TestUsageExpiredRequestSkipsWalletAndStatistics(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	users := &usageBudgetUsers{}
	repo := &usageBudgetRepo{}
	h := &GatewayHandler{userService: service.NewUserService(users, nil, nil, nil),
		usageService: service.NewUsageService(repo, nil, nil, nil)}
	c, w := usageBudgetContext(t, ctx, &service.APIKey{ID: 7})
	h.Usage(c)
	require.Equal(t, http.StatusGatewayTimeout, w.Code)
	require.NotContains(t, w.Body.String(), "Failed to get user info")
	require.False(t, users.read)
	require.Empty(t, repo.calls)
}
