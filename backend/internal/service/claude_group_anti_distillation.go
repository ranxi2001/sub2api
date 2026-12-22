package service

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

// Keep raw protection evidence separate from normalized/forced billing usage.
// Missing, null, fractional, negative or conflicting aliases never mean zero.
func (u *ClaudeUsage) observeAntiDistillationUsage(node gjson.Result) {
	var seen bool
	var tokens int64
	for _, path := range []string{"cache_read_input_tokens", "cached_tokens", "prompt_tokens_details.cached_tokens", "prompt_cache_hit_tokens"} {
		value := node.Get(path)
		if !value.Exists() {
			continue
		}
		if value.Type != gjson.Number || value.Float() < 0 || value.Float() >= float64(math.MaxInt64) || math.Trunc(value.Float()) != value.Float() {
			u.antiDistillationInvalid = true
			continue
		}
		if seen && tokens != value.Int() {
			u.antiDistillationInvalid = true
		}
		tokens, seen = value.Int(), true
	}
	if seen {
		u.antiDistillationCacheKnown = true
		// Cache counters can arrive at message_start and message_delta. A later zero
		// must not erase an earlier positive read.
		u.antiDistillationCacheRead = max(u.antiDistillationCacheRead, int(tokens))
	}
}

func (u *ClaudeUsage) observeAntiDistillationEvent(payload []byte) {
	switch gjson.GetBytes(payload, "type").String() {
	case "message_start":
		u.observeAntiDistillationUsage(gjson.GetBytes(payload, "message.usage"))
	case "message_delta":
		u.observeAntiDistillationUsage(gjson.GetBytes(payload, "usage"))
	case "content_block_start":
		if groupProtectionContentHasMedia(gjson.GetBytes(payload, "content_block")) {
			u.antiDistillationInvalid = true
		}
	}
}

// ObserveClaudeGroupAntiDistillationUsage is called before the lossy billing
// queue, only after a successful forward. Partial/error results cannot sample.
func (s *APIKeyService) ObserveClaudeGroupAntiDistillationUsage(ctx context.Context, key *APIKey, account *Account, result *ForwardResult, forwardErr error, body []byte) {
	if s == nil || (s.groupAntiDistillation == nil && s.accountAntiDistillation == nil) || key == nil || key.Group == nil || key.Group.Platform != PlatformAnthropic ||
		account == nil || account.Platform != PlatformAnthropic || result == nil || forwardErr != nil || result.Stream || result.ClientDisconnect ||
		!result.Usage.antiDistillationCompleted || !result.Usage.antiDistillationCacheKnown || result.Usage.antiDistillationInvalid ||
		result.Usage.InputTokens+result.Usage.CacheReadInputTokens+result.Usage.CacheCreationInputTokens <= 0 ||
		result.ImageEndpoint || result.ImageCount > 0 || result.AudioUsage != nil || result.Usage.ImageOutputTokens > 0 ||
		!gjson.ValidBytes(body) || gjson.GetBytes(body, "stream").Bool() ||
		openAIGroupAntiDistillationRequestHasOpaqueHistory(body) || openAIGroupAntiDistillationRequestHasMedia(body) ||
		groupProtectionContentHasMedia(gjson.GetBytes(body, "system")) || groupProtectionContentHasMedia(gjson.GetBytes(body, "messages")) {
		return
	}
	model := groupAntiDistillationModel(ctx)
	if model == "" {
		model = strings.TrimSpace(result.Model)
	}
	startedAt, _ := ctx.Value(groupAntiDistillationRequestStartKey{}).(time.Time)
	if startedAt.IsZero() {
		startedAt, _ = ctx.Value(ctxkey.RequestStartTime).(time.Time)
	}
	if startedAt.IsZero() {
		startedAt = time.Now().Add(-result.Duration)
	}
	sampleCtx := WithGroupAntiDistillationRequestStart(context.WithoutCancel(ctx), startedAt)
	if result.antiDistillationRequestID == "" {
		result.antiDistillationRequestID = uuid.NewString()
	}
	if s.groupAntiDistillation != nil {
		s.groupAntiDistillation.Observe(sampleCtx, key, model, result.antiDistillationRequestID, result.Usage.antiDistillationCacheRead)
	}
	if s.accountAntiDistillation != nil {
		s.accountAntiDistillation.Observe(sampleCtx, key.UserID, account.ID, model, result.antiDistillationRequestID, int64(result.Usage.antiDistillationCacheRead), startedAt)
	}
}

// Documents can hide images, even when no image-token breakdown is returned.
func groupProtectionContentHasMedia(value gjson.Result) bool {
	if openAIGroupAntiDistillationContentHasMedia(value) {
		return true
	}
	if value.IsArray() {
		for _, part := range value.Array() {
			if groupProtectionContentHasMedia(part) {
				return true
			}
		}
	} else if value.IsObject() {
		switch value.Get("type").String() {
		case "document", "file", "input_file":
			return true
		}
		for _, field := range []string{"content", "output"} {
			if groupProtectionContentHasMedia(value.Get(field)) {
				return true
			}
		}
	}
	return false
}
