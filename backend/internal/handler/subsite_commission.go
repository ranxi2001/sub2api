package handler

import (
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SubsiteHandler) commissionStore(c *gin.Context) service.CommissionStore {
	store, ok := h.s.Repository().(service.CommissionStore)
	if !ok {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return nil
	}
	return store
}

func (h *SubsiteHandler) OwnerWallet(c *gin.Context) {
	site, _, ok := h.site(c)
	if ok {
		h.wallet(c, site)
	}
}

func (h *SubsiteHandler) AdminWallet(c *gin.Context) {
	site, err := strconv.ParseInt(c.DefaultQuery("subsite_id", "0"), 10, 64)
	if err != nil || site < 0 {
		response.BadRequest(c, "Invalid site")
		return
	}
	h.wallet(c, site)
}

func (h *SubsiteHandler) wallet(c *gin.Context, site int64) {
	store := h.commissionStore(c)
	if store == nil {
		return
	}
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > 1000000 {
		response.BadRequest(c, "Invalid page")
		return
	}
	filter := service.CommissionFilter{Site: site, Source: c.Query("source"), Frozen: c.Query("frozen") == "true", Page: page}
	for name, target := range map[string]**time.Time{"start": &filter.Start, "end": &filter.End} {
		if raw := c.Query(name); raw != "" {
			value, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				response.BadRequest(c, "Invalid timestamp")
				return
			}
			*target = &value
		}
	}
	wallet, err := store.Wallet(c.Request.Context(), filter)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, wallet)
}

func (h *SubsiteHandler) SpendCommission(c *gin.Context) {
	site, actor, ok := h.site(c)
	if ok {
		h.commissionAction(c, site, actor, false)
	}
}

func (h *SubsiteHandler) AdjustCommission(c *gin.Context) {
	actor, ok := h.auth(c)
	if !ok {
		return
	}
	site, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || site <= 0 {
		response.BadRequest(c, "Invalid site")
		return
	}
	h.commissionAction(c, site, actor, true)
}

func (h *SubsiteHandler) commissionAction(c *gin.Context, site, actor int64, admin bool) {
	var action service.CommissionAction
	if c.ShouldBindJSON(&action) != nil || admin != (action.Source == "admin_adjust") {
		response.BadRequest(c, "Invalid commission action")
		return
	}
	code, err := h.s.ApplyCommission(c.Request.Context(), site, actor, action)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, gin.H{"code": code})
}

func (h *SubsiteHandler) ConfigureUpstream(c *gin.Context) {
	var request struct {
		Mode    string `json:"rebate_mode"`
		Account int64  `json:"account_id"`
	}
	site, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || site <= 0 || c.ShouldBindJSON(&request) != nil {
		response.BadRequest(c, "Invalid upstream")
		return
	}
	store := h.commissionStore(c)
	if store == nil {
		return
	}
	if err = store.ConfigureUpstream(c.Request.Context(), site, request.Mode, request.Account); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"updated": true})
}

func (h *SubsiteHandler) CreateUpstreamGroup(c *gin.Context) {
	site, actor, ok := h.site(c)
	if !ok {
		return
	}
	var request struct {
		Name    string `json:"name"`
		Account int64  `json:"account_id"`
	}
	if c.ShouldBindJSON(&request) != nil {
		response.BadRequest(c, "Invalid group")
		return
	}
	store := h.commissionStore(c)
	if store == nil {
		return
	}
	if err := store.CreateUpstreamGroup(c.Request.Context(), site, actor, request.Account, request.Name); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"created": true})
}
