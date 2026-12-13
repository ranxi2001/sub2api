package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// Attempt-local diagnostics only. Never feed these counts into SearchCount,
// WebSearchCalls, a usage quote, or wallet/inflight settlement.
const maxNativeSearchKeys = 128

type nativeSearchObservation struct {
	platform                               string
	accountID                              int64
	family                                 string
	keys                                   map[[32]byte]struct{}
	capped, missingID, completed, grounded bool
	requests, intent                       int64
	hasRequests, hasIntent                 bool
}

func newNativeSearchObservation(a *Account) *nativeSearchObservation {
	if a == nil || a.gatewayProtocolSource != nil || a.IsExcelOAuth() {
		return nil
	}
	switch a.Platform {
	case PlatformOpenAI, PlatformQwen, PlatformGemini:
		return &nativeSearchObservation{platform: a.Platform, accountID: a.ID}
	}
	return nil
}

func beginNativeSearchObservation(ctx context.Context, c *gin.Context, a *Account) func() {
	o := beginUpstreamResponseModelObservation(c)
	o.search = newNativeSearchObservation(a)
	return func() { o.search.emit(ctx) }
}

func resetNativeSearchAttempt(c *gin.Context, a *Account) {
	old := upstreamResponseModelObserverFromContext(c)
	next := beginUpstreamResponseModelObservation(c)
	if old != nil && old.search != nil { // The original defer owns this attempt's storage.
		*old.search = nativeSearchObservation{platform: a.Platform, accountID: a.ID}
		next.search = old.search
	}
}

func (s *nativeSearchObservation) add(key string) {
	if key == "" {
		return
	}
	h := sha256.Sum256([]byte(key))
	if _, ok := s.keys[h]; ok {
		return
	}
	if len(s.keys) >= maxNativeSearchKeys {
		s.capped = true
		return
	}
	if s.keys == nil {
		s.keys = make(map[[32]byte]struct{})
	}
	s.keys[h] = struct{}{}
}

func (s *nativeSearchObservation) item(item gjson.Result) {
	if item.Get("type").Str != "web_search_call" || item.Get("status").Str != "completed" {
		return
	}
	id := item.Get("id")
	if id.Type != gjson.String || strings.TrimSpace(id.Str) == "" {
		s.missingID = true
		return
	}
	s.add(id.Str)
}

func (s *nativeSearchObservation) observeOpenAI(data []byte, event string) {
	if s == nil {
		return
	}
	if s.platform == PlatformQwen {
		switch event {
		case "", "response.completed", "response.done":
			s.observeQwen(data)
		}
		return
	}
	if s.platform != PlatformOpenAI {
		return
	}
	switch event {
	case "response.web_search_call.completed":
		id := gjson.GetBytes(data, "item_id")
		if id.Type == gjson.String && strings.TrimSpace(id.Str) != "" {
			s.add(id.Str)
		} else {
			s.missingID = true
		}
	case "response.output_item.done":
		if bytes.Contains(data, []byte(`"web_search_call"`)) {
			s.item(gjson.GetBytes(data, "item"))
		}
	case "response.completed", "response.done", "":
		if len(s.keys) == 0 && !s.missingID && !bytes.Contains(data, []byte(`"web_search_call"`)) {
			return
		}
		r := gjson.ParseBytes(data)
		if event != "" {
			r = r.Get("response")
		}
		if r.Get("status").Str == "completed" {
			s.completed = true
		}
		r.Get("output").ForEach(func(_, item gjson.Result) bool { s.item(item); return true })
	}
}

// These are cumulative provider observations, not additive SSE deltas. A
// positive legacy count can survive an upstream rate limit without a search.
func (s *nativeSearchObservation) observeQwen(data []byte) {
	if s == nil || s.platform != PlatformQwen {
		return
	}
	if !bytes.Contains(data, []byte(`"web_search"`)) && !bytes.Contains(data, []byte(`"web_search_requests"`)) && !bytes.Contains(data, []byte(`"search"`)) {
		return
	}
	root := gjson.ParseBytes(data)
	for _, r := range []gjson.Result{root, root.Get("response"), root.Get("message")} {
		if !r.IsObject() {
			continue
		}
		s.readCounter(r.Get("tool_usage.web_search.num_requests"), true)
		s.readCounter(r.Get("usage.server_tool_use.web_search_requests"), true)
		for _, p := range []string{"usage.x_tools.web_search.count", "usage.x_tools.search.count", "usage.plugins.search.count"} {
			s.readCounter(r.Get(p), false)
		}
	}
}

func (s *nativeSearchObservation) readCounter(v gjson.Result, request bool) {
	if v.Type != gjson.Number {
		return
	}
	n, err := strconv.ParseInt(v.Raw, 10, 64)
	if err != nil || n < 0 {
		return
	}
	if request {
		if n > s.requests {
			s.requests = n
		}
		s.hasRequests = true
	} else {
		if n > s.intent {
			s.intent = n
		}
		s.hasIntent = true
	}
}

func geminiSearchFamily(model string) string {
	model = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "models/")
	if model == "gemini-2.5" || strings.HasPrefix(model, "gemini-2.5-") {
		return "2.5"
	}
	major, _, _ := strings.Cut(strings.TrimPrefix(model, "gemini-"), "-")
	major, _, _ = strings.Cut(major, ".")
	if strings.HasPrefix(model, "gemini-") {
		if n, err := strconv.Atoi(major); err == nil && n >= 3 {
			return "3+"
		}
	}
	return "unknown"
}

func setNativeGeminiSearchModel(c *gin.Context, model string) {
	if o := upstreamResponseModelObserverFromContext(c); o != nil && o.search != nil {
		o.search.family = geminiSearchFamily(model)
	}
}

func observeNativeGeminiSearch(c *gin.Context, data []byte) {
	if o := upstreamResponseModelObserverFromContext(c); o != nil {
		o.search.observeGemini(data)
	}
}

func (s *nativeSearchObservation) observeGemini(data []byte) {
	if s == nil || s.platform != PlatformGemini || !bytes.Contains(data, []byte(`"groundingMetadata"`)) {
		return
	}
	r := gjson.ParseBytes(data)
	for i := 0; i < 2 && !r.Get("candidates").IsArray() && r.Get("response").IsObject(); i++ {
		r = r.Get("response")
	}
	if version := r.Get("modelVersion").Str; version != "" {
		s.family = geminiSearchFamily(version)
	}
	r.Get("candidates").ForEach(func(_, candidate gjson.Result) bool {
		gm := candidate.Get("groundingMetadata")
		if !gm.IsObject() {
			return true
		}
		gm.Get("webSearchQueries").ForEach(func(_, q gjson.Result) bool {
			if q.Type == gjson.String {
				if query := strings.TrimSpace(q.Str); query != "" {
					s.grounded = true
					s.add(query)
				}
			}
			return true
		})
		if !s.grounded {
			gm.Get("groundingChunks").ForEach(func(_, v gjson.Result) bool {
				if v.Get("web.uri").Str != "" {
					s.grounded = true
					return false
				}
				return true
			})
		}
		return true
	})
}

type nativeSearchMeasure struct {
	unit, evidence string
	quantity       int64
}

func (s *nativeSearchObservation) measures() []nativeSearchMeasure {
	if s == nil {
		return nil
	}
	switch s.platform {
	case PlatformOpenAI:
		if len(s.keys) > 0 || s.missingID {
			e := "completed_call_ids"
			if s.capped || s.missingID || !s.completed {
				e = "lower_bound"
			}
			return []nativeSearchMeasure{{"call", e, int64(len(s.keys))}}
		}
	case PlatformQwen:
		var m []nativeSearchMeasure
		if s.hasRequests {
			m = append(m, nativeSearchMeasure{"request", "request_count_only", s.requests})
		}
		if s.hasIntent {
			m = append(m, nativeSearchMeasure{"intent", "intent_only", s.intent})
		}
		return m
	case PlatformGemini:
		if s.grounded {
			switch s.family {
			case "2.5":
				return []nativeSearchMeasure{{"grounded_prompt", "observed", 1}}
			case "3+":
				return []nativeSearchMeasure{{"unique_query", "lower_bound", int64(len(s.keys))}}
			default:
				return []nativeSearchMeasure{{"grounding_signal", "unknown_model_family", 1}}
			}
		}
	}
	return nil
}

func (s *nativeSearchObservation) emit(ctx context.Context) {
	for _, m := range s.measures() {
		logger.FromContext(ctx).Info("native search observation", zap.String("component", "gateway.native_search_observation"), zap.String("platform", s.platform), zap.Int64("account_id", s.accountID), zap.String("tool", "web_search"), zap.String("unit", m.unit), zap.String("evidence", m.evidence), zap.Int64("quantity", m.quantity), zap.Bool("capped", s.capped))
	}
}
