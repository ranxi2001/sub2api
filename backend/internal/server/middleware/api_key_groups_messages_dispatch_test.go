//go:build unit

package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type messagesListingRates struct {
	service.UserGroupRateRepository
}

func (messagesListingRates) GetRPMOverrideByUserAndGroup(context.Context, int64, int64) (*int, error) {
	return nil, nil
}

func (messagesListingRates) GetDeniedModelsByUserAndGroup(context.Context, int64, int64) ([]string, error) {
	return nil, nil
}

func TestMultiGroupMessagesDispatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		path, platform string
		dispatch       bool
		wantID         int64
	}{
		{"/v1/messages", service.PlatformAnthropic, false, 2},
		{"/v1/messages", service.PlatformOpenAI, true, 2},
		{"/v1/messages/count_tokens", service.PlatformAnthropic, false, 2},
		{"/v1/messages/count_tokens", service.PlatformOpenAI, true, 2},
		{"/messages/count_tokens", service.PlatformDeepseek, false, 2},
		{"/v1/responses", service.PlatformOpenAI, true, 1},
		{"/responses", service.PlatformOpenAI, true, 1},
		{"/v1/chat/completions", service.PlatformOpenAI, true, 1},
		{"/v1/models", service.PlatformAnthropic, false, 1},
		{"/v1/messages", service.PlatformOpenAI, false, 0},
	} {
		t.Run(tc.path+"/"+tc.platform, func(t *testing.T) {
			cfg := &config.Config{}
			id := int64(1)
			groups := map[int64]*service.Group{
				1: {ID: 1, Status: service.StatusActive, Platform: service.PlatformOpenAI, RateMultiplier: 0.1},
				2: {ID: 2, Status: service.StatusActive, Platform: tc.platform, AllowMessagesDispatch: tc.dispatch, RateMultiplier: 1},
			}
			key := &service.APIKey{
				ID: 7, UserID: 8, Status: service.StatusActive, GroupID: &id, GroupIDs: []int64{1, 2}, Group: groups[1],
				User: &service.User{ID: 8, Status: service.StatusActive, Balance: 1},
			}
			var rates service.UserGroupRateRepository
			if tc.path == "/v1/models" {
				rates = messagesListingRates{}
			}
			svc := service.NewAPIKeyService(nil, nil, creditFallbackGroups{groups: groups}, nil, rates, nil, cfg)
			svc.SetGroupRouter(creditFallbackRouter{})
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{"model":"fixture"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			if tc.path == "/v1/models" {
				c.Request = httptest.NewRequest(http.MethodGet, tc.path, nil)
			}

			got, err := selectAPIKeyRequestGroup(c, svc, nil, cfg, key, false)
			if tc.wantID == 0 {
				require.Error(t, err)
				require.Equal(t, "NO_ELIGIBLE_API_KEY_GROUP", infraerrors.Reason(err))
				require.Nil(t, got)
				require.Equal(t, http.StatusForbidden, c.Writer.Status())
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)
			if tc.path == "/v1/models" {
				listed, ok := GetModelListingGroups(c)
				require.True(t, ok)
				require.Len(t, listed, 2)
				require.ElementsMatch(t, []int64{1, 2}, []int64{listed[0].Group.ID, listed[1].Group.ID})
				return
			}
			require.Equal(t, tc.wantID, got.Group.ID)
		})
	}
}
