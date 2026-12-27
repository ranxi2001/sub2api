package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/klauspost/compress/zstd"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"golang.org/x/net/http/httpguts"
)

// RequestRewriteRule changes the parameters and headers of matching requests
// just before they leave for the upstream. The conditions look at the request
// that the customer sent, like those of the price rules, so a speed-up and its
// price can depend on the same field.
type RequestRewriteRule struct {
	Name     string `json:"name"`
	Disabled bool   `json:"disabled,omitempty"`
	// An empty list means any. Models match the customer's or the upstream's
	// name, and hosts the address that is called. Both accept "*".
	Models   []string `json:"models,omitempty"`
	Hosts    []string `json:"hosts,omitempty"`
	Accounts []int64  `json:"accounts,omitempty"`
	Groups   []int64  `json:"groups,omitempty"`

	When    []CatalogCondition `json:"when,omitempty"`
	Changes []RequestChange    `json:"changes"`
}

// RequestChange is one step of a rule. Value is JSON. A text in it can use
// {{header.name}} and {{param.path}} of the customer's request; without that
// field the step is left out.
type RequestChange struct {
	Target string          `json:"target"` // "param" or "header"
	Action string          `json:"action"`
	Key    string          `json:"key"`
	Value  json.RawMessage `json:"value,omitempty"`
	To     string          `json:"to,omitempty"` // The new name for "rename".
}

const (
	rewriteSet     = "set"
	rewriteDefault = "default" // Only when the request lacks it.
	rewriteRemove  = "remove"
	rewriteRename  = "rename" // Parameters only.
	rewriteAppend  = "append" // Headers only: one more entry of a comma list.

	maxRewriteRules      = 100
	maxRewriteChanges    = 30
	maxRewriteScope      = 200
	maxRewriteValueBytes = 8192
)

// The gateway reads the answer by these fields and settles by the model.
var fixedUpstreamParams = []string{"model", "stream", "stream_options"}

type compiledRewrites struct {
	rules  []*compiledRewrite
	fields pricingRequestFields
}

type compiledRewrite struct {
	RequestRewriteRule
	when    *catalogProgram
	changes []compiledChange
}

type compiledChange struct {
	RequestChange
	// text is set when the value is a text that uses the customer's request.
	text *rewriteTemplate
	// header is the value of a header.
	header string
}

func invalidRewrite(index int, message string) error {
	return infraerrors.BadRequest("INVALID_REQUEST_REWRITE", message).WithMetadata(map[string]string{"index": strconv.Itoa(index)})
}

func compileRequestRewrites(rules []RequestRewriteRule) (*compiledRewrites, error) {
	if len(rules) > maxRewriteRules {
		return nil, invalidRewrite(0, "Use at most 100 rewrite rules.")
	}
	out := &compiledRewrites{}
	for i := range rules {
		rule, err := compileRequestRewrite(&rules[i])
		if err != nil {
			return nil, invalidRewrite(i, infraerrors.Message(err))
		}
		if rule.Disabled {
			continue
		}
		out.rules = append(out.rules, rule)
		out.fields.add(&catalogRule{params: rule.when.params, headers: rule.when.headers})
		for _, change := range rule.changes {
			if change.text != nil {
				out.fields.add(&catalogRule{params: change.text.params, headers: change.text.headers})
			}
		}
		if len(rule.Models) > 0 {
			out.fields.add(&catalogRule{params: []string{"model"}})
		}
	}
	return out, nil
}

func compileRequestRewrite(rule *RequestRewriteRule) (*compiledRewrite, error) {
	rule.Name = strings.TrimSpace(rule.Name)
	if !validRuleName(rule.Name) {
		return nil, invalidCatalog("Name each rule, with at most 40 characters.")
	}
	if len(rule.Models)+len(rule.Hosts)+len(rule.Accounts)+len(rule.Groups) > maxRewriteScope {
		return nil, invalidCatalog("Use at most 200 models, addresses, accounts and groups in one rule.")
	}
	for i, model := range rule.Models {
		if rule.Models[i] = strings.TrimSpace(model); !validCatalogName(strings.ReplaceAll(rule.Models[i], "*", "x")) {
			return nil, invalidCatalog("Enter valid model names. Use * for any text.")
		}
	}
	for i, host := range rule.Hosts {
		host, ok := normalizeRewriteHost(host)
		if !ok {
			return nil, invalidCatalog("Enter the upstream address as a host name, such as api.example.com.")
		}
		rule.Hosts[i] = host
	}
	for _, id := range slices.Concat(rule.Accounts, rule.Groups) {
		if id <= 0 {
			return nil, invalidCatalog("Unknown account or group.")
		}
	}
	for _, condition := range rule.When {
		if condition.Field != "param" && condition.Field != "header" {
			return nil, invalidCatalog("A rewrite rule can only check request parameters and headers.")
		}
	}
	if len(rule.Changes) == 0 || len(rule.Changes) > maxRewriteChanges {
		return nil, invalidCatalog("Add between 1 and 30 changes to each rule.")
	}
	when, err := compileConditions(rule.When)
	if err != nil {
		return nil, err
	}
	out := &compiledRewrite{RequestRewriteRule: *rule, when: when}
	for i := range rule.Changes {
		change, err := compileRequestChange(&rule.Changes[i])
		if err != nil {
			return nil, err
		}
		out.changes = append(out.changes, change)
	}
	return out, nil
}

func normalizeRewriteHost(raw string) (string, bool) {
	host := strings.ToLower(strings.TrimSpace(raw))
	if strings.Contains(host, "://") {
		parsed, err := url.Parse(host)
		if err != nil {
			return "", false
		}
		host = parsed.Host
	}
	host, _, _ = strings.Cut(host, "/")
	return host, rewriteHostPattern.MatchString(host)
}

var rewriteHostPattern = regexp.MustCompile(`^(\*\.)?[a-z0-9_-]+(\.[a-z0-9_-]+)*(:[0-9]{1,5})?$`)

func compileRequestChange(change *RequestChange) (compiledChange, error) {
	out := compiledChange{}
	change.Key, change.To = strings.TrimSpace(change.Key), strings.TrimSpace(change.To)
	needsValue := false
	switch change.Target + ":" + change.Action {
	case "param:set", "param:default", "header:set", "header:default", "header:append":
		needsValue = true
	case "param:remove", "param:rename", "header:remove":
	default:
		return out, invalidCatalog("Unknown change in a rewrite rule.")
	}
	if len(change.Value) > maxRewriteValueBytes {
		return out, invalidCatalog("The new value is too long.")
	}
	if needsValue != (len(change.Value) > 0) || needsValue && !json.Valid(change.Value) {
		return out, invalidCatalog("Enter the new value as text, a number, true, false or JSON.")
	}
	if (change.Action == rewriteRename) != (change.To != "") {
		return out, invalidCatalog("Enter the new name of the parameter.")
	}
	var text string
	isText := needsValue && json.Unmarshal(change.Value, &text) == nil && gjson.ParseBytes(change.Value).Type == gjson.String
	if isText && strings.Contains(text, headerOverrideVarOpen) {
		template, err := parseRewriteTemplate(text)
		if err != nil {
			return out, err
		}
		out.text = template
	}
	if change.Target == "header" {
		if needsValue && !isText {
			text = strings.TrimSpace(string(change.Value))
		}
		name, value, err := normalizeHeaderOverrideEntry(change.Key, text)
		if err != nil {
			return out, err
		}
		if name == "" || needsValue && value == "" {
			return out, invalidCatalog("Enter the name and value of the header.")
		}
		change.Key, out.header = name, value
	} else if !validRewriteParam(change.Key) || change.To != "" && !validRewriteParam(change.To) {
		return out, invalidCatalog("Enter the parameter as a path such as service_tier or metadata.priority. model, stream and stream_options cannot be changed here.")
	}
	out.RequestChange = *change
	return out, nil
}

func validRewriteParam(path string) bool {
	if !validPricingParam(path) || strings.Contains(path, "*") {
		return false
	}
	for i, part := range strings.Split(path, ".") {
		if i == 0 && slices.ContainsFunc(fixedUpstreamParams, func(fixed string) bool { return sameParamName(fixed, part) }) {
			return false
		}
		// A number is a position in a list. Far ones would create a huge list.
		if index, err := strconv.Atoi(part); err == nil && (index < 0 || index > 999) {
			return false
		}
	}
	return true
}

// rewriteTemplate is a text with {{header.name}} and {{param.path}} in it.
type rewriteTemplate struct {
	parts           []rewriteTemplatePart
	params, headers []string
}

type rewriteTemplatePart struct{ literal, param, header string }

func parseRewriteTemplate(text string) (*rewriteTemplate, error) {
	out := &rewriteTemplate{}
	ok := walkHeaderOverrideTemplate(text, func(literal string) {
		if literal != "" {
			out.parts = append(out.parts, rewriteTemplatePart{literal: literal})
		}
	}, func(name string) bool {
		if path, found := strings.CutPrefix(name, "param."); found && validPricingParam(path) {
			out.parts, out.params = append(out.parts, rewriteTemplatePart{param: path}), append(out.params, path)
			return true
		}
		header, found := strings.CutPrefix(strings.ToLower(name), "header.")
		if !found || !validPricingHeader(header) {
			return false
		}
		out.parts, out.headers = append(out.parts, rewriteTemplatePart{header: header}), append(out.headers, header)
		return true
	})
	if !ok {
		return nil, invalidCatalog("Write a field of the customer's request as {{header.x-priority}} or {{param.metadata.priority}}.")
	}
	return out, nil
}

func (t *rewriteTemplate) expand(request *PricingRequest) (string, bool) {
	var out strings.Builder
	for _, part := range t.parts {
		values := []string{part.literal}
		if part.param != "" {
			values = request.param(part.param)
		} else if part.header != "" {
			values = request.header(part.header)
		}
		if len(values) == 0 || values[0] == "" {
			return "", false
		}
		_, _ = out.WriteString(values[0])
	}
	return out.String(), true
}

// param returns the JSON to write into the body.
func (c *compiledChange) param(request *PricingRequest) (json.RawMessage, bool) {
	if c.text == nil {
		return c.Value, true
	}
	text, ok := c.text.expand(request)
	if !ok {
		return nil, false
	}
	if len(c.text.parts) == 1 {
		// A lone field keeps its type.
		if value := gjson.Parse(text); json.Valid([]byte(text)) && (value.Type == gjson.Number || value.IsBool()) {
			return json.RawMessage(text), true
		}
	}
	raw, err := json.Marshal(text)
	return raw, err == nil
}

func (c *compiledChange) headerValue(request *PricingRequest) (string, bool) {
	if c.text == nil {
		return c.header, true
	}
	value, ok := c.text.expand(request)
	value = strings.TrimSpace(value)
	return value, ok && value != "" && httpguts.ValidHeaderFieldValue(value)
}

// requestRewrite is what one customer request brings along for the rules.
type requestRewrite struct {
	rules   *compiledRewrites
	request *PricingRequest
	// sent holds the speed that the last attempt asked for, if a rule changed it.
	sent atomic.Pointer[rewrittenSpeed]
}

// rewrittenSpeed matters for the price. A nil field was not touched.
type rewrittenSpeed struct{ tier, speed *string }

type requestRewriteCtxKey struct{}
type rewrittenRequestCtxKey struct{}

func requestRewriteFrom(ctx context.Context) *requestRewrite {
	if ctx == nil {
		return nil
	}
	rewrite, _ := ctx.Value(requestRewriteCtxKey{}).(*requestRewrite)
	return rewrite
}

// withRequestRewrite copies the fields that the rules read. It keeps neither
// the headers nor the body.
func withRequestRewrite(ctx context.Context, rules *compiledRewrites, header http.Header, body []byte) context.Context {
	if rules == nil || len(rules.rules) == 0 {
		return ctx
	}
	return context.WithValue(ctx, requestRewriteCtxKey{}, &requestRewrite{rules: rules, request: rules.fields.read(header, body)})
}

// rewriteConnection lets a WebSocket use the rules of today for each turn,
// however old the connection is.
type rewriteConnection struct {
	rules  func(context.Context) *compiledRewrites
	header http.Header
}

type rewriteConnectionCtxKey struct{}

// withRewriteTurn prepares one turn of a WebSocket. The headers of the
// connection count for every turn.
func withRewriteTurn(ctx context.Context, body []byte) context.Context {
	connection, _ := ctx.Value(rewriteConnectionCtxKey{}).(*rewriteConnection)
	if connection == nil {
		return ctx
	}
	if turn := withRequestRewrite(ctx, connection.rules(ctx), connection.header, body); turn != ctx {
		return turn
	}
	return context.WithValue(ctx, requestRewriteCtxKey{}, (*requestRewrite)(nil))
}

func (r *compiledRewrite) covers(host, hostname, clientModel, upstreamModel string, accountID, groupID int64) bool {
	matches := func(patterns []string, values ...string) bool {
		return len(patterns) == 0 || slices.ContainsFunc(patterns, func(pattern string) bool {
			return slices.ContainsFunc(values, func(value string) bool { return value != "" && matchRewritePattern(pattern, value) })
		})
	}
	return matches(r.Models, clientModel, upstreamModel) && matches(r.Hosts, host, hostname) &&
		(len(r.Accounts) == 0 || slices.Contains(r.Accounts, accountID)) &&
		(len(r.Groups) == 0 || slices.Contains(r.Groups, groupID))
}

// matchRewritePattern compares without regard to case. "*" stands for any text.
func matchRewritePattern(pattern, value string) bool {
	parts := strings.Split(strings.ToLower(pattern), "*")
	value = strings.ToLower(value)
	if len(parts) == 1 {
		return parts[0] == value
	}
	last := parts[len(parts)-1]
	if !strings.HasPrefix(value, parts[0]) || !strings.HasSuffix(value[len(parts[0]):], last) {
		return false
	}
	value = value[len(parts[0]) : len(value)-len(last)]
	for _, part := range parts[1 : len(parts)-1] {
		_, rest, found := strings.Cut(value, part)
		if !found {
			return false
		}
		value = rest
	}
	return true
}

// matching lists the rules that apply to one attempt.
func (r *requestRewrite) matching(ctx context.Context, target *url.URL, upstreamModel string, accountID int64) []*compiledRewrite {
	groupID := int64(0)
	if scope := headerOverrideScopeFromContext(ctx); scope != nil {
		groupID = scope.groupID
	}
	clientModel := ""
	if models := r.request.param("model"); len(models) > 0 {
		clientModel = models[0]
	}
	if call := customAPICallFrom(ctx); call != nil {
		clientModel, upstreamModel = call.model, call.upstreamModel
	}
	scope := &catalogScope{numbers: catalogVariables{}, request: r.request}
	var out []*compiledRewrite
	for _, rule := range r.rules.rules {
		if rule.covers(target.Host, target.Hostname(), clientModel, upstreamModel, accountID, groupID) && rule.when.evaluate(scope) != 0 {
			out = append(out, rule)
		}
	}
	return out
}

// body applies the parameter changes. A body that is not a JSON object stays.
func (r *requestRewrite) body(rules []*compiledRewrite, body []byte) []byte {
	speed := &rewrittenSpeed{}
	defer func() {
		if speed.tier == nil && speed.speed == nil {
			speed = nil
		}
		r.sent.Store(speed)
	}()
	if !slices.ContainsFunc(rules, (*compiledRewrite).changesBody) || !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return body
	}
	out := body
	for _, rule := range rules {
		for i := range rule.changes {
			change := &rule.changes[i]
			if change.Target != "param" {
				continue
			}
			if next, err := change.applyParam(out, r.request); err == nil {
				out = next
			}
			for _, key := range []string{change.Key, change.To} {
				switch key {
				case "service_tier":
					tier := normalizedOpenAIServiceTierValue(gjson.GetBytes(out, key).String())
					speed.tier = &tier
				case "speed":
					value := gjson.GetBytes(out, key).String()
					speed.speed = &value
				}
			}
		}
	}
	return out
}

func (r *compiledRewrite) changesBody() bool {
	return slices.ContainsFunc(r.changes, func(change compiledChange) bool { return change.Target == "param" })
}

func (c *compiledChange) applyParam(body []byte, request *PricingRequest) ([]byte, error) {
	current := gjson.GetBytes(body, c.Key)
	switch c.Action {
	case rewriteRemove:
		if !current.Exists() {
			return body, nil
		}
		return sjson.DeleteBytes(body, c.Key)
	case rewriteRename:
		if !current.Exists() {
			return body, nil
		}
		next, err := sjson.SetRawBytes(body, c.To, []byte(current.Raw))
		if err != nil {
			return nil, err
		}
		return sjson.DeleteBytes(next, c.Key)
	case rewriteDefault:
		if current.Exists() {
			return body, nil
		}
	}
	value, ok := c.param(request)
	if !ok {
		return body, nil
	}
	return sjson.SetRawBytes(body, c.Key, value)
}

func (r *requestRewrite) headers(rules []*compiledRewrite, header http.Header) {
	for _, rule := range rules {
		for i := range rule.changes {
			if change := &rule.changes[i]; change.Target == "header" {
				change.applyHeader(header, r.request)
			}
		}
	}
}

func (c *compiledChange) applyHeader(header http.Header, request *PricingRequest) {
	// Relays write some names in their own case, which Header.Get cannot find.
	var present []string
	key := resolveWireCasing(c.Key)
	for name, values := range header {
		if strings.EqualFold(name, c.Key) {
			present, key = append(present, values...), name
		}
	}
	value := ""
	if c.Action != rewriteRemove {
		var ok bool
		if value, ok = c.headerValue(request); !ok || c.Action == rewriteDefault && len(present) > 0 {
			return
		}
	}
	if c.Action == rewriteAppend && len(present) > 0 {
		list := strings.Join(present, ",")
		for _, entry := range strings.Split(list, ",") {
			if strings.EqualFold(strings.TrimSpace(entry), value) {
				return
			}
		}
		value = list + "," + value
	}
	for name := range header {
		if strings.EqualFold(name, c.Key) {
			delete(header, name)
		}
	}
	if c.Action != rewriteRemove {
		header[key] = []string{value}
	}
}

// rewritablePaths are the calls that generate something. Token counts, model
// lists, uploads and the gateway's own checks stay as they are. So do Bedrock
// calls, whose signature covers the body.
var rewritablePaths = []string{
	"/responses", "/responses/compact", "/chat/completions", "/completions", "/messages", "/embeddings", "/rerank", "/interactions",
	"/images/generations", "/images/edits", "/images/variations", "/audio/speech", "/audio/transcriptions", "/audio/translations",
	"/videos", "/videos/generations", "/videos/edits", "/videos/extensions", "/contents/generations/tasks", "/video_generation",
	":generateContent", ":streamGenerateContent", ":rawPredict", ":streamRawPredict", ":predict", ":predictLongRunning",
}

// customAPICall marks a request of a custom interface, which can name the model
// anywhere.
type customAPICall struct{ model, upstreamModel string }

type customAPICallCtxKey struct{}

func customAPICallFrom(ctx context.Context) *customAPICall {
	call, _ := ctx.Value(customAPICallCtxKey{}).(*customAPICall)
	return call
}

type rewritableCallCtxKey struct{}

// keepRewritable is for a request whose address is about to change to one that
// an administrator entered, which can have any path.
func keepRewritable(req *http.Request) context.Context {
	if !isRewritableCall(req) {
		return req.Context()
	}
	return context.WithValue(req.Context(), rewritableCallCtxKey{}, true)
}

func isRewritableCall(req *http.Request) bool {
	if customAPICallFrom(req.Context()) != nil || req.Context().Value(rewritableCallCtxKey{}) != nil {
		return true
	}
	path := strings.TrimRight(req.URL.Path, "/")
	return req.Method == http.MethodPost && slices.ContainsFunc(rewritablePaths, func(suffix string) bool { return strings.HasSuffix(path, suffix) })
}

// ApplyRequestRewrites is the last step before a customer's request is sent.
// It returns the request itself when no rule applies and a copy otherwise, so
// another attempt starts from the original.
func ApplyRequestRewrites(req *http.Request, accountID int64) *http.Request {
	if req == nil || req.URL == nil {
		return req
	}
	rewrite := requestRewriteFrom(req.Context())
	// A call can pass here twice, on its way through another transport.
	if rewrite == nil || req.Context().Value(rewrittenRequestCtxKey{}) != nil || !isRewritableCall(req) {
		return req
	}
	body, encode := rewritableBody(req)
	model := gjson.GetBytes(body, "model").String()
	if _, name, found := strings.Cut(req.URL.Path, "/models/"); found && model == "" {
		model, _, _ = strings.Cut(name, ":")
	}
	rules := rewrite.matching(req.Context(), req.URL, model, accountID)
	next := rewrite.body(rules, body)
	if len(rules) == 0 {
		return req
	}
	req = req.Clone(context.WithValue(req.Context(), rewrittenRequestCtxKey{}, true))
	rewrite.headers(rules, req.Header)
	if !bytes.Equal(next, body) {
		next = encode(next)
		req.Body = io.NopCloser(bytes.NewReader(next))
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(next)), nil }
		req.ContentLength = int64(len(next))
		req.Header.Del("Content-Length")
	}
	return req
}

var rewriteZstdDecoder = sync.OnceValues(func() (*zstd.Decoder, error) {
	return zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(256<<20))
})

// rewritableBody returns the readable body and how to pack a changed one. The
// Codex endpoint receives zstd.
func rewritableBody(req *http.Request) ([]byte, func([]byte) []byte) {
	plain := func(body []byte) []byte { return body }
	if req.Header.Get("Content-Encoding") != codexRequestContentEncoding {
		return peekRequestBody(req), plain
	}
	if req.GetBody == nil {
		return nil, plain
	}
	reader, err := req.GetBody()
	if err != nil {
		return nil, plain
	}
	defer func() { _ = reader.Close() }()
	packed, err := io.ReadAll(reader)
	if err != nil {
		return nil, plain
	}
	decoder, err := rewriteZstdDecoder()
	if err != nil {
		return nil, plain
	}
	encoder, err := codexRequestZstdEncoder()
	if err != nil {
		return nil, plain
	}
	body, err := decoder.DecodeAll(packed, nil)
	if err != nil {
		return nil, plain
	}
	return body, func(body []byte) []byte { return encoder.EncodeAll(body, make([]byte, 0, len(body)/4)) }
}

// rewriteUpstreamEvent changes the parameters of one WebSocket request. Its
// headers belong to the connection, which later turns and requests share, so
// header changes do not apply.
func rewriteUpstreamEvent(ctx context.Context, account *Account, address string, payload []byte) []byte {
	rewrite := requestRewriteFrom(ctx)
	if event := gjson.GetBytes(payload, "type").String(); rewrite == nil || account == nil || event != "" && event != "response.create" {
		return payload
	}
	target, err := url.Parse(address)
	if err != nil {
		return payload
	}
	return rewrite.body(rewrite.matching(ctx, target, gjson.GetBytes(payload, "model").String(), account.ID), payload)
}

func rewriteUpstreamValue(ctx context.Context, account *Account, address string, value any) any {
	if requestRewriteFrom(ctx) == nil {
		return value
	}
	raw, ok := value.(openAIWSPreparedJSON)
	if !ok {
		encoded, err := json.Marshal(value)
		if err != nil {
			return value
		}
		raw = encoded
	}
	next := rewriteUpstreamEvent(ctx, account, address, raw)
	if bytes.Equal(next, raw) {
		return value
	}
	return openAIWSPreparedJSON(next)
}

// copyRequestRewrite lets the usage record see what was sent.
func copyRequestRewrite(from, to context.Context) context.Context {
	if rewrite := requestRewriteFrom(from); rewrite != nil {
		return context.WithValue(to, requestRewriteCtxKey{}, rewrite)
	}
	return to
}

// sentServiceTier returns the tier that really went upstream: what a rule set,
// or else what the gateway had prepared.
func sentServiceTier(ctx context.Context, prepared *string) *string {
	if rewrite := requestRewriteFrom(ctx); rewrite != nil {
		if sent := rewrite.sent.Load(); sent != nil && sent.tier != nil {
			if *sent.tier == "" {
				return nil
			}
			return sent.tier
		}
	}
	return prepared
}

// sentAnthropicTier is sentServiceTier for Anthropic, whose fast mode is the
// parameter "speed".
func sentAnthropicTier(ctx context.Context, account *Account, model string, prepared *string) *string {
	if rewrite := requestRewriteFrom(ctx); rewrite != nil {
		if sent := rewrite.sent.Load(); sent != nil && sent.speed != nil {
			return anthropicSpeedServiceTier(account, *sent.speed, model)
		}
	}
	return prepared
}

// RequestRewritePreview is a customer request to try rules on.
type RequestRewritePreview struct {
	Rules   []RequestRewriteRule `json:"rules"`
	Headers map[string]string    `json:"headers"`
	Body    json.RawMessage      `json:"body"`
	Host    string               `json:"host"`
	Account int64                `json:"account"`
	Group   int64                `json:"group"`
}

type RequestRewriteResult struct {
	Matched []string          `json:"matched"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body,omitempty"`
}

// PreviewRequestRewrites shows what the rules make of a request. It takes the
// request as if the gateway sent it on in the customer's format.
func PreviewRequestRewrites(in RequestRewritePreview) (*RequestRewriteResult, error) {
	rules, err := compileRequestRewrites(in.Rules)
	if err != nil {
		return nil, err
	}
	if len(in.Body) > 0 && !gjson.ParseBytes(in.Body).IsObject() {
		return nil, invalidCatalog("Paste the request body as a JSON object.")
	}
	header := make(http.Header, len(in.Headers))
	for name, value := range in.Headers {
		header.Set(name, value)
	}
	ctx := WithHeaderOverrideRequestScope(context.Background(), 0, 0, &in.Group)
	rewrite := requestRewriteFrom(withRequestRewrite(ctx, rules, header, in.Body))
	out := &RequestRewriteResult{Matched: []string{}, Headers: map[string]string{}, Body: in.Body}
	if rewrite == nil {
		return out, nil
	}
	host, ok := normalizeRewriteHost(in.Host)
	if !ok && strings.TrimSpace(in.Host) != "" {
		return nil, invalidCatalog("Enter the upstream address as a host name, such as api.example.com.")
	}
	matching := rewrite.matching(ctx, &url.URL{Host: host}, gjson.GetBytes(in.Body, "model").String(), in.Account)
	for _, rule := range matching {
		out.Matched = append(out.Matched, rule.Name)
	}
	out.Body = rewrite.body(matching, in.Body)
	sent := make(http.Header)
	rewrite.headers(matching, sent)
	for name := range sent {
		out.Headers[name] = strings.Join(sent[name], ", ")
	}
	return out, nil
}
