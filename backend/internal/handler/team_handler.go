package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const teamSensitiveBodyMaxBytes = 16 << 10

type TeamHandler struct {
	teamService *service.TeamService
	keys        *service.APIKeyService
	users       *service.UserService
	totp        *service.TotpService
}

func NewTeamHandler(t *service.TeamService, k *service.APIKeyService, u *service.UserService, totp *service.TotpService) *TeamHandler {
	return &TeamHandler{teamService: t, keys: k, users: u, totp: totp}
}

type teamVerificationRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
	Method   string `json:"method"`
}

func (h *TeamHandler) requireSensitiveVerification(c *gin.Context, id int64, v *teamVerificationRequest, password string) bool {
	u, err := h.users.GetByID(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return false
	}
	if v != nil && v.Password != "" {
		password = v.Password
	}
	if !u.CheckPassword(password) {
		response.ErrorFrom(c, infraerrors.Forbidden("TEAM_VERIFICATION_FAILED", "Password verification failed"))
		return false
	}
	if u.TotpEnabled {
		if h.totp == nil {
			response.ErrorFrom(c, service.ErrServiceUnavailable)
			return false
		}
		granted, err := h.totp.HasStepUpGrant(c.Request.Context(), id, middleware2.StepUpSessionKey(c, id))
		if err != nil {
			response.ErrorFrom(c, err)
			return false
		}
		if !granted {
			if v == nil || v.Code == "" {
				response.ErrorFrom(c, infraerrors.Forbidden("TEAM_TOTP_REQUIRED", "Two-factor verification required"))
				return false
			}
			if err = h.totp.VerifyCode(c.Request.Context(), id, v.Code); err != nil {
				response.ErrorFrom(c, err)
				return false
			}
		}
	}
	return true
}
func (h *TeamHandler) requireInteractiveUser(c *gin.Context) (int64, bool) {
	if c == nil || c.Request == nil {
		return 0, false
	}
	authMethod := strings.TrimSpace(c.GetString("auth_method"))
	if authMethod == "user_api_key" || (authMethod != "" && authMethod != service.AuditAuthMethodJWT) {
		response.ErrorFrom(c, service.ErrTeamForbidden)
		return 0, false
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return 0, false
	}
	if h == nil || h.teamService == nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return 0, false
	}
	return subject.UserID, true
}
func parseTeamPathID(c *gin.Context, param string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(param), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid "+param)
		return 0, false
	}
	return id, true
}
func sanitizeTeamSummaryForUser(item *service.TeamSummary) {
	if item == nil {
		return
	}
	item.SubsiteID = nil
}
func sanitizeTeamDetailForUser(detail *service.TeamDetail) {
	if detail == nil {
		return
	}
	detail.SubsiteID = nil
}
func sanitizeTeamForUser(team *service.Team) {
	if team == nil {
		return
	}
	team.SubsiteID = nil
}

// ListMyTeams handles GET /api/v1/teams
func (h *TeamHandler) ListMyTeams(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teams, err := h.teamService.ListMyTeams(c.Request.Context(), userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	for i := range teams {
		sanitizeTeamSummaryForUser(&teams[i])
	}
	response.Success(c, gin.H{"items": teams})
}

// CreateTeam handles POST /api/v1/teams
func (h *TeamHandler) CreateTeam(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	var req service.CreateTeamRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request parameters")
		return
	}
	detail, err := h.teamService.CreateTeam(c.Request.Context(), userID, req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	sanitizeTeamDetailForUser(detail)
	response.Success(c, detail)
}

// GetTeamDetail handles GET /api/v1/teams/:id
func (h *TeamHandler) GetTeamDetail(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	detail, err := h.teamService.GetTeamDetail(c.Request.Context(), teamID, userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	sanitizeTeamDetailForUser(detail)
	response.Success(c, detail)
}

// UpdateTeam handles PATCH /api/v1/teams/:id
func (h *TeamHandler) UpdateTeam(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	var req service.UpdateTeamRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request parameters")
		return
	}
	updated, err := h.teamService.UpdateTeam(c.Request.Context(), teamID, userID, req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	sanitizeTeamForUser(updated)
	response.Success(c, updated)
}

type dissolveTeamRequest struct {
	Password     string                   `json:"password"`
	Verification *teamVerificationRequest `json:"verification"`
}

// DissolveTeam handles DELETE /api/v1/teams/:id
func (h *TeamHandler) DissolveTeam(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	var req dissolveTeamRequest
	if c.Request != nil && c.Request.Body != nil && c.Request.Body != http.NoBody {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, teamSensitiveBodyMaxBytes)
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			response.BadRequest(c, "Invalid request parameters")
			return
		}
	}
	if !h.requireSensitiveVerification(c, userID, req.Verification, req.Password) {
		return
	}
	res, err := h.teamService.DissolveTeam(c.Request.Context(), teamID, userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, res)
}

type teamWalletTransferRequest struct {
	WaitForSettlement bool                     `json:"wait_for_settlement"`
	Amount            float64                  `json:"amount" binding:"required"`
	RefID             string                   `json:"ref_id"`
	Note              string                   `json:"note"`
	Password          string                   `json:"password"`
	Verification      *teamVerificationRequest `json:"verification"`
}

// DepositPreview handles GET /api/v1/teams/:id/wallet/deposit/preview.
func (h *TeamHandler) DepositPreview(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	preview, err := h.teamService.DepositPreview(c.Request.Context(), teamID, userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, preview)
}

// DepositToTeam handles POST /api/v1/teams/:id/wallet/deposit
func (h *TeamHandler) DepositToTeam(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, teamSensitiveBodyMaxBytes)
	var req teamWalletTransferRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request parameters")
		return
	}
	if !h.requireSensitiveVerification(c, userID, req.Verification, req.Password) {
		return
	}
	deposit := h.teamService.DepositToTeam
	if req.WaitForSettlement {
		deposit = h.teamService.DepositAfterSettlement
	}
	res, err := deposit(c.Request.Context(), teamID, userID, req.Amount, req.RefID, req.Note)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, res)
}

// WithdrawFromTeam handles POST /api/v1/teams/:id/wallet/withdraw
func (h *TeamHandler) WithdrawFromTeam(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, teamSensitiveBodyMaxBytes)
	var req teamWalletTransferRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request parameters")
		return
	}
	if !h.requireSensitiveVerification(c, userID, req.Verification, req.Password) {
		return
	}
	res, err := h.teamService.WithdrawFromTeam(c.Request.Context(), teamID, userID, req.Amount, req.RefID, req.Note)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, res)
}

// WalletPreview handles GET /api/v1/teams/:id/wallet/preview
func (h *TeamHandler) WalletPreview(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	preview, err := h.teamService.WalletPreview(c.Request.Context(), teamID, userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, preview)
}

func downloadTeamCSV(c *gin.Context, filename string, write func(io.Writer) error) {
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Header("Cache-Control", "private, no-store")
	if err := write(c.Writer); err != nil {
		if !c.Writer.Written() {
			c.Writer.Header().Del("Content-Disposition")
			c.Writer.Header().Del("Content-Type")
			response.ErrorFrom(c, err)
		} else {
			// A status or JSON error cannot replace an already-started CSV.
			// Recovery propagates this sentinel so net/http closes the HTTP/1
			// response without a final chunk or resets the HTTP/2 stream.
			_ = c.Error(err)
			panic(http.ErrAbortHandler)
		}
	}
}

// ListWalletLedger handles GET /api/v1/teams/:id/wallet/ledger
func (h *TeamHandler) ListWalletLedger(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	if c.Query("format") == "csv" {
		downloadTeamCSV(c, "team-wallet.csv", func(dst io.Writer) error {
			return h.teamService.ExportTeamLedger(c.Request.Context(), teamID, userID, dst)
		})
		return
	}
	page, pageSize := response.ParsePagination(c)
	items, pageRes, err := h.teamService.ListWalletLedger(c.Request.Context(), teamID, userID, pagination.PaginationParams{
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, pageRes.Total, pageRes.Page, pageRes.PageSize)
}

// ListMembers handles GET /api/v1/teams/:id/members
func (h *TeamHandler) ListMembers(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	members, err := h.teamService.ListMembers(c.Request.Context(), teamID, userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": members})
}

// UpdateMember handles PATCH /api/v1/teams/:id/members/:user_id
func (h *TeamHandler) UpdateMember(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	targetUserID, ok := parseTeamPathID(c, "user_id")
	if !ok {
		return
	}
	var req service.UpdateTeamMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request parameters")
		return
	}
	updated, err := h.teamService.UpdateMember(c.Request.Context(), teamID, userID, targetUserID, req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, updated)
}

// ResetMemberQuota handles POST /api/v1/teams/:id/members/:user_id/reset-quota
func (h *TeamHandler) ResetMemberQuota(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	targetUserID, ok := parseTeamPathID(c, "user_id")
	if !ok {
		return
	}
	updated, err := h.teamService.ResetMemberQuota(c.Request.Context(), teamID, userID, targetUserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, updated)
}

// RemoveMember handles DELETE /api/v1/teams/:id/members/:user_id
func (h *TeamHandler) RemoveMember(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	targetUserID, ok := parseTeamPathID(c, "user_id")
	if !ok {
		return
	}
	if err := h.teamService.RemoveMember(c.Request.Context(), teamID, userID, targetUserID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"message": "Member removed"})
}

// LeaveTeam handles POST /api/v1/teams/:id/leave
func (h *TeamHandler) LeaveTeam(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	if err := h.teamService.LeaveTeam(c.Request.Context(), teamID, userID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"message": "Left team successfully"})
}

type transferOwnershipRequest struct {
	TargetUserID int64                    `json:"target_user_id" binding:"required"`
	Password     string                   `json:"password"`
	Verification *teamVerificationRequest `json:"verification"`
}

// TransferOwnership handles POST /api/v1/teams/:id/transfer-ownership
func (h *TeamHandler) TransferOwnership(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, teamSensitiveBodyMaxBytes)
	var req transferOwnershipRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request parameters")
		return
	}
	if !h.requireSensitiveVerification(c, userID, req.Verification, req.Password) {
		return
	}
	updated, err := h.teamService.TransferOwnership(c.Request.Context(), teamID, userID, req.TargetUserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	sanitizeTeamForUser(updated)
	response.Success(c, updated)
}

// ListTeamInvitations handles GET /api/v1/teams/:id/invitations
func (h *TeamHandler) ListTeamInvitations(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	page, pageSize := response.ParsePagination(c)
	items, pageRes, err := h.teamService.ListTeamInvitations(c.Request.Context(), teamID, userID, pagination.PaginationParams{
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, pageRes.Total, pageRes.Page, pageRes.PageSize)
}

// CreateInvitation handles POST /api/v1/teams/:id/invitations
func (h *TeamHandler) CreateInvitation(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	var req service.CreateTeamInvitationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request parameters")
		return
	}
	created, err := h.teamService.CreateInvitation(c.Request.Context(), teamID, userID, req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, created)
}

// RevokeInvitation handles DELETE /api/v1/teams/:id/invitations/:invite_id
func (h *TeamHandler) RevokeInvitation(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	inviteID, ok := parseTeamPathID(c, "invite_id")
	if !ok {
		return
	}
	if err := h.teamService.RevokeInvitation(c.Request.Context(), teamID, userID, inviteID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"message": "Invitation revoked"})
}

// ListMyInvitations handles GET /api/v1/teams/invitations/mine
func (h *TeamHandler) ListMyInvitations(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	items, err := h.teamService.ListMyInvitations(c.Request.Context(), userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

// GetInvitationPreview handles GET /api/v1/teams/invitations/preview?token=...
func (h *TeamHandler) GetInvitationPreview(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if c == nil || c.Request == nil {
		return
	}
	authMethod := strings.TrimSpace(c.GetString("auth_method"))
	if authMethod == "user_api_key" {
		response.ErrorFrom(c, infraerrors.Forbidden(
			"PERSONAL_API_KEY_FORBIDDEN",
			"Personal API key cannot access team endpoints",
		))
		return
	}
	if h == nil || h.teamService == nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	var viewerUserID int64
	if subject, ok := middleware2.GetAuthSubjectFromContext(c); ok && subject.UserID > 0 {
		viewerUserID = subject.UserID
	}
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		response.BadRequest(c, "Invitation token is required")
		return
	}
	preview, err := h.teamService.GetInvitationPreview(c.Request.Context(), token, viewerUserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, preview)
}

type acceptInvitationRequest struct {
	Token string `json:"token" binding:"required"`
}

// AcceptInvitation handles POST /api/v1/teams/invitations/accept
func (h *TeamHandler) AcceptInvitation(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	var req acceptInvitationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invitation token is required")
		return
	}
	member, err := h.teamService.AcceptInvitationByToken(c.Request.Context(), req.Token, userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, member)
}

// AcceptInvitationByID handles POST /api/v1/teams/invitations/:invite_id/accept
func (h *TeamHandler) AcceptInvitationByID(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	inviteID, ok := parseTeamPathID(c, "invite_id")
	if !ok {
		return
	}
	member, err := h.teamService.AcceptInvitationByID(c.Request.Context(), inviteID, userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, member)
}

// DeclineInvitation handles POST /api/v1/teams/invitations/:invite_id/decline
func (h *TeamHandler) DeclineInvitation(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	inviteID, ok := parseTeamPathID(c, "invite_id")
	if !ok {
		return
	}
	if err := h.teamService.DeclineInvitation(c.Request.Context(), inviteID, userID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"message": "Invitation declined"})
}

func parseTeamUsageDates(c *gin.Context) (time.Time, time.Time, bool) {
	var startDate, endDate time.Time
	if raw := strings.TrimSpace(c.Query("start_date")); raw != "" {
		parsed, err := time.Parse("2006-01-02", raw)
		if err != nil {
			response.BadRequest(c, "Invalid start_date; expected YYYY-MM-DD")
			return time.Time{}, time.Time{}, false
		}
		startDate = parsed
	}
	if raw := strings.TrimSpace(c.Query("end_date")); raw != "" {
		parsed, err := time.Parse("2006-01-02", raw)
		if err != nil {
			response.BadRequest(c, "Invalid end_date; expected YYYY-MM-DD")
			return time.Time{}, time.Time{}, false
		}
		endDate = parsed
	}
	return startDate, endDate, true
}

// GetTeamUsage returns the page and totals from the same filtered call history.
func (h *TeamHandler) GetTeamUsage(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	start, end, ok := parseTeamUsageDates(c)
	if !ok {
		return
	}
	filter := service.TeamUsageFilter{Start: start, End: end, Model: c.Query("model")}
	for key, dest := range map[string]*int64{"user_id": &filter.UserID, "api_key_id": &filter.KeyID, "group_id": &filter.GroupID} {
		if value := c.Query(key); value != "" {
			id, err := strconv.ParseInt(value, 10, 64)
			if err != nil || id <= 0 {
				response.BadRequest(c, "Invalid "+key)
				return
			}
			*dest = id
		}
	}
	if c.Query("format") == "csv" {
		downloadTeamCSV(c, "team-usage.csv", func(dst io.Writer) error {
			return h.teamService.ExportTeamUsage(c.Request.Context(), teamID, userID, filter, dst)
		})
		return
	}
	page, size := response.ParsePagination(c)
	result, err := h.teamService.TeamUsage(c.Request.Context(), teamID, userID, filter, pagination.PaginationParams{Page: page, PageSize: size})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

// GetTeamUsageSummary handles GET /api/v1/teams/:id/usage/summary
func (h *TeamHandler) GetTeamUsageSummary(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	startDate, endDate, ok := parseTeamUsageDates(c)
	if !ok {
		return
	}
	summary, err := h.teamService.GetTeamUsageSummary(c.Request.Context(), teamID, userID, startDate, endDate)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, summary)
}

// GetTeamMemberUsageBreakdown handles GET /api/v1/teams/:id/usage/members
func (h *TeamHandler) GetTeamMemberUsageBreakdown(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	userID, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	teamID, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	startDate, endDate, ok := parseTeamUsageDates(c)
	if !ok {
		return
	}
	items, err := h.teamService.GetTeamMemberUsageBreakdown(c.Request.Context(), teamID, userID, startDate, endDate)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

type teamKeyHolder struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type teamKeyPayload struct {
	*dto.APIKey
	TeamID *int64         `json:"team_id"`
	User   *teamKeyHolder `json:"user,omitempty"`
}

// Personal balances, account metadata and last-used IPs are not team data.
// Only a freshly issued credential may be included in a one-time response.
func teamKeyResponse(k *service.APIKey, locale string, issued bool) teamKeyPayload {
	dtoKey := dto.APIKeyFromService(k).Localized(locale)
	dtoKey.User = nil
	dtoKey.LastUsedIP = nil
	if !issued || !strings.HasPrefix(k.Key, "tk_") {
		dtoKey.Key = ""
	}
	out := teamKeyPayload{APIKey: dtoKey, TeamID: k.TeamID}
	if k.User != nil {
		out.User = &teamKeyHolder{ID: k.UserID, Username: k.User.Username}
	}
	return out
}

func (h *TeamHandler) Keys(c *gin.Context) {
	id, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	u, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "private, no-store")
	page, size := response.ParsePagination(c)
	filter := service.APIKeyListFilters{
		Search: strings.TrimSpace(c.Query("search")),
		Status: strings.TrimSpace(c.Query("status")),
	}
	if raw := c.Query("group_id"); raw != "" {
		groupID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || groupID <= 0 {
			response.BadRequest(c, "Invalid group_id")
			return
		}
		filter.GroupID = &groupID
	}
	v, total, e := h.keys.ListTeamKeys(c.Request.Context(), id, u, pagination.PaginationParams{Page: page, PageSize: size}, filter)
	if e != nil {
		response.ErrorFrom(c, e)
		return
	}
	type listedKey struct {
		teamKeyPayload
		AllowedActions []string `json:"allowed_actions"`
	}
	items := make([]listedKey, 0, len(v))
	for i := range v {
		items = append(items, listedKey{teamKeyPayload: teamKeyResponse(&v[i].APIKey, c.GetHeader("Accept-Language"), false), AllowedActions: v[i].AllowedActions})
	}
	response.Paginated(c, items, total, page, size)
}

func (h *TeamHandler) CreateKey(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	id, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	u, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	var q struct {
		service.CreateAPIKeyRequest
		Verification *teamVerificationRequest `json:"verification"`
	}
	if c.ShouldBindJSON(&q) != nil {
		response.BadRequest(c, "invalid request")
		return
	}
	if !h.requireSensitiveVerification(c, u, q.Verification, "") {
		return
	}
	v, e := h.keys.CreateTeamKey(c.Request.Context(), id, u, q.CreateAPIKeyRequest)
	if e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Created(c, teamKeyResponse(v, c.GetHeader("Accept-Language"), true))
}

func (h *TeamHandler) DeleteKey(c *gin.Context) {
	id, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	u, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	k, e := strconv.ParseInt(c.Param("key_id"), 10, 64)
	if e != nil {
		response.BadRequest(c, "invalid key id")
		return
	}
	if e = h.keys.DeleteTeamKey(c.Request.Context(), id, u, k); e != nil {
		response.ErrorFrom(c, e)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}

func (h *TeamHandler) UpdateKey(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	id, ok := parseTeamPathID(c, "id")
	if !ok {
		return
	}
	user, ok := h.requireInteractiveUser(c)
	if !ok {
		return
	}
	keyID, ok := parseTeamPathID(c, "key_id")
	if !ok {
		return
	}
	var req struct {
		service.UpdateAPIKeyRequest
		Regenerate   bool                     `json:"regenerate_key"`
		Verification *teamVerificationRequest `json:"verification"`
	}
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	if req.Regenerate {
		if !h.requireSensitiveVerification(c, user, req.Verification, "") {
			return
		}
	}
	key, err := h.keys.UpdateTeamKey(c.Request.Context(), id, user, keyID, req.UpdateAPIKeyRequest)
	if err == nil && req.Regenerate {
		key, err = h.keys.RotateTeamKey(c.Request.Context(), id, user, keyID)
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, teamKeyResponse(key, c.GetHeader("Accept-Language"), req.Regenerate))
}
