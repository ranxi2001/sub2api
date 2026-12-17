//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 所有候选账号都因上游 400 "No available accounts" 失败、failover 耗尽后，
// 最终返回客户的必须是 503 api_error，绝不能是上游的 400。
func TestNoAvailableAccountsExhaustedReturns503(t *testing.T) {
	gin.SetMode(gin.TestMode)
	err := &service.UpstreamFailoverError{
		StatusCode:   http.StatusBadRequest,
		ResponseBody: []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"No available accounts"}}`),
	}

	t.Run("anthropic", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		(&GatewayHandler{}).handleFailoverExhausted(c, err, service.PlatformAnthropic, false)
		require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
		require.Contains(t, recorder.Body.String(), "api_error")
		require.Contains(t, recorder.Body.String(), "No available accounts")
	})

	t.Run("chat completions", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		(&GatewayHandler{}).handleCCFailoverExhausted(c, err, false)
		require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
		require.Contains(t, recorder.Body.String(), "No available accounts")
	})

	t.Run("responses", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		(&GatewayHandler{}).handleResponsesFailoverExhausted(c, err, false)
		require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
		require.Contains(t, recorder.Body.String(), "No available accounts")
	})

	t.Run("openai", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		(&OpenAIGatewayHandler{}).handleFailoverExhausted(c, err, false)
		require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
		require.Contains(t, recorder.Body.String(), "api_error")
	})
}
