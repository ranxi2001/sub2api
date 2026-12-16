package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/util/textsanitize"
)

var (
	ErrTeamAccessConflict    = infraerrors.Conflict("TEAM_REQUEST_CONFLICT", "a request is already open or has changed")
	ErrTeamAccessUnavailable = infraerrors.Conflict("TEAM_REQUEST_UNAVAILABLE", "request is unavailable or expired")
)

type TeamAccessRequest struct {
	ID             int64      `json:"id"`
	TeamID         int64      `json:"team_id"`
	UserID         int64      `json:"user_id"`
	Username       string     `json:"username"`
	Kind           string     `json:"kind"`
	Reason         string     `json:"reason"`
	BaseQuota      float64    `json:"base_quota"`
	QuotaPeriod    string     `json:"quota_period"`
	RequestedQuota float64    `json:"requested_quota,omitempty"`
	KeyName        string     `json:"key_name,omitempty"`
	GroupID        *int64     `json:"group_id,omitempty"`
	Status         string     `json:"status"`
	ReviewerID     *int64     `json:"reviewer_id,omitempty"`
	ReviewNote     string     `json:"review_note,omitempty"`
	KeyID          *int64     `json:"key_id,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	ExpiresAt      time.Time  `json:"expires_at"`
	ReviewedAt     *time.Time `json:"reviewed_at,omitempty"`
	CanReview      bool       `json:"can_review"`
	CanClaim       bool       `json:"can_claim"`
	CanCancel      bool       `json:"can_cancel"`
}

type TeamAccessPage struct {
	Items         []TeamAccessRequest `json:"items"`
	Total         int64               `json:"total"`
	Page          int                 `json:"page"`
	PageSize      int                 `json:"page_size"`
	Pages         int64               `json:"pages"`
	PendingReview int64               `json:"pending_review"`
	ReadyToClaim  int64               `json:"ready_to_claim"`
	MyPending     int64               `json:"my_pending"`
}

type TeamAccessInput struct {
	Kind           string  `json:"kind"`
	Reason         string  `json:"reason"`
	RequestedQuota float64 `json:"requested_quota"`
	KeyName        string  `json:"key_name"`
	GroupID        *int64  `json:"group_id"`
}

type TeamAccessRepository interface {
	ListAccess(context.Context, int64, int64, pagination.PaginationParams) (*TeamAccessPage, error)
	CreateAccess(context.Context, int64, int64, TeamAccessInput) (int64, error)
	DecideAccess(context.Context, int64, int64, int64, string, string) error
	ApprovedKey(context.Context, int64, int64, int64) (string, int64, error)
}

func (s *TeamService) accessRepository(ctx context.Context) (TeamAccessRepository, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	r, ok := s.teamRepo.(TeamAccessRepository)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	return r, nil
}

func (s *TeamService) ListAccess(ctx context.Context, team, actor int64, p pagination.PaginationParams) (*TeamAccessPage, error) {
	r, err := s.accessRepository(ctx)
	if err != nil {
		return nil, err
	}
	return r.ListAccess(ctx, team, actor, p)
}

func (s *TeamService) CreateAccess(ctx context.Context, team, actor int64, req TeamAccessInput) (int64, error) {
	r, err := s.accessRepository(ctx)
	if err != nil {
		return 0, err
	}
	req.Reason = textsanitize.PlainTextMax(req.Reason, 500)
	if req.Reason == "" {
		return 0, teamInvalidInput("a reason is required")
	}
	switch req.Kind {
	case "quota":
		limit, err := validateTeamMonetaryFloat(req.RequestedQuota, false)
		if err != nil {
			return 0, err
		}
		req.RequestedQuota = limit.InexactFloat64()
		req.KeyName = ""
		req.GroupID = nil
	case "key":
		req.KeyName = textsanitize.PlainTextMax(req.KeyName, 100)
		req.RequestedQuota = 0
		if req.KeyName == "" || req.GroupID == nil || *req.GroupID <= 0 {
			return 0, teamInvalidInput("a key name and a group are required")
		}
	default:
		return 0, teamInvalidInput("invalid request type")
	}
	return r.CreateAccess(ctx, team, actor, req)
}

func (s *TeamService) DecideAccess(ctx context.Context, team, actor, request int64, action, note string) error {
	r, err := s.accessRepository(ctx)
	if err != nil {
		return err
	}
	note = textsanitize.PlainTextMax(note, 500)
	switch action {
	case "approve":
	case "reject":
		if note == "" {
			return teamInvalidInput("a reason for rejection is required")
		}
	case "cancel":
		note = ""
	default:
		return teamInvalidInput("invalid decision")
	}
	return r.DecideAccess(ctx, team, actor, request, action, note)
}

type teamClaimContext struct{}

// TeamClaimID is set only by ClaimTeamKey after resolving the applicant's grant.
// The repository must consume that grant in the key insertion transaction.
func TeamClaimID(ctx context.Context) int64 {
	id, _ := ctx.Value(teamClaimContext{}).(int64)
	return id
}

func (s *APIKeyService) ClaimTeamKey(ctx context.Context, team, actor, request int64) (*APIKey, error) {
	if _, _, err := s.teamKeyAccess(ctx, team, actor, false); err != nil {
		return nil, err
	}
	r, err := s.teams.accessRepository(ctx)
	if err != nil {
		return nil, err
	}
	name, group, err := r.ApprovedKey(ctx, team, actor, request)
	if err != nil {
		return nil, err
	}
	return s.CreateTeamKey(context.WithValue(ctx, teamClaimContext{}, request), team, actor, CreateAPIKeyRequest{Name: name, GroupID: &group})
}
