package admin

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChannelRechargeRejectsBodyChannelAndInvalidMethod(t *testing.T) {
	router := gin.New()
	router.POST("/channels/:id/recharges", (&ChannelHandler{}).CreateChannelCostRecord)
	for _, body := range []string{
		`{"channel_name":"Forged","request_id":"aa338b23-ea22-442e-af20-f2814a6c99bb","amount":"10","currency":"CNY","payment_method":"wechat","recharged_at":"2026-01-01T00:00:00Z"}`,
		`{"channel_id":2,"request_id":"aa338b23-ea22-442e-af20-f2814a6c99bb","amount":"10","currency":"CNY","payment_method":"wechat","recharged_at":"2026-01-01T00:00:00Z"}`,
		`{"request_id":"aa338b23-ea22-442e-af20-f2814a6c99bb","amount":"10","currency":"CNY","payment_method":"cash","recharged_at":"2026-01-01T00:00:00Z"}`,
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/channels/manual-example1/recharges", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		require.Equal(t, 400, w.Code)
	}
}
