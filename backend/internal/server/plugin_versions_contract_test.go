//go:build unit

package server_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPluginVersionAPIContracts(t *testing.T) {
	router := gin.New()
	manager := service.NewPluginManager(pluginVersionContractRepo{}, nil, &config.Config{}, service.PluginHostInfo{}, nil)
	h := adminhandler.NewPluginHandler(manager)
	router.GET("/api/v1/admin/plugins/:id/versions", h.ListVersions)
	router.POST("/api/v1/admin/plugins/:id/versions/:version_id/rollback", h.RollbackVersion)

	status, body := doRequest(t, router, http.MethodGet, "/api/v1/admin/plugins/7/versions", "", nil)
	require.Equal(t, http.StatusOK, status)
	require.JSONEq(t, `{"code":0,"message":"success","data":[
		{"id":0,"version":"2.0.0","signature_status":"trusted","installed_at":"2026-01-01T12:00:00Z","current":true},
		{"id":3,"version":"1.0.0","signature_status":"unsigned","installed_at":"2026-01-01T12:00:00Z","current":false}
	]}`, body)

	status, body = doRequest(t, router, http.MethodPost, "/api/v1/admin/plugins/7/versions/0/rollback", "", nil)
	require.Equal(t, http.StatusBadRequest, status)
	require.JSONEq(t, `{"code":400,"message":"插件版本 ID 无效"}`, body)
}

type pluginVersionContractRepo struct {
	service.PluginRepository
}

func (pluginVersionContractRepo) ListVersions(context.Context, int64) ([]service.PluginVersion, error) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	return []service.PluginVersion{
		{Current: true, Version: "2.0.0", SignatureStatus: service.PluginSignatureTrusted, InstalledAt: at},
		{ID: 3, Version: "1.0.0", SignatureStatus: service.PluginSignatureUnsigned, InstalledAt: at},
	}, nil
}
