//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type userListBudgetCache struct {
	testutil.StubConcurrencyCache
	read func(context.Context, []service.UserWithConcurrency) (map[int64]*service.UserLoadInfo, error)
}

func (s *userListBudgetCache) GetUsersLoadBatch(ctx context.Context, users []service.UserWithConcurrency) (map[int64]*service.UserLoadInfo, error) {
	return s.read(ctx, users)
}

type userListBudgetDebt struct {
	service.AutoCreditRepository
	read func(context.Context, []int64) (map[int64]string, error)
}

func (s *userListBudgetDebt) OutstandingByUsers(ctx context.Context, ids []int64) (map[int64]string, error) {
	return s.read(ctx, ids)
}

type userListBudgetAdmin struct {
	service.AdminService
	list func(context.Context, int, int, service.UserListFilters, string, string) ([]service.User, int64, error)
}

func (s *userListBudgetAdmin) ListUsers(ctx context.Context, page, size int, filters service.UserListFilters, sortBy, order string) ([]service.User, int64, error) {
	return s.list(ctx, page, size, filters, sortBy, order)
}

func requestUserListBudget(h *UserHandler, ctx context.Context, query string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/users"+query, nil).WithContext(ctx)
	h.List(c)
	return rec
}

type userListBudgetPayload struct {
	Data struct {
		Items []UserWithConcurrency `json:"items"`
		Total int64                 `json:"total"`
		Page  int                   `json:"page"`
		Pages int                   `json:"pages"`
	} `json:"data"`
}

func decodeUserListBudget(t *testing.T, rec *httptest.ResponseRecorder) userListBudgetPayload {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload userListBudgetPayload
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	return payload
}

// The cache really blocks until the handler's child deadline. A timeout added
// only to the test request would let the old unbounded handler pass this test.
func TestUserListLoadBudgetDeadlineAndRecovery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	admin := newStubAdminService()
	rpm := 7
	admin.users = []service.User{
		{ID: 42, Concurrency: 5, CurrentRPM: &rpm, Balance: 12,
			GroupRates: map[int64]float64{9: 0.85}, Subscriptions: []service.UserSubscription{{ID: 8, DailyUsageUSD: 10}}},
		{ID: 43, Concurrency: 0},
	}
	var calls atomic.Int32
	var dependencyExited atomic.Bool
	cache := &userListBudgetCache{read: func(ctx context.Context, users []service.UserWithConcurrency) (map[int64]*service.UserLoadInfo, error) {
		require.Equal(t, []service.UserWithConcurrency{{ID: 42, MaxConcurrency: 5}, {ID: 43}}, users)
		if calls.Add(1) == 1 {
			deadline, ok := ctx.Deadline()
			require.True(t, ok, "the handler must bound supplemental reads")
			require.InDelta(t, 2, time.Until(deadline).Seconds(), 0.5)
			// Keep old code from hanging the CI test if the deadline regresses.
			if !ok {
				return nil, errors.New("missing deadline")
			}
			<-ctx.Done()
			dependencyExited.Store(true)
			// A dependency returning a late success must still be unknown.
			return map[int64]*service.UserLoadInfo{42: {CurrentConcurrency: 99}}, nil
		}
		return map[int64]*service.UserLoadInfo{42: {CurrentConcurrency: 3}, 43: {}}, nil
	}}
	h := NewUserHandler(admin, service.NewConcurrencyService(cache), nil, nil, nil, nil, nil)
	debtCalls := 0
	h.SetAutoCredit(&userListBudgetDebt{read: func(ctx context.Context, ids []int64) (map[int64]string, error) {
		debtCalls++
		require.NoError(t, ctx.Err(), "the metric deadline must not cancel the debt query")
		require.Equal(t, []int64{42, 43}, ids)
		return map[int64]string{42: "4.25", 43: "0"}, nil
	}})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := time.Now()
	first := decodeUserListBudget(t, requestUserListBudget(h, ctx, "?page=2&page_size=2&sort_by=concurrency&sort_order=asc&status=active&role=user&search=fixture&group_name=team&api_key_group_id=9&attr[8]=company&include_subscriptions=true"))
	require.Less(t, time.Since(start), 4*time.Second)
	require.True(t, dependencyExited.Load(), "no detached metric worker may survive the response")
	require.NoError(t, ctx.Err())
	require.Len(t, first.Data.Items, 2)
	require.False(t, first.Data.Items[0].ConcurrencyAvailable)
	require.Zero(t, first.Data.Items[0].CurrentConcurrency) // legacy field, availability is authoritative
	require.Equal(t, 7, *first.Data.Items[0].CurrentRPM)
	require.Equal(t, "4.25", first.Data.Items[0].AutoCreditOutstanding)
	require.Equal(t, float64(12), first.Data.Items[0].Balance)
	require.Equal(t, 0.85, first.Data.Items[0].GroupRates[9])
	require.Len(t, first.Data.Items[0].Subscriptions, 1)
	require.Equal(t, int64(8), first.Data.Items[0].Subscriptions[0].ID)
	require.Equal(t, float64(10), first.Data.Items[0].Subscriptions[0].DailyUsageUSD)
	require.Equal(t, int64(2), first.Data.Total)
	require.Equal(t, 2, first.Data.Page)
	require.Equal(t, 1, first.Data.Pages)
	require.Equal(t, 2, admin.lastListUsers.pageSize)
	require.Equal(t, "concurrency", admin.lastListUsers.sortBy)
	require.Equal(t, "asc", admin.lastListUsers.sortOrder)
	require.Equal(t, "active", admin.lastListUsers.filters.Status)
	require.Equal(t, "user", admin.lastListUsers.filters.Role)
	require.Equal(t, "fixture", admin.lastListUsers.filters.Search)
	require.Equal(t, "team", admin.lastListUsers.filters.GroupName)
	require.Equal(t, int64(9), admin.lastListUsers.filters.APIKeyGroupID)
	require.Equal(t, map[int64]string{8: "company"}, admin.lastListUsers.filters.Attributes)
	require.NotNil(t, admin.lastListUsers.filters.IncludeSubscriptions)
	require.True(t, *admin.lastListUsers.filters.IncludeSubscriptions)

	recovered := decodeUserListBudget(t, requestUserListBudget(h, ctx, ""))
	require.True(t, recovered.Data.Items[0].ConcurrencyAvailable)
	require.Equal(t, 3, recovered.Data.Items[0].CurrentConcurrency)
	require.True(t, recovered.Data.Items[1].ConcurrencyAvailable)
	require.Zero(t, recovered.Data.Items[1].CurrentConcurrency)
	require.Equal(t, int32(2), calls.Load(), "one batch read per list, no retries or per-user reads")
	require.Equal(t, 2, debtCalls)
}

func TestUserListLoadBudgetCancellationAndConcurrentRecovery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	entered := make(chan struct{})
	exited := make(chan struct{})
	var calls atomic.Int32
	cache := &userListBudgetCache{read: func(ctx context.Context, _ []service.UserWithConcurrency) (map[int64]*service.UserLoadInfo, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-ctx.Done()
			close(exited)
			return nil, ctx.Err()
		}
		return map[int64]*service.UserLoadInfo{42: {CurrentConcurrency: 2}}, nil
	}}
	// Separate request services keep the fixture's capture fields out of the
	// concurrency assertion; both requests share the real ConcurrencyService.
	concurrency := service.NewConcurrencyService(cache)
	makeHandler := func() *UserHandler {
		admin := newStubAdminService()
		admin.users = []service.User{{ID: 42}}
		return NewUserHandler(admin, concurrency, nil, nil, nil, nil, nil)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *httptest.ResponseRecorder, 1)
	first := makeHandler()
	go func() { done <- requestUserListBudget(first, ctx, "") }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first request did not reach the cache")
	}
	second := decodeUserListBudget(t, requestUserListBudget(makeHandler(), context.Background(), ""))
	require.True(t, second.Data.Items[0].ConcurrencyAvailable, "a slow request must not block other lists")
	require.Equal(t, 2, second.Data.Items[0].CurrentConcurrency)
	select {
	case <-exited:
		t.Fatal("the second request waited for the first metric read to finish")
	default:
	}
	cancel()
	select {
	case rec := <-done:
		payload := decodeUserListBudget(t, rec)
		require.False(t, payload.Data.Items[0].ConcurrencyAvailable)
	case <-time.After(time.Second):
		t.Fatal("request cancellation did not stop the metric read")
	}
	select {
	case <-exited:
	default:
		t.Fatal("metric read survived its request")
	}
	require.Equal(t, int32(2), calls.Load())
}

func TestUserListLoadBudgetErrorsAndRestrictedPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, failure := range []string{"list", "debt", "restricted"} {
		t.Run(failure, func(t *testing.T) {
			var metricCalls, debtCalls int
			admin := &userListBudgetAdmin{list: func(_ context.Context, _, _ int, _ service.UserListFilters, _, _ string) ([]service.User, int64, error) {
				if failure == "list" {
					return nil, 0, errors.New("list unavailable")
				}
				return []service.User{{ID: 42, Balance: 12, Notes: "private fixture"}}, 1, nil
			}}
			cache := &userListBudgetCache{read: func(context.Context, []service.UserWithConcurrency) (map[int64]*service.UserLoadInfo, error) {
				metricCalls++
				return nil, errors.New("metrics unavailable")
			}}
			h := NewUserHandler(admin, service.NewConcurrencyService(cache), nil, nil, nil, nil, nil)
			h.SetAutoCredit(&userListBudgetDebt{read: func(context.Context, []int64) (map[int64]string, error) {
				debtCalls++
				return nil, errors.New("debt unavailable")
			}})
			ctx := context.Background()
			if failure == "restricted" {
				ctx = adminaccess.WithPrincipal(ctx, &adminaccess.Principal{KeyID: "fixture"})
			}
			rec := requestUserListBudget(h, ctx, "")
			if failure == "restricted" {
				require.Equal(t, http.StatusOK, rec.Code)
				require.NotContains(t, rec.Body.String(), "auto_credit_outstanding")
				require.NotContains(t, rec.Body.String(), "private fixture")
			} else {
				require.Equal(t, http.StatusInternalServerError, rec.Code)
			}
			if failure == "debt" {
				require.Equal(t, 1, metricCalls)
				require.Equal(t, 1, debtCalls)
			} else {
				require.Zero(t, metricCalls)
				require.Zero(t, debtCalls)
			}
		})
	}
}
