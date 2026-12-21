package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Use a separate input type. Neither saved documents nor responses contain a
// secret, and the idempotency fingerprint still covers the submitted keys.
type upstreamPoolInput struct {
	ChannelID      int64 `json:"upstream_channel_id"`
	ConfirmChannel bool  `json:"confirm_upstream_channel_binding"`
	service.UpstreamPool
	Lines []struct {
		service.UpstreamLine
		APIKey        string   `json:"api_key"`
		InitialModels []string `json:"initial_models"`
	} `json:"lines"`
}

func (h *AccountHandler) poolAdmin(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	if _, observer := service.ObserverGroupIDs(ctx); observer || adminaccess.RestrictedFromContext(ctx) != nil {
		response.Forbidden(c, "Upstream pools require an unrestricted administrator")
		return false
	}
	if h.upstreamBillingProbe == nil || h.concurrencyService == nil {
		response.Error(c, http.StatusServiceUnavailable, "Upstream pools unavailable")
		return false
	}
	return true
}
func (h *AccountHandler) poolForAction(c *gin.Context) *service.UpstreamPool {
	if !h.poolAdmin(c) {
		return nil
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid pool ID")
		return nil
	}
	p, err := h.upstreamBillingProbe.Pool(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return nil
	}
	return p
}
func (h *AccountHandler) ListUpstreamPools(c *gin.Context) {
	if !h.poolAdmin(c) {
		return
	}
	ctx := c.Request.Context()
	ps, err := h.upstreamBillingProbe.Pools(ctx, 0)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	for i := range ps {
		if err = h.upstreamBillingProbe.PopulatePool(ctx, &ps[i], h.concurrencyService); err != nil {
			response.ErrorFrom(c, err)
			return
		}
	}
	// Channel ownership comes from the existing operations directory. Never
	// store a second, potentially stale channel assignment in a pool document.
	bindings := map[int64]service.UpstreamChannelBinding{}
	if h.upstreamChannels != nil {
		repo, e := h.upstreamChannels.UpstreamChannelRepository()
		if e != nil {
			response.ErrorFrom(c, e)
			return
		}
		ids := []int64{}
		for _, p := range ps {
			for _, l := range p.Lines {
				ids = append(ids, l.AccountID)
			}
		}
		for len(ids) > 0 {
			n := min(len(ids), 100)
			current, e := repo.ReadUpstreamChannelBindings(ctx, ids[:n])
			if e != nil {
				response.ErrorFrom(c, e)
				return
			}
			for _, b := range current {
				bindings[b.AccountID] = b
			}
			ids = ids[n:]
		}
	}
	response.Success(c, gin.H{"items": ps, "bindings": bindings})
}
func (h *AccountHandler) SaveUpstreamPool(c *gin.Context) {
	if !h.poolAdmin(c) {
		return
	}
	var req upstreamPoolInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	if c.ShouldBindJSON(&req) != nil || req.Lines == nil || len(req.Lines) > 100 {
		response.BadRequest(c, "Invalid upstream pool or lines")
		return
	}
	if req.ChannelID < 0 || req.ChannelID > 0 && !req.ConfirmChannel {
		response.ErrorFrom(c, service.ErrUpstreamChannelValidation)
		return
	}
	executeAdminIdempotentJSON(c, "admin.accounts.upstream_pool.save", req, service.DefaultWriteIdempotencyTTL(), func(ctx context.Context) (any, error) {
		p, _, err := h.poolInput(ctx, req)
		if err != nil {
			return nil, err
		}
		if req.ChannelID > 0 {
			ctx = service.WithInitialUpstreamChannel(ctx, req.ChannelID)
		}
		if err := h.upstreamBillingProbe.SavePool(ctx, &p, h.adminService, h.concurrencyService); err != nil {
			return nil, err
		}
		return p, nil
	})
}

func poolSiteKind(site string) string {
	if site == "newapi" {
		return "new_api"
	}
	return site
}

func (h *AccountHandler) poolInput(ctx context.Context, req upstreamPoolInput) (service.UpstreamPool, map[string]service.PoolRemoteGroup, error) {
	p := req.UpstreamPool
	p.Lines = make([]service.UpstreamLine, len(req.Lines))
	needProvider := false
	for i, x := range req.Lines {
		p.Lines[i] = x.UpstreamLine
		if x.AccountID == 0 {
			p.Lines[i].InitialModels = x.InitialModels
			p.Lines[i].Secret = strings.TrimSpace(x.APIKey)
			if x.ProviderKeyID != "" {
				if p.ProviderID <= 0 || p.Lines[i].Secret != "" || !validProviderKeyID(x.ProviderKeyID) {
					return p, nil, service.ErrMatureProviderValidation
				}
				needProvider = true
			}
		}
	}
	if err := p.Validate(); err != nil {
		return p, nil, err
	}
	if !needProvider {
		return p, nil, nil
	}
	m, err := h.poolMetadata(ctx, &p, true)
	return p, m, err
}

func poolKeyGroup(kind string, key providerKeyView, ratios map[string]any) service.PoolRemoteGroup {
	g := service.PoolRemoteGroup{ID: key.GroupID, Name: key.GroupName, Description: key.groupDescription, Rate: key.GroupMultiplier, Available: key.Available, Mixed: key.mixedGroup, Source: "sub2api_groups"}
	if kind == "new_api" {
		g.Source = "new_api_user_groups"
		if key.GroupID == "" {
			g.ID = key.GroupName
			g.DefaultGroup = true
		}
		if g.Rate == nil && g.ID != "" {
			g.Rate = providerMultiplier(ratios[g.ID])
			g.Source = "new_api_pricing"
		}
		if g.ID == "" || g.Mixed || g.ID == "auto" {
			g.Rate = nil
		}
	}
	return g
}

func (h *AccountHandler) poolMetadata(ctx context.Context, p *service.UpstreamPool, resolve bool) (map[string]service.PoolRemoteGroup, error) {
	metadata := map[string]service.PoolRemoteGroup{}
	if p.ProviderID == 0 {
		return metadata, nil
	}
	if h.providerCatalog == nil {
		return nil, service.ErrMatureProviderValidation
	}
	err := h.providerCatalog.withMatureProviderSession(ctx, p.ProviderID, 0, func(ctx context.Context, s *providerSession) error {
		if strings.TrimRight(s.record.BaseURL, "/") != p.BaseURL || poolSiteKind(s.record.SiteType) != p.Kind {
			return service.ErrMatureProviderValidation
		}
		keys, err := s.listKeys(ctx)
		if err != nil {
			return err
		}
		var ratios map[string]any
		if p.Kind == "new_api" {
			// New API pricing is a site-wide quote. A user-specific rate
			// supplied by /self/groups always takes precedence.
			if _, envelope, e := s.call(ctx, http.MethodGet, "/api/pricing", nil, nil, true); e == nil {
				ratios, _ = envelope["group_ratio"].(map[string]any)
			}
		}
		for _, k := range keys {
			metadata[k.ID] = poolKeyGroup(p.Kind, k, ratios)
		}
		if resolve {
			for i := range p.Lines {
				l := &p.Lines[i]
				if l.AccountID != 0 || l.ProviderKeyID == "" {
					continue
				}
				k, e := s.resolveListedKey(ctx, l.ProviderKeyID, keys)
				if e != nil {
					return e
				}
				l.Secret = k.secret
				l.Provenance = map[string]any{"provider_id": p.ProviderID, "provider_revision": s.record.Revision, "provider_name": s.record.Name, "site_type": s.record.SiteType, "key_id": k.ID, "key_name": k.Name, "group_id": k.GroupID, "group_name": k.GroupName, "group_multiplier": k.GroupMultiplier}
			}
		}
		return nil
	})
	if err != nil {
		return nil, providerKeyError(err)
	}
	return metadata, nil
}
func (h *AccountHandler) InspectUpstreamPool(c *gin.Context) {
	if !h.poolAdmin(c) {
		return
	}
	var req upstreamPoolInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	if c.ShouldBindJSON(&req) != nil || req.Lines == nil || len(req.Lines) > 100 {
		response.BadRequest(c, "Invalid upstream pool")
		return
	}
	ctx := c.Request.Context()
	p, metadata, err := h.poolInput(ctx, req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if metadata == nil && p.ProviderID > 0 {
		metadata, err = h.poolMetadata(ctx, &p, false)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
	}
	items, err := h.upstreamBillingProbe.InspectPool(ctx, &p, metadata)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *AccountHandler) syncPool(ctx context.Context, p *service.UpstreamPool) error {
	metadata, err := h.poolMetadata(ctx, p, false)
	if err != nil {
		return err
	}
	return h.upstreamBillingProbe.SyncPool(ctx, p, metadata)
}

func (h *AccountHandler) SyncUpstreamPool(c *gin.Context) {
	p := h.poolForAction(c)
	if p == nil {
		return
	}
	if err := h.syncPool(c.Request.Context(), p); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, p)
}
func (h *AccountHandler) CheckUpstreamPool(c *gin.Context) {
	p := h.poolForAction(c)
	if p == nil {
		return
	}
	var req struct {
		AccountID int64  `json:"account_id"`
		Action    string `json:"action"`
	}
	if c.ShouldBindJSON(&req) != nil || req.AccountID < 1 {
		response.BadRequest(c, "Invalid check")
		return
	}
	err := h.upstreamBillingProbe.CheckPool(c.Request.Context(), p, req.AccountID, req.Action, h.adminService, h.concurrencyService, false)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, p)
}
func (h *AccountHandler) PreviewUpstreamPool(c *gin.Context) {
	p := h.poolForAction(c)
	if p == nil {
		return
	}
	var req struct {
		GroupID      int64  `json:"group_id"`
		Model        string `json:"model"`
		Effort       string `json:"effort"`
		Endpoint     string `json:"endpoint"`
		InputTokens  int    `json:"input_tokens"`
		OutputTokens int    `json:"output_tokens"`
	}
	if c.ShouldBindJSON(&req) != nil || req.GroupID < 1 || req.InputTokens < 0 || req.OutputTokens < 0 || req.InputTokens > 10000000 || req.OutputTokens > 10000000 || strings.TrimSpace(req.Model) == "" {
		response.BadRequest(c, "Invalid group or model")
		return
	}
	items, err := h.upstreamBillingProbe.PreviewPool(service.WithPoolPreviewEstimate(c.Request.Context(), req.InputTokens, req.OutputTokens), p, req.GroupID, req.Model, req.Effort, req.Endpoint, h.concurrencyService, h.openAIGatewayService)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

// Scheduled jobs share the existing probe service's startup, cancellation,
// background-role gating and distributed leader election.
func (h *AccountHandler) StartPoolJobs() {
	if h == nil || h.upstreamBillingProbe == nil || h.concurrencyService == nil {
		return
	}
	s := h.upstreamBillingProbe
	s.StartPoolJobs(func(ctx context.Context, p *service.UpstreamPool, accountID int64, action string) error {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		if action == "sync" {
			return h.syncPool(ctx, p)
		}
		return s.CheckPool(ctx, p, accountID, action, h.adminService, h.concurrencyService, true)
	})
}
