package admin

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AccountHandler) GetUpstreamCostGuard(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return
	}
	if h.upstreamBillingProbe == nil {
		response.ErrorFrom(c, service.ErrUpstreamBillingProbeUnavailable)
		return
	}
	view, err := h.upstreamBillingProbe.GetCostGuard(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, view)
}
func (h *AccountHandler) SaveUpstreamCostGuard(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return
	}
	if h.upstreamBillingProbe == nil {
		response.ErrorFrom(c, service.ErrUpstreamBillingProbeUnavailable)
		return
	}
	var req struct {
		Revision time.Time       `json:"revision"`
		Config   json.RawMessage `json:"config"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 16384))
	if err != nil {
		response.BadRequest(c, "Invalid cost guard request")
		return
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&req); err != nil {
		response.BadRequest(c, "Invalid cost guard request")
		return
	}
	if err = d.Decode(new(any)); err != io.EOF {
		response.BadRequest(c, "Unexpected trailing request")
		return
	}
	cfg, err := service.DecodeUpstreamCostGuardConfig(req.Config)
	if err != nil {
		response.BadRequest(c, "Invalid cost guard configuration")
		return
	}
	view, err := h.upstreamBillingProbe.SaveCostGuard(c.Request.Context(), id, cfg, req.Revision)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, view)
}
