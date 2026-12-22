package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"strconv"
)

type SubsiteHandler struct{ s *service.SubsiteService }

func NewSubsiteHandler(s *service.SubsiteService) *SubsiteHandler { return &SubsiteHandler{s: s} }
func (h *SubsiteHandler) Service() *service.SubsiteService        { return h.s }
func (h *SubsiteHandler) auth(c *gin.Context) (int64, bool) {
	u, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return 0, false
	}
	return u.UserID, true
}
func (h *SubsiteHandler) site(c *gin.Context) (int64, int64, bool) {
	u, ok := h.auth(c)
	if !ok {
		return 0, 0, false
	}
	id, e := strconv.ParseInt(c.Param("id"), 10, 64)
	if e != nil || id <= 0 {
		response.BadRequest(c, "invalid site id")
		return 0, 0, false
	}
	if _, e = h.s.Authorize(c.Request.Context(), id, u, false); e != nil {
		response.ErrorFrom(c, e)
		return 0, 0, false
	}
	return id, u, true
}
func (h *SubsiteHandler) List(c *gin.Context) {
	u, ok := h.auth(c)
	if !ok {
		return
	}
	v, e := h.s.Repository().List(c.Request.Context(), u, false)
	if e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Success(c, v)
}
func (h *SubsiteHandler) Create(c *gin.Context) {
	u, ok := h.auth(c)
	if !ok {
		return
	}
	var q struct {
		Name           string `json:"site_name"`
		LogoURL        string `json:"logo_url"`
		DomainMode     string `json:"domain_mode"`
		PlatformPrefix string `json:"platform_prefix"`
		PlatformSuffix string `json:"platform_suffix"`
		CustomDomain   string `json:"custom_domain"`
		AdminPassword  string `json:"admin_password"`
		TurnstileToken string `json:"turnstile_token"`
		TencentTicket  string `json:"tencent_ticket"`
		TencentRandstr string `json:"tencent_randstr"`
	}
	if c.ShouldBindJSON(&q) != nil {
		response.BadRequest(c, "invalid request")
		return
	}
	v, e := h.s.OpenSite(c.Request.Context(), u, service.SubsiteOpeningInput{
		SiteName:       q.Name,
		LogoURL:        q.LogoURL,
		DomainMode:     q.DomainMode,
		PlatformPrefix: q.PlatformPrefix,
		PlatformSuffix: q.PlatformSuffix,
		CustomDomain:   q.CustomDomain,
		AdminPassword:  q.AdminPassword,
		CaptchaProof:   captchaProof(q.TurnstileToken, q.TencentTicket, q.TencentRandstr),
		RemoteIP:       c.ClientIP(),
	})
	if e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Created(c, v)
}
func (h *SubsiteHandler) OpeningConfig(c *gin.Context) {
	if _, ok := h.auth(c); !ok {
		return
	}
	v, e := h.s.OpeningConfig(c.Request.Context())
	if e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Success(c, v)
}
func (h *SubsiteHandler) Brand(c *gin.Context) {
	id, u, ok := h.site(c)
	if !ok {
		return
	}
	if c.Request.Method == "GET" {
		v, e := h.s.Repository().Get(c.Request.Context(), id)
		if e != nil {
			response.ErrorFrom(c, e)
			return
		}
		response.Success(c, v)
		return
	}
	var q service.Subsite
	if c.ShouldBindJSON(&q) != nil {
		response.BadRequest(c, "invalid request")
		return
	}
	if e := h.s.Repository().UpdateBrand(c.Request.Context(), id, u, q); e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Success(c, gin.H{"updated": true})
}
func (h *SubsiteHandler) Domains(c *gin.Context) {
	id, u, ok := h.site(c)
	if !ok {
		return
	}
	if c.Request.Method == "GET" {
		v, e := h.s.Repository().Domains(c.Request.Context(), id)
		if e != nil {
			response.ErrorFrom(c, e)
			return
		}
		for i := range v {
			v[i].VerificationToken = ""
		}
		response.Success(c, v)
		return
	}
	var q struct {
		Domain string `json:"domain"`
	}
	if c.ShouldBindJSON(&q) != nil {
		response.BadRequest(c, "invalid request")
		return
	}
	v, e := h.s.AddDomain(c.Request.Context(), id, u, q.Domain)
	if e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Created(c, v)
}
func (h *SubsiteHandler) VerifyDomain(c *gin.Context) {
	id, u, ok := h.site(c)
	if !ok {
		return
	}
	d, e := strconv.ParseInt(c.Param("domain_id"), 10, 64)
	if e != nil {
		response.BadRequest(c, "invalid domain id")
		return
	}
	if e = h.s.VerifyDomain(c.Request.Context(), id, u, d); e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Success(c, gin.H{"verified": true})
}
func (h *SubsiteHandler) Groups(c *gin.Context) {
	id, u, ok := h.site(c)
	if !ok {
		return
	}
	if c.Request.Method == "GET" {
		v, e := h.s.Repository().Groups(c.Request.Context(), id)
		if e != nil {
			response.ErrorFrom(c, e)
			return
		}
		response.Success(c, v)
		return
	}
	var q service.SubsiteGroup
	if c.ShouldBindJSON(&q) != nil {
		response.BadRequest(c, "invalid request")
		return
	}
	if e := h.s.Repository().SetGroup(c.Request.Context(), id, u, false, q); e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Success(c, gin.H{"updated": true})
}
func (h *SubsiteHandler) Customers(c *gin.Context) {
	id, _, ok := h.site(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("page_size", "50"))
	if page < 1 {
		page = 1
	}
	v, e := h.s.Repository().Customers(c.Request.Context(), id, size, (page-1)*size)
	if e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Success(c, v)
}
func RegisterSubsiteRoutes(v1 *gin.RouterGroup, h *SubsiteHandler, jwt middleware.JWTAuthMiddleware, audit middleware.AuditLogMiddleware, settings *service.SettingService, limit *middleware.PanelRateLimiter) {
	if h == nil {
		return
	}
	g := v1.Group("/my-sites")
	g.Use(gin.HandlerFunc(jwt))
	g.Use(middleware.BackendModeUserGuard(settings))
	if limit != nil {
		g.Use(limit.Global())
	}
	if audit != nil {
		g.Use(gin.HandlerFunc(audit))
	}
	g.GET("", h.List)
	g.POST("", h.Create)
	g.GET("/opening-config", h.OpeningConfig)
	g.GET("/:id", h.Brand)
	g.PUT("/:id/brand", h.Brand)
	g.GET("/:id/domains", h.Domains)
	g.POST("/:id/domains", h.Domains)
	g.POST("/:id/domains/:domain_id/verify", h.VerifyDomain)
	g.GET("/:id/groups", h.Groups)
	g.PUT("/:id/groups", h.Groups)
	g.GET("/:id/customers", h.Customers)
	g.GET("/:id/ledger", h.Ledger)
}
