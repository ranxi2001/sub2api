//go:build unit

package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestWanfubaoWebhookRoutesRejectAmbiguousOrders(t *testing.T) {
	r := gin.New()
	deny := func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }
	RegisterPaymentRoutes(r.Group("/api/v1"), &handler.PaymentHandler{}, &handler.PaymentWebhookHandler{}, &admin.PaymentHandler{},
		middleware.JWTAuthMiddleware(deny), middleware.AdminAuthMiddleware(deny), middleware.AuditLogMiddleware(deny), nil, nil, nil)
	for _, suffix := range []string{"5fbao", "qufu"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/payment/webhook/"+suffix+"?orderNo=one&orderNo=two", nil))
		require.Equal(t, http.StatusBadRequest, w.Code, suffix)
		require.Equal(t, "fail", w.Body.String())
	}
}
