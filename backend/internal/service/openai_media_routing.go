package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// The provider may expose client video reads without hosted reads, or return
// video frames while rejecting audio. Learn only the capability it rejected.
type openAIMediaCapability uint8

const (
	mediaAudio openAIMediaCapability = 1 << iota
	mediaClientVideo
	mediaHostedVideo
	mediaSoundtrack
	mediaUpload
)

var ErrOpenAIMediaUnavailable = errors.New("no eligible media route")

const OpenAIMediaUnsupportedReason GatewayFailureReason = "openai_media_unsupported"
const mediaCapabilityTTL = 15 * time.Minute

type mediaRouteKey struct{}
type mediaRoute struct {
	replayable bool
	required   openAIMediaCapability
	cache      *openAIMediaCapabilityCache
	skipped    atomic.Bool
}
type openAIMediaCapabilityCache struct {
	mu    sync.RWMutex
	until map[string]time.Time
}

func mediaCacheKey(a *Account, model string, cap openAIMediaCapability) string {
	return fmt.Sprintf("%d/%s/%d/%s", a.ID, a.AuthConnectionID, cap, model)
}

func (c *openAIMediaCapabilityCache) remember(a *Account, model string, cap openAIMediaCapability) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.until == nil {
		c.until = make(map[string]time.Time)
	}
	key := mediaCacheKey(a, model, cap)
	ensureBindingCapacity(c.until, key, 4096)
	c.until[key] = time.Now().Add(mediaCapabilityTTL)
}

func (s *OpenAIGatewayService) WithOpenAIMediaRequest(ctx context.Context, body []byte) context.Context {
	required := openAIMediaRequirements(body)
	if required == 0 && ctx.Value(mediaRouteKey{}) == nil {
		return ctx
	}
	route := &mediaRoute{required: required, cache: &s.mediaCapabilities}
	if required != 0 {
		route.replayable = openAIWSInitialInputCanReplay(ctx, body, true)
	}
	return context.WithValue(ctx, mediaRouteKey{}, route)
}

func (s *OpenAIGatewayService) WithOpenAIFileUpload(ctx context.Context) context.Context {
	return context.WithValue(ctx, mediaRouteKey{}, &mediaRoute{required: mediaUpload, replayable: true, cache: &s.mediaCapabilities})
}

func mediaRouteAllows(ctx context.Context, a *Account, model string) bool {
	if ctx == nil || a == nil || !a.IsOpenAI() {
		return true
	}
	route, _ := ctx.Value(mediaRouteKey{}).(*mediaRoute)
	if route == nil || route.required == 0 {
		return true
	}
	model = normalizeOpenAIModelForUpstream(a, a.GetMappedModel(model))
	return route.allows(a, model)
}

func (route *mediaRoute) allows(a *Account, model string) bool {
	if route == nil || route.required == 0 {
		return true
	}
	// The account's own setting also covers turns that cannot be replayed.
	// Learned refusals do not: moving those would lose provider-side state.
	if route.required&mediaAudio != 0 && a.IsAudioInputDisabled() {
		route.skipped.Store(true)
		return false
	}
	if !route.replayable {
		return true
	}
	// SIWC validates its hosted-tool list locally before sending.
	if a.IsSIWCEnabled() && route.required&(mediaClientVideo|mediaHostedVideo) != 0 {
		route.skipped.Store(true)
		return false
	}
	// A managed parent can select another connection.
	if a.HasManagedOpenAIConnections() && a.AuthConnectionID == "" {
		return true
	}
	route.cache.mu.RLock()
	defer route.cache.mu.RUnlock()
	if len(route.cache.until) == 0 {
		return true
	}
	for cap := mediaAudio; cap <= mediaUpload; cap <<= 1 {
		if route.required&cap == 0 {
			continue
		}
		if cap == mediaUpload {
			model = ""
		}
		if time.Now().Before(route.cache.until[mediaCacheKey(a, model, cap)]) {
			route.skipped.Store(true)
			return false
		}
	}
	return true
}

func openAIMediaRouteExcluded(ctx context.Context) bool {
	r, _ := ctx.Value(mediaRouteKey{}).(*mediaRoute)
	return r != nil && r.skipped.Load()
}

func openAIMediaRequirements(body []byte) openAIMediaCapability {
	if !bytes.Contains(body, []byte("video_")) && !bytes.Contains(body, []byte("input_audio")) && !JSONMayEscapePlainASCII(body) {
		return 0
	}
	root := parseRawJSONView(body)
	var required openAIMediaCapability
	visit := func(item gjson.Result) {
		switch item.Get("type").String() {
		case "input_audio":
			required |= mediaAudio
		case "video_read", "input_video_reference", "video_metadata_call", "video_metadata_call_output", "video_read_call", "video_read_call_output":
			if item.Get("execution").String() == "server" || item.Get("file_id").Str != "" {
				required |= mediaHostedVideo
			} else {
				required |= mediaClientVideo
			}
			if item.Get("type").Str == "video_read_call_output" && item.Get("output.audio.audio_url").Str != "" {
				required |= mediaSoundtrack
			}
		}
	}
	eachFilePart(root.Get("tools"), visit)
	for _, field := range []string{"input", "messages"} {
		eachFilePart(root.Get(field), func(item gjson.Result) {
			visit(item)
			eachFilePart(item.Get("content"), visit)
			eachFilePart(item.Get("output"), visit)
		})
	}
	if required&mediaAudio == 0 && chatMessagesHaveAudio(root) {
		required |= mediaAudio
	}
	return required
}

// Some relays route every multipart upload through a model dispatcher. Files
// accepts a purpose and a file, so this particular rejection is account-local.
var fileUploadRequestIDSuffix = regexp.MustCompile(` \(request id: [A-Za-z0-9_-]{1,160}\)$`)

func openAIFileCreateUnsupported(status int, body []byte) bool {
	switch status {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return true
	case http.StatusBadRequest:
		if !gjson.ValidBytes(body) {
			return false
		}
		message := strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "error.message").Str))
		message = fileUploadRequestIDSuffix.ReplaceAllString(message, "")
		switch message {
		case "未指定模型名称，模型名称不能为空", "model name is required", "model name cannot be empty":
			return true
		}
	}
	return false
}

func mediaRejection(status int, payload []byte, required openAIMediaCapability) openAIMediaCapability {
	if status != http.StatusBadRequest || required == 0 || !gjson.ValidBytes(payload) {
		return 0
	}
	e := gjson.GetBytes(payload, "error")
	if !e.IsObject() {
		e = gjson.GetBytes(payload, "response.error")
	}
	switch e.Get("code").Str {
	case "", "invalid_request_error", "unsupported_value", "unsupported_tool", "unsupported_tool_type", "unsupported_content_type":
	case "invalid_value":
		// Codex may reject a valid input_audio part using the same generic code
		// as a malformed recording. Only learn the explicit model-level refusal.
		if e.Get("type").Str != "invalid_request_error" || e.Get("param").Str != "input" ||
			!strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(e.Get("message").Str), "."), "Audio input is not supported by this model") {
			return 0
		}
		return required & mediaAudio
	default:
		return 0
	}
	kind := e.Get("type").Str
	if kind != "" && kind != "invalid_request_error" {
		return 0
	}
	msg := e.Get("message").Str
	if msg == "" {
		msg = gjson.GetBytes(payload, "detail").Str
	}
	switch strings.TrimSuffix(strings.ToLower(strings.TrimSpace(msg)), ".") {
	case "unsupported tool type: video_read", "this route does not support video_read":
		video := required & (mediaClientVideo | mediaHostedVideo)
		if video == mediaClientVideo || video == mediaHostedVideo {
			return video
		}
	case "unsupported content type: input_audio", "this route does not support input_audio":
		return required & mediaAudio
	case "user subscription sharing supports text, image, and file input. remove unsupported content or use an api key instead":
		if required == mediaAudio {
			return mediaAudio
		}
	case "this route does not support video audio", "video audio is not supported":
		return required & mediaSoundtrack
	}
	return 0
}

func (s *OpenAIGatewayService) mediaFailover(ctx context.Context, c *gin.Context, a *Account, model string, cap openAIMediaCapability, status int, headers http.Header, retry bool) *UpstreamFailoverError {
	s.mediaCapabilities.remember(a, model, cap)
	names := map[openAIMediaCapability]string{mediaAudio: "input_audio", mediaClientVideo: "client video_read", mediaHostedVideo: "server video_read", mediaSoundtrack: "video audio", mediaUpload: "POST /v1/files"}
	msg := "The upstream route does not support " + names[cap]
	action := NextAccountStop
	if retry && !isControlledExperiment(ctx) && !OpenAIAgentRecoveryNoReplay(ctx) && ctx.Err() == nil {
		action = NextAccountRetry
	}
	kind := "http_error"
	if action == NextAccountRetry {
		kind = "failover"
	}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{AccountID: a.ID, AccountName: a.Name, Platform: a.Platform, UpstreamStatusCode: status, UpstreamRequestID: headers.Get("x-request-id"), Kind: kind, Reason: string(OpenAIMediaUnsupportedReason), Message: msg})
	return &UpstreamFailoverError{Stage: GatewayFailureStageRequestCompatibility, Reason: OpenAIMediaUnsupportedReason, Scope: GatewayFailureScopeRequest, NextAccountAction: action, StatusCode: status, ClientStatusCode: http.StatusBadRequest, ClientMessage: msg, ResponseHeaders: headers}
}

func mediaStreamHasUsage(usage *OpenAIUsage) bool {
	return openAIUsageHasTokens(usage) || (usage != nil && (usage.ImageCacheReadTokens > 0 ||
		usage.CacheCreation5mTokens > 0 || usage.CacheCreation1hTokens > 0 ||
		usage.CacheCreation30mInputTokens > 0 || usage.CacheCreation12hInputTokens > 0))
}

// A generic failure wrapper must not bypass the media replay guards after
// an upstream has already started producing output or charging the request.
func mediaStreamReplayBlocked(ctx context.Context, usage *OpenAIUsage, semanticOutput bool) bool {
	route, _ := ctx.Value(mediaRouteKey{}).(*mediaRoute)
	return route != nil && route.required != 0 && (!route.replayable || semanticOutput || mediaStreamHasUsage(usage))
}

// Some relays wrap a specific error in a second, generic failure event.
// Prefer the terminal in all other cases, especially explicit capacity errors.
// The caller must have checked for committed output and usage on both events.
func mediaFailurePayload(terminal, previous []byte) []byte {
	if len(previous) != 0 && gjson.GetBytes(terminal, "response.error.code").Str == "upstream_error" &&
		gjson.GetBytes(terminal, "response.error.message").Str == "Upstream request failed" {
		for _, field := range gjson.GetManyBytes(terminal, openAIStreamErrorStatusPaths...) {
			if field.Exists() && field.Int() != http.StatusBadRequest {
				return terminal
			}
		}
		return previous
	}
	return terminal
}

// Stream transports carry a terminal error inside an otherwise successful HTTP
// response. A failure after output/usage cannot be replayed.
func (s *OpenAIGatewayService) observeMediaEvent(ctx context.Context, c *gin.Context, a *Account, model string, headers http.Header, event []byte, retry bool) *UpstreamFailoverError {
	route, _ := ctx.Value(mediaRouteKey{}).(*mediaRoute)
	if route == nil || a == nil || !a.IsOpenAI() {
		return nil
	}
	status := openAIWSRejectedFieldRetryHTTPStatus(event)
	if inner := gjson.GetBytes(event, "response.error"); inner.IsObject() && !gjson.GetBytes(event, "error").IsObject() && !gjson.GetBytes(event, "status_code").Exists() && !gjson.GetBytes(event, "status").Exists() {
		status = openAIWSErrorHTTPStatusFromRaw(inner.Get("code").Str, inner.Get("type").Str)
	}
	cap := mediaRejection(status, event, route.required)
	if cap == 0 {
		return nil
	}
	return s.mediaFailover(ctx, c, a, model, cap, status, headers, retry && route.replayable)
}

func (s *OpenAIGatewayService) observeMediaRejection(ctx context.Context, c *gin.Context, a *Account, body []byte, status int, headers http.Header, errBody []byte, retry bool) *UpstreamFailoverError {
	if a == nil || !a.IsOpenAI() || status != http.StatusBadRequest {
		return nil
	}
	cap := mediaRejection(status, errBody, openAIMediaRequirements(body))
	if cap == 0 {
		return nil
	}
	// A file, previous response, or already delivered tool result belongs to
	// its original provider. Only a self-contained initial turn may move.
	root := parseRawJSONView(body)
	retry = retry && openAIWSInitialInputCanReplay(ctx, body, true)
	return s.mediaFailover(ctx, c, a, root.Get("model").Str, cap, status, headers, retry)
}
