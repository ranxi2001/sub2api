//go:build unit

package middleware

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

type qualityMiddlewarePolicy bool

func (p qualityMiddlewarePolicy) APIKeyMultiGroupEnabled(context.Context) (bool, error) {
	return true, nil
}
func (p qualityMiddlewarePolicy) APIKeyGroupQualityRoutingEnabled(context.Context) bool {
	return bool(p)
}
func TestGroupQualityActualHTTPAndWSHandshake(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, transport := range []string{"http", "ws", "ws-no-model", "history"} {
			t.Run(transport+map[bool]string{true: "-enabled", false: "-legacy"}[enabled], func(t *testing.T) {
				cfg := &config.Config{}
				id := int64(1)
				groups := map[int64]*service.Group{1: {ID: 1, Status: service.StatusActive, Platform: service.PlatformOpenAI, RateMultiplier: 1.1}, 2: {ID: 2, Status: service.StatusActive, Platform: service.PlatformOpenAI, RateMultiplier: 1}}
				key := &service.APIKey{ID: 7, UserID: 8, Status: service.StatusActive, GroupID: &id, GroupIDs: []int64{1, 2}, Group: groups[1], User: &service.User{ID: 8, Status: service.StatusActive, Balance: 10}}
				svc := service.NewAPIKeyService(nil, nil, creditFallbackGroups{groups: groups}, nil, nil, nil, cfg)
				svc.SetGroupRouter(&balanceGroupRouter{available: true})
				svc.SetGroupPolicy(qualityMiddlewarePolicy(enabled))
				method, url, body := "POST", "/v1/responses", `{"model":"fixture-model","input":"fixture"}`
				if strings.HasPrefix(transport, "ws") {
					method = "GET"
					body = ""
					if transport == "ws" {
						url += "?model=fixture-model"
					}
				}
				if transport == "history" {
					body = `{"model":"fixture-model","previous_response_id":"resp_fixture"}`
				}
				router := gin.New()
				router.Handle(method, "/v1/responses", func(c *gin.Context) {
					selected, err := selectAPIKeyRequestGroup(c, svc, nil, cfg, key, false)
					require.NoError(t, err)
					want := int64(2)
					if enabled && transport != "ws-no-model" && transport != "history" {
						want = 1
					}
					require.Equal(t, want, *selected.GroupID)
					// Simulate per-turn/queued authorization on changed quality/price. The
					// admission seam pins the original group, so billing/history do not move.
					groups[want].RateMultiplier = 9
					for range 3 {
						pinned, err := svc.PinAPIKeyGroup(c.Request.Context(), key, want)
						require.NoError(t, err)
						require.Equal(t, want, *pinned.GroupID)
					}
					groups[want].IsExclusive = true
					_, err = svc.PinAPIKeyGroup(c.Request.Context(), key, want)
					require.Error(t, err, "revocation rejects instead of switching history")
					c.Status(204)
				})
				request := httptest.NewRequest(method, url, strings.NewReader(body))
				request.Header.Set("Content-Type", "application/json")
				request.Header.Set("session_id", "synthetic-session")
				if strings.HasPrefix(transport, "ws") {
					request.Header.Set("Upgrade", "websocket")
					request.Header.Set("Connection", "Upgrade")
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, request)
				require.Equal(t, 204, rec.Code)
			})
		}
	}
}
