//go:build unit

package server_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type reconciliationContract struct {
	service.ChannelRepository
	service.ReconciliationStore
}

func (reconciliationContract) ReconciliationEnabled(context.Context) (bool, error) { return false, nil }
func reconciliationHandler() gin.HandlerFunc {
	return adminhandler.NewChannelHandler(service.NewChannelService(reconciliationContract{}, nil, nil, nil, nil), nil, nil).ProfitReconciliation
}
func TestProfitReconciliationDayValidation(t *testing.T) {
	r := gin.New()
	r.GET("/read", reconciliationHandler())
	r.POST("/read", reconciliationHandler())
	for _, day := range []string{"", "2024-02-30", "2025-1-2", "9999-01-01", time.Now().In(service.ProfitConsumptionLocation()).Format(time.DateOnly)} {
		for _, method := range []string{"GET", "POST"} {
			status, _ := doRequest(t, r, method, "/read?day="+day, "", nil)
			require.Equal(t, 400, status)
		}
	}
}

func doRequest(t *testing.T, router http.Handler, method, path, body string, headers map[string]string) (int, string) {
	t.Helper()

	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	respBody, err := io.ReadAll(w.Result().Body)
	require.NoError(t, err)

	return w.Result().StatusCode, string(respBody)
}
