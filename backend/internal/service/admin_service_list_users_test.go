//go:build unit

package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

type userRepoStubForListUsers struct {
	userRepoStub
	users                 []User
	err                   error
	listWithFiltersParams pagination.PaginationParams
	lastUsedByUserID      map[int64]*time.Time
	lastUsedErr           error
	lastUsedRead          func(context.Context, []int64) (map[int64]*time.Time, error)
}

func (s *userRepoStubForListUsers) ListWithFilters(_ context.Context, params pagination.PaginationParams, _ UserListFilters) ([]User, *pagination.PaginationResult, error) {
	s.listWithFiltersParams = params
	if s.err != nil {
		return nil, nil, s.err
	}
	out := make([]User, len(s.users))
	copy(out, s.users)
	return out, &pagination.PaginationResult{
		Total:    int64(len(out)),
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}

func (s *userRepoStubForListUsers) GetLatestUsedAtByUserIDs(ctx context.Context, userIDs []int64) (map[int64]*time.Time, error) {
	if s.lastUsedRead != nil {
		return s.lastUsedRead(ctx, userIDs)
	}
	if s.lastUsedErr != nil {
		return nil, s.lastUsedErr
	}
	result := make(map[int64]*time.Time, len(userIDs))
	for _, userID := range userIDs {
		if ts, ok := s.lastUsedByUserID[userID]; ok {
			result[userID] = ts
		}
	}
	return result, nil
}

func (s *userRepoStubForListUsers) GetLatestUsedAtByUserID(_ context.Context, userID int64) (*time.Time, error) {
	if s.lastUsedErr != nil {
		return nil, s.lastUsedErr
	}
	return s.lastUsedByUserID[userID], nil
}

type userGroupRateRepoStubForListUsers struct {
	batchCalls int
	singleCall []int64

	batchErr  error
	batchData map[int64]map[int64]float64

	singleErr  map[int64]error
	singleData map[int64]map[int64]float64
}

func (s *userGroupRateRepoStubForListUsers) GetByUserIDs(_ context.Context, _ []int64) (map[int64]map[int64]float64, error) {
	s.batchCalls++
	if s.batchErr != nil {
		return nil, s.batchErr
	}
	return s.batchData, nil
}

func (s *userGroupRateRepoStubForListUsers) GetByUserID(_ context.Context, userID int64) (map[int64]float64, error) {
	s.singleCall = append(s.singleCall, userID)
	if err, ok := s.singleErr[userID]; ok {
		return nil, err
	}
	if rates, ok := s.singleData[userID]; ok {
		return rates, nil
	}
	return map[int64]float64{}, nil
}

func (s *userGroupRateRepoStubForListUsers) GetByUserAndGroup(_ context.Context, userID, groupID int64) (*float64, error) {
	panic("unexpected GetByUserAndGroup call")
}

func (s *userGroupRateRepoStubForListUsers) GetRPMOverrideByUserAndGroup(_ context.Context, _, _ int64) (*int, error) {
	panic("unexpected GetRPMOverrideByUserAndGroup call")
}

func (s *userGroupRateRepoStubForListUsers) SyncUserGroupRates(_ context.Context, userID int64, rates map[int64]*float64) error {
	panic("unexpected SyncUserGroupRates call")
}

func (s *userGroupRateRepoStubForListUsers) GetByGroupID(_ context.Context, _ int64) ([]UserGroupRateEntry, error) {
	panic("unexpected GetByGroupID call")
}

func (s *userGroupRateRepoStubForListUsers) SyncGroupRateMultipliers(_ context.Context, _ int64, _ []GroupRateMultiplierInput) error {
	panic("unexpected SyncGroupRateMultipliers call")
}

func (s *userGroupRateRepoStubForListUsers) SyncGroupRPMOverrides(_ context.Context, _ int64, _ []GroupRPMOverrideInput) error {
	panic("unexpected SyncGroupRPMOverrides call")
}

func (s *userGroupRateRepoStubForListUsers) ClearGroupRPMOverrides(_ context.Context, _ int64) error {
	panic("unexpected ClearGroupRPMOverrides call")
}

func (s *userGroupRateRepoStubForListUsers) GetDeniedModelsByUserAndGroup(_ context.Context, _, _ int64) ([]string, error) {
	panic("unexpected GetDeniedModelsByUserAndGroup call")
}

func (s *userGroupRateRepoStubForListUsers) GetDeniedModelsByUserID(_ context.Context, _ int64) (map[int64][]string, error) {
	panic("unexpected GetDeniedModelsByUserID call")
}

func (s *userGroupRateRepoStubForListUsers) SyncGroupDeniedModels(_ context.Context, _ int64, _ []GroupUserDeniedModelsInput) error {
	panic("unexpected SyncGroupDeniedModels call")
}

func (s *userGroupRateRepoStubForListUsers) ClearGroupDeniedModels(_ context.Context, _ int64) error {
	panic("unexpected ClearGroupDeniedModels call")
}

func (s *userGroupRateRepoStubForListUsers) DeleteByGroupID(_ context.Context, _ int64) error {
	panic("unexpected DeleteByGroupID call")
}

func (s *userGroupRateRepoStubForListUsers) DeleteByUserID(_ context.Context, userID int64) error {
	panic("unexpected DeleteByUserID call")
}

func TestAdminService_ListUsers_BatchRateFallbackToSingle(t *testing.T) {
	userRepo := &userRepoStubForListUsers{
		users: []User{
			{ID: 101, Username: "u1"},
			{ID: 202, Username: "u2"},
		},
	}
	rateRepo := &userGroupRateRepoStubForListUsers{
		batchErr: errors.New("batch unavailable"),
		singleData: map[int64]map[int64]float64{
			101: {11: 1.1},
			202: {22: 2.2},
		},
	}
	svc := &adminServiceImpl{
		userRepo:          userRepo,
		userGroupRateRepo: rateRepo,
	}

	users, total, err := svc.ListUsers(context.Background(), 1, 20, UserListFilters{}, "", "")
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
	require.Len(t, users, 2)
	require.Equal(t, 1, rateRepo.batchCalls)
	require.ElementsMatch(t, []int64{101, 202}, rateRepo.singleCall)
	require.Equal(t, 1.1, users[0].GroupRates[11])
	require.Equal(t, 2.2, users[1].GroupRates[22])
}

func TestAdminService_ListUsers_PassesSortParams(t *testing.T) {
	userRepo := &userRepoStubForListUsers{
		users: []User{{ID: 1, Email: "a@example.com"}},
	}
	svc := &adminServiceImpl{userRepo: userRepo}

	_, _, err := svc.ListUsers(context.Background(), 2, 50, UserListFilters{}, "email", "ASC")
	require.NoError(t, err)
	require.Equal(t, pagination.PaginationParams{
		Page:      2,
		PageSize:  50,
		SortBy:    "email",
		SortOrder: "ASC",
	}, userRepo.listWithFiltersParams)
}

func TestAdminService_ListUsers_PopulatesLastUsedAt(t *testing.T) {
	lastUsed := time.Now().UTC().Add(-30 * time.Minute).Truncate(time.Second)
	userRepo := &userRepoStubForListUsers{
		users: []User{{ID: 101, Email: "u@example.com"}},
		lastUsedByUserID: map[int64]*time.Time{
			101: &lastUsed,
		},
	}
	svc := &adminServiceImpl{userRepo: userRepo}

	users, total, err := svc.ListUsers(context.Background(), 1, 20, UserListFilters{}, "", "")
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, users, 1)
	require.NotNil(t, users[0].LastUsedAt)
	require.WithinDuration(t, lastUsed, *users[0].LastUsedAt, time.Second)
}

func TestAdminService_ListUsers_LastUsedTimeoutKeepsBalanceAndRequestAlive(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	var captured context.Context
	userRepo := &userRepoStubForListUsers{
		users: []User{{ID: 101, Balance: 25.5}},
		lastUsedRead: func(ctx context.Context, ids []int64) (map[int64]*time.Time, error) {
			captured = ctx
			require.Equal(t, []int64{101}, ids)
			deadline, ok := ctx.Deadline()
			require.True(t, ok, "display query must have a separate deadline")
			require.LessOrEqual(t, time.Until(deadline), 2*time.Second)
			<-ctx.Done()
			// Even a late success must not turn an expired query into fresh metadata.
			now := time.Now()
			return map[int64]*time.Time{101: &now}, nil
		},
	}
	rateRepo := &userGroupRateRepoStubForListUsers{batchData: map[int64]map[int64]float64{101: {11: 1.1}}}
	svc := &adminServiceImpl{userRepo: userRepo, userGroupRateRepo: rateRepo}
	users, total, err := svc.ListUsers(parent, 1, 20, UserListFilters{SkipLiveUsage: true}, "balance", "desc")
	require.NoError(t, err)
	require.NoError(t, parent.Err(), "the handler still needs this context for balance/debt reads")
	require.ErrorIs(t, captured.Err(), context.DeadlineExceeded)
	require.Equal(t, int64(1), total)
	require.Len(t, users, 1)
	require.Equal(t, 25.5, users[0].Balance)
	require.Nil(t, users[0].LastUsedAt)
	require.Equal(t, 1.1, users[0].GroupRates[11])
	require.Equal(t, 1, rateRepo.batchCalls)
}

func TestAdminService_ListUsers_LastUsedContextReleasedOnSuccess(t *testing.T) {
	var captured context.Context
	now := time.Now().UTC()
	repo := &userRepoStubForListUsers{
		users: []User{{ID: 101}},
		lastUsedRead: func(ctx context.Context, _ []int64) (map[int64]*time.Time, error) {
			captured = ctx
			return map[int64]*time.Time{101: &now}, nil
		},
	}
	svc := &adminServiceImpl{userRepo: repo}
	users, _, err := svc.ListUsers(context.Background(), 1, 20, UserListFilters{SkipLiveUsage: true}, "", "")
	require.NoError(t, err)
	require.Equal(t, &now, users[0].LastUsedAt)
	require.ErrorIs(t, captured.Err(), context.Canceled)
}

type userRPMBatchListStub struct {
	UserRPMCache
	ids []int64
	err error
}

func (s *userRPMBatchListStub) GetUserRPMBatch(_ context.Context, ids []int64) (map[int64]int, error) {
	s.ids = append([]int64(nil), ids...)
	return map[int64]int{101: 7, 202: 12, 303: 0}, s.err
}
func TestAdminService_ListUsers_ReadsExistingRPMIncludingUnlimitedUsers(t *testing.T) {
	cache := &userRPMBatchListStub{}
	svc := &adminServiceImpl{
		userRepo:     &userRepoStubForListUsers{users: []User{{ID: 101, RPMLimit: 60}, {ID: 202}, {ID: 303, RPMLimit: 10}}},
		userRPMCache: cache,
	}
	users, _, err := svc.ListUsers(context.Background(), 1, 20, UserListFilters{}, "", "")
	require.NoError(t, err)
	require.Equal(t, []int64{101, 202, 303}, cache.ids)
	require.Equal(t, 7, *users[0].CurrentRPM)
	require.Equal(t, 12, *users[1].CurrentRPM)
	require.Equal(t, 0, *users[2].CurrentRPM)
	cache.err = errors.New("redis unavailable")
	users, _, err = svc.ListUsers(context.Background(), 1, 20, UserListFilters{}, "", "")
	require.NoError(t, err)
	for _, user := range users {
		require.Nil(t, user.CurrentRPM)
	}
}

func TestAdminService_ListUsers_SkipDisplayRPM(t *testing.T) {
	cache := &userRPMBatchListStub{}
	svc := &adminServiceImpl{userRepo: &userRepoStubForListUsers{users: []User{{ID: 101}}}, userRPMCache: cache}
	users, _, err := svc.ListUsers(context.Background(), 1, 20, UserListFilters{SkipLiveUsage: true}, "", "")
	require.NoError(t, err)
	require.Nil(t, cache.ids)
	require.Nil(t, users[0].CurrentRPM)
	values, err := svc.GetUserRPMBatchForDisplay(context.Background(), []int64{101})
	require.NoError(t, err)
	require.Equal(t, 7, values[101])
}

type userRPMBudgetListStub struct {
	UserRPMCache
	read func(context.Context, []int64) (map[int64]int, error)
}

func (s *userRPMBudgetListStub) GetUserRPMBatch(ctx context.Context, ids []int64) (map[int64]int, error) {
	return s.read(ctx, ids)
}

func TestAdminService_ListUsers_RPMDeadlineAndRecovery(t *testing.T) {
	var calls atomic.Int32
	var exited atomic.Bool
	cache := &userRPMBudgetListStub{read: func(ctx context.Context, ids []int64) (map[int64]int, error) {
		require.Equal(t, []int64{101, 202}, ids)
		if calls.Add(1) == 1 {
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			require.InDelta(t, 2, time.Until(deadline).Seconds(), 0.5)
			if !ok {
				return nil, errors.New("missing deadline")
			}
			<-ctx.Done()
			exited.Store(true)
			// Reject late successes as well as explicit timeout errors.
			return map[int64]int{101: 99, 202: 99}, nil
		}
		return map[int64]int{101: 0, 202: 7}, nil
	}}
	staleRPM := 99
	svc := &adminServiceImpl{
		userRepo: &userRepoStubForListUsers{users: []User{
			{ID: 101, RPMLimit: 10, CurrentRPM: &staleRPM}, {ID: 202},
		}},
		userRPMCache: cache,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := time.Now()
	users, total, err := svc.ListUsers(ctx, 1, 20, UserListFilters{}, "", "")
	require.NoError(t, err)
	require.Less(t, time.Since(start), 4*time.Second)
	require.True(t, exited.Load(), "the timed out dependency must finish before the response")
	require.NoError(t, ctx.Err())
	require.Equal(t, int64(2), total)
	require.Len(t, users, 2)
	for _, user := range users {
		require.Nil(t, user.CurrentRPM)
	}
	users, _, err = svc.ListUsers(ctx, 1, 20, UserListFilters{}, "", "")
	require.NoError(t, err)
	require.Equal(t, 0, *users[0].CurrentRPM)
	require.Equal(t, 7, *users[1].CurrentRPM)
	require.Equal(t, int32(2), calls.Load(), "one batch per request, including unlimited users")
}

func TestAdminService_ListUsers_RPMCancellationDoesNotBlockConcurrentList(t *testing.T) {
	entered := make(chan struct{})
	exited := make(chan struct{})
	var calls atomic.Int32
	cache := &userRPMBudgetListStub{read: func(ctx context.Context, _ []int64) (map[int64]int, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-ctx.Done()
			close(exited)
			return nil, ctx.Err()
		}
		return map[int64]int{101: 7}, nil
	}}
	makeService := func() *adminServiceImpl {
		return &adminServiceImpl{
			userRepo:     &userRepoStubForListUsers{users: []User{{ID: 101}}},
			userRPMCache: cache,
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		users []User
		err   error
	}
	done := make(chan result, 1)
	first := makeService()
	go func() {
		users, _, err := first.ListUsers(ctx, 1, 20, UserListFilters{}, "", "")
		done <- result{users, err}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first request did not reach the RPM cache")
	}
	users, _, err := makeService().ListUsers(context.Background(), 1, 20, UserListFilters{}, "", "")
	require.NoError(t, err)
	require.Equal(t, 7, *users[0].CurrentRPM)
	select {
	case <-exited:
		t.Fatal("the second list waited for the first RPM read to finish")
	default:
	}
	cancel()
	select {
	case result := <-done:
		require.NoError(t, result.err)
		require.Len(t, result.users, 1)
		require.Nil(t, result.users[0].CurrentRPM)
	case <-time.After(time.Second):
		t.Fatal("cancellation did not stop the RPM dependency")
	}
	select {
	case <-exited:
	default:
		t.Fatal("RPM read survived its request")
	}
	require.Equal(t, int32(2), calls.Load())
}

func TestAdminService_ListUsers_RPMUnavailableClearsSnapshot(t *testing.T) {
	staleRPM := 99
	for _, cache := range []UserRPMCache{
		nil,
		&userRPMBudgetListStub{read: func(context.Context, []int64) (map[int64]int, error) {
			return map[int64]int{101: 1}, errors.New("partial failure")
		}},
	} {
		svc := &adminServiceImpl{
			userRepo:     &userRepoStubForListUsers{users: []User{{ID: 101, CurrentRPM: &staleRPM}}},
			userRPMCache: cache,
		}
		users, _, err := svc.ListUsers(context.Background(), 1, 20, UserListFilters{}, "", "")
		require.NoError(t, err)
		require.Nil(t, users[0].CurrentRPM)
	}
}
