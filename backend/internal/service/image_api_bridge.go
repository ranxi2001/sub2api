package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/imagebridge"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	// MaxBridgedImages caps n. Gemini returns one picture per call, so a larger
	// number would keep the client waiting for minutes.
	MaxBridgedImages = 4
	// maxBridgedReferences is the most input pictures a Gemini image model takes.
	maxBridgedReferences = 14
)

// NativeImageAPIFormat returns the image API a platform's handler speaks, or ""
// when it has none.
func NativeImageAPIFormat(platform string) string {
	switch platform {
	case PlatformOpenAI, PlatformGrok:
		return APIFormatOpenAIImages
	case PlatformGemini, PlatformAntigravity:
		return APIProtocolGemini
	}
	return ""
}

// ---- Gemini accounts whose upstream speaks the OpenAI Images API ----

func isBridgeableGeminiImageRequest(body []byte, models ...string) bool {
	return isGeminiImageGenerationIntent(body, models...) || slices.ContainsFunc(models, isOpenAIImageGenerationModel)
}

// doGeminiUpstream sends a native Gemini request along the account's route. For
// Images upstreams it converts the finished request, so retries, failover,
// image counting and billing keep seeing Gemini traffic.
func (s *GeminiMessagesCompatService) doGeminiUpstream(c *gin.Context, account *Account, req *http.Request, mappedModel, proxyURL string) (*http.Response, error) {
	send := func(r *http.Request) (*http.Response, error) {
		return s.httpUpstream.Do(r, proxyURL, account.ID, account.Concurrency)
	}
	generates := strings.HasSuffix(req.URL.Path, ":generateContent") || strings.HasSuffix(req.URL.Path, ":streamGenerateContent")
	if account.upstreamRoute == nil || account.upstreamRoute.To != APIFormatOpenAIImages || !generates {
		return sendUpstreamRoute(account, req, s.cfg, s.validateUpstreamBaseURL, send)
	}
	ctx := req.Context()
	body, err := requestBodyBytes(req)
	if err != nil {
		return nil, err
	}
	bridged, err := imagebridge.ParseGemini(mappedModel, body)
	if err != nil {
		return syntheticResponse(http.StatusBadRequest, nil, googleErrorBody(http.StatusBadRequest, err.Error())), nil
	}
	path, contentType, payload, err := bridged.OpenAIBody()
	if err != nil {
		return syntheticResponse(http.StatusBadRequest, nil, googleErrorBody(http.StatusBadRequest, err.Error())), nil
	}
	base, err := s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return nil, err
	}
	if s.upstreamBridge != nil {
		ctx = s.upstreamBridge.withOpenAIImageResponseHeaderTimeout(ctx, c)
	}
	imagesReq, err := http.NewRequestWithContext(ctx, http.MethodPost, buildOpenAIImagesURL(base, path), bytes.NewReader(payload)) //nolint:gosec // G704: the base URL passed the upstream address check
	if err != nil {
		return nil, err
	}
	imagesReq.Header.Set("Content-Type", contentType)
	imagesReq.Header.Set("Authorization", "Bearer "+account.GetCredential("api_key"))
	SetActualOpenAIUpstreamEndpoint(c, path)

	resp, err := sendUpstreamRoute(account, imagesReq, s.cfg, s.validateUpstreamBaseURL, send)
	if err != nil {
		return nil, err
	}
	return s.geminiResponseFromImages(ctx, account, resp, mappedModel, strings.HasSuffix(req.URL.Path, ":streamGenerateContent"))
}

func (s *GeminiMessagesCompatService) geminiResponseFromImages(ctx context.Context, account *Account, resp *http.Response, model string, stream bool) (*http.Response, error) {
	defer func() { _ = resp.Body.Close() }()
	body, err := readLimitedBody(resp.Body, resolveUpstreamResponseReadLimit(s.cfg))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= http.StatusBadRequest || (gjson.GetBytes(body, "error").Exists() && !gjson.GetBytes(body, "data.0").Exists()) {
		status := resp.StatusCode
		if status < http.StatusBadRequest {
			status = http.StatusBadGateway
		}
		return syntheticResponse(status, resp.Header, googleErrorBody(status, openAIErrorMessage(body))), nil
	}
	result, err := imagebridge.ParseOpenAIResponse(body)
	if err != nil {
		return syntheticResponse(http.StatusBadGateway, resp.Header, googleErrorBody(http.StatusBadGateway, err.Error())), nil
	}
	s.upstreamBridge.inlineBridgedImages(ctx, account, &result)
	converted, err := result.GeminiJSON(model)
	if err != nil {
		return nil, err
	}
	out := syntheticResponse(http.StatusOK, resp.Header, converted)
	if stream {
		out = syntheticResponse(http.StatusOK, resp.Header, slices.Concat([]byte("data: "), converted, []byte("\r\n\r\n")))
		out.Header.Set("Content-Type", "text/event-stream; charset=utf-8")
	}
	return out, nil
}

// inlineBridgedImages downloads linked pictures, because Gemini clients read
// inlineData. A picture that cannot be fetched keeps its link.
func (s *OpenAIGatewayService) inlineBridgedImages(ctx context.Context, account *Account, result *imagebridge.Result) {
	if s == nil {
		return
	}
	for i := range result.Images {
		if result.Images[i].Data != "" || result.Images[i].URL == "" {
			continue
		}
		if encoded, err := s.fetchOpenAIImageURLBase64(ctx, account, result.Images[i].URL); err == nil {
			if image, ok := imagebridge.ParseDataURL("data:;base64," + encoded); ok {
				result.Images[i].Image = image
			}
		}
	}
}

// ---- OpenAI accounts whose upstream speaks Gemini generateContent ----

// openAIImagesViaGemini returns the first upstream request and a function that
// sends it, once per picture, and answers in the Images format.
func (s *OpenAIGatewayService) openAIImagesViaGemini(ctx context.Context, account *Account, parsed *OpenAIImagesRequest, model, token, proxyURL string) (*http.Request, func() (*http.Response, error), error) {
	bridged, err := s.BridgedImageRequest(ctx, account, parsed)
	if err != nil {
		return nil, nil, &OpenAIImagesModelError{Model: model, Reason: err.Error()}
	}
	bridged.Model = model
	payload, err := bridged.GeminiBody()
	if err != nil {
		return nil, nil, &OpenAIImagesModelError{Model: model, Reason: err.Error()}
	}
	base, err := s.validateUpstreamBaseURL(trimAPIVersion(account.GetOpenAIBaseURL()))
	if err != nil {
		return nil, nil, err
	}
	target, err := buildGeminiAIStudioModelActionURL(base, model, "generateContent", false)
	if err != nil {
		return nil, nil, err
	}
	build := func() (*http.Request, error) {
		req, buildErr := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
		if buildErr != nil {
			return nil, buildErr
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-goog-api-key", token)
		account.ApplyHeaderOverridesWithContext(ctx, req.Header)
		return req, nil
	}
	first, err := build()
	if err != nil {
		return nil, nil, err
	}
	send := func() (*http.Response, error) {
		var merged imagebridge.Result
		var header http.Header
		for i := range bridged.N {
			req := first
			if i > 0 {
				if req, err = build(); err != nil {
					break
				}
			}
			resp, sendErr := s.doOpenAIUpstream(req, proxyURL, account)
			if sendErr != nil {
				if len(merged.Images) == 0 {
					return nil, sendErr
				}
				break
			}
			result, failed, readErr := s.readGeminiImage(resp)
			if readErr != nil || failed != nil {
				if len(merged.Images) == 0 {
					return failed, readErr
				}
				break // Return the pictures that are already paid for.
			}
			if header == nil {
				header = resp.Header
			}
			merged.Append(result)
		}
		return openAIImagesResponse(header, merged, parsed)
	}
	return first, send, nil
}

// readGeminiImage returns the picture, or the failure as an Images error response.
func (s *OpenAIGatewayService) readGeminiImage(resp *http.Response) (imagebridge.Result, *http.Response, error) {
	defer func() { _ = resp.Body.Close() }()
	body, err := readLimitedBody(resp.Body, resolveUpstreamResponseReadLimit(s.cfg))
	if err != nil {
		return imagebridge.Result{}, nil, err
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return imagebridge.Result{}, syntheticResponse(resp.StatusCode, resp.Header, openAIImagesErrorBody(resp.StatusCode, "", openAIErrorMessage(body))), nil
	}
	result, err := imagebridge.ParseGeminiResponse(body)
	var none *imagebridge.NoImageError
	if errors.As(err, &none) {
		status, body := BridgedNoImageError(none)
		return result, syntheticResponse(status, resp.Header, body), nil
	}
	return result, nil, err
}

func openAIImagesResponse(header http.Header, result imagebridge.Result, parsed *OpenAIImagesRequest) (*http.Response, error) {
	now := time.Now().Unix()
	if parsed.Stream {
		events, err := result.OpenAIEvents(now, parsed.IsEdits())
		if err != nil {
			return nil, err
		}
		out := syntheticResponse(http.StatusOK, header, events)
		out.Header.Set("Content-Type", "text/event-stream; charset=utf-8")
		return out, nil
	}
	body, err := result.OpenAIJSON(now, parsed.ResponseFormat == "url")
	if err != nil {
		return nil, err
	}
	return syntheticResponse(http.StatusOK, header, body), nil
}

// ---- Shared request handling ----

// ParseBridgedImagesRequest reads an Images request for a group whose native
// image API is Gemini. The group's own model rules apply later, so the OpenAI
// model family checks do not run here.
func (s *OpenAIGatewayService) ParseBridgedImagesRequest(c *gin.Context, body []byte) (*OpenAIImagesRequest, error) {
	parsed, err := parseOpenAIImagesBody(c, body)
	if err != nil {
		return nil, err
	}
	if parsed.Model = strings.TrimSpace(parsed.Model); parsed.Model == "" {
		return nil, errors.New("model is required")
	}
	return parsed, nil
}

// BridgedImageRequest converts a parsed Images request. Options that Gemini has
// no counterpart for are refused when ignoring them would change the picture.
func (s *OpenAIGatewayService) BridgedImageRequest(ctx context.Context, account *Account, parsed *OpenAIImagesRequest) (imagebridge.Request, error) {
	request := imagebridge.Request{Model: parsed.Model, Prompt: parsed.Prompt, N: max(1, parsed.N)}
	switch {
	case strings.TrimSpace(parsed.Prompt) == "":
		return request, errors.New("prompt is required")
	case parsed.HasMask || parsed.MaskUpload != nil:
		return request, errors.New("mask is not supported by this model: describe the area to change in the prompt")
	case parsed.SVG != nil || parsed.MarkupImageURL != "" || parsed.MarkupUpload != nil:
		return request, errors.New("svg and markup are not supported by this model")
	case strings.EqualFold(parsed.Background, "transparent"):
		return request, errors.New("a transparent background is not supported by this model")
	case len(parsed.Uploads)+len(parsed.InputImageURLs) > maxBridgedReferences:
		return request, fmt.Errorf("at most %d reference images are supported", maxBridgedReferences)
	case request.N > MaxBridgedImages:
		return request, fmt.Errorf("n must be between 1 and %d for this model", MaxBridgedImages)
	}
	var err error
	if request.AspectRatio, request.Resolution, err = imagebridge.ParseSize(parsed.Size); err != nil {
		return request, err
	}
	// Images clients commonly send these two extensions for Gemini models.
	if !parsed.Multipart {
		if ratio := strings.TrimSpace(gjson.GetBytes(parsed.Body, "aspect_ratio").String()); ratio != "" && ratio != "auto" {
			if request.AspectRatio, _, err = imagebridge.ParseSize(ratio); err != nil {
				return request, err
			}
		}
		for _, field := range []string{"image_size", "resolution"} {
			if value := strings.TrimSpace(gjson.GetBytes(parsed.Body, field).String()); value != "" {
				if _, request.Resolution, err = imagebridge.ParseSize(value); err != nil {
					return request, err
				}
				break
			}
		}
	}
	for _, upload := range parsed.Uploads {
		request.Images = append(request.Images, imagebridge.NewImage(upload.ContentType, upload.Data))
	}
	if account == nil {
		account = &Account{}
	}
	for _, link := range parsed.InputImageURLs {
		image, ok := imagebridge.ParseDataURL(link)
		if !ok {
			encoded, fetchErr := s.fetchOpenAIImageURLBase64(ctx, account, link)
			if fetchErr != nil {
				// The error can hold a signed link. Do not repeat it.
				return request, errors.New("a reference image could not be downloaded: use a public image URL or send base64")
			}
			image, _ = imagebridge.ParseDataURL("data:;base64," + encoded)
		}
		request.Images = append(request.Images, image)
	}
	return request, nil
}

// InlineBridgedImages is the handler's entry for Gemini clients on groups whose
// native image API is OpenAI Images.
func (s *OpenAIGatewayService) InlineBridgedImages(ctx context.Context, result *imagebridge.Result) {
	s.inlineBridgedImages(ctx, &Account{}, result)
}

// ServesImageModel reports whether the group's Images API takes the model.
func (s *OpenAIGatewayService) ServesImageModel(c *gin.Context, platform, model string) bool {
	if resolved, ok := ResolvedUpstreamModelFromContext(c.Request.Context()); ok {
		model = resolved
	}
	if platform == PlatformGrok {
		return isGrokImageGenerationModel(model)
	}
	var groupID *int64
	if value, ok := c.Get("api_key"); ok {
		if key, ok := value.(*APIKey); ok && key != nil {
			groupID = key.GroupID
		}
	}
	mapping, _ := s.ResolveChannelMappingAndRestrict(c.Request.Context(), groupID, model)
	request := &OpenAIImagesRequest{Endpoint: openAIImagesGenerationsEndpoint, Model: model, clientModel: model}
	return s.ValidateImagesRouting(c, request, mapping.MappedModel) == nil
}

// IsImageGenerationRequest reports whether a Gemini body or model asks for a picture.
func IsImageGenerationRequest(body []byte, models ...string) bool {
	return isBridgeableGeminiImageRequest(body, models...)
}

// BridgedNoImageError is the Images error for an answer without a picture. It
// is a 400 unless the answer was unreadable: SDKs retry 5xx on their own, and
// the same prompt would only cost the upstream call again.
func BridgedNoImageError(err *imagebridge.NoImageError) (int, []byte) {
	status, code := http.StatusBadRequest, "no_image_generated"
	switch {
	case err.Refused:
		code = "moderation_blocked"
	case err.Unreadable:
		status = http.StatusBadGateway
	}
	return status, openAIImagesErrorBody(status, code, err.Message)
}

// BridgedImagesError rewrites an error body from the Gemini side.
func BridgedImagesError(status int, body []byte) []byte {
	return openAIImagesErrorBody(status, "", openAIErrorMessage(body))
}

// BridgedGeminiError rewrites an error body from the Images side.
func BridgedGeminiError(status int, body []byte) []byte {
	return googleErrorBody(status, openAIErrorMessage(body))
}

const bridgedImageRequestKey = "bridged_image_request"

// MarkBridgedImageRequest tells the forwarders that the gateway built the body.
func MarkBridgedImageRequest(c *gin.Context) { c.Set(bridgedImageRequestKey, true) }

// dropUnsupportedImageSize removes the size the bridge derived from the Images
// request when the account maps the model to one with a single output size.
func dropUnsupportedImageSize(c *gin.Context, mappedModel string, body []byte) []byte {
	if c == nil || !c.GetBool(bridgedImageRequestKey) || imagebridge.SupportsResolution(mappedModel) {
		return body
	}
	if out, err := sjson.DeleteBytes(body, "generationConfig.imageConfig.imageSize"); err == nil {
		return out
	}
	return body
}

func readLimitedBody(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrUpstreamResponseBodyTooLarge
	}
	return data, nil
}

// syntheticResponse carries a converted body. Headers that describe the old
// body are dropped; request IDs and Retry-After stay.
func syntheticResponse(status int, source http.Header, body []byte) *http.Response {
	header := http.Header{}
	if source != nil {
		header = source.Clone()
	}
	for _, name := range []string{"Content-Length", "Content-Encoding", "Transfer-Encoding", "Etag", "Digest"} {
		header.Del(name)
	}
	header.Set("Content-Type", "application/json; charset=utf-8")
	return &http.Response{
		StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: header, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)),
		Request: &http.Request{Method: http.MethodPost, URL: &url.URL{}},
	}
}

func openAIImagesErrorBody(status int, code, message string) []byte {
	kind := "api_error"
	switch {
	case code == "moderation_blocked":
		kind = "image_generation_user_error"
	case status == http.StatusBadRequest:
		kind = "invalid_request_error"
	case status == http.StatusUnauthorized:
		kind = "authentication_error"
	case status == http.StatusForbidden:
		kind = "permission_error"
	case status == http.StatusNotFound:
		kind = "not_found_error"
	case status == http.StatusTooManyRequests:
		kind = "rate_limit_error"
	}
	payload := map[string]any{"message": message, "type": kind, "param": nil, "code": nil}
	if code != "" {
		payload["code"] = code
	}
	body, _ := json.Marshal(map[string]any{"error": payload})
	return body
}
