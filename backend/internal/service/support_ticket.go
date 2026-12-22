package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	SupportTicketStatusPending    = "pending"
	SupportTicketStatusProcessing = "processing"
	SupportTicketStatusReplied    = "replied"
	SupportTicketStatusClosed     = "closed"
	// SupportTicketStatusOpen is a list filter for every status except closed.
	SupportTicketStatusOpen = "open"

	SupportTicketRoleUser  = "user"
	SupportTicketRoleAdmin = "admin"

	SupportTicketKeywordMaxRunes = 100
	// SupportTicketMaxUserMessages caps what a user can add to one ticket.
	SupportTicketMaxUserMessages = 200

	// Flood limits for users; admins are not limited.
	SupportTicketMessagesPerMinute = 5
	SupportTicketTicketsPerDay     = 10

	supportTicketDefaultPageSize = 20
	supportTicketMaxPageSize     = 100
)

var (
	ErrSupportTicketDisabled    = infraerrors.Forbidden("SUPPORT_TICKET_DISABLED", "support tickets are disabled")
	ErrSupportTicketNotFound    = infraerrors.NotFound("SUPPORT_TICKET_NOT_FOUND", "support ticket not found")
	ErrSupportTicketClosed      = infraerrors.Conflict("SUPPORT_TICKET_CLOSED", "the ticket is closed; reopen it first")
	ErrSupportTicketNotClosed   = infraerrors.Conflict("SUPPORT_TICKET_NOT_CLOSED", "only a closed ticket can be reopened")
	ErrSupportTicketTooManyOpen = infraerrors.Conflict("SUPPORT_TICKET_TOO_MANY_OPEN", "too many unclosed tickets")
	ErrSupportTicketTooFast     = infraerrors.TooManyRequests("SUPPORT_TICKET_TOO_FAST", "messages are sent too quickly")
	ErrSupportTicketDailyLimit  = infraerrors.TooManyRequests("SUPPORT_TICKET_DAILY_LIMIT", "too many tickets created today")
	ErrSupportTicketFull        = infraerrors.Conflict("SUPPORT_TICKET_FULL", "this ticket has too many messages; open a new one")

	// ErrSupportTicketBanned rejects writes (create / reply / reopen) from a
	// user an admin has banned from the ticket system. Reads stay allowed.
	ErrSupportTicketBanned = infraerrors.Forbidden("SUPPORT_TICKET_BANNED", "您的工单提交权限已被停用，如有问题请通过其他渠道联系")
	// Creation thresholds use their own codes so clients can tell them apart
	// from a ban; the concrete errors carry the numbers (see below).
	ErrSupportTicketAccountTooNew  = infraerrors.Forbidden("SUPPORT_TICKET_ACCOUNT_TOO_NEW", "账号注册时间未达到提交工单的要求")
	ErrSupportTicketRechargeTooLow = infraerrors.Forbidden("SUPPORT_TICKET_RECHARGE_TOO_LOW", "累计充值未达到提交工单的要求")
	ErrSupportTicketUserNotFound   = infraerrors.NotFound("SUPPORT_TICKET_USER_NOT_FOUND", "user not found")
	// ErrSupportTicketTooManyPending rejects a user message when the user has
	// already sent the configured number of messages since the last admin reply.
	ErrSupportTicketTooManyPending = infraerrors.TooManyRequests("SUPPORT_TICKET_TOO_MANY_PENDING", "您已连续发送多条消息，请等待管理员回复后再补充")
	// ErrSupportTicketTempBanned rejects writes during a stage-1 punishment;
	// the concrete error carries the expiry (see supportTicketTempBannedError).
	ErrSupportTicketTempBanned = infraerrors.Forbidden("SUPPORT_TICKET_TEMP_BANNED", "您已被临时禁止提交工单")

	ErrSupportTicketTitleRequired = infraerrors.BadRequest("SUPPORT_TICKET_TITLE_REQUIRED", "the title is required")
	ErrSupportTicketTitleTooLong  = infraerrors.BadRequest("SUPPORT_TICKET_TITLE_TOO_LONG", "the title is too long")
	ErrSupportTicketBodyRequired  = infraerrors.BadRequest("SUPPORT_TICKET_BODY_REQUIRED", "the message is required")
	ErrSupportTicketBodyTooLong   = infraerrors.BadRequest("SUPPORT_TICKET_BODY_TOO_LONG", "the message is too long")
	ErrSupportTicketBadCategory   = infraerrors.BadRequest("SUPPORT_TICKET_CATEGORY_INVALID", "choose one of the listed categories")
	ErrSupportTicketBadStatus     = infraerrors.BadRequest("SUPPORT_TICKET_STATUS_INVALID", "invalid ticket status")
)

// SupportTicket is one conversation. User is filled for admin views only.
type SupportTicket struct {
	ID              int64              `json:"id"`
	UserID          int64              `json:"user_id"`
	Category        string             `json:"category"`
	Title           string             `json:"title"`
	Status          string             `json:"status"`
	MessageCount    int                `json:"message_count"`
	LastMessageAt   time.Time          `json:"last_message_at"`
	LastMessageRole string             `json:"last_message_role"`
	UserUnread      bool               `json:"user_unread"`
	AdminUnread     bool               `json:"admin_unread"`
	ClosedAt        *time.Time         `json:"closed_at,omitempty"`
	ClosedByRole    string             `json:"closed_by_role,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
	User            *SupportTicketUser `json:"user,omitempty"`
	// AIReview is the AI pre-review; it is attached for admin views only and
	// must never be populated on a user's own views.
	AIReview *SupportTicketAIReview `json:"ai_review,omitempty"`
}

// SupportTicketUser is what an admin sees about the ticket's author.
type SupportTicketUser struct {
	ID        int64     `json:"id"`
	Email     string    `json:"email"`
	Username  string    `json:"username"`
	Status    string    `json:"status"`
	Balance   float64   `json:"balance"`
	Deleted   bool      `json:"deleted"`
	CreatedAt time.Time `json:"created_at"`
	// SupportTicketBanned mirrors users.support_ticket_banned.
	SupportTicketBanned bool `json:"support_ticket_banned"`
	// TempBannedUntil mirrors users.support_ticket_temp_banned_until.
	TempBannedUntil *time.Time `json:"temp_banned_until,omitempty"`
	// PenaltyStage mirrors users.support_ticket_penalty_stage.
	PenaltyStage int `json:"penalty_stage"`
}

// SupportTicketUserBanState is the admin view of one user's punishment state:
// the permanent ban flag, an active stage-1 temporary ban, the ladder stage
// reached so far, and the recent audit events.
type SupportTicketUserBanState struct {
	UserID          int64                       `json:"user_id"`
	Banned          bool                        `json:"support_ticket_banned"`
	TempBannedUntil *time.Time                  `json:"temp_banned_until,omitempty"`
	PenaltyStage    int                         `json:"penalty_stage"`
	Events          []SupportTicketPenaltyEvent `json:"events,omitempty"`
}

// SupportTicketPenaltyEvent is one audit record of the punishment ladder:
// an automatic stage-1/stage-2 trigger, or an admin ban / unban / temp-ban
// clearance. Reason names the violation kind that triggered an auto event.
type SupportTicketPenaltyEvent struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	Kind      string     `json:"kind"`
	Stage     int        `json:"stage"`
	Reason    string     `json:"reason,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

const (
	SupportTicketPenaltyEventStage1TempBan   = "stage1_temp_ban"
	SupportTicketPenaltyEventStage2Permanent = "stage2_permanent_ban"
	SupportTicketPenaltyEventAdminBan        = "admin_ban"
	SupportTicketPenaltyEventAdminUnban      = "admin_unban"
	SupportTicketPenaltyEventAdminTempClear  = "admin_temp_ban_clear"
)

// Violation kinds recorded when a user write is blocked by the new limits.
const (
	SupportTicketViolationMessageTooLong = "message_too_long"
	SupportTicketViolationTooManyPending = "too_many_pending"
)

// SupportTicketViolationConfig carries the ladder knobs into storage.
type SupportTicketViolationConfig struct {
	Limit        int
	WindowHours  int
	TempBanHours int
}

// SupportTicketViolationOutcome reports a recorded blocked write: how many
// violations stand in the window, and the punishment stage this one triggered
// (0 = none).
type SupportTicketViolationOutcome struct {
	Count           int
	Stage           int
	TempBannedUntil *time.Time
}

// SupportTicketWriteState is everything that can block a user's ticket writes.
type SupportTicketWriteState struct {
	Banned          bool
	TempBannedUntil *time.Time
	PenaltyStage    int
}

// SupportTicketMessage is one entry of the conversation. AuthorName names the
// admin who replied and is only sent to admins.
type SupportTicketMessage struct {
	ID          int64                     `json:"id"`
	AuthorRole  string                    `json:"author_role"`
	AuthorName  string                    `json:"author_name,omitempty"`
	Body        string                    `json:"body"`
	Attachments []SupportTicketAttachment `json:"attachments,omitempty"`
	CreatedAt   time.Time                 `json:"created_at"`
}

type SupportTicketDetail struct {
	Ticket   SupportTicket          `json:"ticket"`
	Messages []SupportTicketMessage `json:"messages"`
}

type SupportTicketPage struct {
	Items    []SupportTicket `json:"items"`
	Total    int64           `json:"total"`
	Page     int             `json:"page"`
	PageSize int             `json:"page_size"`
}

// SupportTicketUserSummary feeds the user's menu badge and ticket form.
type SupportTicketUserSummary struct {
	UnreadCount int64    `json:"unread_count"`
	OpenCount   int64    `json:"open_count"`
	MaxOpen     int      `json:"max_open"`
	Categories  []string `json:"categories"`
	Notice      string   `json:"notice"`
	// Banned mirrors users.support_ticket_banned so the form can explain why
	// submitting is unavailable.
	Banned bool `json:"banned"`
	// TempBannedUntil is set while a stage-1 temporary ban is active.
	TempBannedUntil *time.Time `json:"temp_banned_until,omitempty"`
	// MaxMessageChars is the configured per-message length cap for the form.
	MaxMessageChars int `json:"max_message_chars"`
	// Attachment limits so the form can pre-validate before uploading.
	AttachmentMaxBytes      int64 `json:"attachment_max_bytes"`
	AttachmentMaxPerMessage int   `json:"attachment_max_per_message"`
}

type SupportTicketAdminSummary struct {
	PendingCount int64    `json:"pending_count"`
	Categories   []string `json:"categories"`
	// Attachment limits so the reply box can pre-validate before uploading.
	AttachmentMaxBytes      int64 `json:"attachment_max_bytes"`
	AttachmentMaxPerMessage int   `json:"attachment_max_per_message"`
}

type SupportTicketCreateRequest struct {
	Category      string  `json:"category"`
	Title         string  `json:"title"`
	Body          string  `json:"body"`
	AttachmentIDs []int64 `json:"attachment_ids"`
}

// SupportTicketListFilter selects tickets. UserID 0 means every user (admins).
type SupportTicketListFilter struct {
	UserID       int64
	Status       string
	Category     string
	Keyword      string
	PendingFirst bool
	// SortByUrgency orders by the AI pre-review urgency score (highest first,
	// unreviewed tickets last). Admin lists only.
	SortByUrgency bool
	Page          int
	PageSize      int
}

// SupportTicketLimits are enforced inside the write transaction; zero disables one.
type SupportTicketLimits struct {
	MaxOpen           int
	MessagesPerMinute int
	TicketsPerDay     int
	// MaxPendingUserMessages caps user messages in one ticket since the last
	// admin reply.
	MaxPendingUserMessages int
}

type SupportTicketCreateInput struct {
	UserID        int64
	Category      string
	Title         string
	Body          string
	AttachmentIDs []int64
	Limits        SupportTicketLimits
	// Creation thresholds copied from the config; the repository re-checks
	// them inside the write transaction (0 disables one).
	MinAccountAgeDays int
	MinTotalRecharge  float64
}

// SupportTicketMessageInput adds a message. OwnerID scopes a user's write to
// their own ticket; admins pass 0.
type SupportTicketMessageInput struct {
	TicketID      int64
	OwnerID       int64
	AuthorRole    string
	AuthorUserID  int64
	Body          string
	AttachmentIDs []int64
	NextStatus    string
	Limits        SupportTicketLimits
}

// SupportTicketStatusInput changes the status without a message. Reopening
// (closed → pending) checks Limits.MaxOpen against the ticket's owner.
type SupportTicketStatusInput struct {
	TicketID  int64
	OwnerID   int64
	ActorRole string
	Status    string
	Limits    SupportTicketLimits
}

type SupportTicketRepository interface {
	CreateTicket(ctx context.Context, in SupportTicketCreateInput) (int64, error)
	ListTickets(ctx context.Context, filter SupportTicketListFilter) ([]SupportTicket, int64, error)
	// GetTicket returns ErrSupportTicketNotFound when the ticket is missing or,
	// with ownerID set, belongs to someone else.
	GetTicket(ctx context.Context, id, ownerID int64, withUser bool) (*SupportTicket, []SupportTicketMessage, error)
	// MarkRead clears the reader's unread mark unless a message arrived after
	// the reader loaded seenMessages of them.
	MarkRead(ctx context.Context, id int64, role string, seenMessages int) error
	AddMessage(ctx context.Context, in SupportTicketMessageInput) error
	SetStatus(ctx context.Context, in SupportTicketStatusInput) error
	DeleteTicket(ctx context.Context, id int64) (bool, error)
	CountUnread(ctx context.Context, userID int64) (int64, error)
	CountOpen(ctx context.Context, userID int64) (int64, error)
	CountPending(ctx context.Context) (int64, error)
	// UserTicketWriteState reads the user's ban flag, temporary ban and
	// ladder stage; a missing user is ErrSupportTicketUserNotFound.
	UserTicketWriteState(ctx context.Context, userID int64) (SupportTicketWriteState, error)
	// SetUserTicketBanned writes the flag (and audits the change) and reports
	// whether the user exists.
	SetUserTicketBanned(ctx context.Context, userID int64, banned bool) (bool, error)
	// ClearUserTicketTempBan lifts a stage-1 temporary ban early (audited)
	// and reports whether the user exists.
	ClearUserTicketTempBan(ctx context.Context, userID int64) (bool, error)
	// RecordTicketViolation counts one blocked write in the rolling window
	// and applies the punishment ladder when the configured limit is hit:
	// the first trigger sets a temporary ban, a later one the permanent flag.
	// Triggering consumes the counted violations.
	RecordTicketViolation(ctx context.Context, userID int64, kind string, cfg SupportTicketViolationConfig) (SupportTicketViolationOutcome, error)
	// ListUserPenaltyEvents returns the newest audit events for one user.
	ListUserPenaltyEvents(ctx context.Context, userID int64, limit int) ([]SupportTicketPenaltyEvent, error)
	// Attachments (#1418). Create/Get/Delete manage single uploads;
	// CreateTicket and AddMessage bind the ids in AttachmentIDs atomically.
	CreateAttachment(ctx context.Context, att SupportTicketAttachment) (int64, error)
	GetAttachment(ctx context.Context, id int64) (*SupportTicketAttachment, error)
	// DeleteAttachment removes an unbound upload and returns its storage path.
	DeleteAttachment(ctx context.Context, id int64) (string, bool, error)
	CountAttachmentsSince(ctx context.Context, userID int64, since time.Time) (int64, error)
	SumAttachmentBytes(ctx context.Context, userID int64) (int64, error)
	ListAttachmentPaths(ctx context.Context, ticketID int64) ([]string, error)
}

type supportTicketSettings interface {
	GetSupportTicketRuntime(ctx context.Context) (SupportTicketRuntime, error)
}

type SupportTicketService struct {
	repo        SupportTicketRepository
	settings    supportTicketSettings
	attachments *SupportTicketAttachmentStore
	// aiReview is optional: without it tickets work exactly as before.
	aiReview supportTicketAIReviewHook
}

func NewSupportTicketService(repo SupportTicketRepository, settings *SettingService) *SupportTicketService {
	return &SupportTicketService{repo: repo, settings: settings}
}

// SetAttachmentStore enables image attachments backed by the given store.
// Without a store, uploads answer "unavailable" and text tickets are unaffected.
func (s *SupportTicketService) SetAttachmentStore(store *SupportTicketAttachmentStore) {
	s.attachments = store
}

// SetAIReviewHook wires the AI pre-review engine after construction (the
// engine itself depends on the ticket repository, so it cannot be a
// constructor argument without a dependency cycle in the provider graph).
func (s *SupportTicketService) SetAIReviewHook(hook supportTicketAIReviewHook) {
	if s != nil {
		s.aiReview = hook
	}
}

// Enabled reports the feature switch; unreadable settings count as disabled.
func (s *SupportTicketService) Enabled(ctx context.Context) bool {
	runtime, err := s.runtime(ctx)
	return err == nil && runtime.Enabled
}

func (s *SupportTicketService) runtime(ctx context.Context) (SupportTicketRuntime, error) {
	if s == nil || s.settings == nil {
		return SupportTicketRuntime{}, errSupportTicketSettingsUnavailable
	}
	return s.settings.GetSupportTicketRuntime(ctx)
}

func (s *SupportTicketService) config(ctx context.Context) (SupportTicketConfig, error) {
	runtime, err := s.runtime(ctx)
	if err != nil {
		return SupportTicketConfig{}, err
	}
	if !runtime.Enabled {
		return SupportTicketConfig{}, ErrSupportTicketDisabled
	}
	return runtime.Config, nil
}

func supportTicketUserLimits(cfg SupportTicketConfig) SupportTicketLimits {
	return SupportTicketLimits{
		MaxOpen:                cfg.MaxOpenPerUser,
		MessagesPerMinute:      SupportTicketMessagesPerMinute,
		TicketsPerDay:          SupportTicketTicketsPerDay,
		MaxPendingUserMessages: cfg.MaxPendingUserMessages,
	}
}

// supportTicketMaxMessageChars resolves the effective per-message cap; a
// config built without normalization (tests, zero value) takes the default.
func supportTicketMaxMessageChars(cfg SupportTicketConfig) int {
	if cfg.MaxMessageChars > 0 {
		return cfg.MaxMessageChars
	}
	return SupportTicketDefaultMaxMessageChars
}

func supportTicketTempBannedError(until time.Time) error {
	return infraerrors.Newf(403, ErrSupportTicketTempBanned.Reason,
		"您因多次违规提交已被临时禁止提交工单，将于 %s 自动恢复", until.Format("2006-01-02 15:04")).
		WithMetadata(map[string]string{"temp_banned_until": until.Format(time.RFC3339)})
}

// supportTicketMoney renders a balance-unit amount without trailing zeros.
func supportTicketMoney(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func supportTicketAccountTooNewError(minDays int) error {
	return infraerrors.Newf(403, ErrSupportTicketAccountTooNew.Reason,
		"账号注册满 %d 天后可提交工单", minDays).
		WithMetadata(map[string]string{"min_account_age_days": strconv.Itoa(minDays)})
}

func supportTicketRechargeTooLowError(min, current float64) error {
	return infraerrors.Newf(403, ErrSupportTicketRechargeTooLow.Reason,
		"累计充值满 %s 元后可提交工单，当前累计 %s 元", supportTicketMoney(min), supportTicketMoney(current)).
		WithMetadata(map[string]string{
			"min_total_recharge": supportTicketMoney(min),
			"total_recharged":    supportTicketMoney(current),
		})
}

// SupportTicketThresholdError reports why a user may not open a new ticket yet:
// the account is younger than minAccountAgeDays, or its lifetime recharge total
// (users.total_recharged) is below minTotalRecharge. A zero threshold is off.
// Replies to existing tickets are never gated by this. Shared by the service
// (pre-checks) and the repository (in-transaction re-check).
func SupportTicketThresholdError(createdAt time.Time, totalRecharged float64, minAccountAgeDays int, minTotalRecharge float64, now time.Time) error {
	if minAccountAgeDays > 0 && createdAt.AddDate(0, 0, minAccountAgeDays).After(now) {
		return supportTicketAccountTooNewError(minAccountAgeDays)
	}
	if minTotalRecharge > 0 && totalRecharged < minTotalRecharge {
		return supportTicketRechargeTooLowError(minTotalRecharge, totalRecharged)
	}
	return nil
}

// ensureCanWrite rejects ticket writes from a permanently banned user or
// during an active stage-1 temporary ban. Reads (list, detail, summary)
// never call it. An expired temporary ban lets the write through.
func (s *SupportTicketService) ensureCanWrite(ctx context.Context, userID int64) error {
	state, err := s.repo.UserTicketWriteState(ctx, userID)
	if err != nil {
		return err
	}
	if state.Banned {
		return ErrSupportTicketBanned
	}
	if state.TempBannedUntil != nil && state.TempBannedUntil.After(time.Now()) {
		return supportTicketTempBannedError(*state.TempBannedUntil)
	}
	return nil
}

// recordViolation counts one blocked write toward the punishment ladder and
// returns the punishment error when this block triggers a stage; otherwise
// it returns the original blocking error unchanged. A counting failure never
// masks the block itself.
func (s *SupportTicketService) recordViolation(ctx context.Context, cfg SupportTicketConfig, userID int64, kind string, original error) error {
	outcome, err := s.repo.RecordTicketViolation(ctx, userID, kind, SupportTicketViolationConfig{
		Limit: cfg.ViolationLimit, WindowHours: cfg.ViolationWindowHours, TempBanHours: cfg.TempBanHours,
	})
	if err != nil {
		return original
	}
	switch {
	case outcome.Stage >= 2:
		return ErrSupportTicketBanned
	case outcome.Stage == 1 && outcome.TempBannedUntil != nil:
		return supportTicketTempBannedError(*outcome.TempBannedUntil)
	}
	return original
}

// ---- users ----

func (s *SupportTicketService) UserSummary(ctx context.Context, userID int64) (*SupportTicketUserSummary, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	unread, err := s.repo.CountUnread(ctx, userID)
	if err != nil {
		return nil, err
	}
	open, err := s.repo.CountOpen(ctx, userID)
	if err != nil {
		return nil, err
	}
	state, err := s.repo.UserTicketWriteState(ctx, userID)
	if err != nil {
		return nil, err
	}
	maxBytes, maxPerMessage := supportTicketAttachmentLimits(cfg)
	summary := &SupportTicketUserSummary{
		UnreadCount: unread, OpenCount: open, MaxOpen: cfg.MaxOpenPerUser,
		Categories: cfg.Categories, Notice: cfg.Notice, Banned: state.Banned,
		MaxMessageChars:         supportTicketMaxMessageChars(cfg),
		AttachmentMaxBytes:      maxBytes,
		AttachmentMaxPerMessage: maxPerMessage,
	}
	if state.TempBannedUntil != nil && state.TempBannedUntil.After(time.Now()) {
		summary.TempBannedUntil = state.TempBannedUntil
	}
	return summary, nil
}

func (s *SupportTicketService) ListForUser(ctx context.Context, userID int64, status string, page, pageSize int) (*SupportTicketPage, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, err
	}
	return s.list(ctx, SupportTicketListFilter{UserID: userID, Status: status, Page: page, PageSize: pageSize})
}

func (s *SupportTicketService) Create(ctx context.Context, userID int64, req SupportTicketCreateRequest) (*SupportTicketDetail, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.ensureCanWrite(ctx, userID); err != nil {
		return nil, err
	}
	maxChars := supportTicketMaxMessageChars(cfg)
	title, err := normalizeSupportTicketTitle(req.Title, maxChars)
	if err != nil {
		return nil, s.lengthViolation(ctx, cfg, userID, err)
	}
	body, err := normalizeSupportTicketBody(req.Body, maxChars)
	if err != nil {
		return nil, s.lengthViolation(ctx, cfg, userID, err)
	}
	category, err := matchSupportTicketCategory(req.Category, cfg.Categories)
	if err != nil {
		return nil, err
	}
	attachmentIDs, err := normalizeSupportTicketAttachmentIDs(req.AttachmentIDs, cfg.AttachmentMaxPerMessage)
	if err != nil {
		return nil, err
	}
	id, err := s.repo.CreateTicket(ctx, SupportTicketCreateInput{
		UserID: userID, Category: category, Title: title, Body: body, AttachmentIDs: attachmentIDs, Limits: supportTicketUserLimits(cfg),
		MinAccountAgeDays: cfg.MinAccountAgeDays, MinTotalRecharge: cfg.MinTotalRecharge,
	})
	if err != nil {
		return nil, supportTicketLimitError(err, cfg)
	}
	// Fire-and-forget: the pre-review runs in the background and can never
	// fail or delay ticket creation.
	if s.aiReview != nil {
		s.aiReview.OnTicketCreated(id)
	}
	return s.detail(ctx, id, userID, false)
}

// GetForUser opens the user's own ticket and clears its unread mark.
func (s *SupportTicketService) GetForUser(ctx context.Context, userID, id int64) (*SupportTicketDetail, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, err
	}
	return s.open(ctx, id, userID, false)
}

func (s *SupportTicketService) ReplyAsUser(ctx context.Context, userID, id int64, rawBody string, attachmentIDs []int64) (*SupportTicketDetail, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	// The ban also blocks replies; the creation thresholds deliberately do
	// not, so a conversation started while eligible is never cut off.
	if err := s.ensureCanWrite(ctx, userID); err != nil {
		return nil, err
	}
	body, err := normalizeSupportTicketBody(rawBody, supportTicketMaxMessageChars(cfg))
	if err != nil {
		return nil, s.lengthViolation(ctx, cfg, userID, err)
	}
	attachmentIDs, err = normalizeSupportTicketAttachmentIDs(attachmentIDs, cfg.AttachmentMaxPerMessage)
	if err != nil {
		return nil, err
	}
	if err := s.repo.AddMessage(ctx, SupportTicketMessageInput{
		TicketID: id, OwnerID: userID, AuthorRole: SupportTicketRoleUser, AuthorUserID: userID,
		Body: body, AttachmentIDs: attachmentIDs, NextStatus: SupportTicketStatusPending, Limits: supportTicketUserLimits(cfg),
	}); err != nil {
		if errors.Is(err, ErrSupportTicketTooManyPending) {
			return nil, s.recordViolation(ctx, cfg, userID, SupportTicketViolationTooManyPending, supportTicketLimitError(err, cfg))
		}
		return nil, supportTicketLimitError(err, cfg)
	}
	return s.detail(ctx, id, userID, false)
}

// lengthViolation records an overlong title/body as a ladder violation.
func (s *SupportTicketService) lengthViolation(ctx context.Context, cfg SupportTicketConfig, userID int64, err error) error {
	if errors.Is(err, ErrSupportTicketTitleTooLong) || errors.Is(err, ErrSupportTicketBodyTooLong) {
		return s.recordViolation(ctx, cfg, userID, SupportTicketViolationMessageTooLong, err)
	}
	return err
}

func (s *SupportTicketService) CloseAsUser(ctx context.Context, userID, id int64) (*SupportTicketDetail, error) {
	return s.setUserStatus(ctx, userID, id, SupportTicketStatusClosed)
}

func (s *SupportTicketService) ReopenAsUser(ctx context.Context, userID, id int64) (*SupportTicketDetail, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureCanWrite(ctx, userID); err != nil {
		return nil, err
	}
	return s.setUserStatus(ctx, userID, id, SupportTicketStatusPending)
}

func (s *SupportTicketService) setUserStatus(ctx context.Context, userID, id int64, status string) (*SupportTicketDetail, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetStatus(ctx, SupportTicketStatusInput{
		TicketID: id, OwnerID: userID, ActorRole: SupportTicketRoleUser, Status: status, Limits: supportTicketUserLimits(cfg),
	}); err != nil {
		return nil, supportTicketLimitError(err, cfg)
	}
	return s.detail(ctx, id, userID, false)
}

// ---- admins ----

func (s *SupportTicketService) AdminSummary(ctx context.Context) (*SupportTicketAdminSummary, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	pending, err := s.repo.CountPending(ctx)
	if err != nil {
		return nil, err
	}
	maxBytes, maxPerMessage := supportTicketAttachmentLimits(cfg)
	return &SupportTicketAdminSummary{
		PendingCount: pending, Categories: cfg.Categories,
		AttachmentMaxBytes: maxBytes, AttachmentMaxPerMessage: maxPerMessage,
	}, nil
}

func (s *SupportTicketService) ListForAdmin(ctx context.Context, filter SupportTicketListFilter) (*SupportTicketPage, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, err
	}
	filter.UserID = 0
	filter.Category = strings.TrimSpace(filter.Category)
	filter.Keyword = cleanSupportTicketLine(filter.Keyword)
	if utf8.RuneCountInString(filter.Keyword) > SupportTicketKeywordMaxRunes {
		filter.Keyword = string([]rune(filter.Keyword)[:SupportTicketKeywordMaxRunes])
	}
	filter.PendingFirst = filter.Status == "" || filter.Status == SupportTicketStatusOpen
	page, err := s.list(ctx, filter)
	if err != nil {
		return nil, err
	}
	s.attachAIReviews(ctx, page.Items)
	return page, nil
}

// attachAIReviews fills the AI pre-review on admin list/detail views. It is
// best-effort: a review-store problem must not break the ticket views, and it
// is only ever called on admin paths.
func (s *SupportTicketService) attachAIReviews(ctx context.Context, items []SupportTicket) {
	if s.aiReview == nil || len(items) == 0 {
		return
	}
	ids := make([]int64, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	reviews, err := s.aiReview.ListSupportTicketAIReviews(ctx, ids)
	if err != nil || len(reviews) == 0 {
		return
	}
	for i := range items {
		if review, ok := reviews[items[i].ID]; ok {
			items[i].AIReview = review
		}
	}
}

// GetForAdmin opens any ticket with its author and clears the admin unread mark.
func (s *SupportTicketService) GetForAdmin(ctx context.Context, id int64) (*SupportTicketDetail, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, err
	}
	return s.open(ctx, id, 0, true)
}

// ReplyAsAdmin answers a ticket and moves it to nextStatus: replied (the
// default), processing or closed.
func (s *SupportTicketService) ReplyAsAdmin(ctx context.Context, adminID, id int64, rawBody, nextStatus string, attachmentIDs []int64) (*SupportTicketDetail, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	body, err := normalizeSupportTicketBody(rawBody, supportTicketMaxMessageChars(cfg))
	if err != nil {
		return nil, err
	}
	attachmentIDs, err = normalizeSupportTicketAttachmentIDs(attachmentIDs, cfg.AttachmentMaxPerMessage)
	if err != nil {
		return nil, err
	}
	switch nextStatus {
	case "":
		nextStatus = SupportTicketStatusReplied
	case SupportTicketStatusReplied, SupportTicketStatusProcessing, SupportTicketStatusClosed:
	default:
		return nil, ErrSupportTicketBadStatus
	}
	if err := s.repo.AddMessage(ctx, SupportTicketMessageInput{
		TicketID: id, AuthorRole: SupportTicketRoleAdmin, AuthorUserID: adminID, Body: body, AttachmentIDs: attachmentIDs, NextStatus: nextStatus,
	}); err != nil {
		return nil, err
	}
	return s.detail(ctx, id, 0, true)
}

// SetStatusAsAdmin marks a ticket processing, closes it, or reopens a closed
// one as pending. Admin reopening ignores the user's open-ticket limit.
func (s *SupportTicketService) SetStatusAsAdmin(ctx context.Context, id int64, status string) (*SupportTicketDetail, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, err
	}
	switch status {
	case SupportTicketStatusProcessing, SupportTicketStatusClosed, SupportTicketStatusPending:
	default:
		return nil, ErrSupportTicketBadStatus
	}
	if err := s.repo.SetStatus(ctx, SupportTicketStatusInput{TicketID: id, ActorRole: SupportTicketRoleAdmin, Status: status}); err != nil {
		return nil, err
	}
	return s.detail(ctx, id, 0, true)
}

func (s *SupportTicketService) Delete(ctx context.Context, id int64) error {
	if _, err := s.config(ctx); err != nil {
		return err
	}
	// Collect the file paths first: the rows cascade away with the ticket,
	// and the files must not be left behind as orphans.
	paths, err := s.repo.ListAttachmentPaths(ctx, id)
	if err != nil {
		return err
	}
	deleted, err := s.repo.DeleteTicket(ctx, id)
	if err != nil {
		return err
	}
	if !deleted {
		return ErrSupportTicketNotFound
	}
	if s.attachments != nil {
		for _, path := range paths {
			_ = s.attachments.Delete(path)
		}
	}
	return nil
}

// GetUserBanAsAdmin reports one user's punishment state with its audit trail.
func (s *SupportTicketService) GetUserBanAsAdmin(ctx context.Context, userID int64) (*SupportTicketUserBanState, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, err
	}
	return s.userBanState(ctx, userID)
}

// SetUserBanAsAdmin sets or clears one user's permanent ticket ban flag. The
// flag only blocks that user's ticket writes; admin actions are never affected.
func (s *SupportTicketService) SetUserBanAsAdmin(ctx context.Context, userID int64, banned bool) (*SupportTicketUserBanState, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, err
	}
	found, err := s.repo.SetUserTicketBanned(ctx, userID, banned)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrSupportTicketUserNotFound
	}
	return s.userBanState(ctx, userID)
}

// ClearUserTempBanAsAdmin lifts a stage-1 temporary ban before it expires.
func (s *SupportTicketService) ClearUserTempBanAsAdmin(ctx context.Context, userID int64) (*SupportTicketUserBanState, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, err
	}
	found, err := s.repo.ClearUserTicketTempBan(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrSupportTicketUserNotFound
	}
	return s.userBanState(ctx, userID)
}

func (s *SupportTicketService) userBanState(ctx context.Context, userID int64) (*SupportTicketUserBanState, error) {
	state, err := s.repo.UserTicketWriteState(ctx, userID)
	if err != nil {
		return nil, err
	}
	events, err := s.repo.ListUserPenaltyEvents(ctx, userID, 20)
	if err != nil {
		return nil, err
	}
	return &SupportTicketUserBanState{
		UserID: userID, Banned: state.Banned, TempBannedUntil: state.TempBannedUntil,
		PenaltyStage: state.PenaltyStage, Events: events,
	}, nil
}

// ---- helpers ----

func (s *SupportTicketService) list(ctx context.Context, filter SupportTicketListFilter) (*SupportTicketPage, error) {
	switch filter.Status {
	case "", SupportTicketStatusOpen, SupportTicketStatusPending, SupportTicketStatusProcessing, SupportTicketStatusReplied, SupportTicketStatusClosed:
	default:
		return nil, ErrSupportTicketBadStatus
	}
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.PageSize < 1 {
		filter.PageSize = supportTicketDefaultPageSize
	}
	if filter.PageSize > supportTicketMaxPageSize {
		filter.PageSize = supportTicketMaxPageSize
	}
	items, total, err := s.repo.ListTickets(ctx, filter)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []SupportTicket{}
	}
	return &SupportTicketPage{Items: items, Total: total, Page: filter.Page, PageSize: filter.PageSize}, nil
}

// open loads a ticket for its reader and clears that side's unread mark.
func (s *SupportTicketService) open(ctx context.Context, id, ownerID int64, admin bool) (*SupportTicketDetail, error) {
	detail, err := s.detail(ctx, id, ownerID, admin)
	if err != nil {
		return nil, err
	}
	role, unread := SupportTicketRoleUser, &detail.Ticket.UserUnread
	if admin {
		role, unread = SupportTicketRoleAdmin, &detail.Ticket.AdminUnread
	}
	if *unread {
		if err := s.repo.MarkRead(ctx, id, role, len(detail.Messages)); err != nil {
			return nil, err
		}
		*unread = false
	}
	return detail, nil
}

func (s *SupportTicketService) detail(ctx context.Context, id, ownerID int64, admin bool) (*SupportTicketDetail, error) {
	ticket, messages, err := s.repo.GetTicket(ctx, id, ownerID, admin)
	if err != nil {
		return nil, err
	}
	if messages == nil {
		messages = []SupportTicketMessage{}
	}
	if !admin {
		ticket.User = nil
		// The AI pre-review is an admin-only triage aid; never leak it into a
		// user's own view even if a future query starts joining it.
		ticket.AIReview = nil
		for i := range messages {
			messages[i].AuthorName = ""
		}
	} else if s.aiReview != nil {
		if review, err := s.aiReview.GetSupportTicketAIReview(ctx, ticket.ID); err == nil && review != nil {
			ticket.AIReview = review
		}
	}
	for i := range messages {
		for j := range messages[i].Attachments {
			messages[i].Attachments[j].URL = s.AttachmentURL(messages[i].Attachments[j].ID, admin)
		}
	}
	return &SupportTicketDetail{Ticket: *ticket, Messages: messages}, nil
}

// supportTicketLimitError adds the configured limit to the open-ticket error so
// the UI can say how many tickets are allowed.
func supportTicketLimitError(err error, cfg SupportTicketConfig) error {
	if errors.Is(err, ErrSupportTicketTooManyPending) {
		return ErrSupportTicketTooManyPending.WithMetadata(map[string]string{"max": strconv.Itoa(cfg.MaxPendingUserMessages)})
	}
	if errors.Is(err, ErrSupportTicketTooManyOpen) {
		return ErrSupportTicketTooManyOpen.WithMetadata(map[string]string{"max": strconv.Itoa(cfg.MaxOpenPerUser)})
	}
	if errors.Is(err, ErrSupportTicketTooFast) {
		return ErrSupportTicketTooFast.WithMetadata(map[string]string{"max": strconv.Itoa(SupportTicketMessagesPerMinute)})
	}
	if errors.Is(err, ErrSupportTicketDailyLimit) {
		return ErrSupportTicketDailyLimit.WithMetadata(map[string]string{"max": strconv.Itoa(SupportTicketTicketsPerDay)})
	}
	if errors.Is(err, ErrSupportTicketFull) {
		return ErrSupportTicketFull.WithMetadata(map[string]string{"max": strconv.Itoa(SupportTicketMaxUserMessages)})
	}
	return err
}

// supportTicketTooLongError builds the shared overlong-content error: one
// configured cap (max_message_chars) applies to titles and bodies alike.
func supportTicketTooLongError(sentinel *infraerrors.ApplicationError, maxRunes int) error {
	return infraerrors.Newf(400, sentinel.Reason,
		"内容过长，请精简后重新提交（上限 %d 字符）", maxRunes).
		WithMetadata(map[string]string{"max": strconv.Itoa(maxRunes)})
}

func normalizeSupportTicketTitle(raw string, maxRunes int) (string, error) {
	title := cleanSupportTicketLine(raw)
	if title == "" {
		return "", ErrSupportTicketTitleRequired
	}
	if utf8.RuneCountInString(title) > maxRunes {
		return "", supportTicketTooLongError(ErrSupportTicketTitleTooLong, maxRunes)
	}
	return title, nil
}

func normalizeSupportTicketBody(raw string, maxRunes int) (string, error) {
	body := cleanSupportTicketText(raw)
	if body == "" {
		return "", ErrSupportTicketBodyRequired
	}
	if utf8.RuneCountInString(body) > maxRunes {
		return "", supportTicketTooLongError(ErrSupportTicketBodyTooLong, maxRunes)
	}
	return body, nil
}

// matchSupportTicketCategory returns the configured spelling of the chosen
// category. Without configured categories the field is ignored.
func matchSupportTicketCategory(raw string, categories []string) (string, error) {
	if len(categories) == 0 {
		return "", nil
	}
	chosen := strings.ToLower(cleanSupportTicketLine(raw))
	for _, category := range categories {
		if strings.ToLower(category) == chosen {
			return category, nil
		}
	}
	return "", ErrSupportTicketBadCategory
}
