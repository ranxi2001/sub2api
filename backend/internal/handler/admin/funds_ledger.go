package admin

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ChannelHandler) FundsLedger(c *gin.Context) {
	h.readFundsLedger(c, false)
}

func (h *ChannelHandler) RechargeSummary(c *gin.Context) {
	h.readFundsLedger(c, true)
}

func (h *ChannelHandler) readFundsLedger(c *gin.Context, breakdown bool) {
	c.Header("Cache-Control", "no-store")
	from, e1 := time.Parse(time.RFC3339, c.Query("from"))
	until, e2 := time.Parse(time.RFC3339, c.Query("until"))
	incomePage, e3 := strconv.Atoi(c.DefaultQuery("income_page", "1"))
	costPage, e4 := strconv.Atoi(c.DefaultQuery("cost_page", "1"))
	size, e5 := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	f := service.FundsLedgerFilter{From: from, Until: until, IncomePage: incomePage, CostPage: costPage, PageSize: size}
	if breakdown {
		f.Breakdown = true
		f.CostChannelID = c.Query("cost_channel_id")
	}
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || service.NormalizeFundsLedgerFilter(&f) != nil {
		response.ErrorFrom(c, service.ErrFundsLedgerFilter)
		return
	}
	repo, ok := h.upstreamChannelRepo(c)
	if !ok {
		return
	}
	reader, ok := repo.(service.FundsLedgerRepository)
	if !ok {
		response.Error(c, 503, "Funds ledger unavailable")
		return
	}
	ctx := c.Request.Context()
	if breakdown {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	out, err := reader.ReadFundsLedger(ctx, f)
	if breakdown && (errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		response.ErrorWithDetails(c, http.StatusGatewayTimeout, "Recharge summary timed out; retry later", "PROFIT_OPERATIONS_TIMEOUT", nil)
		return
	}
	if err != nil {
		response.Error(c, 503, "Unable to read funds ledger; retry or narrow the period")
		return
	}
	response.Success(c, out)
}
