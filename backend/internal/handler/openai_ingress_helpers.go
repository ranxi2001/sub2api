package handler

import (
	"context"
	"errors"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/tidwall/gjson"
	"strings"
	"time"
	"unsafe"
)

type openAIResponsesIngressFields struct {
	Model                     string
	ModelValid                bool
	Stream                    bool
	StreamValid               bool
	ServiceTier               gjson.Result
	PreviousResponseID        string
	ReasoningEffort           string
	ReasoningEffortTop        string
	OutputConfigEffort        string
	HasExperimentalPersistent bool
}

// parseOpenAIResponsesIngressFields 单次只读扫描 /v1/responses 顶层入口字段，
// 提取出的字符串全部 clone 断开对原始请求体的引用；ServiceTier 仅在本次同步校验期间使用。
func parseOpenAIResponsesIngressFields(body []byte) openAIResponsesIngressFields {
	fields := openAIResponsesIngressFields{StreamValid: true}
	if len(body) == 0 {
		return fields
	}
	root := gjson.Parse(unsafe.String(unsafe.SliceData(body), len(body)))
	if !root.IsObject() {
		return fields
	}
	const (
		seenModel uint8 = 1 << iota
		seenStream
		seenServiceTier
		seenPrevRespID
		seenReasoning
		seenReasoningTop
		seenOutputConfig
		seenAll = seenModel | seenStream | seenServiceTier | seenPrevRespID |
			seenReasoning | seenReasoningTop | seenOutputConfig
	)
	var seen uint8
	root.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "model":
			if seen&seenModel == 0 {
				seen |= seenModel
				if value.Type == gjson.String && value.String() != "" {
					fields.ModelValid = true
					fields.Model = strings.Clone(value.String())
				}
			}
		case "stream":
			if seen&seenStream == 0 {
				seen |= seenStream
				if value.Type != gjson.True && value.Type != gjson.False {
					fields.StreamValid = false
				} else {
					fields.Stream = value.Bool()
				}
			}
		case "service_tier":
			if seen&seenServiceTier == 0 {
				seen |= seenServiceTier
				fields.ServiceTier = value
			}
		case "previous_response_id":
			if seen&seenPrevRespID == 0 {
				seen |= seenPrevRespID
				fields.PreviousResponseID = strings.Clone(strings.TrimSpace(value.String()))
			}
		case "reasoning":
			if !fields.HasExperimentalPersistent && value.Get("experimental.persistent").IsObject() {
				fields.HasExperimentalPersistent = true
			}
			if seen&seenReasoning == 0 {
				if effort := value.Get("effort"); effort.Exists() {
					seen |= seenReasoning
					fields.ReasoningEffort = strings.Clone(strings.TrimSpace(effort.String()))
				}
			}
		case "reasoning_effort":
			if seen&seenReasoningTop == 0 {
				seen |= seenReasoningTop
				fields.ReasoningEffortTop = strings.Clone(strings.TrimSpace(value.String()))
			}
		case "output_config":
			if seen&seenOutputConfig == 0 {
				if effort := value.Get("effort"); effort.Exists() {
					seen |= seenOutputConfig
					fields.OutputConfigEffort = strings.Clone(strings.TrimSpace(effort.String()))
				}
			}
		}
		return seen != seenAll
	})
	return fields
}

var openAIWSUserSlotWait = 60 * time.Second

//nolint:unused // Retained for build-tagged regression and historical source compatibility.
func (h *OpenAIGatewayHandler) acquireOpenAIWSUserSlot(ctx context.Context, subject middleware2.AuthSubject, apiKeyID int64) (func(), bool, error) {
	releaseFunc, err := h.concurrencyHelper.AcquireUserSlotForAPIKeyWithWait(ctx, subject.UserID, subject.Concurrency, apiKeyID, openAIWSUserSlotWait)
	if err == nil {
		return releaseFunc, true, nil
	}
	var concurrencyErr *ConcurrencyError
	var queueFullErr *WaitQueueFullError
	if errors.As(err, &concurrencyErr) || errors.As(err, &queueFullErr) || ctx.Err() != nil {
		return nil, false, nil
	}
	return nil, false, err
}
