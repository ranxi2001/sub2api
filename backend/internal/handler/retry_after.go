package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// applyRateLimitRetryAfter forwards an upstream rate-limit cooldown hint to the
// downstream error response. Only explicit upstream 429s qualify: capacity-shed
// and generic 5xx responses advertise long windows that clients would honor by
// sleeping through a transient blip (#8560, #8938).
func applyRateLimitRetryAfter(c *gin.Context, failoverErr *service.UpstreamFailoverError, cfg *config.Config) {
	if c == nil || failoverErr == nil || failoverErr.IsOpenAICapacityShed() {
		return
	}
	service.SetUpstreamRateLimitRetryAfter(c, failoverErr.StatusCode, failoverErr.ResponseHeaders, failoverErr.ResponseBody, cfg)
}

// handleFailoverExhaustedSimple 简化版本，用于没有响应体的情况

func copyForkRetryAfter(c *gin.Context, headers http.Header) {
	if c == nil || headers == nil {
		return
	}
	retryAfter := strings.TrimSpace(headers.Get("Retry-After"))
	if retryAfter == "" || len(retryAfter) > 128 || strings.ContainsAny(retryAfter, "\r\n") || !isSafeForkRetryAfter(retryAfter) {
		return
	}
	c.Header("Retry-After", retryAfter)
}

// Capacity hints above the downstream limit are omitted, not capped: a long
// overload window must not make clients sleep through a transient failure.
// Local admission and non-capacity request-scoped failures retain their own
// contracts through copyForkRetryAfter.
func copyForkCapacityRetryAfter(c *gin.Context, headers http.Header, maxSeconds int) {
	retryAfter := strings.TrimSpace(headers.Get("Retry-After"))
	if seconds, err := strconv.ParseUint(retryAfter, 10, 32); err == nil {
		if seconds > uint64(maxSeconds) {
			return
		}
	} else {
		retryAt, err := http.ParseTime(retryAfter)
		if err != nil || time.Until(retryAt).Seconds() > float64(maxSeconds) {
			return
		}
	}
	copyForkRetryAfter(c, headers)
}

func isSafeForkRetryAfter(value string) bool {
	digitsOnly := true
	for _, char := range value {
		if char < '0' || char > '9' {
			digitsOnly = false
			break
		}
	}
	if digitsOnly {
		seconds, err := strconv.ParseUint(value, 10, 32)
		return err == nil && seconds <= uint64((7*24*time.Hour)/time.Second)
	}
	retryAt, err := http.ParseTime(value)
	if err != nil {
		return false
	}
	return !retryAt.After(time.Now().Add(7 * 24 * time.Hour))
}

// handleFailoverExhaustedSimple 简化版本，用于没有响应体的情况
