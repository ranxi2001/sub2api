package service

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// PricingRequest holds the few request fields that active price rules read.
// They are copied when the request arrives, so settlement neither keeps the
// body alive nor sees a value that the gateway rewrote later.
type PricingRequest struct {
	Params  map[string][]string `json:"params,omitempty"`
	Headers map[string][]string `json:"headers,omitempty"`
	// at is when an asynchronous task was accepted. Zero for other requests.
	at time.Time
}

func (r *PricingRequest) param(path string) []string {
	if r == nil {
		return nil
	}
	return r.Params[path]
}

func (r *PricingRequest) header(name string) []string {
	if r == nil {
		return nil
	}
	return r.Headers[name]
}

// pricingRequestFields lists what the active rules read. Without such a rule
// it is empty and a request body is never scanned.
type pricingRequestFields struct{ params, headers []string }

func (f pricingRequestFields) empty() bool { return len(f.params)+len(f.headers) == 0 }

func (f *pricingRequestFields) add(rule *catalogRule) {
	if rule == nil || rule.err != nil {
		return
	}
	for _, path := range rule.params {
		if !slices.Contains(f.params, path) {
			f.params = append(f.params, path)
		}
	}
	for _, name := range rule.headers {
		if !slices.Contains(f.headers, name) {
			f.headers = append(f.headers, name)
		}
	}
}

const (
	maxPricingParamDepth  = 8
	maxPricingFieldValues = 64
)

var (
	pricingParamPath = regexp.MustCompile(`^(\*|[A-Za-z0-9_-]{1,64})(\.(\*|[A-Za-z0-9_-]{1,64}))*$`)
	pricingHeaderID  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	// A price rule is visible to every administrator and in the audit log.
	secretPricingHeaders = []string{"authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key", "x-goog-api-key", "api-key"}
)

func validPricingParam(path string) bool {
	return len(path) <= 200 && pricingParamPath.MatchString(path) && strings.Count(path, ".") < maxPricingParamDepth
}

func validPricingHeader(name string) bool {
	return pricingHeaderID.MatchString(name) && !slices.Contains(secretPricingHeaders, name)
}

// read copies the fields from a request. A body that is not JSON has no
// parameters.
func (f pricingRequestFields) read(header http.Header, body []byte) *PricingRequest {
	out := &PricingRequest{Params: make(map[string][]string, len(f.params)), Headers: make(map[string][]string, len(f.headers))}
	for _, name := range f.headers {
		for _, value := range header.Values(name) {
			if len(out.Headers[name]) < maxPricingFieldValues {
				out.Headers[name] = append(out.Headers[name], shortField(value))
			}
		}
	}
	if len(f.params) > 0 && len(body) > 0 && gjson.ValidBytes(body) {
		root := gjson.ParseBytes(body)
		for _, path := range f.params {
			var values []string
			collectParam(root, strings.Split(path, "."), &values)
			if len(values) > 0 {
				out.Params[path] = values
			}
		}
	}
	return out
}

func collectParam(at gjson.Result, path []string, values *[]string) {
	if len(*values) >= maxPricingFieldValues {
		return
	}
	if len(path) == 0 {
		switch {
		case !at.Exists() || at.Type == gjson.Null:
		case at.IsObject() || at.IsArray():
			*values = append(*values, "") // It exists, without a value to compare.
		default:
			*values = append(*values, shortField(at.String()))
		}
		return
	}
	key, rest := path[0], path[1:]
	if at.IsArray() {
		index, err := strconv.Atoi(key)
		if key != "*" && err != nil {
			return
		}
		n := 0
		at.ForEach(func(_, item gjson.Result) bool {
			if key == "*" || n == index {
				collectParam(item, rest, values)
			}
			n++
			return len(*values) < maxPricingFieldValues && (key == "*" || n <= index)
		})
		return
	}
	if !at.IsObject() {
		return
	}
	// JSON decoders keep the last of several equal names. Gemini accepts both
	// thinkingConfig and thinking_config.
	var found gjson.Result
	at.ForEach(func(name, item gjson.Result) bool {
		if key == "*" {
			collectParam(item, rest, values)
		} else if sameParamName(name.String(), key) {
			found = item
		}
		return len(*values) < maxPricingFieldValues
	})
	if key != "*" && found.Exists() {
		collectParam(found, rest, values)
	}
}

func sameParamName(a, b string) bool {
	return a == b || strings.EqualFold(strings.ReplaceAll(a, "_", ""), strings.ReplaceAll(b, "_", ""))
}

func shortField(value string) string {
	if len(value) <= maxExpressionText {
		return value
	}
	cut := maxExpressionText
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

type pricingRequestCtxKey struct{}
type pricingFollowUpCtxKey struct{}

// WithPricingRequest copies the request fields that active price rules read.
func (s *BillingService) WithPricingRequest(ctx context.Context, header http.Header, body []byte) context.Context {
	ctx = s.WithBillingSettlement(ctx)
	if s == nil || s.pricingService == nil {
		return ctx
	}
	s.pricingService.mu.RLock()
	fields := s.pricingService.catalog.requestFields
	s.pricingService.mu.RUnlock()
	if fields.empty() {
		return ctx
	}
	return context.WithValue(ctx, pricingRequestCtxKey{}, fields.read(header, body))
}

func (s *GatewayService) WithPricingRequest(ctx context.Context, header http.Header, body []byte) context.Context {
	if s == nil {
		return ctx
	}
	return s.billingService.WithPricingRequest(ctx, header, body)
}

func (s *OpenAIGatewayService) WithPricingRequest(ctx context.Context, header http.Header, body []byte) context.Context {
	if s == nil {
		return ctx
	}
	return s.billingService.WithPricingRequest(ctx, header, body)
}

// PricingRequestFrom returns the fields that WithPricingRequest copied.
func PricingRequestFrom(ctx context.Context) *PricingRequest { return pricingRequestFrom(ctx) }

// PricingTask is what price rules know of an asynchronous task: the request
// that created it, and when.
type PricingTask struct {
	Request        *PricingRequest
	CreatedAt      time.Time
	customAPIPrice *customAPITaskPrice
}

// WithPricingTask settles a task by the request that created it. The poll that
// finds the task complete has other parameters, headers and a later time, so
// nothing of it may decide the price.
func WithPricingTask(ctx context.Context, task *PricingTask) context.Context {
	if task == nil {
		return ctx
	}
	request := PricingRequest{at: task.CreatedAt}
	if task.Request != nil {
		request.Params, request.Headers = task.Request.Params, task.Request.Headers
	}
	return context.WithValue(ctx, pricingRequestCtxKey{}, &request)
}

func pricingRequestFrom(ctx context.Context) *PricingRequest {
	if ctx == nil {
		return nil
	}
	request, _ := ctx.Value(pricingRequestCtxKey{}).(*PricingRequest)
	return request
}

// CopyPricingRequest carries the fields into the task that records the usage,
// with the speed that a rewrite rule may have asked for.
func CopyPricingRequest(from, to context.Context) context.Context {
	if request := pricingRequestFrom(from); request != nil {
		to = context.WithValue(to, pricingRequestCtxKey{}, request)
	}
	if from != nil {
		if snapshot, ok := from.Value(billingSettlementContextKey{}).(BillingSettlementConfig); ok {
			to = withBillingSettlement(to, snapshot)
		}
	}
	return copyRequestRewrite(from, to)
}

// withPricingFollowUp marks a later step of one request. Each step has its own
// context size, but a price per request is charged once.
func withPricingFollowUp(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, pricingFollowUpCtxKey{}, true)
}

func isPricingFollowUp(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	followUp, _ := ctx.Value(pricingFollowUpCtxKey{}).(bool)
	return followUp
}
