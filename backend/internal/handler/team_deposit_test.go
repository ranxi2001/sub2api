//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

type depositHandlerRepo struct {
	service.TeamRuntimeRepository
	ended, review, reserved int
	estimate                decimal.Decimal
	actor                   int64
}

func (r *depositHandlerRepo) PreviewTeamDeposit(_ context.Context, team, user int64) (*service.TeamDepositPreview, error) {
	if team != 7 {
		return nil, service.ErrTeamForbidden
	}
	r.actor = user
	return &service.TeamDepositPreview{Balance: 100, Available: 92, Reserved: 8, Active: 1}, nil
}

func (*depositHandlerRepo) BeginPersonalTransferLease(context.Context, int64, string, service.PersonalLeaseOrigin) (bool, error) {
	return true, nil
}
func (r *depositHandlerRepo) EndPersonalTransferLease(context.Context, string) error {
	r.ended++
	return nil
}
func (r *depositHandlerRepo) MarkPersonalTransferUncertain(context.Context, string) error {
	r.review++
	return nil
}
func (r *depositHandlerRepo) ReservePersonalTransfer(_ context.Context, _ int64, _ string, amount decimal.Decimal) error {
	if !amount.IsZero() {
		return service.ErrTeamInvalidAmount
	}
	r.reserved++
	return nil
}

type depositHandlerSettings struct{ service.SettingRepository }

func (*depositHandlerSettings) GetValue(context.Context, string) (string, error) { return "true", nil }

func (r *depositHandlerRepo) begin(t *testing.T) (context.Context, func()) {
	t.Helper()
	keys := &service.APIKeyService{}
	keys.SetCollaboration(service.NewTeamService(r, nil, nil, service.NewSettingService(&depositHandlerSettings{}, nil)), nil)
	ctx, done, err := keys.BeginTeamRequest(t.Context(), &service.APIKey{ID: 9, UserID: 11})
	require.NoError(t, err)
	require.True(t, service.TeamRequestFromContext(ctx).Personal())
	return ctx, done
}

func TestTeamDepositPreviewUsesInteractiveActor(t *testing.T) {
	repo := &depositHandlerRepo{}
	h := NewTeamHandler(service.NewTeamService(repo, nil, nil, nil), nil, nil, nil)
	get := func(method string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11})
		c.Set("auth_method", method)
		c.Params = gin.Params{{Key: "id", Value: "7"}}
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/teams/7/wallet/deposit/preview?user_id=99", nil)
		h.DepositPreview(c)
		return w
	}
	require.Equal(t, http.StatusForbidden, get("user_api_key").Code)
	require.Zero(t, repo.actor)
	w := get(service.AuditAuthMethodJWT)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	require.EqualValues(t, 11, repo.actor)
	require.Contains(t, w.Body.String(), `"available":92`)
	require.NotContains(t, w.Body.String(), "owner")
}

func TestTeamDepositPinnedSubscriptionOnly(t *testing.T) {
	r := &depositHandlerRepo{}
	ctx, done := r.begin(t)
	defer done()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/messages", nil)
	group := int64(4)
	fallback := int64(5)
	k := &service.APIKey{UserID: 11, GroupID: &group, Group: &service.Group{ID: 4, SubscriptionType: service.SubscriptionTypeSubscription}}
	sub := &service.UserSubscription{ID: 3, UserID: 11, GroupID: 4}
	run := func(sub *service.UserSubscription) {
		t.Helper()
		release, err := reserveInflightBalance(c, nil, nil, k, sub, tokenInflightEstimate("example", nil))
		require.NoError(t, err)
		release()
	}
	run(nil)
	k.GroupIDs = []int64{4, 5}
	run(sub)
	k.GroupIDs = nil
	k.Group.FallbackGroupID = &fallback
	run(sub)
	k.Group.FallbackGroupID = nil
	k.Group.FallbackGroupIDOnInvalidRequest = &fallback
	run(sub)
	k.Group.FallbackGroupIDOnInvalidRequest = nil
	run(&service.UserSubscription{ID: 3, UserID: 12, GroupID: 4})
	release, err := reserveInflightBalance(c, nil, nil, k, sub, service.InflightEstimateRequest{Kind: service.InflightEstimateVideo})
	require.NoError(t, err)
	release()
	require.Zero(t, r.reserved)
	run(sub)
	require.Equal(t, 1, r.reserved)
}

func TestTeamDepositUsageOverflowAndPanic(t *testing.T) {
	pool := service.NewUsageRecordWorkerPoolWithOptions(service.UsageRecordWorkerPoolOptions{
		WorkerCount: 1, QueueSize: 1, TaskTimeout: time.Minute, OverflowPolicy: config.UsageRecordOverflowPolicyDrop,
	})
	t.Cleanup(pool.Stop)
	started, block := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(block) })
	require.Equal(t, service.UsageRecordSubmitModeEnqueued, pool.Submit(func(context.Context) { close(started); <-block }))
	<-started
	require.Equal(t, service.UsageRecordSubmitModeEnqueued, pool.Submit(func(context.Context) { <-block }))
	for _, submit := range []func(context.Context, service.UsageRecordTask){
		(&GatewayHandler{usageRecordWorkerPool: pool}).submitUsageRecordTask,
		(&OpenAIGatewayHandler{usageRecordWorkerPool: pool}).submitUsageRecordTask,
	} {
		repo := &depositHandlerRepo{}
		parent, done := repo.begin(t)
		runs := 0
		submit(parent, func(ctx context.Context) {
			runs++
			require.True(t, service.TeamRequestFromContext(ctx).Personal())
		})
		done()
		require.Equal(t, 1, runs)
		require.Equal(t, 1, repo.ended)
		require.Zero(t, repo.review)
		parent, done = repo.begin(t)
		submit(parent, func(context.Context) { panic("interrupted task") })
		done()
		require.Equal(t, 1, repo.ended)
		require.Equal(t, 1, repo.review)
	}
}

func (r *depositHandlerRepo) EstimatePersonalTransfer(_ context.Context, _ int64, _ string, amount decimal.Decimal) error {
	r.estimate = amount
	return nil
}

func TestTeamDepositRecordsPersonalEstimateWithoutBindingIt(t *testing.T) {
	r := &depositHandlerRepo{}
	ctx, done := r.begin(t)
	cfg := &config.Config{}
	cfg.Billing.InflightReservation.Enabled = true
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	key := &service.APIKey{ID: 9, UserID: 11, User: &service.User{ID: 11}}
	est := &countingEstimator{cost: 0.123456781, priced: true}
	_, release, err := reserveInflightBalanceCtx(ctx, billing, est, key, nil, tokenInflightEstimate("model", nil))
	require.NoError(t, err)
	release()
	require.Equal(t, "0.12345679", r.estimate.String())
	require.Zero(t, r.reserved)
	service.TeamRequestFromContext(ctx).Hold()
	done()
	require.Equal(t, 1, r.review)
}
