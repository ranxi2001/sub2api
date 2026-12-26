//go:build unit

package middleware

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type failoverMiddlewarePolicy bool

func (p failoverMiddlewarePolicy) APIKeyMultiGroupEnabled(context.Context) (bool, error) {
	return true, nil
}
func (p failoverMiddlewarePolicy) APIKeyGroupFailoverEnabled(context.Context) bool { return bool(p) }

func TestGroupFailoverStrictSessionGroupsPreserveLegacy(t *testing.T) {
	for _, strictID := range []int64{1, 2} {
		cfg := &config.Config{}
		cfg.Gateway.OpenAIScheduler.StrictSessionAffinityGroupIDs = []int64{strictID}
		id := int64(1)
		groups := map[int64]*service.Group{
			1: {ID: 1, Status: service.StatusActive, Platform: service.PlatformOpenAI, RateMultiplier: 1},
			2: {ID: 2, Status: service.StatusActive, Platform: service.PlatformOpenAI, RateMultiplier: 2},
		}
		key := &service.APIKey{ID: 7, UserID: 8, Status: service.StatusActive, GroupID: &id, GroupIDs: []int64{1, 2}, Group: groups[1], User: &service.User{ID: 8, Status: service.StatusActive, Balance: 10}}
		svc := service.NewAPIKeyService(nil, nil, creditFallbackGroups{groups: groups}, nil, nil, nil, cfg)
		svc.SetGroupRouter(&balanceGroupRouter{available: true})
		svc.SetGroupPolicy(failoverMiddlewarePolicy(true))
		state := service.NewAPIKeyGroupFailover()
		router := gin.New()
		router.POST("/v1/responses", func(c *gin.Context) {
			selected, err := selectAPIKeyRequestGroup(c, svc, nil, cfg, key, false)
			require.NoError(t, err)
			require.EqualValues(t, 1, *selected.GroupID)
			require.False(t, state.Active())
			require.False(t, state.CapacityMiss(c.Request.Context()))
			c.Status(204)
		})
		r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"fixture","input":"text"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Session-Id", "strict-session-fixture")
		r = r.WithContext(service.WithAPIKeyGroupFailover(r.Context(), state))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, 204, w.Code)
	}
}

func TestGroupFailoverSelectionRechecksTargetPolicy(t *testing.T) {
	for _, mode := range []string{"allowed", "revoked", "inactive", "model", "stream", "subscription", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			cfg := &config.Config{}
			id := int64(1)
			groups := map[int64]*service.Group{
				1: {ID: 1, Status: service.StatusActive, Platform: service.PlatformOpenAI, RateMultiplier: 1},
				2: {ID: 2, Status: service.StatusActive, Platform: service.PlatformOpenAI, RateMultiplier: 2},
			}
			key := &service.APIKey{ID: 7, UserID: 8, Status: service.StatusActive, GroupID: &id, GroupIDs: []int64{1, 2}, Group: groups[1], ModelMapping: map[string]string{"alias": "fixture"}, User: &service.User{ID: 8, Status: service.StatusActive, Balance: 10}}
			svc := service.NewAPIKeyService(nil, nil, creditFallbackGroups{groups: groups}, nil, nil, nil, cfg)
			svc.SetGroupRouter(&balanceGroupRouter{available: true})
			svc.SetGroupPolicy(failoverMiddlewarePolicy(true))
			state := service.NewAPIKeyGroupFailover()
			body := `{"model":"fixture","input":"hello","stream":false}`
			attempt := 0
			router := gin.New()
			router.POST("/v1/responses", func(c *gin.Context) {
				attempt++
				selected, err := selectAPIKeyRequestGroup(c, svc, nil, cfg, key, false)
				if attempt == 1 {
					require.NoError(t, err)
					require.EqualValues(t, 1, *selected.GroupID)
					require.True(t, state.CapacityMiss(c.Request.Context()))
					c.Status(503)
					return
				}
				if mode != "allowed" {
					require.Error(t, err)
					require.Nil(t, selected)
					return
				}
				require.NoError(t, err)
				require.EqualValues(t, 2, *selected.GroupID)
				require.NotSame(t, key, selected)
				require.NotSame(t, key.User, selected.User)
				selected.ModelMapping["alias"] = "changed"
				c.Status(204)
			})
			request := func() *httptest.ResponseRecorder {
				r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				r = r.WithContext(service.WithAPIKeyGroupFailover(r.Context(), state))
				w := httptest.NewRecorder()
				router.ServeHTTP(w, r)
				return w
			}
			require.Equal(t, 503, request().Code)
			require.Equal(t, body, string(state.Next(context.Background())))
			switch mode {
			case "revoked":
				groups[2].IsExclusive = true
			case "inactive":
				groups[2].Status = "inactive"
			case "model":
				groups[2].ModelAllowlist = service.GroupModelAllowlist{Enabled: true, Models: []string{"other"}}
			case "stream":
				groups[2].StreamOnly = true
			case "subscription":
				groups[2].SubscriptionType = service.SubscriptionTypeSubscription
			case "disabled":
				svc.SetGroupPolicy(failoverMiddlewarePolicy(false))
			}
			w := request()
			if mode == "allowed" {
				require.Equal(t, 204, w.Code)
			} else {
				require.GreaterOrEqual(t, w.Code, 400)
			}
			require.EqualValues(t, 1, *key.GroupID)
			require.Same(t, groups[1], key.Group)
			require.Equal(t, "fixture", key.ModelMapping["alias"])
			require.Equal(t, []int64{1, 2}, key.GroupIDs)
			require.Equal(t, float64(10), key.User.Balance)
		})
	}
}
