package service

import (
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// relayAccountUnusableCooldown pauses a pool-mode account whose key or balance
// at the relay is used up. It is short because a relay may also pass on the same
// answer from one of its own accounts, and because topping up fixes it.
const relayAccountUnusableCooldown = 2 * time.Minute

const relayAccountUnusableReason = "relay_account_unusable"

// RelayAccountUnusable reports whether the relay itself rejected this key.
// Another attempt with the same key cannot succeed.
func (e *UpstreamFailoverError) RelayAccountUnusable() bool {
	return e != nil && isRelayAccountUnusable(e.StatusCode, e.ResponseBody)
}

// isRelayAccountUnusable recognizes the "invalid key" and "no balance" answers
// of Sub2API and New API. A bare 401 or 403 is not enough: a relay also returns
// those when one of its own accounts fails.
func isRelayAccountUnusable(status int, body []byte) bool {
	switch status {
	case http.StatusPaymentRequired:
		return true
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
	default:
		return false
	}
	if len(body) > 32*1024 || !gjson.ValidBytes(body) {
		return false
	}
	answer := gjson.ParseBytes(body)
	for _, path := range []string{"code", "error.code", "error.type"} {
		switch strings.ToUpper(answer.Get(path).String()) {
		case "INVALID_API_KEY":
			// Lower case is OpenAI's own code, passed on from the relay's account.
			if answer.Get(path).String() == "INVALID_API_KEY" {
				return true
			}
		case "API_KEY_DISABLED", "API_KEY_EXPIRED", "API_KEY_QUOTA_EXHAUSTED", "USER_INACTIVE",
			"INSUFFICIENT_BALANCE", "INSUFFICIENT_USER_QUOTA":
			return true
		}
	}
	message := answer.Get("error.message").String() + answer.Get("message").String()
	for _, phrase := range []string{"无效的令牌", "令牌已过期", "该令牌状态不可用", "令牌额度已用尽", "额度不足", "余额不足"} {
		if strings.Contains(message, phrase) {
			return true
		}
	}
	return false
}
