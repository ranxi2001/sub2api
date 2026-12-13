package service

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

var discountThreshold = regexp.MustCompile(`^(0|[1-9][0-9]{0,9})(\.[0-9]{1,8})?$`)

type UsageDiscountPreviewInput struct {
	GroupID      int64
	MinSpend     string
	TopN, MaxBPS int
}

func (in UsageDiscountPreviewInput) Valid() bool {
	return in.GroupID > 0 && in.TopN >= 1 && in.TopN <= 100 && in.MaxBPS >= 1 && in.MaxBPS <= 1000 && discountThreshold.MatchString(in.MinSpend)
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
	now := time.Now().In(time.FixedZone("Asia/Shanghai", 8*60*60))
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return repo.ReadDiscountPreview(ctx, end.AddDate(0, 0, -1), end, in)
}
