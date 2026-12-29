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
)

// Only bounded, self-contained text Responses requests enter the first version.
const APIKeyGroupFailoverBodyLimit = 64 << 10
const APIKeyGroupFailoverMaxAttempts = 3

type apiKeyGroupFailoverContextKey struct{}

// APIKeyGroupFailover belongs to one HTTP request, never a cached key/session.
// Every attempt gets a fresh Gin context. Input, exclusions and the logical
// request's global RPM admission survive; target-group policies are rechecked.
type APIKeyGroupFailover struct {
	mu                           sync.Mutex
	body                         []byte
	keyID, userID, groupID       int64
	visited                      map[int64]bool
	maxAttempts                  int
	active, closed, output, miss bool
	userRPMCounted               bool
	upstreamObserved             bool
	headerTimeoutRetries         int
	affinity                     *groupFailoverAffinity
	window                       *apiKeyGroupResponseWindow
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

// Activate runs after auth and body admission. Changed identity/policy fails
// closed on retry rather than reviving a visited group or stale authorization.
func (s *APIKeyGroupFailover) Activate(key *APIKey, body []byte, enabled bool) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	allowed := enabled && !s.closed && key != nil && key.User != nil && key.TeamID == nil &&
		len(key.ConfiguredGroupIDs()) > 1 && key.PrimaryOnlyGroupID() == 0 && SafeGroupFailoverBody(body)
	if s.keyID != 0 && (key == nil || key.ID != s.keyID || key.UserID != s.userID || !bytes.Equal(body, s.body)) {
		allowed = false
	}
	s.active = allowed
	if allowed && s.body == nil {
		s.body = bytes.Clone(body)
		s.keyID, s.userID = key.ID, key.UserID
		s.maxAttempts = min(APIKeyGroupFailoverMaxAttempts, len(key.ConfiguredGroupIDs()))
	}
	return allowed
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
	return s.visited[id]
}

func (s *APIKeyGroupFailover) Select(key *APIKey) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == nil || key.Group == nil || key.Group.Platform != PlatformOpenAI || key.GroupID == nil || s.visited[*key.GroupID] {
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
	s.window.close()
}

// OutputStarted includes headers, Flush and keepalives, not just semantic bytes.
func (s *APIKeyGroupFailover) OutputStarted() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.output = true
	s.window.close()
}

// CapacityMiss certifies a real local account-selection capacity failure.
// Forward errors use ForwardFailure after policy/accounting checks instead.
func (s *APIKeyGroupFailover) CapacityMiss(ctx context.Context) bool {
	return s.certifyFailure(ctx)
}

// ForwardFailure certifies only after the legacy within-group retry loop has
// ended. It is NOT evidence that the upstream did no work: even transport
// failures can have executed a POST. Caller must reject partial usage, local
// policy/auth failures and stateful requests before certifying exhaustion.
func (s *APIKeyGroupFailover) ForwardFailure(ctx context.Context) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	observed := s.upstreamObserved
	s.mu.Unlock()
	return observed && s.certifyFailure(ctx)
}

// Reset before EVERY native HTTP attempt, including internal compatibility
// retries. An earlier network response must not license a later local denial.
func (s *APIKeyGroupFailover) beginUpstreamAttempt() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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
	var groupTimeout *apiKeyGroupAttemptTimeout
	if err != nil && (errors.As(context.Cause(ctx), &phase) || errors.Is(context.Cause(ctx), context.DeadlineExceeded)) {
		observed = true
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		observed = observed || errors.As(err, &opErr) || errors.As(err, &dnsErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &phase) || errors.As(err, &silent) || errors.As(err, &groupTimeout) || (errors.As(err, &timeout) && timeout.Timeout())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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

func (s *APIKeyGroupFailover) certifyFailure(ctx context.Context) bool {
	if s == nil || ctx.Err() != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active || s.closed || s.output || s.groupID == 0 || s.visited[s.groupID] || (s.window != nil && !s.windowOpenLocked()) {
		return false
	}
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
	return s.miss && !s.output && !s.closed
}

// Next runs only after the complete previous admission/handler has unwound.
func (s *APIKeyGroupFailover) Next(ctx context.Context) []byte {
	if s == nil || ctx.Err() != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.miss || s.closed || s.output || len(s.visited) >= s.maxAttempts || (s.window != nil && !s.windowOpenLocked()) {
		return nil
	}
	s.miss, s.active, s.groupID = false, false, 0
	s.upstreamObserved = false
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

func SafeGroupFailoverBody(body []byte) bool {
	if len(body) == 0 || len(body) > APIKeyGroupFailoverBodyLimit {
		return false
	}
	// Reject duplicates recursively; map decoding alone disagrees with gjson's
	// first-value semantics and could hide an owner-bound field.
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	v, ok := uniqueJSONValue(d, 0)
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
	if !ok || model == "" {
		return false
	}
	for k, v := range obj {
		switch k {
		case "model", "instructions":
			if _, ok := v.(string); !ok {
				return false
			}
		case "input":
			if !safeTextInput(v) {
				return false
			}
		case "stream":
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
		case "service_tier":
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
				if k != "effort" {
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
	_, ok = obj["input"]
	return ok
}

func safeTextInput(v any) bool {
	if _, ok := v.(string); ok {
		return true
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
			if !ok || len(p) != 2 || p["type"] != "input_text" {
				return false
			}
			if _, ok := p["text"].(string); !ok {
				return false
			}
		}
	}
	return true
}

func uniqueJSONValue(d *json.Decoder, depth int) (any, bool) {
	if depth > 12 {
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
			value, ok := uniqueJSONValue(d, depth+1)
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
			value, ok := uniqueJSONValue(d, depth+1)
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
