//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyUpdateDailyResetPUT(t *testing.T) {
	now := time.Now()
	repo := &issue1081HandlerKeys{key: &service.APIKey{ID: 11, UserID: 7, Status: service.StatusActive, QuotaUsed: 17, Usage5h: 2, Usage1d: 4, Usage7d: 8, Window1dStart: &now}}
	svc := service.NewAPIKeyService(repo, nil, nil, nil, nil, nil, &config.Config{})
	router := gin.New()
	router.PUT("/keys/:id", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		NewAPIKeyHandler(svc).Update(c)
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/keys/11", strings.NewReader(`{"reset_daily_quota":true,"reset_rate_limit_usage":false}`))
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Zero(t, repo.key.Usage1d)
	require.Nil(t, repo.key.Window1dStart)
	require.Equal(t, 2.0, repo.key.Usage5h)
	require.Equal(t, 8.0, repo.key.Usage7d)
	require.Equal(t, 17.0, repo.key.QuotaUsed)
}
