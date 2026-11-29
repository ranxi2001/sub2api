package middleware

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGroupAntiDistillationAdmission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, method, path, platform string
		pause                        time.Duration
		err                          error
		status, checks               int
	}{
		{"paused responses", "POST", "/v1/responses", service.PlatformOpenAI, time.Minute, nil, 429, 1},
		{"paused chat", "POST", "/chat/completions", service.PlatformOpenAI, time.Minute, nil, 429, 1},
		{"paused websocket", "GET", "/responses", service.PlatformOpenAI, time.Minute, nil, 204, 0},
		{"disabled or no pause", "POST", "/v1/responses", service.PlatformOpenAI, 0, nil, 204, 1},
		{"cache unavailable", "POST", "/v1/responses", service.PlatformOpenAI, 0, errors.New("unavailable"), 204, 1},
		{"usage remains readable", "GET", "/v1/usage", service.PlatformOpenAI, time.Minute, nil, 204, 0},
		{"models remain readable", "GET", "/v1/models", service.PlatformOpenAI, time.Minute, nil, 204, 0},
		{"media is excluded", "POST", "/v1/images/generations", service.PlatformOpenAI, time.Minute, nil, 204, 0},
		{"Claude protected", "POST", "/v1/messages", service.PlatformAnthropic, time.Minute, nil, 429, 1},
		{"other platform", "POST", "/v1/messages", service.PlatformGemini, time.Minute, nil, 204, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks, forwarded := 0, false
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set(string(ContextKeyAPIKey), &service.APIKey{UserID: 7, Group: &service.Group{ID: 3, Platform: tc.platform}})
			})
			r.Use(GroupAntiDistillation(func(_ context.Context, key *service.APIKey) (time.Duration, error) {
				checks++
				require.EqualValues(t, 7, key.UserID)
				return tc.pause, tc.err
			}))
			r.Handle(tc.method, tc.path, func(c *gin.Context) { forwarded = true; c.Status(204) })
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"model":"public-model","stream":false}`)))
			require.Equal(t, tc.status, w.Code)
			require.Equal(t, tc.checks, checks)
			require.Equal(t, tc.status == 204, forwarded)
			if tc.status == 429 {
				require.Equal(t, "60", w.Header().Get("Retry-After"))
				require.Contains(t, w.Body.String(), "group_anti_distillation_paused")
			}
		})
	}
}

func TestGroupAntiDistillationStreamingRelayRemainsUsable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, platform := range []string{service.PlatformOpenAI, service.PlatformAnthropic} {
		for _, path := range []string{"/v1/messages", "/v1/chat/completions", "/v1/responses"} {
			for _, stream := range []bool{false, true} {
				t.Run(platform+path+fmt.Sprint(stream), func(t *testing.T) {
					checks := 0
					r := gin.New()
					r.Use(func(c *gin.Context) {
						c.Set(string(ContextKeyAPIKey), &service.APIKey{UserID: 7, Group: &service.Group{ID: 3, Platform: platform}})
					})
					r.Use(GroupAntiDistillation(func(context.Context, *service.APIKey) (time.Duration, error) { checks++; return time.Minute, nil }))
					r.POST(path, func(c *gin.Context) {
						body, err := io.ReadAll(c.Request.Body)
						require.NoError(t, err)
						require.Contains(t, string(body), `"stream":true`, "admission must restore the client body")
						c.Status(204)
					})
					w := httptest.NewRecorder()
					r.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(fmt.Sprintf(`{"model":"public-model","stream":%t}`, stream))))
					if stream {
						require.Equal(t, 204, w.Code)
						require.Zero(t, checks)
					} else {
						require.Equal(t, 429, w.Code)
						require.Equal(t, 1, checks)
						if path == "/v1/messages" {
							require.Contains(t, w.Body.String(), `"type":"error"`)
						}
					}
				})
			}
		}
	}
}
