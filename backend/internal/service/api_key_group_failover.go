package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

type apiKeyGroupFailoverContextKey struct{}

// APIKeyGroupFailover belongs to one HTTP request, never a cached key/session.
// Every attempt gets a fresh Gin context. Input, exclusions and the logical
// request's global RPM admission survive; target-group policies are rechecked.
type APIKeyGroupFailover struct {
	mu                           sync.Mutex
	body                         []byte
	releaseBody                  func()
	keyID, userID, groupID       int64
	visited                      map[int64]bool
	configured                   map[int64]bool
	path                         string
	lastGroup, progress          bool
	upstreamAttempted            bool
	active, closed, output, miss bool
	userRPMCounted               bool
	upstreamObserved             bool
	headerTimeoutRetries         int
	firstOutputTimeouts          int // site silence switches, not billable header retries
	affinity                     *groupFailoverAffinity
	streaming                    bool
	parent                       context.Context
	httpBudget                   *openAIHTTPBudget
}

func NewAPIKeyGroupFailover() *APIKeyGroupFailover {
	return &APIKeyGroupFailover{visited: make(map[int64]bool)}
}

func APIKeyGroupFailoverFromContext(ctx context.Context) *APIKeyGroupFailover {
	state, _ := ctx.Value(apiKeyGroupFailoverContextKey{}).(*APIKeyGroupFailover)
	return state
}

func (s *APIKeyService) APIKeyGroupFailoverEnabled(ctx context.Context) bool {
	if s == nil {
		return false
	}
	enabled, err := s.multiGroupEnabled(ctx)
	if err != nil || !enabled {
		return false
	}
	policy, ok := s.groupPolicy.(interface{ APIKeyGroupFailoverEnabled(context.Context) bool })
	return ok && policy.APIKeyGroupFailoverEnabled(ctx)
}

func (s *APIKeyGroupFailover) Activate(key *APIKey, body []byte, enabled bool) bool {
	return s.ActivateForPath(context.Background(), key, body, enabled, "/v1/responses")
}

// ActivateForPath runs after auth and body admission. Each fresh attempt checks
// current permissions; never expand the original destination set during replay.
func (s *APIKeyGroupFailover) ActivateForPath(ctx context.Context, key *APIKey, body []byte, enabled bool, path string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = false
	if !enabled || s.closed || s.output || s.progress || key == nil || key.User == nil || key.TeamID != nil || key.PrimaryOnlyGroupID() != 0 {
		return false
	}
	ids := key.ConfiguredGroupIDs()
	if len(ids) < 2 {
		return false
	}
	if s.body == nil {
		// Ingress already enforces the route's size limit. Replay shares its
		// memory budget instead of imposing a second byte limit.
		if len(body) == 0 || ctx.Err() != nil {
			return false
		}
		// A Gin attempt releases its own ingress reservation on return. Charge
		// the replay copy separately until the outer HTTP coordinator closes;
		// also leave room for the JSON decoder and strings while validating.
		memory, release := pkghttputil.WithRequestBodyMemoryScope(ctx)
		n := int64(len(body))
		if pkghttputil.ReserveRequestBodyMemory(memory, 4*n) != nil {
			release()
			logger.FromContext(ctx).Debug("gateway.group_failover_replay_budget_exhausted", zap.Int64("body_bytes", n))
			return false
		}
		if !safeGroupFailoverBody(body, path) {
			release()
			return false
		}
		pkghttputil.ReleaseRequestBodyMemory(memory, 3*n)
		s.streaming = gjson.GetBytes(body, "stream").Bool()
		s.body, s.releaseBody = bytes.Clone(body), release
		s.keyID, s.userID, s.path = key.ID, key.UserID, path
		s.configured = make(map[int64]bool, len(ids))
		for _, id := range ids {
			s.configured[id] = true
		}
	} else if key.ID != s.keyID || key.UserID != s.userID || path != s.path || !bytes.Equal(body, s.body) {
		return false
	}
	s.active, s.lastGroup = true, false
	return true
}

func (s *APIKeyGroupFailover) Active() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active && !s.closed && !s.output
}

func (s *APIKeyGroupFailover) Retrying() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.visited) > 0
}

func (s *APIKeyGroupFailover) Excludes(id int64) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.visited[id] || (s.configured != nil && !s.configured[id])
}

// Do not sacrifice the final group's account retries for an inactive,
// disallowed or empty binding. Quality routing already probes all candidates;
// sticky/price routing may have stopped early, so only check until we find one.
func (s *APIKeyGroupFailover) checkAlternatives(ctx context.Context, router APIKeyGroupRouter, candidates []apiKeyGroupCandidate, selected int64, model string) {
	probeCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	for _, candidate := range candidates {
		group := candidate.key.Group
		if group.ID == selected || group.Platform != PlatformOpenAI || s.Excludes(group.ID) {
			continue
		}
		if candidate.probed {
			if candidate.availability.Available {
				return
			}
			continue
		}
		if probeCtx.Err() != nil {
			return // Unknown; a fresh attempt will re-evaluate capacity.
		}
		if a, err := router.ProbeAPIKeyGroup(probeCtx, group, model, "token"); err == nil && a.Available {
			return
		}
	}
	s.mu.Lock()
	s.lastGroup = true
	s.mu.Unlock()
}

// HasAlternative keeps the existing account retry path on the last routable
// group. A probe is a hint, never permission to skip a target's admission.
func (s *APIKeyGroupFailover) HasAlternative() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replayableLocked() && s.hasAlternativeLocked()
}

func (s *APIKeyGroupFailover) replayableLocked() bool {
	return s.active && !s.closed && !s.output && !s.progress && s.groupID != 0 && !s.visited[s.groupID] &&
		(s.parent == nil || s.parent.Err() == nil)
}

func (s *APIKeyGroupFailover) hasAlternativeLocked() bool {
	return !s.lastGroup && len(s.visited)+1 < len(s.configured)
}

func (s *APIKeyGroupFailover) Select(key *APIKey) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == nil || key.Group == nil || key.Group.Platform != PlatformOpenAI || key.GroupID == nil || !s.configured[*key.GroupID] || s.visited[*key.GroupID] {
		s.closed = true
		return
	}
	s.groupID = *key.GroupID
}

// Close permanently ends eligibility on policy rejection, cancellation,
// uncertain accounting, panic or a response-writer observation bypass.
func (s *APIKeyGroupFailover) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.releaseBody != nil {
		s.releaseBody()
		s.body, s.releaseBody = nil, nil
	}
}

// OutputStarted includes headers, Flush and keepalives, not just semantic bytes.
func (s *APIKeyGroupFailover) OutputStarted() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.output = true
}

// CapacityMiss certifies a real local account-selection capacity failure.
// Forward errors use ForwardFailure after policy/accounting checks instead.
func (s *APIKeyGroupFailover) CapacityMiss(ctx context.Context) bool {
	return s.certifyFailure(ctx, false)
}

// CanRetryForward checks this attempt without consuming the group. The account
// scheduler must be allowed to choose a different account in this group first.
func (s *APIKeyGroupFailover) CanRetryForward() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.upstreamObserved && s.replayableLocked() && s.hasAlternativeLocked()
}

// ForwardFailure requires fresh transport evidence. It is NOT proof that the
// provider did no work. The handler must also reject policy/ownership errors.
func (s *APIKeyGroupFailover) ForwardFailure(ctx context.Context) bool {
	return s.certifyFailure(ctx, true)
}

// Reset before EVERY native HTTP attempt, including internal compatibility
// retries. An earlier network response must not license a later local denial.
func (s *APIKeyGroupFailover) beginUpstreamAttempt() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upstreamAttempted = true
	s.upstreamObserved = false
}

// Called at the native HTTP transport boundary AFTER local service admission.
// A generic error returned by doOpenAIUpstream is not sufficient. Accept real
// HTTP responses or typed network/timeout failures, never arbitrary 4xx/5xx
// manufactured by a handler or a local error string. This is NOT an unsent proof.
func (s *APIKeyGroupFailover) observeUpstreamResult(ctx context.Context, resp *http.Response, err error) {
	if s == nil {
		return
	}
	observed := resp != nil && resp.StatusCode >= 100
	var opErr *net.OpError
	var dnsErr *net.DNSError
	var timeout net.Error
	var phase *openAIHTTPPhaseTimeout
	var silent *firstOutputTimeoutError
	if err != nil && (errors.As(context.Cause(ctx), &phase) || errors.Is(context.Cause(ctx), context.DeadlineExceeded)) {
		observed = true
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		observed = observed || errors.As(err, &opErr) || errors.As(err, &dnsErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &phase) || errors.As(err, &silent) || (errors.As(err, &timeout) && timeout.Timeout())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upstreamAttempted = true
	s.upstreamObserved = observed
}

func (s *APIKeyGroupFailover) AddHeaderTimeoutRetries(count int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.headerTimeoutRetries += count
}

func (s *APIKeyGroupFailover) HeaderTimeoutRetries() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.headerTimeoutRetries
}

func (s *APIKeyGroupFailover) certifyFailure(ctx context.Context, forward bool) bool {
	if s == nil || ctx.Err() != nil || InflightReservationFromContext(ctx).Uncertain() || TeamRequestFromContext(ctx).Uncertain() || OpenAIAgentRecoveryNoReplay(ctx) {
		return false
	}
	// Read before locking the group. Account scheduling has its own mutex.
	timeouts := RequestFailoverFromContext(ctx).firstOutputTimeoutCount()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.replayableLocked() {
		return false
	}
	if (forward && !s.upstreamObserved) || (!forward && s.upstreamAttempted) {
		return false
	}
	// A capacity-only attempt may have no account loop at all.
	s.firstOutputTimeouts = max(s.firstOutputTimeouts, timeouts)
	s.visited[s.groupID] = true
	s.miss = true
	return true
}

func (s *APIKeyGroupFailover) CertifiedMiss() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.miss && !s.output && !s.progress && !s.closed
}

// Next runs only after the complete previous admission/handler has unwound.
func (s *APIKeyGroupFailover) Next(ctx context.Context) []byte {
	if s == nil || ctx.Err() != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.miss || s.closed || s.output || s.progress || s.lastGroup || len(s.visited) >= len(s.configured) || (s.parent != nil && s.parent.Err() != nil) {
		return nil
	}
	s.miss, s.active, s.groupID = false, false, 0
	s.upstreamAttempted, s.upstreamObserved = false, false
	return s.body
}

// UserRPMCounted is deliberately independent of Active: a later attempt can
// lose replay eligibility, but must not double-count this logical request.
func (s *APIKeyGroupFailover) UserRPMCounted(userID int64) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.userID == userID && s.userRPMCounted
}

func (s *APIKeyGroupFailover) MarkUserRPMCounted(userID int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.userID == userID && s.keyID != 0 {
		s.userRPMCounted = true
	}
}

// Explicit session labels are routing hints, not upstream response ownership.
// Do not normalize conflicting aliases or invalid labels into shared bindings.
func GroupFailoverClientSession(h http.Header) (id, kind string, valid bool) {
	for name, values := range h {
		var currentKind string
		switch http.CanonicalHeaderKey(name) {
		case "Session-Id", "Session_id", "X-Session-Id", "X-Session_id":
			currentKind = openAIClientSessionKindSession
		case "Conversation-Id", "Conversation_id":
			currentKind = openAIClientSessionKindThread
		default:
			continue
		}
		if len(values) != 1 {
			return "", "", false
		}
		if strings.IndexFunc(values[0], func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			return "", "", false
		}
		value := strings.TrimSpace(values[0])
		if value == "" || sanitizeSessionID(value) != value {
			return "", "", false
		}
		if id != "" && (value != id || kind != currentKind) {
			return "", "", false
		}
		id, kind = value, currentKind
	}
	return id, kind, true
}

func SafeGroupFailoverHeaders(h http.Header, forwardTimeoutHeaders ...bool) bool {
	if _, _, valid := GroupFailoverClientSession(h); !valid {
		return false
	}
	for name := range h {
		switch http.CanonicalHeaderKey(name) {
		case "Session-Id", "Session_id", "X-Session-Id", "X-Session_id", "Conversation-Id", "Conversation_id":
		case "Authorization", "X-Api-Key", "Content-Type", "Content-Length", "Accept", "Accept-Encoding", "Accept-Language", "User-Agent", "Connection", "Host", "X-Request-Id", "X-Client-Request-Id", "X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-Ip", "Cf-Connecting-Ip", "Traceparent", "Tracestate":
		case "X-Stainless-Lang", "X-Stainless-Package-Version", "X-Stainless-Os", "X-Stainless-Arch",
			"X-Stainless-Runtime", "X-Stainless-Runtime-Version", "X-Stainless-Async", "X-Stainless-Retry-Count":
		case "X-Stainless-Read-Timeout":
			if len(forwardTimeoutHeaders) > 0 && forwardTimeoutHeaders[0] {
				return false
			}
		default:
			return false
		}
	}
	return h.Get("Content-Encoding") == ""
}

// SafeResponsesBody reuses the validated ingress copy unless the handler has
// rebuilt the request. Charge another decode only for a changed body.
func (s *APIKeyGroupFailover) SafeResponsesBody(ctx context.Context, body []byte) bool {
	s.mu.Lock()
	unchanged := bytes.Equal(s.body, body)
	s.mu.Unlock()
	if unchanged {
		return true
	}
	memory, release := pkghttputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	return ctx.Err() == nil && pkghttputil.ReserveRequestBodyMemory(memory, 3*int64(len(body))) == nil && SafeGroupFailoverBody(body)
}

func SafeGroupFailoverBody(body []byte) bool {
	return safeGroupFailoverBody(body, "/v1/responses")
}

func safeGroupFailoverBody(body []byte, path string) bool {
	chat := path == "/v1/chat/completions" || path == "/chat/completions"
	if !chat && path != "/v1/responses" && path != "/responses" && path != "/backend-api/codex/responses" {
		return false
	}
	// Reject duplicates recursively; map decoding alone disagrees with gjson's
	// first-value semantics and could hide an owner-bound field.
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	budget := 1 << 16 // bound JSON complexity independently of request size
	v, ok := uniqueJSONValue(d, 0, &budget)
	if !ok {
		return false
	}
	if _, err := d.Token(); err != io.EOF {
		return false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return false
	}
	model, ok := obj["model"].(string)
	if !ok || strings.TrimSpace(model) == "" || isOpenAIImageGenerationModel(model) {
		return false
	}
	for k, v := range obj {
		switch k {
		case "model", "instructions", "prompt_cache_key", "user", "safety_identifier":
			if _, ok := v.(string); !ok {
				return false
			}
		case "input", "messages":
			if (k == "messages") != chat || !safeTextInput(v, chat) {
				return false
			}
		case "stream", "parallel_tool_calls":
			if _, ok := v.(bool); !ok {
				return false
			}
		case "store", "background":
			if v != false {
				return false
			}
		case "temperature", "top_p", "max_output_tokens":
			if _, ok := v.(json.Number); !ok {
				return false
			}
		case "max_tokens", "max_completion_tokens", "frequency_penalty", "presence_penalty", "seed":
			if _, ok := v.(json.Number); !chat || !ok {
				return false
			}
		case "stream_options":
			options, ok := v.(map[string]any)
			if !ok {
				return false
			}
			for name, value := range options {
				if _, valid := value.(bool); !valid || (name != "include_usage" && name != "include_obfuscation") {
					return false
				}
			}
		case "tools":
			// Only client-side function declarations. No hosted execution,
			// tool results, provider IDs, media, or opaque conversation state.
			tools, ok := v.([]any)
			if !ok {
				return false
			}
			for _, item := range tools {
				tool, ok := item.(map[string]any)
				if !ok || tool["type"] != "function" {
					return false
				}
				if chat {
					tool, ok = tool["function"].(map[string]any)
					if !ok {
						return false
					}
				}
				if name, ok := tool["name"].(string); !ok || name == "" {
					return false
				}
			}
		case "tool_choice":
			if v != "auto" && v != "none" && v != "required" {
				return false
			}
		case "text":
			text, ok := v.(map[string]any)
			if !ok || chat {
				return false
			}
			for k, val := range text {
				if k == "format" && safeGroupTextFormat(val) {
					continue
				}
				if _, ok := val.(string); k != "verbosity" || !ok {
					return false
				}
			}
		case "response_format":
			if !chat || !safeGroupTextFormat(v) {
				return false
			}
		case "reasoning_effort", "service_tier":
			if _, ok := v.(string); !ok {
				return false
			}
		case "truncation":
			if v != "disabled" {
				return false
			}
		case "reasoning":
			m, ok := v.(map[string]any)
			if !ok {
				return false
			}
			for k, val := range m {
				if k != "effort" && k != "summary" {
					return false
				}
				if _, ok := val.(string); !ok {
					return false
				}
			}
		default:
			return false
		}
	}
	if chat {
		return obj["messages"] != nil
	}
	return obj["input"] != nil
}

func safeGroupTextFormat(v any) bool {
	format, ok := v.(map[string]any)
	return ok && (format["type"] == "text" || format["type"] == "json_object" || format["type"] == "json_schema")
}

func safeTextInput(v any, chat bool) bool {
	if _, ok := v.(string); ok {
		return !chat
	}
	items, ok := v.([]any)
	if !ok || len(items) == 0 {
		return false
	}
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			return false
		}
		for k := range m {
			if k != "role" && k != "content" && k != "type" {
				return false
			}
		}
		if t, exists := m["type"]; exists && t != "message" {
			return false
		}
		switch m["role"] {
		case "user", "assistant", "system", "developer":
		default:
			return false
		}
		if _, ok := m["content"].(string); ok {
			continue
		}
		parts, ok := m["content"].([]any)
		if !ok || len(parts) == 0 {
			return false
		}
		for _, part := range parts {
			p, ok := part.(map[string]any)
			if !ok || len(p) != 2 || (chat && p["type"] != "text") || (!chat && p["type"] != "input_text" && p["type"] != "output_text") {
				return false
			}
			if _, ok := p["text"].(string); !ok {
				return false
			}
		}
	}
	return true
}

func uniqueJSONValue(d *json.Decoder, depth int, budget *int) (any, bool) {
	*budget--
	if *budget < 0 || depth > 32 {
		return nil, false
	}
	token, err := d.Token()
	if err != nil {
		return nil, false
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, true
	}
	switch delim {
	case '{':
		obj := map[string]any{}
		for d.More() {
			t, err := d.Token()
			key, ok := t.(string)
			if err != nil || !ok {
				return nil, false
			}
			if _, exists := obj[key]; exists {
				return nil, false
			}
			value, ok := uniqueJSONValue(d, depth+1, budget)
			if !ok {
				return nil, false
			}
			obj[key] = value
		}
		t, err := d.Token()
		return obj, err == nil && t == json.Delim('}')
	case '[':
		var list []any
		for d.More() {
			value, ok := uniqueJSONValue(d, depth+1, budget)
			if !ok {
				return nil, false
			}
			list = append(list, value)
		}
		t, err := d.Token()
		return list, err == nil && t == json.Delim(']')
	default:
		return nil, false
	}
}
