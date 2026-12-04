package service

import (
	"context"
	"fmt"
	"time"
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
	Details     []OpsErrorInsightDetail `json:"details"`
	Tails       []OpsErrorInsightBucket `json:"tails"`
	StartTime   *time.Time              `json:"start_time,omitempty"`
	EndTime     *time.Time              `json:"end_time,omitempty"`
	SiteName    string                  `json:"site_name"`
	ReportURL   string                  `json:"report_url"`
	DetailsHTML string                  `json:"details_html"`
}

// One group of recorded errors, not a count of independent requests/attempts.
// Names are current metadata joined on recorded IDs. No supplier binding is
// retroactively attributed; historical supplier identity is not recorded.
type OpsErrorInsightDetail struct {
	Key            string    `json:"key"`
	ReasonKey      string    `json:"reason_key"`
	Platform       string    `json:"platform"`
	AccountID      *int64    `json:"account_id"`
	AccountName    string    `json:"account_name"`
	GroupID        *int64    `json:"group_id"`
	GroupName      string    `json:"group_name"`
	Model          string    `json:"model"`
	ClientStatus   *int      `json:"client_status"`
	UpstreamStatus *int      `json:"upstream_status"`
	Code           string    `json:"code"`
	CodeSource     string    `json:"code_source"`
	Reason         string    `json:"reason"`
	Class          string    `json:"class"`
	Count          int64     `json:"count"`
	FirstSeen      time.Time `json:"first_seen"`
	LastSeen       time.Time `json:"last_seen"`
	URL            string    `json:"url"`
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
	filter.ReportSiteName = defaultSiteName
	if s.settingRepo != nil {
		values, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyErrorRequestsBalanceMode, SettingKeySiteName, SettingKeyFrontendURL, SettingKeyAPIBaseURL})
		if err != nil {
			return err
		}
		filter.BalanceMode = NormalizeErrorRequestsBalanceMode(values[SettingKeyErrorRequestsBalanceMode])
		if values[SettingKeySiteName] != "" {
			filter.ReportSiteName = values[SettingKeySiteName]
		}
		filter.ReportBaseURL = values[SettingKeyFrontendURL]
		if filter.ReportBaseURL == "" {
			filter.ReportBaseURL = values[SettingKeyAPIBaseURL]
		}
	}
	// An explicit HTTP status selection restores individual matching records.
	if len(filter.StatusCodes) > 0 || filter.StatusCodesOther {
		filter.BalanceMode = ""
	}
	// Preserve the original report's balance scope when opening an emailed
	// fixed-window link, even after an administrator changes the default.
	switch filter.ReportBalanceMode {
	case "hide", "collapse":
		filter.BalanceMode = filter.ReportBalanceMode
	case "all":
		filter.BalanceMode = ""
	}
	return nil
}
