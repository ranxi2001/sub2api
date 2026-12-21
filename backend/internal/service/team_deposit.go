package service

import "context"

// TeamDepositPreview describes the authenticated contributor's own wallet.
// It deliberately excludes the owner's private withdrawal/ownership data.
type TeamDepositPreview struct {
	Balance         float64 `json:"balance"`
	Frozen          float64 `json:"frozen_balance"`
	Pending         float64 `json:"pending_debits"`
	Reserved        float64 `json:"reserved_amount"`
	Available       float64 `json:"available"`
	Estimated       float64 `json:"estimated_amount,omitempty"`
	BillingMismatch bool    `json:"billing_mismatch,omitempty"`
	Active          int64   `json:"active_requests"`
	Waiting         int64   `json:"waiting_requests"`
	Review          int64   `json:"review_requests"`
	LegacyReview    int64   `json:"legacy_review_requests,omitempty"`
	FrozenMismatch  bool    `json:"frozen_mismatch"`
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
