package service

import "context"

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
