package service

import "context"

// TeamWalletPreview reports the result of the current financial checks only.
// Every mutation repeats them under lock, including membership checks.
type TeamWalletPreview struct {
	Balance      float64 `json:"balance"`
	Frozen       float64 `json:"frozen_balance"`
	OwnerCap     float64 `json:"owner_cap"`
	Withdrawable float64 `json:"withdrawable"`
	Pending      bool    `json:"pending"`
	Active       bool    `json:"active"`
	CanDissolve  bool    `json:"can_dissolve"`
	CanTransfer  bool    `json:"can_transfer"`
	KeyCount     int64   `json:"key_count"`
}

type TeamWalletPreviewReader interface {
	PreviewTeamWallet(context.Context, int64, int64) (*TeamWalletPreview, error)
}

func (s *TeamService) WalletPreview(ctx context.Context, teamID, actor int64) (*TeamWalletPreview, error) {
	if err := s.ensureEnabled(ctx); err != nil {
		return nil, err
	}
	repo, ok := s.teamRepo.(TeamWalletPreviewReader)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	return repo.PreviewTeamWallet(ctx, teamID, actor)
}
