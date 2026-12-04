package admin

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

var opsReportKeyPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

func applyOpsErrorReportFilters(c *gin.Context, f *service.OpsErrorLogFilter) error {
	for _, field := range []struct {
		name string
		dest *string
	}{{"report_key", &f.ReportKey}, {"reason_key", &f.ReasonKey}} {
		if value := c.Query(field.name); value != "" {
			if !opsReportKeyPattern.MatchString(value) {
				return fmt.Errorf("invalid %s", field.name)
			}
			*field.dest = value
		}
	}
	if code := c.Query("error_code"); code != "" {
		if service.OpsReportMachineCode(code) != code {
			return fmt.Errorf("invalid error_code")
		}
		f.ErrorCode = code
	}
	for _, field := range []struct {
		name string
		dest **int
	}{{"client_status", &f.ClientStatus}, {"upstream_status", &f.UpstreamStatus}} {
		if value, ok := c.GetQuery(field.name); ok {
			status, err := strconv.Atoi(value)
			if err != nil || (status != 0 && (status < 100 || status > 599)) {
				return fmt.Errorf("invalid %s", field.name)
			}
			*field.dest = &status
		}
	}
	if mode := c.Query("report_balance_mode"); mode != "" {
		if !f.UsageInsights || (mode != "hide" && mode != "collapse" && mode != "all") || strings.TrimSpace(c.Query("start_time")) == "" || strings.TrimSpace(c.Query("end_time")) == "" {
			return fmt.Errorf("report balance mode requires a fixed admin report window")
		}
		f.ReportBalanceMode = mode
	}
	return nil
}
