package service

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

type TeamActivity struct {
	ID         int64            `json:"id"`
	ActorID    int64            `json:"actor_id"`
	ActorName  string           `json:"actor_name"`
	TargetID   *int64           `json:"target_id,omitempty"`
	TargetName string           `json:"target_name,omitempty"`
	Action     string           `json:"action"`
	ObjectID   *int64           `json:"object_id,omitempty"`
	Details    TeamEventDetails `json:"details"`
	CreatedAt  time.Time        `json:"created_at"`
}

// Keep this allow-list narrow. Never serialize request bodies or secrets.
type TeamEventDetails struct {
	Role          string   `json:"role,omitempty"`
	Status        string   `json:"status,omitempty"`
	Period        string   `json:"period,omitempty"`
	Quota         *float64 `json:"quota,omitempty"`
	PreviousQuota *float64 `json:"previous_quota,omitempty"`
	GroupIDs      *[]int64 `json:"group_ids,omitempty"`
	Amount        *float64 `json:"amount,omitempty"`
	Kind          string   `json:"kind,omitempty"`
	Changes       []string `json:"changes,omitempty"`
}

type TeamAttentionMember struct {
	UserID   int64   `json:"user_id"`
	Username string  `json:"username"`
	Used     float64 `json:"used"`
	Limit    float64 `json:"limit"`
}
type TeamAttention struct {
	PendingInvitations int64                 `json:"pending_invitations"`
	NearLimit          []TeamAttentionMember `json:"near_limit"`
}

type TeamActivityReader interface {
	ReadTeamActivity(context.Context, int64, int64, pagination.PaginationParams) ([]TeamActivity, int64, error)
	ReadTeamAttention(context.Context, int64, int64) (*TeamAttention, error)
}

func (s *TeamService) ListActivity(ctx context.Context, team, user int64, p pagination.PaginationParams) ([]TeamActivity, int64, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, 0, err
	}
	r, ok := s.teamRepo.(TeamActivityReader)
	if !ok {
		return nil, 0, ErrServiceUnavailable
	}
	return r.ReadTeamActivity(ctx, team, user, p)
}
func (s *TeamService) Attention(ctx context.Context, team, user int64) (*TeamAttention, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	r, ok := s.teamRepo.(TeamActivityReader)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	return r.ReadTeamAttention(ctx, team, user)
}
