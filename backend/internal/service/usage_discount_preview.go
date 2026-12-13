package service

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

var discountThreshold = regexp.MustCompile(`^(0|[1-9][0-9]{0,9})(\.[0-9]{1,8})?$`)

const DiscountCurveReciprocal = "reciprocal"
const DiscountCurveLinear = "linear"

type UsageDiscountPreviewInput struct {
	GroupID   int64  `json:"group_id"`
	MinSpend  string `json:"min_spend"`
	TopN      int    `json:"top_n"`
	MaxBPS    int    `json:"max_bps"`
	Algorithm string `json:"algorithm"`
	MarginBPS int    `json:"margin_bps"`
}

func DefaultDiscountDraft(id int64) DiscountDraft {
	return DiscountDraft{UsageDiscountPreviewInput: UsageDiscountPreviewInput{GroupID: id, TopN: 40, MaxBPS: 1000, MarginBPS: 10000, Algorithm: DiscountCurveReciprocal}}
}
func (in UsageDiscountPreviewInput) Valid() bool {
	return in.GroupID > 0 && in.TopN >= 1 && in.TopN <= 100 && in.MaxBPS >= 1 && in.MaxBPS <= 1000 && discountThreshold.MatchString(in.MinSpend) && in.MarginBPS >= 1 && in.MarginBPS <= 10000 && (in.Algorithm == DiscountCurveReciprocal || in.Algorithm == DiscountCurveLinear)
}

type DiscountDraft struct {
	UsageDiscountPreviewInput
	Revision int64 `json:"revision"`
}

var ErrDiscountRevision = errors.New("discount draft revision conflict")

type discountDraftStore interface {
	LoadDiscountDraft(context.Context, int64) (DiscountDraft, error)
	SaveDiscountDraft(context.Context, DiscountDraft) (DiscountDraft, error)
}

func (s *UsageService) DiscountDraftStore() (discountDraftStore, error) {
	repo, ok := s.usageRepo.(discountDraftStore)
	if !ok {
		return nil, errors.New("discount draft storage unavailable")
	}
	return repo, nil
}

type discountPreviewReader interface {
	ReadDiscountPreview(context.Context, time.Time, time.Time, UsageDiscountPreviewInput) (json.RawMessage, error)
}

func (s *UsageService) PreviewUsageDiscount(ctx context.Context, in UsageDiscountPreviewInput) (json.RawMessage, error) {
	if !in.Valid() {
		return nil, errors.New("invalid usage discount preview")
	}
	repo, ok := s.usageRepo.(discountPreviewReader)
	if !ok {
		return nil, errors.New("discount preview unavailable")
	}
	end := timezone.StartOfDayInUserLocation(time.Now(), "Asia/Shanghai")
	return repo.ReadDiscountPreview(ctx, end.AddDate(0, 0, -1), end, in)
}
