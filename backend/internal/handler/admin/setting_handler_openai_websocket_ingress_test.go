package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type openAIWebSocketIngressAdminRepo struct{ values map[string]string }

func (*openAIWebSocketIngressAdminRepo) Get(context.Context, string) (*service.Setting, error) {
	return nil, service.ErrSettingNotFound
}
func (r *openAIWebSocketIngressAdminRepo) GetValue(_ context.Context, key string) (string, error) {
	value, ok := r.values[key]
	if !ok {
		return "", service.ErrSettingNotFound
	}
	return value, nil
}
func (r *openAIWebSocketIngressAdminRepo) Set(_ context.Context, key, value string) error {
	if r.values == nil {
		r.values = map[string]string{}
	}
	r.values[key] = value
	return nil
}
func (*openAIWebSocketIngressAdminRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}
func (*openAIWebSocketIngressAdminRepo) SetMultiple(context.Context, map[string]string) error {
	return nil
}
func (r *openAIWebSocketIngressAdminRepo) GetAll(context.Context) (map[string]string, error) {
	return r.values, nil
}
func (*openAIWebSocketIngressAdminRepo) Delete(context.Context, string) error { return nil }

func TestOpenAIWebSocketIngressAdminHandlerValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &openAIWebSocketIngressAdminRepo{values: map[string]string{}}
	handler := &SettingHandler{settingService: service.NewSettingService(repo, nil)}
	router := gin.New()
	router.GET("/settings", handler.GetOpenAIWebSocketIngress)
	router.PUT("/settings", handler.UpdateOpenAIWebSocketIngress)
	request := func(method, body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, req)
		return recorder
	}
	require.Equal(t, http.StatusOK, request(http.MethodPut, `{"mode":"enabled"}`).Code)
	get := request(http.MethodGet, "")
	require.Equal(t, http.StatusOK, get.Code)
	require.Contains(t, get.Body.String(), `"mode":"enabled"`)
	require.Equal(t, http.StatusOK, request(http.MethodPut, `{"enabled":false}`).Code)
	for _, body := range []string{`{"unknown":true}`, `{"mode":"enabled","enabled":false}`, `{"enabled":null}`, `{"mode":false}`, `{"mode":"enabled"} {}`} {
		require.Equal(t, http.StatusBadRequest, request(http.MethodPut, body).Code, body)
	}
}
