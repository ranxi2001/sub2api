package service

import (
	"context"
	"fmt"
)

type OpsErrorInsightBucket struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int64  `json:"count"`
}
type OpsErrorInsights struct {
	Total       int64                   `json:"total"`
	BalanceMode string                  `json:"balance_mode"`
	Types       []OpsErrorInsightBucket `json:"types"`
	Accounts    []OpsErrorInsightBucket `json:"accounts"`
	Groups      []OpsErrorInsightBucket `json:"groups"`
	Models      []OpsErrorInsightBucket `json:"models"`
}

// GetErrorInsights reads the same full-window aggregation used by the admin
// Errors tab. Pagination and raw records are deliberately omitted; Total is the
// pre-collapse error-sample count, never a total-request denominator.
func (s *OpsService) GetErrorInsights(ctx context.Context, filter OpsErrorLogFilter) (*OpsErrorInsights, error) {
	if filter.StartTime == nil || filter.EndTime == nil || filter.StartTime.IsZero() || filter.EndTime.IsZero() || !filter.StartTime.Before(*filter.EndTime) {
		return nil, fmt.Errorf("error insights require a non-empty fixed time window")
	}
	filter.UsageInsights = true
	filter.InsightsOnly = true
	result, err := s.GetErrorLogs(ctx, &filter)
	if err != nil {
		return nil, err
	}
	if result == nil || result.Insights == nil {
		return nil, fmt.Errorf("error insights unavailable")
	}
	return result.Insights, nil
}

func NormalizeErrorRequestsBalanceMode(mode string) string {
	if mode == "collapse" {
		return mode
	}
	return "hide"
}
func (s *OpsService) applyErrorInsightsSettings(ctx context.Context, filter *OpsErrorLogFilter) error {
	if filter == nil || !filter.UsageInsights {
		return nil
	}
	filter.BalanceMode = "hide"
	if s.settingRepo != nil {
		values, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyErrorRequestsBalanceMode})
		if err != nil {
			return err
		}
		filter.BalanceMode = NormalizeErrorRequestsBalanceMode(values[SettingKeyErrorRequestsBalanceMode])
	}
	// An explicit HTTP status selection restores individual matching records.
	if len(filter.StatusCodes) > 0 || filter.StatusCodesOther {
		filter.BalanceMode = ""
	}
	return nil
}
