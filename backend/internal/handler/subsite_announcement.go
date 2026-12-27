package handler

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SubsiteHandler) ListAnnouncements(c *gin.Context) {
	site, ok := h.ownedSite(c)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	items, result, err := h.announcements.List(c.Request.Context(),
		pagination.PaginationParams{Page: page, PageSize: size},
		service.AnnouncementListFilters{SubsiteID: &site.ID})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	out := make([]dto.Announcement, 0, len(items))
	for i := range items {
		out = append(out, *dto.AnnouncementFromService(&items[i]))
	}
	response.Paginated(c, out, result.Total, page, size)
}

func (h *SubsiteHandler) announcementWriteTarget(c *gin.Context) (*service.Subsite, int64, bool) {
	site, ok := h.ownedSite(c)
	if !ok {
		return nil, 0, false
	}
	if !site.IsActive() {
		response.ErrorFrom(c, service.ErrSubsiteForbidden)
		return nil, 0, false
	}
	if c.Request.Method == http.MethodPost {
		return site, 0, true
	}
	id, err := strconv.ParseInt(c.Param("announcement_id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "invalid announcement id")
		return nil, 0, false
	}
	return site, id, true
}

func (h *SubsiteHandler) SaveAnnouncement(c *gin.Context) {
	site, id, ok := h.announcementWriteTarget(c)
	if !ok {
		return
	}
	// Owner requests never control the audience, actor or site.
	var req struct {
		Title        string `json:"title" binding:"required,max=200"`
		Content      string `json:"content" binding:"required,max=10000"`
		Status       string `json:"status" binding:"required,oneof=draft active archived"`
		NotifyMode   string `json:"notify_mode" binding:"required,oneof=silent popup"`
		ShowInHeader bool   `json:"show_in_header"`
	}
	if !bindSubsiteFields(c, &req) {
		return
	}
	ctx := c.Request.Context()
	var item *service.Announcement
	var err error
	if id == 0 {
		item, err = h.announcements.Create(ctx, &service.CreateAnnouncementInput{
			SubsiteID: &site.ID, ActorID: &site.OwnerUserID, Title: req.Title, Content: req.Content,
			Status: req.Status, NotifyMode: req.NotifyMode, ShowInHeader: req.ShowInHeader,
		})
	} else {
		item, err = h.announcements.Update(ctx, id, &service.UpdateAnnouncementInput{
			SubsiteID: &site.ID, ActorID: &site.OwnerUserID, Title: &req.Title, Content: &req.Content,
			Status: &req.Status, NotifyMode: &req.NotifyMode, ShowInHeader: &req.ShowInHeader,
		})
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.AnnouncementFromService(item))
}

func (h *SubsiteHandler) DeleteAnnouncement(c *gin.Context) {
	site, id, ok := h.announcementWriteTarget(c)
	if !ok {
		return
	}
	if err := h.announcements.Delete(c.Request.Context(), id, &site.ID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}
