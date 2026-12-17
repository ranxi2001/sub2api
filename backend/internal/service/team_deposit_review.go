package service

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

const PersonalTransferReviewLimit = 100

var ErrPersonalTransferReviewChanged = infraerrors.Conflict("PERSONAL_TRANSFER_REVIEW_CHANGED", "Billing evidence or review selection changed. Reload the review.")

type PersonalTransferCandidate struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
}

// Diagnostic only. Neither a live request nor an uncertain async charge is
// eligible for a historical clearance.
type PersonalTransferTrace struct {
	PersonalTransferCandidate
	APIKeyID        *int64  `json:"api_key_id,omitempty"`
	ClientRequestID *string `json:"client_request_id,omitempty"`
	Turn            *int    `json:"turn,omitempty"`
}

type PersonalTransferDecision struct {
	BatchID      string     `json:"batch_id"`
	Count        int64      `json:"count"`
	ReviewedAt   time.Time  `json:"reviewed_at"`
	ReviewedBy   int64      `json:"reviewed_by"`
	Reason       string     `json:"reason"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	RevokedBy    *int64     `json:"revoked_by,omitempty"`
	RevokeReason *string    `json:"revoke_reason,omitempty"`
}

// The review covers the contributor's own wallet across all teams.
// Candidates are not receipts. A person must verify the external evidence.
type PersonalTransferReview struct {
	UserID       int64                       `json:"user_id"`
	Waiting      int64                       `json:"waiting_requests"`
	Review       int64                       `json:"review_requests"`
	Legacy       int64                       `json:"legacy_review_requests"`
	FundsPending bool                        `json:"funds_pending"`
	Candidates   []PersonalTransferCandidate `json:"candidates"`
	Traces       []PersonalTransferTrace     `json:"traces,omitempty"`
	HasMore      bool                        `json:"has_more"`
	Snapshot     string                      `json:"snapshot"`
	History      []PersonalTransferDecision  `json:"history"`
}

type PersonalTransferReviewChange struct {
	Action    string   `json:"action"`
	Snapshot  string   `json:"snapshot"`
	IDs       []string `json:"lease_ids"`
	BatchID   string   `json:"batch_id"`
	Reason    string   `json:"reason"`
	Confirmed bool     `json:"confirmed"`
}

func (c PersonalTransferReviewChange) Valid() bool {
	if !c.Confirmed || strings.TrimSpace(c.Reason) == "" || utf8.RuneCountInString(c.Reason) > 240 || strings.ContainsRune(c.Reason, 0) {
		return false
	}
	switch c.Action {
	case "revoke":
		id, err := uuid.Parse(c.BatchID)
		return err == nil && id != uuid.Nil && id.String() == c.BatchID && len(c.IDs) == 0 && c.Snapshot == ""
	case "approve":
		if c.BatchID != "" || len(c.Snapshot) != 64 || len(c.IDs) == 0 || len(c.IDs) > PersonalTransferReviewLimit {
			return false
		}
		seen := make(map[string]bool, len(c.IDs))
		for _, id := range c.IDs {
			if id == "" || len(id) > 128 || seen[id] {
				return false
			}
			seen[id] = true
		}
		return true
	default:
		return false
	}
}

type PersonalTransferReviewer interface {
	PersonalTransferReview(ctx context.Context, actor, userID int64) (*PersonalTransferReview, error)
	ChangePersonalTransferReview(ctx context.Context, actor, userID int64, change PersonalTransferReviewChange) (*PersonalTransferDecision, error)
}

func (s *TeamService) PersonalTransferReview(ctx context.Context, actor, userID int64) (*PersonalTransferReview, error) {
	repo, ok := s.teamRepo.(PersonalTransferReviewer)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	if actor <= 0 || userID <= 0 {
		return nil, ErrTeamForbidden
	}
	return repo.PersonalTransferReview(ctx, actor, userID)
}

func (s *TeamService) ChangePersonalTransferReview(ctx context.Context, actor, userID int64, change PersonalTransferReviewChange) (*PersonalTransferDecision, error) {
	repo, ok := s.teamRepo.(PersonalTransferReviewer)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	if actor <= 0 || userID <= 0 {
		return nil, ErrTeamForbidden
	}
	if !change.Valid() {
		return nil, ErrTeamInvalidInput
	}
	change.Reason = strings.TrimSpace(change.Reason)
	return repo.ChangePersonalTransferReview(ctx, actor, userID, change)
}
