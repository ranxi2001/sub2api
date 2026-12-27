package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// CustomUpstreamHandler serves the settings that say how to talk to upstreams:
// request rewriting and custom interfaces.
type CustomUpstreamHandler struct {
	config  *service.CustomUpstreamService
	gateway *service.OpenAIGatewayService
}

func NewCustomUpstreamHandler(config *service.CustomUpstreamService, gateway *service.OpenAIGatewayService) *CustomUpstreamHandler {
	return &CustomUpstreamHandler{config: config, gateway: gateway}
}

func (h *CustomUpstreamHandler) RequestRewrites(c *gin.Context) {
	result, err := h.config.RequestRewrites(c.Request.Context())
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *CustomUpstreamHandler) SaveRequestRewrites(c *gin.Context) {
	var in service.CustomUpstreamConfig[service.RequestRewriteRule]
	if _, ok := catalogInput(c, &in); !ok {
		return
	}
	result, err := h.config.SaveRequestRewrites(c.Request.Context(), in)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

// PreviewRequestRewrites shows what unsaved rules make of a request.
func (h *CustomUpstreamHandler) PreviewRequestRewrites(c *gin.Context) {
	var in service.RequestRewritePreview
	if _, ok := catalogInput(c, &in); !ok {
		return
	}
	result, err := service.PreviewRequestRewrites(in)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *CustomUpstreamHandler) CustomAPIs(c *gin.Context) {
	result, err := h.config.CustomAPIs(c.Request.Context())
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *CustomUpstreamHandler) SaveCustomAPIs(c *gin.Context) {
	var in service.CustomUpstreamConfig[service.CustomAPI]
	if _, ok := catalogInput(c, &in); !ok {
		return
	}
	result, err := h.config.SaveCustomAPIs(c.Request.Context(), in)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

// ReadCustomAPI shows what an unsaved interface reads from a pasted answer.
func (h *CustomUpstreamHandler) ReadCustomAPI(c *gin.Context) { h.checkCustomAPI(c, true) }

// TestCustomAPI makes a real call with an account. The upstream can charge it.
func (h *CustomUpstreamHandler) TestCustomAPI(c *gin.Context) { h.checkCustomAPI(c, false) }

func (h *CustomUpstreamHandler) checkCustomAPI(c *gin.Context, pasted bool) {
	var in service.CustomAPICheck
	if _, ok := catalogInput(c, &in); !ok {
		return
	}
	if pasted == (len(in.Response) == 0) {
		response.BadRequest(c, "Paste an answer to read it, or choose an account to call the upstream")
		return
	}
	result, err := h.gateway.CheckCustomAPI(c.Request.Context(), h.config, in)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *CustomUpstreamHandler) CustomAPITasks(c *gin.Context) {
	tasks, err := h.config.RecentTasks(c.Request.Context(), c.Query("api"))
	if !response.ErrorFrom(c, err) {
		response.Success(c, tasks)
	}
}

// CustomAPIAccounts lists the accounts that offer custom interfaces.
func (h *CustomUpstreamHandler) CustomAPIAccounts(c *gin.Context) {
	accounts, err := h.config.Accounts(c.Request.Context())
	if !response.ErrorFrom(c, err) {
		response.Success(c, accounts)
	}
}

func (h *CustomUpstreamHandler) ChangeCustomAPIAccount(c *gin.Context) {
	var in service.CustomAPIAccountChange
	if _, ok := catalogInput(c, &in); !ok {
		return
	}
	account, err := h.config.ChangeAccount(c.Request.Context(), in)
	if !response.ErrorFrom(c, err) {
		response.Success(c, account)
	}
}
