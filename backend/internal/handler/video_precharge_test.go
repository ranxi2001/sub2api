//go:build unit

package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type videoPrechargeMemory struct {
	videoTaskRepoStub
	value  *service.VideoPrecharge
	posts  int
	amount float64
}

func (m *videoPrechargeMemory) ReserveVideo(_ context.Context, v *service.VideoPrecharge, _ string) error {
	if m.value != nil {
		return service.ErrVideoDuplicate
	}
	m.value = v
	m.amount = v.Amount
	return nil
}
func (m *videoPrechargeMemory) AcceptVideo(_ context.Context, _, upstream string) error {
	m.value.UpstreamID = upstream
	m.value.State = "submitted"
	return nil
}
func (m *videoPrechargeMemory) BeginVideoDispatch(context.Context, string) error {
	m.value.State = "sending"
	return nil
}
func (m *videoPrechargeMemory) SaveVideoReceipt(context.Context, string, *service.VideoTaskReceipt) error {
	return nil
}
func (m *videoPrechargeMemory) FindVideo(_ context.Context, user, key int64, id string) (*service.VideoPrecharge, error) {
	if m.value == nil || m.value.Task.UserID != user || m.value.Task.APIKeyID != key || m.value.Task.TaskID != id {
		return nil, nil
	}
	copy := *m.value
	return &copy, nil
}
func (m *videoPrechargeMemory) ObserveVideo(_ context.Context, _, state string) error {
	if state == "unknown" {
		m.value.State = "review"
	} else {
		m.value.State = state
	}
	return nil
}
func (m *videoPrechargeMemory) ClaimDueVideo(context.Context) (*service.VideoPrecharge, error) {
	return nil, nil
}
func (m *videoPrechargeMemory) FinalizeVideo(_ context.Context, _ string) error     { return nil }
func (m *videoPrechargeMemory) AckVideoCache(context.Context, string, string) error { return nil }

type videoPrechargeAccount struct {
	openAIImagesFailoverAccountRepo
}

func (r videoPrechargeAccount) GetOpenAITurnAdmission(ctx context.Context, id int64) (*service.Account, *service.Account, error) {
	a, e := r.GetByID(ctx, id)
	return a, nil, e
}

func TestVideoPrechargePricesAndFreezesBeforeSinglePost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(24)
	unit := .25
	group := &service.Group{ID: groupID, Platform: service.PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1, VideoPrice720P: &unit}
	account := service.Account{ID: 7, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{groupID}, Concurrency: 4, Credentials: map[string]any{"base_url": "https://video.example/v1", "api_key": "fixture", "openai_capabilities": []string{"videos"}, "model_mapping": map[string]any{"fixture-video": "fixture-video"}}}
	memory := &videoPrechargeMemory{}
	repo := videoPrechargeAccount{openAIImagesFailoverAccountRepo{accounts: []service.Account{account}}}
	slots := &grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}}
	upstream := &grokMediaSlotUpstream{}
	upstream.call = func(req *http.Request, _ int64) (*http.Response, error) {
		if req.Method != http.MethodPost {
			return nil, errors.New("unexpected second upstream request")
		}
		memory.posts++
		if memory.value == nil || memory.value.Amount != 1.25 || memory.value.State != "sending" {
			t.Fatal("funding was not committed before POST")
		}
		return &http.Response{StatusCode: 202, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"upstream-1","status":"queued"}`))}, nil
	}
	cfg := &config.Config{RunMode: config.RunModeStandard}
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	concurrency := service.NewConcurrencyService(slots)
	gateway := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, &videoAcceptanceBindings{openAIVideoBindings: openAIVideoBindings{tasks: map[string]int64{}}}, cfg, nil, concurrency, service.NewBillingService(cfg, nil), nil, billing, upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	h := NewOpenAIGatewayHandler(gateway, concurrency, billing, nil, nil, nil, nil, nil, cfg)
	h.videoTasks = memory
	c, w := grokMediaSlotContext(context.Background(), false)
	key := &service.APIKey{ID: 20, UserID: 10, GroupID: &groupID, Group: group, User: &service.User{ID: 10}}
	body := []byte(`{"model":"fixture-video","prompt":"wave","seconds":5,"size":"1280x720"}`)
	info, err := service.ParseOpenAIVideoRequest("application/json", body)
	require.NoError(t, err)
	h.createPrechargedVideo(c.Request.Context(), c, key, &account, nil, info, body, "application/json", "", service.PlatformOpenAI, func() {})
	require.Equal(t, 1, memory.posts)
	require.Equal(t, http.StatusAccepted, w.Code)
	require.Equal(t, "submitted", memory.value.State)
	require.Equal(t, "upstream-1", memory.value.UpstreamID)
	require.Contains(t, w.Body.String(), memory.value.Task.TaskID)
	require.NotContains(t, w.Body.String(), "upstream-1")
}
