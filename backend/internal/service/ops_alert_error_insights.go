package service

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
)

// A single report snapshot is shared across recipients/locales. Errors never
// suppress the original platform alert, and no raw error records are fetched.
func newOpsAlertErrorInsightsLoader(ctx context.Context, svc *OpsService, window OpsDashboardFilter) func() *OpsErrorInsights {
	return sync.OnceValue(func() *OpsErrorInsights {
		// The Errors-tab reader cannot express this internal dashboard scope.
		// Do not silently broaden it to all accounts.
		if svc == nil || window.OpenAIOAuthOnly {
			return nil
		}
		queryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		start, end := window.StartTime.UTC(), window.EndTime.UTC()
		insights, err := svc.GetErrorInsights(queryCtx, OpsErrorLogFilter{
			StartTime: &start, EndTime: &end, Platform: window.Platform, GroupID: window.GroupID, View: "all",
		})
		if err != nil {
			return nil
		}
		return insights
	})
}

var opsAlertMetadataPrivatePatterns = []*regexp.Regexp{
	regexp.MustCompile(`[^\s<>]*@[^\s<>]+`),
	regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`),
	regexp.MustCompile(`(?i)(?:[0-9a-f]{0,4}:){2,}[0-9a-f:.]*(?:%[a-z0-9_-]+)?`),
}

var opsReportAuthValue = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[^\s,;]+`)
var opsReportAuthHeader = regexp.MustCompile(`(?i)\b(?:authorization|cookie|set-cookie)\s*[:=].*`)

// For display metadata only, never error bodies, prompts or request payloads.
func opsAlertMetadataLabel(value string) string {
	return opsReportSafeText(value, 80)
}

func opsReportSafeText(value string, limit int) string {
	value = opsReportAuthValue.ReplaceAllString(value, "[redacted]")
	value = opsReportAuthHeader.ReplaceAllString(value, "[redacted]")
	value = logredact.RedactText(value, "api_key", "authorization", "cookie", "secret", "token")
	value = strings.ReplaceAll(redactContentModerationSecrets(value), "[已脱敏]", "[redacted]")
	for _, pattern := range opsAlertMetadataPrivatePatterns {
		value = pattern.ReplaceAllString(value, "[redacted]")
	}
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) > limit {
		value = string(runes[:limit]) + "…"
	}
	return value
}
