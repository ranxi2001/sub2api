//go:build unit

package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIVideoCreateAliasesEnforceCapabilityAndMediaPermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name       string
		capability string
		allowMedia bool
		wantStatus int
	}{
		{"videos", "videos", true, http.StatusInternalServerError},
		{"text-only", "chat_completions", true, http.StatusNotFound},
		{"grok-capability", "grok_media_generation", true, http.StatusNotFound},
		{"media-disabled", "videos", false, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{RunMode: config.RunModeSimple, Gateway: config.GatewayConfig{
				MaxBodySize: 1024 * 1024, TextMaxBodySize: 1024 * 1024,
			}}
			repo := compatibleImagesAccounts{accounts: []service.Account{{
				ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
				Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{1},
				Credentials: map[string]any{"base_url": "https://relay.example/v1", "openai_capabilities": []string{tc.capability}},
			}}}
			gateway := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			videoHandler := handler.NewOpenAIGatewayHandler(gateway, nil, nil, nil, nil, nil, nil, nil, cfg)
			router := gin.New()
			RegisterGatewayRoutes(router, &handler.Handlers{
				Gateway: &handler.GatewayHandler{}, OpenAIGateway: videoHandler,
				AsyncImage: handler.NewAsyncImageHandler(nil, nil),
			}, servermiddleware.APIKeyAuthMiddleware(func(c *gin.Context) {
				groupID := int64(1)
				c.Set(string(servermiddleware.ContextKeyAPIKey), &service.APIKey{
					GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, AllowImageGeneration: tc.allowMedia},
				})
				c.Next()
			}), nil, nil, nil, nil, nil, cfg)
			for _, path := range []string{"/v1/videos", "/v1/videos/generations", "/videos", "/videos/generations"} {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"video-test","seconds":5}`))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				require.Equal(t, tc.wantStatus, w.Code, "%s: %s", path, w.Body.String())
				if tc.wantStatus == http.StatusInternalServerError {
					// Missing user context proves dispatch through the capability gate,
					// without making a paid call or duplicating the handler lifecycle fixture.
					require.Contains(t, w.Body.String(), "User context not found", path)
				} else {
					require.Contains(t, w.Body.String(), "Videos API is not supported for this platform", path)
				}
			}
		})
	}
}
