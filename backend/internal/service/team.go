package service

import (
	"context"
	"database/sql"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/shopspring/decimal"
)

const (
	TeamStatusActive   = "active"
	TeamStatusDisabled = "disabled"

	TeamRoleOwner  = "owner"
	TeamRoleAdmin  = "admin"
	TeamRoleMember = "member"

	TeamMemberStatusActive    = "active"
	TeamMemberStatusSuspended = "suspended"
	TeamMemberStatusRemoved   = "removed"

	TeamInviteTypeDirect = "direct"
	TeamInviteTypeLink   = "link"

	TeamInviteStatusPending  = "pending"
	TeamInviteStatusAccepted = "accepted"
	TeamInviteStatusDeclined = "declined"
	TeamInviteStatusRevoked  = "revoked"
	TeamInviteStatusExpired  = "expired"

	TeamWalletActionDeposit     = "deposit"
	TeamWalletActionWithdraw    = "withdraw"
	TeamWalletActionAdminAdjust = "admin_adjust"

	TeamDefaultMaxMembers     = 20
	TeamMaxMembersCap         = 10000
	TeamDefaultMaxAPIKeys     = 50
	TeamMaxAPIKeysCap         = 10000
	TeamDefaultMaxOwnedTeams  = 10
	TeamMaxMonetaryAmount     = 1e9
	TeamDefaultInviteTTLHours = 168 // 7 days
	TeamMaxInviteTTLHours     = 720 // 30 days
	TeamMaxInviteUses         = 1000
	TeamMaxPendingInvitations = 50
)

var (
	ErrTeamsDisabled                   = infraerrors.Forbidden("TEAMS_DISABLED", "teams feature is currently disabled")
	ErrTeamNotFound                    = infraerrors.NotFound("TEAM_NOT_FOUND", "team not found")
	ErrTeamDisabled                    = infraerrors.Forbidden("TEAM_DISABLED", "team is disabled")
	ErrTeamNotMember                   = infraerrors.Forbidden("TEAM_NOT_MEMBER", "user is not an active member of this team")
	ErrTeamForbidden                   = infraerrors.Forbidden("TEAM_FORBIDDEN", "insufficient team permissions")
	ErrTeamSubsiteMismatch             = infraerrors.Forbidden("TEAM_SITE_MISMATCH", "user does not belong to the same site as this team")
	ErrTeamLimitReached                = infraerrors.Forbidden("TEAM_LIMIT_REACHED", "maximum number of owned teams reached")
	ErrTeamMemberLimitReached          = infraerrors.Conflict("TEAM_MEMBER_LIMIT_REACHED", "team member limit reached")
	ErrTeamAlreadyMember               = infraerrors.Conflict("TEAM_ALREADY_MEMBER", "user is already a member of this team")
	ErrTeamOwnerCannotLeave            = infraerrors.BadRequest("TEAM_OWNER_CANNOT_LEAVE", "team owner must transfer ownership or dissolve the team before leaving")
	ErrTeamFrozenBalanceNonZero        = infraerrors.Conflict("TEAM_FROZEN_BALANCE_NON_ZERO", "team has pending frozen balance and cannot be dissolved yet")
	ErrTeamNegativeBalance             = infraerrors.Conflict("TEAM_NEGATIVE_BALANCE", "team has negative balance and must settle debt before dissolution")
	ErrTeamInflightRequestsActive      = infraerrors.Conflict("TEAM_INFLIGHT_REQUESTS_ACTIVE", "team has active in-flight requests; please retry shortly")
	ErrUserInflightRequestsActive      = infraerrors.Conflict("USER_INFLIGHT_REQUESTS_ACTIVE", "user has active in-flight requests; please retry shortly")
	ErrTeamTransferRequiresZeroBalance = infraerrors.Conflict("TEAM_TRANSFER_REQUIRES_ZERO_BALANCE", "team balance must be zero before transferring ownership")
	ErrTeamInsufficientBalance         = infraerrors.BadRequest("TEAM_INSUFFICIENT_BALANCE", "insufficient available team balance")
	ErrTeamNonOwnerBalanceRemaining    = infraerrors.Conflict("TEAM_NON_OWNER_BALANCE_REMAINING", "team still holds non-owner deposited balance; consume it before dissolving")
	ErrTeamUserInsufficientFunds       = infraerrors.BadRequest("USER_INSUFFICIENT_BALANCE", "insufficient available user balance")
	ErrTeamUnsettledPersonalBilling    = infraerrors.Conflict("TEAM_UNSETTLED_PERSONAL_BILLING", "Personal charges or holds are unconfirmed. Check the team deposit preview.")
	ErrTeamProvisionalDepositPending   = infraerrors.Conflict("TEAM_PROVISIONAL_DEPOSIT_PENDING", "unconfirmed provisional deposit must be confirmed before depositing into a team")
	ErrTeamInvalidAmount               = infraerrors.BadRequest("TEAM_INVALID_AMOUNT", "invalid amount")
	ErrTeamRefIDConflict               = infraerrors.Conflict("TEAM_REF_ID_CONFLICT", "idempotency reference id already used with different parameters")
	ErrTeamInvitationNotFound          = infraerrors.NotFound("TEAM_INVITATION_NOT_FOUND", "team invitation not found")
	ErrTeamInvitationInvalid           = infraerrors.BadRequest("TEAM_INVITATION_INVALID", "team invitation is invalid, expired, or exhausted")
	ErrTeamInvitationWrongTarget       = infraerrors.Forbidden("TEAM_INVITATION_WRONG_TARGET", "team invitation is intended for another user")
	ErrTeamPendingInvitationsLimit     = infraerrors.Conflict("TEAM_PENDING_INVITATIONS_LIMIT", "maximum number of pending invitations reached")
	ErrTeamInviteeUnavailable          = infraerrors.BadRequest("TEAM_INVITEE_UNAVAILABLE", "target user cannot be invited to this team")
	ErrTeamInvalidInput                = infraerrors.BadRequest("TEAM_INVALID_INPUT", "invalid team request parameters")
)

// TeamPlatformHooks allows downstream milestones (M2-A / M2-B) to attach
// transactional API key deactivation and post-commit auth/balance cache invalidation
// without introducing circular dependencies in M1.
type TeamPlatformHooks interface {
	OnTeamDissolvedTx(ctx context.Context, tx *sql.Tx, teamID int64) error
	AfterTeamDissolved(ctx context.Context, teamID int64)
	OnMemberDeactivatedTx(ctx context.Context, tx *sql.Tx, teamID, userID int64) error
	AfterMemberDeactivated(ctx context.Context, teamID, userID int64)
	OnTeamBalanceOrStatusChanged(ctx context.Context, teamID int64)
}

// TeamTxHook is executed inside the repository's ACID transaction before commit.
type TeamTxHook func(ctx context.Context, tx *sql.Tx) error

type Team struct {
	ID                     int64      `json:"id"`
	Name                   string     `json:"name"`
	Description            string     `json:"description"`
	OwnerUserID            int64      `json:"owner_user_id"`
	SubsiteID              *int64     `json:"subsite_id,omitempty"`
	Status                 string     `json:"status"`
	PausedByOwner          bool       `json:"paused_by_owner"`
	Balance                float64    `json:"balance"`
	FrozenBalance          float64    `json:"frozen_balance"`
	MaxMembers             int        `json:"max_members"`
	MaxAPIKeys             int        `json:"max_api_keys"`
	AllowMemberKeyCreation bool       `json:"allow_member_key_creation"`
	DailyLimitUSD          *float64   `json:"daily_limit_usd,omitempty"`
	DailyUsageUSD          float64    `json:"daily_usage_usd"`
	DailyWindowStart       *time.Time `json:"daily_window_start,omitempty"`
	MonthlyLimitUSD        *float64   `json:"monthly_limit_usd,omitempty"`
	MonthlyUsageUSD        float64    `json:"monthly_usage_usd"`
	MonthlyWindowStart     *time.Time `json:"monthly_window_start,omitempty"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
	DeletedAt              *time.Time `json:"deleted_at,omitempty"`
}

type TeamSummary struct {
	MyQuotaPeriod          string    `json:"my_quota_period"`
	MyAllowedGroupIDs      []int64   `json:"my_allowed_group_ids,omitempty"`
	ID                     int64     `json:"id"`
	Name                   string    `json:"name"`
	Description            string    `json:"description"`
	OwnerUserID            int64     `json:"owner_user_id"`
	SubsiteID              *int64    `json:"subsite_id,omitempty"`
	Status                 string    `json:"status"`
	MyRole                 string    `json:"my_role"`
	MyStatus               string    `json:"my_status"`
	MyQuotaLimit           float64   `json:"my_quota_limit"`
	MyQuotaUsed            float64   `json:"my_quota_used"`
	MemberCount            int64     `json:"member_count"`
	AllowMemberKeyCreation bool      `json:"allow_member_key_creation"`
	Balance                *float64  `json:"balance,omitempty"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type TeamDetail struct {
	AllowedActions         []string   `json:"allowed_actions"`
	MyQuotaPeriod          string     `json:"my_quota_period"`
	MyAllowedGroupIDs      []int64    `json:"my_allowed_group_ids,omitempty"`
	ID                     int64      `json:"id"`
	Name                   string     `json:"name"`
	Description            string     `json:"description"`
	OwnerUserID            int64      `json:"owner_user_id"`
	SubsiteID              *int64     `json:"subsite_id,omitempty"`
	Status                 string     `json:"status"`
	PausedByOwner          bool       `json:"paused_by_owner"`
	MaxMembers             int        `json:"max_members"`
	MaxAPIKeys             int        `json:"max_api_keys"`
	AllowMemberKeyCreation bool       `json:"allow_member_key_creation"`
	MemberCount            int64      `json:"member_count"`
	MyRole                 string     `json:"my_role"`
	MyStatus               string     `json:"my_status"`
	MyQuotaLimit           float64    `json:"my_quota_limit"`
	MyQuotaUsed            float64    `json:"my_quota_used"`
	Balance                *float64   `json:"balance,omitempty"`
	FrozenBalance          *float64   `json:"frozen_balance,omitempty"`
	DailyLimitUSD          *float64   `json:"daily_limit_usd,omitempty"`
	DailyUsageUSD          *float64   `json:"daily_usage_usd,omitempty"`
	DailyWindowStart       *time.Time `json:"daily_window_start,omitempty"`
	MonthlyLimitUSD        *float64   `json:"monthly_limit_usd,omitempty"`
	MonthlyUsageUSD        *float64   `json:"monthly_usage_usd,omitempty"`
	MonthlyWindowStart     *time.Time `json:"monthly_window_start,omitempty"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

type TeamMember struct {
	AllowedActions  []string  `json:"allowed_actions"`
	QuotaPeriod     string    `json:"quota_period,omitempty"`
	AllowedGroupIDs []int64   `json:"allowed_group_ids,omitempty"`
	ID              int64     `json:"id"`
	TeamID          int64     `json:"team_id"`
	UserID          int64     `json:"user_id"`
	Email           string    `json:"email,omitempty"`
	Username        string    `json:"username"`
	Role            string    `json:"role"`
	Status          string    `json:"status"`
	QuotaLimit      *float64  `json:"quota_limit,omitempty"`
	QuotaUsed       *float64  `json:"quota_used,omitempty"`
	InvitedBy       *int64    `json:"invited_by,omitempty"`
	JoinedAt        time.Time `json:"joined_at"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type TeamInvitation struct {
	QuotaLimit      float64    `json:"quota_limit"`
	QuotaPeriod     string     `json:"quota_period"`
	AllowedGroupIDs []int64    `json:"allowed_group_ids,omitempty"`
	DeliveryStatus  string     `json:"delivery_status"`
	ID              int64      `json:"id"`
	TeamID          int64      `json:"team_id"`
	TeamName        string     `json:"team_name,omitempty"`
	InviterUserID   int64      `json:"inviter_user_id"`
	InviterName     string     `json:"inviter_name,omitempty"`
	InviteeUserID   *int64     `json:"invitee_user_id,omitempty"`
	InviteeEmail    string     `json:"invitee_email,omitempty"`
	InviteType      string     `json:"invite_type"`
	Role            string     `json:"role"`
	TokenPrefix     string     `json:"token_prefix"`
	MaxUses         int        `json:"max_uses"`
	UsedCount       int        `json:"used_count"`
	Status          string     `json:"status"`
	ExpiresAt       time.Time  `json:"expires_at"`
	AcceptedBy      *int64     `json:"accepted_by,omitempty"`
	AcceptedAt      *time.Time `json:"accepted_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type TeamInvitationCreated struct {
	Invitation *TeamInvitation `json:"invitation"`
	Token      string          `json:"token"`
}

type TeamInvitationPreview struct {
	QuotaLimit      *float64  `json:"quota_limit,omitempty"`
	QuotaPeriod     string    `json:"quota_period,omitempty"`
	AllowedGroupIDs []int64   `json:"allowed_group_ids,omitempty"`
	TeamID          int64     `json:"team_id"`
	TeamName        string    `json:"team_name"`
	TeamDescription string    `json:"team_description"`
	TeamStatus      string    `json:"team_status"`
	Role            string    `json:"role"`
	InviteType      string    `json:"invite_type"`
	InviterName     string    `json:"inviter_name"`
	ExpiresAt       time.Time `json:"expires_at"`
	Valid           bool      `json:"valid"`
	InvalidReason   string    `json:"invalid_reason,omitempty"`
	AlreadyMember   bool      `json:"already_member,omitempty"`
}

type TeamWalletLedgerEntry struct {
	ID               int64     `json:"id"`
	TeamID           int64     `json:"team_id"`
	ActorUserID      int64     `json:"actor_user_id"`
	ActorUsername    string    `json:"actor_username,omitempty"`
	ActorEmail       string    `json:"actor_email,omitempty"`
	Action           string    `json:"action"`
	Amount           float64   `json:"amount"`
	TeamBalanceAfter float64   `json:"team_balance_after"`
	UserBalanceAfter *float64  `json:"user_balance_after,omitempty"`
	RefID            string    `json:"ref_id"`
	Note             string    `json:"note"`
	CreatedAt        time.Time `json:"created_at"`
}

type TeamWalletTransferResult struct {
	Ledger           *TeamWalletLedgerEntry `json:"ledger"`
	TeamBalance      float64                `json:"team_balance"`
	UserBalance      float64                `json:"user_balance"`
	IdempotentReplay bool                   `json:"idempotent_replay,omitempty"`
	UserBalanceDelta float64                `json:"-"`
}

type TeamDissolveResult struct {
	TeamID         int64   `json:"team_id"`
	OwnerUserID    int64   `json:"owner_user_id,omitempty"`
	RefundedAmount float64 `json:"refunded_amount"`
	OwnerBalance   float64 `json:"owner_balance"`
}

type TeamMemberUsageItem struct {
	UserID       int64   `json:"user_id"`
	Username     string  `json:"username"`
	Email        string  `json:"email,omitempty"`
	Role         string  `json:"role"`
	Status       string  `json:"status"`
	Requests     int64   `json:"requests"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CacheTokens  int64   `json:"cache_tokens"`
	TotalCost    float64 `json:"total_cost"`
	ActualCost   float64 `json:"actual_cost"`
}

type TeamUsageSummary struct {
	TeamID       int64                 `json:"team_id"`
	StartDate    string                `json:"start_date"`
	EndDate      string                `json:"end_date"`
	Requests     int64                 `json:"requests"`
	InputTokens  int64                 `json:"input_tokens"`
	OutputTokens int64                 `json:"output_tokens"`
	CacheTokens  int64                 `json:"cache_tokens"`
	TotalCost    float64               `json:"total_cost"`
	ActualCost   float64               `json:"actual_cost"`
	Members      []TeamMemberUsageItem `json:"members"`
}

type TeamUserRecord struct {
	ID            int64
	Email         string
	Username      string
	Status        string
	SubsiteID     *int64
	Balance       decimal.Decimal
	FrozenBalance decimal.Decimal
}

type TeamCreateInput struct {
	OwnerUserID            int64
	Name                   string
	Description            string
	MaxMembers             int
	MaxAPIKeys             int
	AllowMemberKeyCreation bool
	DailyLimitUSD          *decimal.Decimal
	MonthlyLimitUSD        *decimal.Decimal
	MaxOwnedTeams          int
}

type TeamUpdateInput struct {
	Name                   *string
	Description            *string
	MaxMembers             *int
	MaxAPIKeys             *int
	AllowMemberKeyCreation *bool
	DailyLimitUSD          *decimal.Decimal
	ClearDailyLimit        bool
	MonthlyLimitUSD        *decimal.Decimal
	ClearMonthlyLimit      bool
	Status                 *string
}

type TeamMemberUpdateInput struct {
	QuotaPeriod     *string
	AllowedGroupIDs *[]int64
	Role            *string
	Status          *string
	QuotaLimit      *decimal.Decimal
}

type TeamCreateInvitationInput struct {
	SendEmail       bool
	QuotaLimit      decimal.Decimal
	QuotaPeriod     string
	AllowedGroupIDs []int64
	TeamID          int64
	InviterUserID   int64
	InviteType      string
	InviteeEmail    string
	InviteeUserID   *int64
	Role            string
	TokenHash       string
	TokenPrefix     string
	MaxUses         int
	ExpiresAt       time.Time
}

type TeamInvitationRecord struct {
	TeamInvitation
	TokenHash   string
	TeamStatus  string
	TeamSubsite *int64
	MaxMembers  int
}

type TeamRepository interface {
	GetUserByID(ctx context.Context, userID int64) (*TeamUserRecord, error)
	GetUserByEmail(ctx context.Context, email string) (*TeamUserRecord, error)

	CreateTeamAtomic(ctx context.Context, input TeamCreateInput) (*Team, *TeamMember, error)
	GetTeamByID(ctx context.Context, teamID int64) (*Team, error)
	GetMember(ctx context.Context, teamID, userID int64) (*TeamMember, error)
	CountActiveMembers(ctx context.Context, teamID int64) (int64, error)
	ListTeamsByUser(ctx context.Context, userID int64) ([]TeamSummary, error)
	UpdateTeamAtomic(ctx context.Context, teamID, actorUserID int64, input TeamUpdateInput) (*Team, bool, error)
	DissolveTeamAtomic(ctx context.Context, teamID, ownerUserID int64, refID string, txHook TeamTxHook) (*TeamDissolveResult, error)

	DepositToTeamAtomic(ctx context.Context, teamID, actorUserID int64, amount decimal.Decimal, refID, note string) (*TeamWalletTransferResult, error)
	WithdrawFromTeamAtomic(ctx context.Context, teamID, ownerUserID int64, amount decimal.Decimal, refID, note string) (*TeamWalletTransferResult, error)
	ListWalletLedger(ctx context.Context, teamID int64, viewerUserID *int64, params pagination.PaginationParams) ([]TeamWalletLedgerEntry, *pagination.PaginationResult, error)

	ListMembers(ctx context.Context, teamID int64) ([]TeamMember, error)
	UpdateMemberAtomic(ctx context.Context, teamID, actorUserID, targetUserID int64, input TeamMemberUpdateInput, deactivateHook TeamTxHook) (*TeamMember, bool, error)
	ResetMemberQuotaAtomic(ctx context.Context, teamID, actorUserID, targetUserID int64) (*TeamMember, error)
	RemoveMemberAtomic(ctx context.Context, teamID, actorUserID, targetUserID int64, deactivateHook TeamTxHook) error
	LeaveTeamAtomic(ctx context.Context, teamID, userID int64, deactivateHook TeamTxHook) error
	TransferOwnershipAtomic(ctx context.Context, teamID, currentOwnerID, targetUserID int64) (*Team, error)

	CreateInvitationAtomic(ctx context.Context, input TeamCreateInvitationInput) (*TeamInvitation, error)
	ListTeamInvitations(ctx context.Context, teamID int64, params pagination.PaginationParams) ([]TeamInvitation, *pagination.PaginationResult, error)
	RevokeInvitationAtomic(ctx context.Context, teamID, actorUserID, inviteID int64) error
	ListMyInvitations(ctx context.Context, userID int64, userEmail string) ([]TeamInvitation, error)
	GetInvitationPreviewByTokenHash(ctx context.Context, tokenHash string, viewerUserID int64) (*TeamInvitationPreview, error)
	AcceptInvitationByTokenHashAtomic(ctx context.Context, tokenHash string, userID int64) (*TeamMember, error)
	AcceptInvitationByIDAtomic(ctx context.Context, inviteID, userID int64) (*TeamMember, error)
	DeclineInvitationAtomic(ctx context.Context, inviteID, userID int64) error

	GetTeamUsageSummary(ctx context.Context, teamID int64, startDate, endDate time.Time, onlyUserID *int64) (*TeamUsageSummary, error)
}

// TeamWalletReplayReader optionally resolves an already-committed wallet ledger entry
// by (teamID, refID) before acquiring an in-flight balance fence, allowing authorized
// callers to recover committed transfer receipts even during unrelated in-flight activity
// or transient cache unavailability.
type TeamWalletReplayReader interface {
	GetWalletLedgerByRef(ctx context.Context, teamID int64, refID string) (*TeamWalletLedgerEntry, decimal.Decimal, error)
}

// TeamRuntimeRepository keeps wallet authorization authoritative across gateways.
type TeamRuntimeRepository interface {
	TeamRepository
	TeamBalance(context.Context, int64) (float64, error)
	BeginRequest(context.Context, int64, int64, int64, string) error
	EndRequest(context.Context, string) error
	ReserveRequest(context.Context, string, float64) error
	BeginPersonalTransferLease(context.Context, int64, string, PersonalLeaseOrigin) (bool, error)
	EndPersonalTransferLease(context.Context, string) error
	EstimatePersonalTransfer(context.Context, int64, string, decimal.Decimal) error
	ReservePersonalTransfer(context.Context, int64, string, decimal.Decimal) error
	MarkPersonalTransferUncertain(context.Context, string) error
}
