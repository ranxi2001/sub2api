package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"net/mail"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/util/textsanitize"
	"github.com/shopspring/decimal"
)

func teamInvalidInput(msg string) error {
	return infraerrors.BadRequest("TEAM_INVALID_INPUT", msg)
}

type TeamService struct {
	inviteQueue    *EmailQueueService
	teamRepo       TeamRepository
	billingCache   *BillingCacheService
	authCache      APIKeyAuthCacheInvalidator
	settingService *SettingService
	hooks          TeamPlatformHooks
}

func NewTeamService(
	teamRepo TeamRepository,
	billingCache *BillingCacheService,
	authCache APIKeyAuthCacheInvalidator,
	settingService *SettingService,
) *TeamService {
	return &TeamService{
		teamRepo:       teamRepo,
		billingCache:   billingCache,
		authCache:      authCache,
		settingService: settingService,
	}
}

// SetPlatformHooks attaches optional transactional and cache-invalidation hooks
// (wired in M2 for team API key deactivation and gateway cache eviction).
func (s *TeamService) SetPlatformHooks(hooks TeamPlatformHooks) {
	if s == nil {
		return
	}
	s.hooks = hooks
}

func (s *TeamService) ensureEnabled(ctx context.Context) error {
	if s == nil || s.teamRepo == nil {
		return ErrServiceUnavailable
	}
	if s.settingService != nil {
		enabled, err := s.settingService.IsTeamsEnabled(ctx)
		if err != nil {
			return err
		}
		if !enabled {
			return ErrTeamsDisabled
		}
	}
	return nil
}

func (s *TeamService) invalidateUserAuthCache(ctx context.Context, userID int64) {
	if s == nil || s.authCache == nil || userID <= 0 {
		return
	}
	invCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cacheWriteTimeout)
	defer cancel()
	s.authCache.InvalidateAuthCacheByUserID(invCtx, userID)
}

func (s *TeamService) lookupCommittedWalletReplay(
	ctx context.Context,
	teamID, actorUserID int64,
	expectedAction string,
	expectedAmount decimal.Decimal,
	refID string,
) (*TeamWalletTransferResult, error) {
	if s == nil || s.teamRepo == nil || teamID <= 0 || refID == "" {
		return nil, nil
	}
	reader, ok := s.teamRepo.(TeamWalletReplayReader)
	if !ok {
		return nil, nil
	}
	existing, existingAmt, err := reader.GetWalletLedgerByRef(ctx, teamID, refID)
	if err != nil {
		return nil, fmt.Errorf("check %s ref_id: %w", expectedAction, err)
	}
	if existing == nil {
		return nil, nil
	}
	if existing.Action != expectedAction || existing.ActorUserID != actorUserID || !existingAmt.Equal(expectedAmount) {
		return nil, ErrTeamRefIDConflict
	}
	var uBal float64
	if existing.UserBalanceAfter != nil {
		uBal = *existing.UserBalanceAfter
	}
	return &TeamWalletTransferResult{
		Ledger:           existing,
		TeamBalance:      existing.TeamBalanceAfter,
		UserBalance:      uBal,
		IdempotentReplay: true,
	}, nil
}

func validateTeamInviteeEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 254 {
		return "", teamInvalidInput("invitee_email must not exceed 254 characters")
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f || trimmed[i] == ' ' || trimmed[i] == '\t' || trimmed[i] == '<' || trimmed[i] == '>' {
			return "", teamInvalidInput("invalid invitee_email format")
		}
	}
	sanitized := textsanitize.PlainTextMax(trimmed, 254)
	if sanitized != trimmed {
		return "", teamInvalidInput("invalid invitee_email format")
	}
	parsed, err := mail.ParseAddress(sanitized)
	if err != nil || parsed.Address != sanitized {
		return "", teamInvalidInput("invalid invitee_email format")
	}
	at := strings.LastIndexByte(sanitized, '@')
	if at <= 0 || at >= len(sanitized)-1 || strings.IndexByte(sanitized, '@') != at {
		return "", teamInvalidInput("invalid invitee_email format")
	}
	domain := sanitized[at+1:]
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return "", teamInvalidInput("invalid invitee_email format")
	}
	return sanitized, nil
}

func generateTeamRandomHex(numBytes int) (string, error) {
	if numBytes <= 0 {
		numBytes = 16
	}
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func hashTeamInvitationToken(rawToken string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(rawToken)))
	return hex.EncodeToString(sum[:])
}

func validateTeamMonetaryFloat(v float64, allowZero bool) (decimal.Decimal, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v > TeamMaxMonetaryAmount {
		return decimal.Zero, ErrTeamInvalidAmount
	}
	if allowZero {
		if v < 0 {
			return decimal.Zero, ErrTeamInvalidAmount
		}
	} else if v <= 0 {
		return decimal.Zero, ErrTeamInvalidAmount
	}
	d := decimal.NewFromFloat(v).Truncate(8)
	if allowZero {
		if d.IsNegative() || (v > 0 && !d.IsPositive()) {
			return decimal.Zero, ErrTeamInvalidAmount
		}
	} else if !d.IsPositive() {
		return decimal.Zero, ErrTeamInvalidAmount
	}
	return d, nil
}

type CreateTeamRequest struct {
	Name                   string   `json:"name"`
	Description            string   `json:"description"`
	MaxMembers             *int     `json:"max_members"`
	MaxAPIKeys             *int     `json:"max_api_keys"`
	AllowMemberKeyCreation *bool    `json:"allow_member_key_creation"`
	DailyLimitUSD          *float64 `json:"daily_limit_usd"`
	MonthlyLimitUSD        *float64 `json:"monthly_limit_usd"`
}

type UpdateTeamRequest struct {
	Name                   *string  `json:"name"`
	Description            *string  `json:"description"`
	MaxMembers             *int     `json:"max_members"`
	MaxAPIKeys             *int     `json:"max_api_keys"`
	AllowMemberKeyCreation *bool    `json:"allow_member_key_creation"`
	DailyLimitUSD          *float64 `json:"daily_limit_usd"`
	ClearDailyLimit        bool     `json:"clear_daily_limit"`
	MonthlyLimitUSD        *float64 `json:"monthly_limit_usd"`
	ClearMonthlyLimit      bool     `json:"clear_monthly_limit"`
	Status                 *string  `json:"status"`
}

type UpdateTeamMemberRequest struct {
	QuotaPeriod     *string  `json:"quota_period"`
	AllowedGroupIDs *[]int64 `json:"allowed_group_ids"`
	Role            *string  `json:"role"`
	Status          *string  `json:"status"`
	QuotaLimit      *float64 `json:"quota_limit"`
}

type CreateTeamInvitationRequest struct {
	QuotaLimit      float64 `json:"quota_limit"`
	QuotaPeriod     string  `json:"quota_period"`
	AllowedGroupIDs []int64 `json:"allowed_group_ids"`
	SendEmail       bool    `json:"send_email"`
	InviteType      string  `json:"invite_type"`
	InviteeEmail    string  `json:"invitee_email"`
	InviteeUserID   *int64  `json:"invitee_user_id"`
	Role            string  `json:"role"`
	MaxUses         *int    `json:"max_uses"`
	ExpiresInHours  *int    `json:"expires_in_hours"`
}

func (s *TeamService) CreateTeam(ctx context.Context, ownerUserID int64, req CreateTeamRequest) (*TeamDetail, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	if ownerUserID <= 0 {
		return nil, ErrTeamForbidden
	}

	name := textsanitize.PlainTextMax(req.Name, 100)
	if name == "" {
		return nil, teamInvalidInput("team name is required")
	}
	desc := textsanitize.PlainTextMax(req.Description, 1000)

	maxMembers := TeamDefaultMaxMembers
	if req.MaxMembers != nil {
		if *req.MaxMembers < 1 || *req.MaxMembers > TeamMaxMembersCap {
			return nil, teamInvalidInput("max_members must be between 1 and 10000")
		}
		maxMembers = *req.MaxMembers
	}

	maxAPIKeys := TeamDefaultMaxAPIKeys
	if req.MaxAPIKeys != nil {
		if *req.MaxAPIKeys < 1 || *req.MaxAPIKeys > TeamMaxAPIKeysCap {
			return nil, teamInvalidInput("max_api_keys must be between 1 and 10000")
		}
		maxAPIKeys = *req.MaxAPIKeys
	}

	allowMemberKeys := true
	if req.AllowMemberKeyCreation != nil {
		allowMemberKeys = *req.AllowMemberKeyCreation
	}

	var dailyLimitDec, monthlyLimitDec *decimal.Decimal
	if req.DailyLimitUSD != nil {
		d, err := validateTeamMonetaryFloat(*req.DailyLimitUSD, true)
		if err != nil {
			return nil, err
		}
		dailyLimitDec = &d
	}
	if req.MonthlyLimitUSD != nil {
		d, err := validateTeamMonetaryFloat(*req.MonthlyLimitUSD, true)
		if err != nil {
			return nil, err
		}
		monthlyLimitDec = &d
	}

	if tenant, ok := SubsiteTenantFromContext(ctx); ok {
		user, err := s.teamRepo.GetUserByID(ctx, ownerUserID)
		if err != nil {
			return nil, err
		}
		if user.SubsiteID == nil || *user.SubsiteID != tenant.ID {
			return nil, ErrTeamSubsiteMismatch
		}
	}

	team, member, err := s.teamRepo.CreateTeamAtomic(ctx, TeamCreateInput{
		OwnerUserID:            ownerUserID,
		Name:                   name,
		Description:            desc,
		MaxMembers:             maxMembers,
		MaxAPIKeys:             maxAPIKeys,
		AllowMemberKeyCreation: allowMemberKeys,
		DailyLimitUSD:          dailyLimitDec,
		MonthlyLimitUSD:        monthlyLimitDec,
		MaxOwnedTeams:          TeamDefaultMaxOwnedTeams,
	})
	if err != nil {
		return nil, err
	}

	return buildTeamDetail(team, member, 1), nil
}

func buildTeamDetail(team *Team, member *TeamMember, memberCount int64) *TeamDetail {
	var qLimit, qUsed float64
	if member.QuotaLimit != nil {
		qLimit = *member.QuotaLimit
	}
	if member.QuotaUsed != nil {
		qUsed = *member.QuotaUsed
	}
	detail := &TeamDetail{
		AllowedActions:         workspaceActions(team, member),
		ID:                     team.ID,
		Name:                   team.Name,
		Description:            team.Description,
		OwnerUserID:            team.OwnerUserID,
		SubsiteID:              team.SubsiteID,
		Status:                 team.Status,
		PausedByOwner:          team.PausedByOwner,
		MaxMembers:             team.MaxMembers,
		MaxAPIKeys:             team.MaxAPIKeys,
		AllowMemberKeyCreation: team.AllowMemberKeyCreation,
		MemberCount:            memberCount,
		MyRole:                 member.Role,
		MyStatus:               member.Status,
		MyQuotaLimit:           qLimit,
		MyQuotaPeriod:          member.QuotaPeriod,
		MyAllowedGroupIDs:      member.AllowedGroupIDs,
		MyQuotaUsed:            qUsed,
		CreatedAt:              team.CreatedAt,
		UpdatedAt:              team.UpdatedAt,
	}
	if member.Role == TeamRoleOwner || member.Role == TeamRoleAdmin {
		bal := team.Balance
		frozen := team.FrozenBalance
		dailyUsage := team.DailyUsageUSD
		monthlyUsage := team.MonthlyUsageUSD
		now := time.Now().UTC()
		if team.DailyWindowStart == nil || team.DailyWindowStart.Before(now.Truncate(24*time.Hour)) {
			dailyUsage = 0
		}
		if team.MonthlyWindowStart == nil || team.MonthlyWindowStart.Before(time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)) {
			monthlyUsage = 0
		}
		detail.Balance = &bal
		detail.FrozenBalance = &frozen
		detail.DailyLimitUSD = team.DailyLimitUSD
		detail.DailyUsageUSD = &dailyUsage
		detail.DailyWindowStart = team.DailyWindowStart
		detail.MonthlyLimitUSD = team.MonthlyLimitUSD
		detail.MonthlyUsageUSD = &monthlyUsage
		detail.MonthlyWindowStart = team.MonthlyWindowStart
	}
	return detail
}

func (s *TeamService) ListMyTeams(ctx context.Context, userID int64) ([]TeamSummary, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	if userID <= 0 {
		return []TeamSummary{}, nil
	}
	return s.teamRepo.ListTeamsByUser(ctx, userID)
}

func (s *TeamService) GetTeamDetail(ctx context.Context, teamID, callerUserID int64) (*TeamDetail, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	team, err := s.teamRepo.GetTeamByID(ctx, teamID)
	if err != nil {
		return nil, err
	}
	member, err := s.teamRepo.GetMember(ctx, teamID, callerUserID)
	if err != nil {
		return nil, err
	}
	if member.Status != TeamMemberStatusActive {
		return nil, ErrTeamNotMember
	}
	memberCount, err := s.teamRepo.CountActiveMembers(ctx, teamID)
	if err != nil {
		return nil, err
	}
	return buildTeamDetail(team, member, memberCount), nil
}

func (s *TeamService) UpdateTeam(ctx context.Context, teamID, actorUserID int64, req UpdateTeamRequest) (*Team, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	var repoIn TeamUpdateInput
	hasChange := false
	limitChanged := false

	if req.Name != nil {
		n := textsanitize.PlainTextMax(*req.Name, 100)
		if n == "" {
			return nil, teamInvalidInput("team name cannot be empty")
		}
		repoIn.Name = &n
		hasChange = true
	}
	if req.Description != nil {
		d := textsanitize.PlainTextMax(*req.Description, 1000)
		repoIn.Description = &d
		hasChange = true
	}
	if req.MaxMembers != nil {
		if *req.MaxMembers < 1 || *req.MaxMembers > TeamMaxMembersCap {
			return nil, teamInvalidInput("max_members must be between 1 and 10000")
		}
		repoIn.MaxMembers = req.MaxMembers
		hasChange = true
	}
	if req.MaxAPIKeys != nil {
		if *req.MaxAPIKeys < 1 || *req.MaxAPIKeys > TeamMaxAPIKeysCap {
			return nil, teamInvalidInput("max_api_keys must be between 1 and 10000")
		}
		repoIn.MaxAPIKeys = req.MaxAPIKeys
		hasChange = true
	}
	if req.AllowMemberKeyCreation != nil {
		repoIn.AllowMemberKeyCreation = req.AllowMemberKeyCreation
		hasChange = true
	}
	if req.ClearDailyLimit {
		repoIn.ClearDailyLimit = true
		hasChange = true
		limitChanged = true
	} else if req.DailyLimitUSD != nil {
		d, err := validateTeamMonetaryFloat(*req.DailyLimitUSD, true)
		if err != nil {
			return nil, err
		}
		repoIn.DailyLimitUSD = &d
		hasChange = true
		limitChanged = true
	}
	if req.ClearMonthlyLimit {
		repoIn.ClearMonthlyLimit = true
		hasChange = true
		limitChanged = true
	} else if req.MonthlyLimitUSD != nil {
		d, err := validateTeamMonetaryFloat(*req.MonthlyLimitUSD, true)
		if err != nil {
			return nil, err
		}
		repoIn.MonthlyLimitUSD = &d
		hasChange = true
		limitChanged = true
	}
	if req.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*req.Status))
		if st != TeamStatusActive && st != TeamStatusDisabled {
			return nil, teamInvalidInput("status must be active or disabled")
		}
		repoIn.Status = &st
		hasChange = true
	}
	if !hasChange {
		return nil, teamInvalidInput("no update fields provided")
	}

	updated, statusChanged, err := s.teamRepo.UpdateTeamAtomic(ctx, teamID, actorUserID, repoIn)
	if err != nil {
		return nil, err
	}
	if (statusChanged || limitChanged) && s.hooks != nil {
		s.hooks.OnTeamBalanceOrStatusChanged(ctx, teamID)
	}
	return updated, nil
}

func (s *TeamService) DissolveTeam(ctx context.Context, teamID, ownerUserID int64) (*TeamDissolveResult, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	team, err := s.teamRepo.GetTeamByID(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if team.OwnerUserID != ownerUserID {
		return nil, ErrTeamForbidden
	}
	suffix, err := generateTeamRandomHex(8)
	if err != nil {
		return nil, fmt.Errorf("generate dissolve ref id: %w", err)
	}
	refID := fmt.Sprintf("dissolve:%d:%s", teamID, suffix)

	var txHook TeamTxHook
	if s.hooks != nil {
		txHook = func(hookCtx context.Context, tx *sql.Tx) error {
			return s.hooks.OnTeamDissolvedTx(hookCtx, tx, teamID)
		}
	}

	res, err := s.teamRepo.DissolveTeamAtomic(ctx, teamID, ownerUserID, refID, txHook)
	if err != nil {
		return nil, err
	}

	if res.RefundedAmount > 0 {
		s.invalidatePersonalBalance(ctx, ownerUserID)

		s.invalidateUserAuthCache(ctx, ownerUserID)
	}
	if s.hooks != nil {
		s.hooks.AfterTeamDissolved(ctx, teamID)
		s.hooks.OnTeamBalanceOrStatusChanged(ctx, teamID)
	}
	return res, nil
}

func (s *TeamService) DepositToTeam(
	ctx context.Context,
	teamID, actorUserID int64,
	amount float64,
	refID, note string,
) (*TeamWalletTransferResult, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	amtDec, err := validateTeamMonetaryFloat(amount, false)
	if err != nil {
		return nil, err
	}
	if _, err := s.teamRepo.GetTeamByID(ctx, teamID); err != nil {
		return nil, err
	}
	member, err := s.teamRepo.GetMember(ctx, teamID, actorUserID)
	if err != nil {
		return nil, err
	}
	if member.Status != TeamMemberStatusActive {
		return nil, ErrTeamNotMember
	}
	if member.Role != TeamRoleOwner && member.Role != TeamRoleAdmin {
		return nil, ErrTeamForbidden
	}
	cleanRef := textsanitize.PlainTextMax(refID, 128)
	if cleanRef != "" {
		if replay, replayErr := s.lookupCommittedWalletReplay(ctx, teamID, actorUserID, TeamWalletActionDeposit, amtDec, cleanRef); replayErr != nil {
			return nil, replayErr
		} else if replay != nil {
			return replay, nil
		}
	}
	if cleanRef == "" {
		rnd, genErr := generateTeamRandomHex(12)
		if genErr != nil {
			return nil, fmt.Errorf("generate deposit ref id: %w", genErr)
		}
		cleanRef = "dep:" + rnd
	}
	cleanNote := textsanitize.PlainTextMax(note, 500)

	res, err := s.teamRepo.DepositToTeamAtomic(ctx, teamID, actorUserID, amtDec, cleanRef, cleanNote)
	if err != nil {
		return nil, err
	}

	if !res.IdempotentReplay {
		if res.UserBalanceDelta != 0 {
			s.invalidatePersonalBalance(ctx, actorUserID)
		}
		s.invalidateUserAuthCache(ctx, actorUserID)
		if s.hooks != nil {
			s.hooks.OnTeamBalanceOrStatusChanged(ctx, teamID)
		}
	}
	return res, nil
}

func (s *TeamService) WithdrawFromTeam(
	ctx context.Context,
	teamID, ownerUserID int64,
	amount float64,
	refID, note string,
) (*TeamWalletTransferResult, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	amtDec, err := validateTeamMonetaryFloat(amount, false)
	if err != nil {
		return nil, err
	}
	team, err := s.teamRepo.GetTeamByID(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if team.OwnerUserID != ownerUserID {
		return nil, ErrTeamForbidden
	}
	cleanRef := textsanitize.PlainTextMax(refID, 128)
	if cleanRef != "" {
		if replay, replayErr := s.lookupCommittedWalletReplay(ctx, teamID, ownerUserID, TeamWalletActionWithdraw, amtDec.Neg(), cleanRef); replayErr != nil {
			return nil, replayErr
		} else if replay != nil {
			return replay, nil
		}
	}
	if cleanRef == "" {
		rnd, genErr := generateTeamRandomHex(12)
		if genErr != nil {
			return nil, fmt.Errorf("generate withdraw ref id: %w", genErr)
		}
		cleanRef = "wd:" + rnd
	}
	cleanNote := textsanitize.PlainTextMax(note, 500)

	res, err := s.teamRepo.WithdrawFromTeamAtomic(ctx, teamID, ownerUserID, amtDec, cleanRef, cleanNote)
	if err != nil {
		return nil, err
	}

	if !res.IdempotentReplay {
		if res.UserBalanceDelta != 0 {
			s.invalidatePersonalBalance(ctx, ownerUserID)
		}
		s.invalidateUserAuthCache(ctx, ownerUserID)
		if s.hooks != nil {
			s.hooks.OnTeamBalanceOrStatusChanged(ctx, teamID)
		}
	}
	return res, nil
}

func (s *TeamService) ListWalletLedger(
	ctx context.Context,
	teamID, callerUserID int64,
	params pagination.PaginationParams,
) ([]TeamWalletLedgerEntry, *pagination.PaginationResult, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, nil, err
	}
	if _, err := s.teamRepo.GetTeamByID(ctx, teamID); err != nil {
		return nil, nil, err
	}
	member, err := s.teamRepo.GetMember(ctx, teamID, callerUserID)
	if err != nil {
		return nil, nil, err
	}
	if member.Status != TeamMemberStatusActive {
		return nil, nil, ErrTeamNotMember
	}
	if member.Role != TeamRoleOwner && member.Role != TeamRoleAdmin {
		return nil, nil, ErrTeamForbidden
	}
	items, pageRes, err := s.teamRepo.ListWalletLedger(ctx, teamID, &callerUserID, params)
	if err != nil {
		return nil, nil, err
	}
	for i := range items {
		if items[i].ActorUserID != callerUserID {
			items[i].UserBalanceAfter = nil
		}
		if items[i].Action == TeamWalletActionAdminAdjust {
			items[i].ActorEmail = ""
			items[i].ActorUsername = "admin"
		}
	}
	return items, pageRes, nil
}

func (s *TeamService) ListMembers(ctx context.Context, teamID, callerUserID int64) ([]TeamMember, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	team, err := s.teamRepo.GetTeamByID(ctx, teamID)
	if err != nil {
		return nil, err
	}
	caller, err := s.teamRepo.GetMember(ctx, teamID, callerUserID)
	if err != nil {
		return nil, err
	}
	if caller.Status != TeamMemberStatusActive {
		return nil, ErrTeamNotMember
	}
	members, err := s.teamRepo.ListMembers(ctx, teamID)
	if err != nil {
		return nil, err
	}
	for i := range members {
		members[i].AllowedActions = teamMemberActions(team, caller, &members[i])
	}
	if caller.Role == TeamRoleOwner || caller.Role == TeamRoleAdmin {
		return members, nil
	}

	// Regular members see only active peers without other members' email/quota details.
	filtered := make([]TeamMember, 0, len(members))
	for _, m := range members {
		if m.Status != TeamMemberStatusActive {
			continue
		}
		if m.UserID != callerUserID {
			m.Email = ""
			m.QuotaLimit = nil
			m.QuotaPeriod = ""
			m.AllowedGroupIDs = nil
			m.QuotaUsed = nil
			m.InvitedBy = nil
		}
		filtered = append(filtered, m)
	}
	return filtered, nil
}

func (s *TeamService) UpdateMember(
	ctx context.Context,
	teamID, actorUserID, targetUserID int64,
	req UpdateTeamMemberRequest,
) (*TeamMember, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	var in TeamMemberUpdateInput
	hasChange := false

	if req.Role != nil {
		r := strings.ToLower(strings.TrimSpace(*req.Role))
		if r != TeamRoleAdmin && r != TeamRoleMember {
			return nil, teamInvalidInput("role must be admin or member")
		}
		in.Role = &r
		hasChange = true
	}
	if req.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*req.Status))
		if st != TeamMemberStatusActive && st != TeamMemberStatusSuspended {
			return nil, teamInvalidInput("status must be active or suspended")
		}
		in.Status = &st
		hasChange = true
	}
	if req.QuotaPeriod != nil {
		if !validTeamQuotaPeriod(*req.QuotaPeriod) {
			return nil, teamInvalidInput("invalid quota period")
		}
		in.QuotaPeriod = req.QuotaPeriod
		hasChange = true
	}
	if req.AllowedGroupIDs != nil {
		if !validTeamGroups(*req.AllowedGroupIDs) {
			return nil, teamInvalidInput("invalid group restrictions")
		}
		in.AllowedGroupIDs = req.AllowedGroupIDs
		hasChange = true
	}
	if req.QuotaLimit != nil {
		d, err := validateTeamMonetaryFloat(*req.QuotaLimit, true)
		if err != nil {
			return nil, err
		}
		in.QuotaLimit = &d
		hasChange = true
	}
	if !hasChange {
		return nil, teamInvalidInput("no member update fields provided")
	}

	var deactivateHook TeamTxHook
	if s.hooks != nil {
		deactivateHook = func(hookCtx context.Context, tx *sql.Tx) error {
			return s.hooks.OnMemberDeactivatedTx(hookCtx, tx, teamID, targetUserID)
		}
	}

	updated, deactivated, err := s.teamRepo.UpdateMemberAtomic(ctx, teamID, actorUserID, targetUserID, in, deactivateHook)
	if err != nil {
		return nil, err
	}
	if s.hooks != nil {
		if deactivated {
			s.hooks.AfterMemberDeactivated(ctx, teamID, targetUserID)
		}
		s.hooks.OnTeamBalanceOrStatusChanged(ctx, teamID)
	}
	return updated, nil
}

func (s *TeamService) ResetMemberQuota(ctx context.Context, teamID, actorUserID, targetUserID int64) (*TeamMember, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	updated, err := s.teamRepo.ResetMemberQuotaAtomic(ctx, teamID, actorUserID, targetUserID)
	if err != nil {
		return nil, err
	}
	if s.hooks != nil {
		s.hooks.AfterMemberDeactivated(ctx, teamID, targetUserID)
		s.hooks.OnTeamBalanceOrStatusChanged(ctx, teamID)
	}
	return updated, nil
}

func (s *TeamService) RemoveMember(ctx context.Context, teamID, actorUserID, targetUserID int64) error {
	if err := s.ensureEnabled(ctx); err != nil {
		return err
	}
	var deactivateHook TeamTxHook
	if s.hooks != nil {
		deactivateHook = func(hookCtx context.Context, tx *sql.Tx) error {
			return s.hooks.OnMemberDeactivatedTx(hookCtx, tx, teamID, targetUserID)
		}
	}
	if err := s.teamRepo.RemoveMemberAtomic(ctx, teamID, actorUserID, targetUserID, deactivateHook); err != nil {
		return err
	}
	if s.hooks != nil {
		s.hooks.AfterMemberDeactivated(ctx, teamID, targetUserID)
	}
	return nil
}

func (s *TeamService) LeaveTeam(ctx context.Context, teamID, userID int64) error {
	if err := s.ensureEnabled(ctx); err != nil {
		return err
	}
	var deactivateHook TeamTxHook
	if s.hooks != nil {
		deactivateHook = func(hookCtx context.Context, tx *sql.Tx) error {
			return s.hooks.OnMemberDeactivatedTx(hookCtx, tx, teamID, userID)
		}
	}
	if err := s.teamRepo.LeaveTeamAtomic(ctx, teamID, userID, deactivateHook); err != nil {
		return err
	}
	if s.hooks != nil {
		s.hooks.AfterMemberDeactivated(ctx, teamID, userID)
	}
	return nil
}

func (s *TeamService) TransferOwnership(ctx context.Context, teamID, currentOwnerID, targetUserID int64) (*Team, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	if targetUserID <= 0 || targetUserID == currentOwnerID {
		return nil, teamInvalidInput("valid target user_id is required")
	}
	team, err := s.teamRepo.GetTeamByID(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if team.OwnerUserID != currentOwnerID {
		return nil, ErrTeamForbidden
	}
	if team.Status != TeamStatusActive {
		return nil, ErrTeamDisabled
	}
	updated, err := s.teamRepo.TransferOwnershipAtomic(ctx, teamID, currentOwnerID, targetUserID)
	if err != nil {
		return nil, err
	}
	if s.hooks != nil {
		s.hooks.OnTeamBalanceOrStatusChanged(ctx, teamID)
	}
	return updated, nil
}

func (s *TeamService) CreateInvitation(
	ctx context.Context,
	teamID, inviterUserID int64,
	req CreateTeamInvitationRequest,
) (*TeamInvitationCreated, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	inviteType := strings.ToLower(strings.TrimSpace(req.InviteType))
	if inviteType == "" {
		if req.InviteeUserID != nil || strings.TrimSpace(req.InviteeEmail) != "" {
			inviteType = TeamInviteTypeDirect
		} else {
			inviteType = TeamInviteTypeLink
		}
	}
	if inviteType != TeamInviteTypeDirect && inviteType != TeamInviteTypeLink {
		return nil, teamInvalidInput("invite_type must be direct or link")
	}

	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role == "" {
		role = TeamRoleMember
	}
	if role != TeamRoleAdmin && role != TeamRoleMember {
		return nil, teamInvalidInput("invitation role must be admin or member")
	}

	if inviteType == TeamInviteTypeLink && role == TeamRoleAdmin {
		return nil, teamInvalidInput("admin invitations must have a recipient")
	}
	if req.QuotaPeriod == "" {
		req.QuotaPeriod = TeamQuotaLifetime
	}
	if !validTeamQuotaPeriod(req.QuotaPeriod) || !validTeamGroups(req.AllowedGroupIDs) {
		return nil, teamInvalidInput("invalid invitation policy")
	}
	limit, err := validateTeamMonetaryFloat(req.QuotaLimit, true)
	if err != nil {
		return nil, err
	}
	var inviteeUserID *int64
	if req.InviteeUserID != nil {
		if *req.InviteeUserID <= 0 {
			return nil, teamInvalidInput("invitee_user_id must be positive")
		}
		v := *req.InviteeUserID
		inviteeUserID = &v
	}
	inviteeEmail := ""
	if inviteType == TeamInviteTypeDirect && inviteeUserID == nil {
		validatedEmail, emailErr := validateTeamInviteeEmail(req.InviteeEmail)
		if emailErr != nil {
			return nil, emailErr
		}
		inviteeEmail = validatedEmail
	}

	maxUses := 1
	if inviteType == TeamInviteTypeDirect {
		if inviteeUserID == nil && inviteeEmail == "" {
			return nil, teamInvalidInput("direct invitation requires invitee_email or invitee_user_id")
		}
		if inviteeUserID != nil && *inviteeUserID == inviterUserID {
			return nil, ErrTeamAlreadyMember
		}
	} else {
		inviteeEmail = ""
		inviteeUserID = nil
		if req.MaxUses != nil {
			if *req.MaxUses < 1 || *req.MaxUses > TeamMaxInviteUses {
				return nil, teamInvalidInput("max_uses must be between 1 and 1000")
			}
			maxUses = *req.MaxUses
		}
	}

	ttlHours := TeamDefaultInviteTTLHours
	if req.ExpiresInHours != nil {
		if *req.ExpiresInHours < 1 || *req.ExpiresInHours > TeamMaxInviteTTLHours {
			return nil, teamInvalidInput("expires_in_hours must be between 1 and 720")
		}
		ttlHours = *req.ExpiresInHours
	}

	rnd, err := generateTeamRandomHex(24)
	if err != nil {
		return nil, fmt.Errorf("generate invitation token: %w", err)
	}
	rawToken := "tinv_" + rnd
	tokenHash := hashTeamInvitationToken(rawToken)
	tokenPrefix := rawToken
	if len(tokenPrefix) > 12 {
		tokenPrefix = tokenPrefix[:12]
	}

	inv, err := s.teamRepo.CreateInvitationAtomic(ctx, TeamCreateInvitationInput{
		SendEmail:  req.SendEmail && inviteType == TeamInviteTypeDirect && inviteeEmail != "" && inviteeUserID == nil,
		QuotaLimit: limit, QuotaPeriod: req.QuotaPeriod, AllowedGroupIDs: req.AllowedGroupIDs,
		TeamID:        teamID,
		InviterUserID: inviterUserID,
		InviteType:    inviteType,
		InviteeEmail:  inviteeEmail,
		InviteeUserID: inviteeUserID,
		Role:          role,
		TokenHash:     tokenHash,
		TokenPrefix:   tokenPrefix,
		MaxUses:       maxUses,
		ExpiresAt:     time.Now().UTC().Add(time.Duration(ttlHours) * time.Hour),
	})
	if err != nil {
		return nil, err
	}

	if inv.DeliveryStatus == "queued" {
		s.enqueueInvitation(ctx, inv, rawToken)
	}
	return &TeamInvitationCreated{
		Invitation: inv,
		Token:      rawToken,
	}, nil
}

func (s *TeamService) ListTeamInvitations(
	ctx context.Context,
	teamID, callerUserID int64,
	params pagination.PaginationParams,
) ([]TeamInvitation, *pagination.PaginationResult, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, nil, err
	}
	if _, err := s.teamRepo.GetTeamByID(ctx, teamID); err != nil {
		return nil, nil, err
	}
	member, err := s.teamRepo.GetMember(ctx, teamID, callerUserID)
	if err != nil {
		return nil, nil, err
	}
	if member.Status != TeamMemberStatusActive {
		return nil, nil, ErrTeamNotMember
	}
	if member.Role != TeamRoleOwner && member.Role != TeamRoleAdmin {
		return nil, nil, ErrTeamForbidden
	}
	return s.teamRepo.ListTeamInvitations(ctx, teamID, params)
}

func (s *TeamService) RevokeInvitation(ctx context.Context, teamID, actorUserID, inviteID int64) error {
	if err := s.ensureEnabled(ctx); err != nil {
		return err
	}
	return s.teamRepo.RevokeInvitationAtomic(ctx, teamID, actorUserID, inviteID)
}

func (s *TeamService) ListMyInvitations(ctx context.Context, userID int64) ([]TeamInvitation, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	user, err := s.teamRepo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return s.teamRepo.ListMyInvitations(ctx, userID, user.Email)
}

func (s *TeamService) GetInvitationPreview(ctx context.Context, rawToken string, viewerUserID int64) (*TeamInvitationPreview, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" {
		return nil, ErrTeamInvitationNotFound
	}
	preview, err := s.teamRepo.GetInvitationPreviewByTokenHash(ctx, hashTeamInvitationToken(trimmed), viewerUserID)
	if err != nil || preview == nil {
		return preview, err
	}
	if viewerUserID == 0 || (!preview.Valid && !preview.AlreadyMember) {
		preview.TeamDescription = ""
		preview.QuotaPeriod = ""
		preview.QuotaLimit = nil
		preview.AllowedGroupIDs = nil
		preview.InviterName = ""
		preview.TeamID = 0
	}
	return preview, nil
}

func (s *TeamService) AcceptInvitationByToken(ctx context.Context, rawToken string, userID int64) (*TeamMember, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" {
		return nil, ErrTeamInvitationInvalid
	}
	return s.teamRepo.AcceptInvitationByTokenHashAtomic(ctx, hashTeamInvitationToken(trimmed), userID)
}

func (s *TeamService) AcceptInvitationByID(ctx context.Context, inviteID, userID int64) (*TeamMember, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	if inviteID <= 0 {
		return nil, ErrTeamInvitationNotFound
	}
	return s.teamRepo.AcceptInvitationByIDAtomic(ctx, inviteID, userID)
}

func (s *TeamService) DeclineInvitation(ctx context.Context, inviteID, userID int64) error {
	if err := s.ensureEnabled(ctx); err != nil {
		return err
	}
	if inviteID <= 0 {
		return ErrTeamInvitationNotFound
	}
	return s.teamRepo.DeclineInvitationAtomic(ctx, inviteID, userID)
}

func normalizeTeamUsageWindow(startDate, endDate time.Time) (time.Time, time.Time, error) {
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if endDate.IsZero() {
		endDate = today
	} else {
		endDate = time.Date(endDate.Year(), endDate.Month(), endDate.Day(), 0, 0, 0, 0, time.UTC)
	}
	if startDate.IsZero() {
		startDate = endDate.AddDate(0, 0, -29)
	} else {
		startDate = time.Date(startDate.Year(), startDate.Month(), startDate.Day(), 0, 0, 0, 0, time.UTC)
	}
	if startDate.After(endDate) {
		return time.Time{}, time.Time{}, teamInvalidInput("start_date cannot be after end_date")
	}
	if endDate.Sub(startDate) >= 366*24*time.Hour {
		return time.Time{}, time.Time{}, teamInvalidInput("date range cannot exceed 366 days")
	}
	return startDate, endDate, nil
}

func (s *TeamService) GetTeamUsageSummary(
	ctx context.Context,
	teamID, callerUserID int64,
	startDate, endDate time.Time,
) (*TeamUsageSummary, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	if _, err := s.teamRepo.GetTeamByID(ctx, teamID); err != nil {
		return nil, err
	}
	member, err := s.teamRepo.GetMember(ctx, teamID, callerUserID)
	if err != nil {
		return nil, err
	}
	if member.Status != TeamMemberStatusActive {
		return nil, ErrTeamNotMember
	}

	normStart, normEnd, err := normalizeTeamUsageWindow(startDate, endDate)
	if err != nil {
		return nil, err
	}

	var onlyUserID *int64
	if member.Role != TeamRoleOwner && member.Role != TeamRoleAdmin {
		id := callerUserID
		onlyUserID = &id
	}
	return s.teamRepo.GetTeamUsageSummary(ctx, teamID, normStart, normEnd, onlyUserID)
}

func (s *TeamService) GetTeamMemberUsageBreakdown(
	ctx context.Context,
	teamID, callerUserID int64,
	startDate, endDate time.Time,
) ([]TeamMemberUsageItem, error) {
	summary, err := s.GetTeamUsageSummary(ctx, teamID, callerUserID, startDate, endDate)
	if err != nil {
		return nil, err
	}
	return summary.Members, nil
}

func (s *TeamService) invalidatePersonalBalance(ctx context.Context, userID int64) {
	if s.billingCache != nil {
		detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), cacheWriteTimeout)
		defer cancel()
		_ = s.billingCache.InvalidateUserBalance(detached, userID)
	}
}
