package middleware

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type groupAntiDistillationChecker func(context.Context, *service.APIKey) (time.Duration, error)
type accountAntiDistillationChecker func(context.Context, *service.APIKey, int64, string) (time.Duration, error)

func GroupAntiDistillation(check groupAntiDistillationChecker, accountChecks ...accountAntiDistillationChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		key, ok := GetAPIKeyFromContext(c)
		if !ok || key == nil || key.Group == nil || !service.SupportsGroupAntiDistillation(key.Group.Platform) || check == nil || !isAntiDistillationGeneration(c) {
			c.Next()
			return
		}
		body, ok := readAdmissionRequestBody(c)
		if !ok {
			return
		}
		// Invalid requests retain the normal handler error. Streams (including WS)
		// never install a pause revalidator, so queued streaming clients stay usable.
		if !gjson.ValidBytes(body) {
			ctx := service.WithRequestStreamMode(c.Request.Context(), service.RequestStreamModeUnknown)
			c.Request = c.Request.WithContext(ctx)
			c.Next()
			return
		}
		if jsonBodyRequestsStreamValidated(body) {
			ctx := service.WithRequestStreamMode(c.Request.Context(), service.RequestStreamModeStream)
			c.Request = c.Request.WithContext(ctx)
			c.Next()
			return
		}
		ctx := service.WithRequestStreamMode(c.Request.Context(), service.RequestStreamModeNonStream)
		c.Request = c.Request.WithContext(ctx)
		model := gjson.GetBytes(body, "model")
		if model.Type != gjson.String || strings.TrimSpace(model.String()) == "" {
			c.Next()
			return
		}
		ctx = service.WithGroupAntiDistillationRequestStart(ctx, time.Now())
		ctx = service.WithGroupAntiDistillationModel(ctx, model.String())
		if len(accountChecks) > 0 && accountChecks[0] != nil {
			accountCheck := accountChecks[0]
			ctx = service.WithAccountAntiDistillationPauseCheck(ctx, func(ctx context.Context, accountID int64, model string) (time.Duration, error) {
				bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				return accountCheck(bounded, key, accountID, model)
			})
		}
		boundedCheck := func(ctx context.Context) (time.Duration, error) {
			bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			return check(bounded, key)
		}
		remaining, err := boundedCheck(ctx)
		if err != nil {
			slog.Warn("group anti-distillation admission unavailable", "group_id", key.Group.ID)
		}
		if err == nil && remaining > 0 {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalPolicyDenied)
			c.Header("Retry-After", strconv.Itoa(int(math.Ceil(remaining.Seconds()))))
			payload := gin.H{"error": gin.H{
				"type": "rate_limit_error", "code": "group_anti_distillation_paused",
				"message": "此分组和模型的零缓存保护已暂停非流式新请求，流式请求仍可使用；请按 Retry-After 等待恢复，此信号不代表已认定蒸馏。",
			}}
			if strings.HasSuffix(strings.TrimSuffix(c.Request.URL.Path, "/"), "/messages") {
				payload["type"] = "error"
			}
			c.AbortWithStatusJSON(http.StatusTooManyRequests, payload)
			return
		}
		ctx = service.WithGroupAntiDistillationAdmission(ctx, boundedCheck)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func isAntiDistillationGeneration(c *gin.Context) bool {
	if c.Request == nil {
		return false
	}
	return c.Request.Method == http.MethodPost && streamOnlyJSONRoutes[c.FullPath()]
}
