package admin

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// AdminAPIKeyHandler handles admin API key management
type AdminAPIKeyHandler struct {
	adminService service.AdminService
	settings     *service.SettingService
}

// NewAdminAPIKeyHandler creates a new admin API key handler
func NewAdminAPIKeyHandler(adminService service.AdminService, settings *service.SettingService) *AdminAPIKeyHandler {
	return &AdminAPIKeyHandler{
		adminService: adminService,
		settings:     settings,
	}
}

// AdminUpdateAPIKeyGroupRequest represents the request to update an API key.
type AdminUpdateAPIKeyGroupRequest struct {
	GroupIDs            *[]int64           `json:"group_ids"`
	GroupID             *int64             `json:"group_id"`               // nil=不修改, 0=解绑, >0=绑定到目标分组
	ResetRateLimitUsage *bool              `json:"reset_rate_limit_usage"` // true=重置 5h/1d/7d 限速用量
	ModelMapping        *map[string]string `json:"model_mapping"`
	ReasoningEffort     *string            `json:"reasoning_effort"`
	ContextTokenLimit   *int               `json:"context_token_limit"`
	AllowLongContext    *bool              `json:"allow_long_context"`
	AllowedAccountIDs   *[]int64           `json:"allowed_account_ids"`
}

// UpdateGroup handles updating an API key's admin-managed fields.
// PUT /api/v1/admin/api-keys/:id
func (h *AdminAPIKeyHandler) UpdateGroup(c *gin.Context) {
	keyID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || keyID <= 0 {
		response.BadRequest(c, "Invalid API key ID")
		return
	}

	var req AdminUpdateAPIKeyGroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if req.GroupIDs != nil {
		ids := *req.GroupIDs
		if len(ids) > 1 || (req.GroupID != nil && len(ids) == 1 && *req.GroupID != ids[0]) {
			if h.settings != nil {
				enabled, err := h.settings.APIKeyMultiGroupEnabled(c.Request.Context())
				if err != nil {
					response.ErrorFrom(c, err)
					return
				}
				if !enabled {
					response.ErrorFrom(c, service.ErrAPIKeyMultiGroupDisabled)
					return
				}
			}
			response.BadRequest(c, "Admin API key editing accepts only one primary group")
			return
		}
		if len(ids) == 1 {
			req.GroupID = &ids[0]
		} else if req.GroupID == nil {
			unbind := int64(0)
			req.GroupID = &unbind
		}
	}
	input := service.AdminUpdateAPIKeySettingsInput{
		GroupID:             req.GroupID,
		AllowedAccountIDs:   req.AllowedAccountIDs,
		ModelMapping:        req.ModelMapping,
		ReasoningEffort:     req.ReasoningEffort,
		AllowLongContext:    req.AllowLongContext,
		ContextTokenLimit:   req.ContextTokenLimit,
		ResetRateLimitUsage: req.ResetRateLimitUsage != nil && *req.ResetRateLimitUsage,
	}
	hasPolicy := req.AllowedAccountIDs != nil || req.ContextTokenLimit != nil || req.ModelMapping != nil || req.ReasoningEffort != nil || req.AllowLongContext != nil
	if err := input.Validate(); err != nil {
		response.ErrorFrom(c, err)
		return
	}

	var resetKey *service.APIKey
	if input.ResetRateLimitUsage && !hasPolicy {
		resetKey, err = h.adminService.AdminResetAPIKeyRateLimitUsage(c.Request.Context(), keyID)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
	}

	var result *service.AdminUpdateAPIKeyGroupIDResult
	if hasPolicy {
		result, err = h.adminService.AdminUpdateAPIKeySettings(c.Request.Context(), keyID, input)
	} else {
		result, err = h.adminService.AdminUpdateAPIKeyGroupID(c.Request.Context(), keyID, req.GroupID)
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if resetKey != nil && req.GroupID == nil && !hasPolicy {
		result.APIKey = resetKey
	}

	resp := struct {
		APIKey                 *dto.AdminAPIKey `json:"api_key"`
		AutoGrantedGroupAccess bool             `json:"auto_granted_group_access"`
		GrantedGroupID         *int64           `json:"granted_group_id,omitempty"`
		GrantedGroupName       string           `json:"granted_group_name,omitempty"`
	}{
		APIKey:                 dto.APIKeyFromServiceAdmin(result.APIKey),
		AutoGrantedGroupAccess: result.AutoGrantedGroupAccess,
		GrantedGroupID:         result.GrantedGroupID,
		GrantedGroupName:       result.GrantedGroupName,
	}
	response.Success(c, resp)
}
