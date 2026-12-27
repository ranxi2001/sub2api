package service

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/gin-gonic/gin"
)

const (
	// APIFormatOpenAIImages joins the text protocols (chat_completions,
	// responses, anthropic, gemini) as a client or upstream API format.
	APIFormatOpenAIImages = "openai_images"
	// APIFormatSame keeps the client's format: no conversion.
	APIFormatSame = "same"

	// AccountExtraUpstreamRoutes holds an account's []UpstreamRoute.
	AccountExtraUpstreamRoutes = "upstream_routes"

	maxUpstreamRoutes      = 64
	maxUpstreamRouteModels = 200
)

// APIFormats lists the formats a customer can call, in display order.
var APIFormats = []string{
	APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic, APIProtocolGemini, APIFormatOpenAIImages,
}

// Credential styles of a route. Empty means the usual one of the upstream format.
const (
	upstreamAuthBearer  = "bearer"
	upstreamAuthXAPIKey = "x-api-key"
	upstreamAuthGoogle  = "x-goog-api-key"
	upstreamAuthAPIKey  = "api-key"
	upstreamAuthQuery   = "query"
)

// UpstreamRoute sends requests of some client formats and models to one
// upstream format. Routes are tried in order and the first match wins. Requests
// without a match keep the account's ordinary behavior.
type UpstreamRoute struct {
	// From lists client formats; empty means all.
	From []string `json:"from,omitempty"`
	// Models lists names with optional * wildcards; empty means all.
	Models []string `json:"models,omitempty"`
	// To is the upstream format, or "same".
	To string `json:"to"`
	// URL replaces the standard address: a path under the base URL or a full
	// URL. {model} becomes the upstream model name.
	URL string `json:"url,omitempty"`
	// Auth replaces the standard way to send the key.
	Auth string `json:"auth,omitempty"`

	model string // upstream model of the matched request
	base  string // base URL without its version segment
}

// NormalizeAPIFormats validates a group's list of client formats. A list with
// every format means the same as an empty one: no restriction.
func NormalizeAPIFormats(formats []string) ([]string, error) {
	for _, format := range formats {
		if !slices.Contains(APIFormats, format) {
			return nil, infraerrors.BadRequest("INVALID_API_FORMATS", fmt.Sprintf("unknown API format %q", format))
		}
	}
	out := slices.DeleteFunc(slices.Clone(APIFormats), func(format string) bool { return !slices.Contains(formats, format) })
	if len(out) == len(APIFormats) {
		out = nil
	}
	return out, nil
}

// AcceptsAPIFormat reports whether customers of the group may call a format.
func (g *Group) AcceptsAPIFormat(format string) bool {
	return g == nil || len(g.APIFormats) == 0 || slices.Contains(g.APIFormats, format)
}

func parseUpstreamRoutes(raw any) ([]UpstreamRoute, error) {
	if raw == nil {
		return nil, nil
	}
	if routes, ok := raw.([]UpstreamRoute); ok {
		return routes, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var routes []UpstreamRoute
	if err := json.Unmarshal(data, &routes); err != nil {
		return nil, err
	}
	return routes, nil
}

func platformAcceptsUpstreamRoutes(platform, accountType string) bool {
	return accountType == AccountTypeAPIKey &&
		(platform == PlatformOpenAI || platform == PlatformAnthropic || platform == PlatformGemini)
}

// NormalizeUpstreamRoutes validates the setting inside extra and stores its
// canonical form. An empty list removes the setting.
func NormalizeUpstreamRoutes(platform, accountType string, credentials, extra map[string]any) error {
	raw, exists := extra[AccountExtraUpstreamRoutes]
	if !exists {
		return nil
	}
	invalid := func(format string, args ...any) error {
		return infraerrors.BadRequest("INVALID_UPSTREAM_ROUTES", fmt.Sprintf(format, args...))
	}
	routes, err := parseUpstreamRoutes(raw)
	if err != nil {
		return invalid("upstream_routes must be a list of routes")
	}
	if len(routes) == 0 {
		// Keep the key: a merge update could not remove the old list otherwise.
		extra[AccountExtraUpstreamRoutes] = []any{}
		return nil
	}
	if !platformAcceptsUpstreamRoutes(platform, accountType) {
		return invalid("upstream_routes requires an OpenAI, Anthropic or Gemini API key account")
	}
	if len(routes) > maxUpstreamRoutes {
		return invalid("upstream_routes accepts at most %d routes", maxUpstreamRoutes)
	}
	hasBase := accountHasBaseURL(platform, credentials)
	for i := range routes {
		route := &routes[i]
		for _, from := range route.From {
			if !slices.Contains(APIFormats, from) {
				return invalid("route %d: unknown client format %q", i+1, from)
			}
		}
		if route.To != APIFormatSame && !slices.Contains(APIFormats, route.To) {
			return invalid("route %d: unknown upstream format %q", i+1, route.To)
		}
		if !slices.ContainsFunc(formatsOrAll(route.From), func(from string) bool {
			return convertsAPIFormat(from, route.target(from), true) || convertsAPIFormat(from, route.target(from), false)
		}) {
			return invalid("route %d: %s requests cannot be converted to %s", i+1, strings.Join(route.From, ", "), route.To)
		}
		if len(route.Models) > maxUpstreamRouteModels {
			return invalid("route %d: at most %d models", i+1, maxUpstreamRouteModels)
		}
		models := make([]string, 0, len(route.Models))
		for _, model := range route.Models {
			if model = strings.TrimSpace(model); model != "" && !slices.Contains(models, model) {
				models = append(models, model)
			}
		}
		route.Models = models
		if route.URL = strings.TrimSpace(route.URL); route.URL != "" {
			if err := validateUpstreamRouteURL(route.URL); err != nil {
				return invalid("route %d: %s", i+1, err.Error())
			}
		}
		switch route.Auth = strings.TrimSpace(route.Auth); route.Auth {
		case "", upstreamAuthBearer, upstreamAuthXAPIKey, upstreamAuthGoogle, upstreamAuthAPIKey, upstreamAuthQuery:
		default:
			return invalid("route %d: unknown auth style %q", i+1, route.Auth)
		}
		if !hasBase && !strings.HasPrefix(route.URL, "http") && !officialUpstreamServes(platform, route.To) {
			return invalid("route %d: set the account's base URL first, the official address does not offer this format", i+1)
		}
	}
	data, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	var canonical []any
	if err := json.Unmarshal(data, &canonical); err != nil {
		return err
	}
	extra[AccountExtraUpstreamRoutes] = canonical
	return nil
}

func formatsOrAll(formats []string) []string {
	if len(formats) == 0 {
		return APIFormats
	}
	return formats
}

func officialUpstreamServes(platform, format string) bool {
	switch format {
	case APIFormatSame:
		return true
	case APIProtocolAnthropic:
		return platform == PlatformAnthropic
	case APIProtocolGemini:
		return platform == PlatformGemini
	default:
		return platform == PlatformOpenAI
	}
}

func accountHasBaseURL(platform string, credentials map[string]any) bool {
	if base, _ := credentials["base_url"].(string); strings.TrimSpace(base) != "" {
		return true
	}
	bases, _ := credentials["api_base_urls"].(map[string]any)
	for _, value := range bases {
		if base, _ := value.(string); platform == PlatformGemini && strings.TrimSpace(base) != "" {
			return true
		}
	}
	return false
}

func validateUpstreamRouteURL(raw string) error {
	const placeholder = "model-placeholder"
	u, err := url.Parse(strings.ReplaceAll(raw, "{model}", placeholder))
	if err != nil {
		return fmt.Errorf("invalid address")
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		if u.Fragment != "" || strings.Contains(u.Path, "..") {
			return fmt.Errorf("invalid path")
		}
		return nil
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Fragment != "" || strings.Contains(u.Host, placeholder) || strings.Contains(raw, "..") {
		return fmt.Errorf("the address must start with / or be an HTTP(S) URL without credentials")
	}
	return nil
}

// convertsAPIFormat reports whether the gateway can answer a client format from
// an upstream format. Pictures only travel between the Images API and Gemini.
func convertsAPIFormat(from, to string, image bool) bool {
	if from == to {
		return true
	}
	if from == APIFormatOpenAIImages {
		return to == APIProtocolGemini
	}
	if from == APIProtocolGemini && image {
		return to == APIFormatOpenAIImages
	}
	return to != APIFormatOpenAIImages
}

func (r *UpstreamRoute) target(from string) string {
	if r.To == APIFormatSame {
		return from
	}
	return r.To
}

func (r *UpstreamRoute) matches(from string, image bool, models ...string) bool {
	if len(r.From) > 0 && !slices.Contains(r.From, from) {
		return false
	}
	if len(r.Models) > 0 && !slices.ContainsFunc(r.Models, func(pattern string) bool {
		return slices.ContainsFunc(models, func(model string) bool { return matchModelWildcard(pattern, model) })
	}) {
		return false
	}
	return convertsAPIFormat(from, r.target(from), image)
}

// matchModelWildcard compares case-insensitively; * matches any run of characters.
func matchModelWildcard(pattern, model string) bool {
	pattern, model = strings.ToLower(pattern), strings.ToLower(model)
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == model
	}
	rest, ok := strings.CutPrefix(model, parts[0])
	if !ok {
		return false
	}
	last := parts[len(parts)-1]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, part)
		if i < 0 {
			return false
		}
		rest = rest[i+len(part):]
	}
	return strings.HasSuffix(rest, last)
}

// ---- Request scope ----

type clientAPIRequestKey struct{}

// clientAPIRequest belongs to one customer request.
type clientAPIRequest struct {
	format string
	// endpoint is what the latest routed attempt called upstream. The route is
	// applied below the forwarders, whose own records name the format they built.
	endpoint atomic.Pointer[string]
}

// WithClientAPIFormat records the format the customer called. Bridges between
// handlers change the body, never this value.
func WithClientAPIFormat(ctx context.Context, format string) context.Context {
	return context.WithValue(ctx, clientAPIRequestKey{}, &clientAPIRequest{format: format})
}

func clientAPIRequestFrom(ctx context.Context) *clientAPIRequest {
	if ctx == nil {
		return nil
	}
	request, _ := ctx.Value(clientAPIRequestKey{}).(*clientAPIRequest)
	return request
}

func clientAPIFormat(ctx context.Context, fallback string) string {
	if request := clientAPIRequestFrom(ctx); request != nil && request.format != "" {
		return request.format
	}
	return fallback
}

// RoutedUpstreamEndpoint returns the endpoint the latest attempt called along an
// account route, or "" when no route applied.
func RoutedUpstreamEndpoint(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	if request := clientAPIRequestFrom(c.Request.Context()); request != nil {
		if endpoint := request.endpoint.Load(); endpoint != nil {
			return *endpoint
		}
	}
	return ""
}

func clearRoutedUpstreamEndpoint(c *gin.Context) {
	if c == nil || c.Request == nil {
		return
	}
	if request := clientAPIRequestFrom(c.Request.Context()); request != nil {
		request.endpoint.Store(nil)
	}
}

// recordRoutedUpstreamEndpoint expects the standard address, before a custom one
// replaces it. Usage statistics group by this value, so it holds no model name.
func recordRoutedUpstreamEndpoint(req *http.Request) {
	request := clientAPIRequestFrom(req.Context())
	if request == nil {
		return
	}
	if strings.Contains(req.URL.Path, "/v1beta/models/") {
		endpoint := "/v1beta/models"
		request.endpoint.Store(&endpoint)
		return
	}
	for _, path := range []string{"/chat/completions", "/responses", "/messages", "/images/generations", "/images/edits"} {
		if strings.HasSuffix(req.URL.Path, path) {
			endpoint := "/v1" + path
			request.endpoint.Store(&endpoint)
			return
		}
	}
}

// withUpstreamRoute returns a request-local copy of the account bound to its
// matching route, or the account itself. inbound is the protocol of the calling
// entry point and applies when the context does not carry the client's format.
func (a *Account) withUpstreamRoute(ctx context.Context, inbound, model string, image bool) *Account {
	if a == nil || a.upstreamRoute != nil || a.Extra[AccountExtraUpstreamRoutes] == nil ||
		!platformAcceptsUpstreamRoutes(a.Platform, a.Type) || a.gatewayProtocolSource != nil ||
		a.HasManagedOpenAIConnections() || a.IsSIWCEnabled() || a.IsCopilotSDKEnabled() {
		return a
	}
	routes, err := parseUpstreamRoutes(a.Extra[AccountExtraUpstreamRoutes])
	if err != nil {
		return a
	}
	from := clientAPIFormat(ctx, inbound)
	view := *a // Mapping caches are mutable: resolve on the copy.
	mapped := view.GetMappedModel(model)
	for _, route := range routes {
		if route.matches(from, image || from == APIFormatOpenAIImages, model, mapped) {
			route.To, route.model = route.target(from), mapped
			return a.bindUpstreamRoute(route)
		}
	}
	return a
}

func (a *Account) bindUpstreamRoute(route UpstreamRoute) *Account {
	view := *a
	base := a.upstreamRouteBaseURL(&route)
	route.base = trimAPIVersion(base)
	view.upstreamRoute = &route
	if view.upstreamModelProtocolSource == nil {
		view.upstreamModelProtocolSource = a
	}
	if base != strings.TrimSpace(a.GetCredential("base_url")) {
		view.Credentials = withMapValue(a.Credentials, "base_url", base)
	}
	if a.Platform == PlatformOpenAI {
		mode := openai_compat.ResponsesSupportModeForceChatCompletions
		if route.To == APIProtocolResponses {
			mode = openai_compat.ResponsesSupportModeForceResponses
		}
		view.Extra = withMapValue(a.Extra, openai_compat.ExtraKeyResponsesMode, string(mode))
	}
	return &view
}

// withMapValue copies a map, which may be nil, and sets one value.
func withMapValue(source map[string]any, key string, value any) map[string]any {
	out := make(map[string]any, len(source)+1)
	maps.Copy(out, source)
	out[key] = value
	return out
}

// upstreamRouteBaseURL picks the address for the target format. A version
// segment that belongs to another API family is dropped.
func (a *Account) upstreamRouteBaseURL(route *UpstreamRoute) string {
	base := strings.TrimSpace(a.GetCredential("base_url"))
	if a.Platform == PlatformGemini && a.GetCredential("api_protocol") == APIProtocolAdaptive {
		bases, _ := a.Credentials["api_base_urls"].(map[string]any)
		keys := []string{route.To}
		if route.To == APIFormatOpenAIImages {
			keys = []string{APIProtocolChatCompletions, APIProtocolResponses}
		}
		for _, key := range append(keys, APIFormats...) {
			if value, _ := bases[key].(string); strings.TrimSpace(value) != "" {
				base = strings.TrimSpace(value)
				break
			}
		}
	}
	if base == "" {
		if u, err := url.Parse(route.URL); err == nil && u.Host != "" {
			base = u.Scheme + "://" + u.Host
		}
		return base
	}
	switch route.To {
	case APIProtocolGemini, APIProtocolAnthropic:
		return trimAPIVersion(base)
	default:
		if trimmed, ok := strings.CutSuffix(strings.TrimRight(base, "/"), "/v1beta"); ok {
			return trimmed
		}
	}
	return base
}

// trimAPIVersion drops the version segment so another API's path can follow.
func trimAPIVersion(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	for _, suffix := range []string{"/v1beta/openai", "/v1beta", "/v1"} {
		if trimmed, ok := strings.CutSuffix(base, suffix); ok {
			return trimmed
		}
	}
	return base
}

// routedProtocol is the protocol the OpenAI-side pipelines should produce, or
// "" without a route. Gemini upstreams of other platforms are reached by
// converting Claude Messages when the request is sent (upstream_route_send.go).
func (a *Account) routedProtocol() string {
	if a == nil || a.upstreamRoute == nil {
		return ""
	}
	if a.upstreamRoute.To == APIProtocolGemini && a.Platform != PlatformGemini {
		return APIProtocolAnthropic
	}
	return a.upstreamRoute.To
}

// usesAnthropicUpstreamBridge reports an Anthropic account whose matched route
// leaves the Messages protocol. The OpenAI gateway forwards those requests.
func (a *Account) usesAnthropicUpstreamBridge() bool {
	return a != nil && a.upstreamRoute != nil && a.Platform == PlatformAnthropic && a.upstreamRoute.To != APIProtocolAnthropic
}

// routesImageModel reports whether a route that names the model sends its Images
// requests to an image upstream. Such a route approves the model for that API,
// which otherwise accepts known image model names only.
func (a *Account) routesImageModel(model string) bool {
	if a == nil || !platformAcceptsUpstreamRoutes(a.Platform, a.Type) || a.Extra[AccountExtraUpstreamRoutes] == nil {
		return false
	}
	routes, err := parseUpstreamRoutes(a.Extra[AccountExtraUpstreamRoutes])
	if err != nil {
		return false
	}
	i := slices.IndexFunc(routes, func(route UpstreamRoute) bool { return route.matches(APIFormatOpenAIImages, true, model) })
	return i >= 0 && len(routes[i].Models) > 0 &&
		(routes[i].To == APIProtocolGemini || slices.Contains(routes[i].From, APIFormatOpenAIImages))
}
