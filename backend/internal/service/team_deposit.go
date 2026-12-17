package service

import (
	"context"
	"errors"
	"time"
)

// TeamDepositPreview describes the authenticated contributor's own wallet.
// It deliberately excludes the owner's private withdrawal/ownership data.
type TeamDepositPreview struct {
	Balance   float64 `json:"balance"`
	Frozen    float64 `json:"frozen_balance"`
	Pending   float64 `json:"pending_debits"`
	Reserved  float64 `json:"reserved_amount"`
	Available float64 `json:"available"`
	// Only an input limit when waiting. New charges can reduce it at commit.
	WaitingLimit   float64 `json:"waiting_limit,omitempty"`
	Active         int64   `json:"active_requests"`
	Waiting        int64   `json:"waiting_requests"`
	Review         int64   `json:"review_requests"`
	LegacyReview   int64   `json:"legacy_review_requests,omitempty"`
	FrozenMismatch bool    `json:"frozen_mismatch"`
}

type TeamDepositPreviewReader interface {
	PreviewTeamDeposit(context.Context, int64, int64) (*TeamDepositPreview, error)
}

func (s *TeamService) DepositPreview(ctx context.Context, teamID, actor int64) (*TeamDepositPreview, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	repo, ok := s.teamRepo.(TeamDepositPreviewReader)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	return repo.PreviewTeamDeposit(ctx, teamID, actor)
}

// Only the verified, opt-in POST can briefly queue new personal requests.
// The window contains no payment instructions; cancellation ends this attempt.
const TeamDepositWindow = 5 * time.Second

type teamDepositWaiter interface {
	WaitForPersonalCharges(ctx context.Context, userID int64) (release func(), err error)
}

func (s *TeamService) DepositAfterSettlement(ctx context.Context, teamID, actor int64, amount float64, refID, note string) (*TeamWalletTransferResult, error) {
	// Always preserve committed replays, even if another request has started.
	result, err := s.DepositToTeam(ctx, teamID, actor, amount, refID, note)
	if !errors.Is(err, ErrTeamUnsettledPersonalBilling) {
		return result, err
	}
	waiter, ok := s.teamRepo.(teamDepositWaiter)
	if !ok {
		return nil, err
	}
	preview, err := s.DepositPreview(ctx, teamID, actor)
	if err != nil {
		return nil, err
	}
	if preview.FrozenMismatch || preview.Review > 0 {
		return nil, ErrTeamUnsettledPersonalBilling
	}
	if preview.Waiting > 0 {
		if amount > preview.WaitingLimit {
			return nil, ErrTeamUserInsufficientFunds
		}
		release, err := waiter.WaitForPersonalCharges(ctx, actor)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	// Start a fresh transaction with the original amount and reference. Roles,
	// available funds and the team state may all have changed while waiting.
	return s.DepositToTeam(ctx, teamID, actor, amount, refID, note)
}
