package routes

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func appJSON(c *gin.Context, v any) bool {
	return appJSONLimit(c, v, 65536)
}

func appJSONLimit(c *gin.Context, v any, limit int64) bool {
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		response.BadRequest(c, "invalid_request")
		return false
	}
	return true
}
func appReply(c *gin.Context, data any, err error) {
	if err != nil {
		status, reason := service.AppFailure(err)
		response.ErrorWithDetails(c, status, reason, reason, nil)
		return
	}
	response.Success(c, data)
}

// Clients predating pagination expect all rows as a JSON array.
func appPage(c *gin.Context) (int, int) {
	q := c.Request.URL.Query()
	if !q.Has("page") && !q.Has("page_size") && !q.Has("limit") {
		return 1, 0
	}
	page, size := response.ParsePagination(c)
	return page, min(size, 50)
}

func appListReply(c *gin.Context, out []map[string]any, total int64, page, size int, err error) {
	if err != nil || size == 0 {
		appReply(c, out, err)
		return
	}
	response.Paginated(c, out, total, page, size)
}

func appTime(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	return &t, err
}

func RegisterAppOAuth(v1 *gin.RouterGroup, s *service.AppOAuthService, h *handler.Handlers, jwt middleware.JWTAuthMiddleware, admin middleware.AdminAuthMiddleware, audit middleware.AuditLogMiddleware, step middleware.StepUpAuthMiddleware, settings *service.SettingService, panel *middleware.PanelRateLimiter, cache *redis.Client) {
	if s == nil {
		return
	}
	noStore := func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Next() }
	api := v1.Group("/app-oauth", noStore)
	limit := ratelimit.NewRateLimiter(cache)
	for _, path := range []string{"token", "revoke"} {
		api.POST("/"+path, limit.LimitWithOptions("app-oauth-"+path, 60, time.Minute, mcpRateLimitOptions), func(c *gin.Context) {
			client, secret, ok := c.Request.BasicAuth()
			if !ok {
				c.Header("WWW-Authenticate", "Basic")
				c.JSON(401, gin.H{"error": "invalid_client"})
				return
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
			if c.Request.URL.RawQuery != "" || c.ContentType() != "application/x-www-form-urlencoded" || c.Request.ParseForm() != nil {
				c.JSON(400, gin.H{"error": "invalid_request"})
				return
			}
			for k, v := range c.Request.PostForm {
				if len(v) != 1 || k == "user_id" || k == "key_id" || k == "group_id" || k == "client_id" || k == "client_secret" {
					c.JSON(400, gin.H{"error": "invalid_request"})
					return
				}
			}
			if path == "revoke" && c.Request.PostForm.Get("token") == "" {
				c.JSON(400, gin.H{"error": "invalid_request"})
				return
			}
			out, err := s.Token(c.Request.Context(), client, secret, c.Request.PostForm, path == "revoke")
			if err != nil {
				status, reason := service.AppFailure(err)
				if status == 401 {
					c.Header("WWW-Authenticate", "Basic")
				}
				c.JSON(status, gin.H{"error": reason})
				return
			}
			c.JSON(200, out)
		})
	}
	for _, path := range []string{"me", "usage", "channel"} {
		api.GET("/"+path, limit.LimitWithOptions("app-oauth-resource", 600, time.Minute, mcpRateLimitOptions), func(c *gin.Context) {
			ctx := c.Request.Context()
			for key, values := range c.Request.URL.Query() {
				if path != "usage" || len(values) != 1 || (key != "start" && key != "end") {
					response.BadRequest(c, "invalid_request")
					return
				}
			}
			auth := strings.Fields(c.GetHeader("Authorization"))
			if len(auth) != 2 || !strings.EqualFold(auth[0], "Bearer") {
				response.Unauthorized(c, "invalid_token")
				return
			}
			p, err := s.Authenticate(ctx, auth[1])
			if err != nil {
				appReply(c, nil, err)
				return
			}
			if path == "channel" {
				if !p.Has("channel:read") || !strings.HasPrefix(p.Key.Key, "sk-app.") {
					appReply(c, nil, service.AppError("insufficient_scope"))
					return
				}
				appReply(c, gin.H{"client_id": p.App.ClientID, "name": p.App.Name, "base_url": strings.TrimRight(settings.GetFrontendURL(ctx), "/"), "group_id": p.App.GroupID, "default_model": p.App.Model, "api_key": p.Key.Key}, nil)
				return
			}
			start, e := appTime(c.Query("start"))
			end, e2 := appTime(c.Query("end"))
			if e != nil || e2 != nil || start != nil && end != nil && !start.Before(*end) {
				response.BadRequest(c, "invalid_request")
				return
			}
			data, err := s.Resource(ctx, p, strings.TrimRight(settings.GetFrontendURL(ctx), "/"), path == "usage", start, end)
			appReply(c, data, err)
		})
	}
	user := v1.Group("", noStore, gin.HandlerFunc(jwt), middleware.BackendModeUserGuard(settings), panel.Global(), func(c *gin.Context) {
		if sub, ok := middleware.GetAuthSubjectFromContext(c); !ok || sub.UserID <= 0 {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	user.GET("/app-oauth/apps/:client", func(c *gin.Context) {
		out, err := s.Launch(c.Request.Context(), c.Param("client"))
		if err == service.AppError("invalid_client") {
			response.ErrorWithDetails(c, http.StatusNotFound, "app_not_found", "app_not_found", nil)
			return
		}
		appReply(c, out, err)
	})
	user.POST("/app-oauth/preview", func(c *gin.Context) {
		var req service.AppRequest
		if !appJSON(c, &req) {
			return
		}
		sub, _ := middleware.GetAuthSubjectFromContext(c)
		out, err := s.Preview(c.Request.Context(), sub.UserID, req)
		appReply(c, out, err)
	})
	user.POST("/app-oauth/decision", func(c *gin.Context) {
		var req struct {
			ID       string `json:"request_id"`
			Approved *bool  `json:"approved"`
		}
		if !appJSON(c, &req) {
			return
		}
		if req.Approved == nil {
			response.BadRequest(c, "invalid_request")
			return
		}
		sub, _ := middleware.GetAuthSubjectFromContext(c)
		callback, err := s.Decision(c.Request.Context(), sub.UserID, req.ID, *req.Approved)
		appReply(c, gin.H{"callback_url": callback}, err)
	})
	manage := v1.Group("/admin/oauth-apps", noStore, gin.HandlerFunc(admin), panel.Global(), gin.HandlerFunc(audit), h.Admin.Account.AuthorizeObserver, middleware.AdminComplianceGuard(settings), h.Admin.Account.ScopedAdminKeyAccounts, h.Admin.Account.InitialOAuthProxyGuard)
	manage.GET("", func(c *gin.Context) {
		page, size := appPage(c)
		out, total, err := s.Apps(c.Request.Context(), page, size)
		appListReply(c, out, total, page, size, err)
	})
	grants := func(isAdmin bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			var uid int64
			if !isAdmin {
				sub, _ := middleware.GetAuthSubjectFromContext(c)
				uid = sub.UserID
			}
			if c.Request.Method == "DELETE" {
				id, err := strconv.ParseInt(c.Param("id"), 10, 64)
				if err != nil || id <= 0 {
					response.BadRequest(c, "invalid_request")
					return
				}
				appReply(c, nil, s.Revoke(c.Request.Context(), uid, c.Param("client"), id))
				return
			}
			page, size := appPage(c)
			out, total, err := s.Grants(c.Request.Context(), uid, c.Param("client"), page, size)
			appListReply(c, out, total, page, size, err)
		}
	}
	user.GET("/user/app-grants", grants(false))
	user.DELETE("/user/app-grants/:id", gin.HandlerFunc(audit), grants(false))
	manage.GET("/:client/grants", grants(true))
	manage.DELETE("/:client/grants/:id", gin.HandlerFunc(step), grants(true))
	save := func(action string) gin.HandlerFunc {
		return func(c *gin.Context) {
			var a service.OAuthApp
			if action == "icon" {
				var body struct {
					Icon *string `json:"icon"`
				}
				if !appJSONLimit(c, &body, 144<<10) {
					return
				}
				if body.Icon == nil {
					response.BadRequest(c, "invalid_request")
					return
				}
				a.Icon = *body.Icon
			} else if (action == "create" || action == "update") && !appJSONLimit(c, &a, 208<<10) {
				return
			}
			secret, err := s.Save(c.Request.Context(), c.Param("client"), action, a)
			out := gin.H{}
			if secret != "" {
				out["client_secret"] = secret
			}
			appReply(c, out, err)
		}
	}
	manage.POST("", gin.HandlerFunc(step), save("create"))
	manage.PUT("/:client", gin.HandlerFunc(step), save("update"))
	manage.PUT("/:client/icon", gin.HandlerFunc(step), save("icon"))
	manage.DELETE("/:client", gin.HandlerFunc(step), save("delete"))
	manage.POST("/:client/rotate", gin.HandlerFunc(step), save("rotate"))
}
