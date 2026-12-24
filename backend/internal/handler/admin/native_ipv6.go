package admin

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type nativeIPv6Provider interface {
	NativeIPv6() *service.NativeIPv6Service
}

func (h *ProxyHandler) nativeIPv6(c *gin.Context) (*service.NativeIPv6Service, bool) {
	provider, ok := h.adminService.(nativeIPv6Provider)
	if !ok || provider.NativeIPv6() == nil {
		response.ErrorFrom(c, service.ErrNativeIPv6Unavailable)
		return nil, false
	}
	return provider.NativeIPv6(), true
}

// NativeIPv6Status reports whether this server can allocate IPv6 exits.
// GET /api/v1/admin/proxies/native-ipv6
func (h *ProxyHandler) NativeIPv6Status(c *gin.Context) {
	svc, ok := h.nativeIPv6(c)
	if !ok {
		return
	}
	status, err := svc.Status(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, status)
}

type updateNativeIPv6Request struct {
	AutoAssign *bool `json:"auto_assign" binding:"required"`
}

// UpdateNativeIPv6 changes automatic assignment for new accounts.
// PUT /api/v1/admin/proxies/native-ipv6
func (h *ProxyHandler) UpdateNativeIPv6(c *gin.Context) {
	svc, ok := h.nativeIPv6(c)
	if !ok {
		return
	}
	var req updateNativeIPv6Request
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if err := svc.SetAutoAssign(c.Request.Context(), *req.AutoAssign); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	h.NativeIPv6Status(c)
}

// AllocateNativeIPv6 creates one IPv6 exit that a single account can use.
// POST /api/v1/admin/proxies/native-ipv6/allocate
func (h *ProxyHandler) AllocateNativeIPv6(c *gin.Context) {
	svc, ok := h.nativeIPv6(c)
	if !ok {
		return
	}
	executeAdminIdempotentJSON(c, "admin.proxies.native_ipv6.allocate", struct{}{}, service.DefaultWriteIdempotencyTTL(), func(ctx context.Context) (any, error) {
		proxy, err := svc.Allocate(ctx)
		if err != nil {
			return nil, err
		}
		return dto.ProxyFromServiceAdmin(proxy), nil
	})
}
