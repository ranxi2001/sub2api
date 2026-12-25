//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type ownerSettings struct{ service.SettingRepository }

func (ownerSettings) GetValue(context.Context, string) (string, error) { return "true", nil }

type ownerHandlerRepo struct {
	service.SubsiteRepository
	service.SubsiteOwnerPricingStore
	markup   float64
	groupID  int64
	override service.SubsiteOwnerOverride
}

func (*ownerHandlerRepo) Get(context.Context, int64) (*service.Subsite, error) {
	return &service.Subsite{ID: 1, OwnerUserID: 2}, nil
}

func (*ownerHandlerRepo) UserPasswordHash(context.Context, int64) (string, error) { return "", nil }

func (repo *ownerHandlerRepo) OwnerMarkup(context.Context, int64, int64) (float64, error) {
	return repo.markup, nil
}

func (repo *ownerHandlerRepo) SetOwnerMarkup(_ context.Context, _, _ int64, rate float64) error {
	repo.markup = rate
	return nil
}

func (repo *ownerHandlerRepo) SetOwnerOverride(_ context.Context, _, _, groupID int64, override service.SubsiteOwnerOverride) error {
	repo.groupID, repo.override = groupID, override
	return nil
}

func TestSubsiteOwnerRequests(t *testing.T) {
	repo := &ownerHandlerRepo{}
	settings := service.NewSettingService(ownerSettings{}, nil)
	handler := NewSubsiteHandler(service.NewSubsiteService(repo, settings))
	router := gin.New()
	userID := int64(2)
	RegisterSubsiteRoutes(router.Group("/api/v1"), handler, func(ctx *gin.Context) {
		ctx.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID})
	}, nil, nil, nil)
	request := func(method, path, body string, status int) response.Response {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, "/api/v1/my-sites"+path, strings.NewReader(body)))
		require.Equal(t, status, recorder.Code, recorder.Body.String())
		var result response.Response
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
		return result
	}
	result := request("POST", "", `{"domain_mode":"custom"}`, 400)
	require.Equal(t, map[string]string{"site_name": "REQUIRED", "custom_domain": "REQUIRED"}, result.Metadata)
	result = request("PUT", "/1/markup", `{"markup_rate":"invalid"}`, 400)
	require.Equal(t, "INVALID_TYPE", result.Metadata["markup_rate"])
	request("PUT", "/1/markup", `{"markup_rate":0.2}`, 200)
	require.Equal(t, map[string]any{"markup_rate": 0.2}, request("GET", "/1/markup", "", 200).Data)
	request("PUT", "/1/markup", `{"markup_rate":0}`, 200)
	require.Zero(t, repo.markup)
	request("PUT", "/1/groups", `{"group_id":7}`, 400)
	require.Zero(t, repo.groupID)
	request("PUT", "/1/groups", `{"group_id":7,"sell_multiplier":1.5}`, 200)
	require.Equal(t, int64(7), repo.groupID)
	require.Equal(t, 1.5, *repo.override.SellMultiplier)
	userID = 3
	request("DELETE", "/1/groups/7", "", 403)
	require.NotNil(t, repo.override.SellMultiplier)
	userID = 2
	request("DELETE", "/1/groups/7", "", 200)
	require.Equal(t, service.SubsiteOwnerOverride{}, repo.override)
}
