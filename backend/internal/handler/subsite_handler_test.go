//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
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
	status   string
	markup   float64
	groupID  int64
	override service.SubsiteOwnerOverride
}

func (r *ownerHandlerRepo) Get(context.Context, int64) (*service.Subsite, error) {
	return &service.Subsite{ID: 1, OwnerUserID: 2, Status: r.status}, nil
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
	handler := NewSubsiteHandler(service.NewSubsiteService(repo, settings), nil)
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
	request("PUT", "/1/groups", `{"group_id":7,"display_name":"Local"}`, 200)
	require.Equal(t, "Local", *repo.override.DisplayName)
	request("PUT", "/1/groups", `{"group_id":7,"display_name":""}`, 200)
	require.Empty(t, *repo.override.DisplayName)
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

type ownerAnnouncementRepo struct {
	service.AnnouncementRepository
	item                 service.Announcement
	listSite, deleteSite *int64
}

func (r *ownerAnnouncementRepo) Create(_ context.Context, a *service.Announcement) error {
	a.ID = 9
	r.item = *a
	return nil
}

func (r *ownerAnnouncementRepo) List(_ context.Context, _ pagination.PaginationParams, filters service.AnnouncementListFilters) ([]service.Announcement, *pagination.PaginationResult, error) {
	r.listSite = filters.SubsiteID
	return []service.Announcement{r.item}, &pagination.PaginationResult{Total: 1}, nil
}

func (r *ownerAnnouncementRepo) GetByID(_ context.Context, id int64) (*service.Announcement, error) {
	if id != r.item.ID {
		return &service.Announcement{ID: id, Targeting: service.AnnouncementTargeting{IncludeSubsites: true}}, nil
	}
	item := r.item
	return &item, nil
}

func (r *ownerAnnouncementRepo) Update(_ context.Context, a *service.Announcement) error {
	r.item = *a
	return nil
}

func (r *ownerAnnouncementRepo) Delete(_ context.Context, _ int64, site *int64) error {
	r.deleteSite = site
	return nil
}

func TestOwnerAnnouncementRoutes(t *testing.T) {
	sites := &ownerHandlerRepo{status: "active"}
	repo := &ownerAnnouncementRepo{}
	settings := service.NewSettingService(ownerSettings{}, nil)
	handler := NewSubsiteHandler(service.NewSubsiteService(sites, settings), service.NewAnnouncementService(repo, nil, nil, nil))
	router := gin.New()
	user := int64(2)
	RegisterSubsiteRoutes(router.Group("/api/v1"), handler, func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user})
	}, nil, nil, nil)
	request := func(method, suffix, body string, status int) {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, "/api/v1/my-sites/1/announcements"+suffix, strings.NewReader(body)))
		require.Equal(t, status, rec.Code, rec.Body.String())
	}
	const body = `{"title":"QQ 联系方式","content":"客服在线时间","status":"active","notify_mode":"popup","show_in_header":true,
		"actor_id":99,"subsite_id":22,"targeting":{"include_subsites":true,"subsite_id":22}}`
	request("POST", "", body, 200)
	require.Equal(t, new(int64(2)), repo.item.CreatedBy)
	require.Equal(t, new(int64(1)), repo.item.Targeting.SubsiteID)
	require.False(t, repo.item.Targeting.IncludeSubsites)
	require.True(t, repo.item.ShowInHeader)
	require.Equal(t, service.AnnouncementNotifyModePopup, repo.item.NotifyMode)
	request("GET", "", "", 200)
	require.Equal(t, new(int64(1)), repo.listSite)
	request("PUT", "/8", body, 404)
	request("PUT", "/9", strings.Replace(body, "active", "archived", 1), 200)
	require.Equal(t, service.AnnouncementStatusArchived, repo.item.Status)
	request("POST", "", strings.Replace(body, "客服在线时间", "   ", 1), 400)
	request("DELETE", "/0", "", 400)
	request("DELETE", "/9", "", 200)
	require.Equal(t, new(int64(1)), repo.deleteSite)
	user = 3
	request("GET", "", "", 403)
	request("POST", "", body, 403)
	request("PUT", "/9", body, 403)
	request("DELETE", "/9", "", 403)
	user = 2
	sites.status = "suspended"
	request("GET", "", "", 200)
	request("POST", "", body, 403)
	request("PUT", "/9", body, 403)
	request("DELETE", "/9", "", 403)
}
