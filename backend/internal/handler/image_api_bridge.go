package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagebridge"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// imageBridgeWriter holds the answer of the handler behind the bridge until it
// is converted. Upstream headers stay separate from the client's.
type imageBridgeWriter struct {
	gin.ResponseWriter
	header  http.Header
	status  int
	body    bytes.Buffer
	written bool
}

func newImageBridgeWriter(client gin.ResponseWriter) *imageBridgeWriter {
	return &imageBridgeWriter{ResponseWriter: client, header: http.Header{}}
}

func (w *imageBridgeWriter) Header() http.Header { return w.header }
func (w *imageBridgeWriter) WriteHeader(code int) {
	if code > 0 && !w.written {
		w.status = code
	}
}
func (w *imageBridgeWriter) WriteHeaderNow() { w.written = true }
func (w *imageBridgeWriter) Write(p []byte) (int, error) {
	w.written = true
	return w.body.Write(p)
}
func (w *imageBridgeWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *imageBridgeWriter) Flush()                            {}
func (w *imageBridgeWriter) Written() bool                     { return w.written }
func (w *imageBridgeWriter) Size() int {
	if !w.written {
		return -1
	}
	return w.body.Len()
}
func (w *imageBridgeWriter) Status() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// copyHeadersTo passes request IDs and rate limit headers on. The converted
// body gets its own content headers.
func (w *imageBridgeWriter) copyHeadersTo(client http.Header) {
	for name, values := range w.header {
		switch name {
		case "Content-Type", "Content-Length", "Content-Encoding", "Transfer-Encoding", "Connection":
		default:
			client[name] = values
		}
	}
}

// bridgedImageMissing reports whether a bridged call succeeded without a picture.
func bridgedImageMissing(c *gin.Context) bool {
	writer, ok := c.Writer.(*imageBridgeWriter)
	if !ok || writer.Status() >= http.StatusBadRequest {
		return false
	}
	_, err := imagebridge.ParseGeminiResponse(writer.body.Bytes())
	return err != nil
}

func imageBridgeGroup(c *gin.Context) *service.Group {
	if apiKey, ok := middleware.GetAPIKeyFromContext(c); ok && apiKey != nil {
		return apiKey.Group
	}
	return nil
}

func imagesBridgeError(c *gin.Context, status int, message string) {
	c.Data(status, "application/json; charset=utf-8", service.BridgedImagesError(status, []byte(message)))
}

// ServeImagesViaGemini answers an OpenAI Images request on a platform whose own
// image API is Gemini. It returns false when the native handler should run. The
// request goes through the Gemini handler once per picture, so scheduling,
// failover, limits and billing are the ones of a native call.
func ServeImagesViaGemini(c *gin.Context, platform string, openAI *OpenAIGatewayHandler, gateway *GatewayHandler) bool {
	group := imageBridgeGroup(c)
	native := service.NativeImageAPIFormat(platform)
	if group == nil || native != service.APIProtocolGemini {
		return false
	}
	if !service.GroupAllowsImageGeneration(group) {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		imagesBridgeError(c, http.StatusForbidden, service.ImageGenerationPermissionMessage())
		return true
	}
	body, ok := readImageBridgeBody(c, imagesBridgeError)
	if !ok {
		return true
	}
	parsed, err := openAI.gatewayService.ParseBridgedImagesRequest(c, body)
	if err != nil {
		imagesBridgeError(c, http.StatusBadRequest, err.Error())
		return true
	}
	setOpsRequestContext(c, parsed.Model, parsed.Stream)
	if !service.IsSafeGeminiModelPathSegment(parsed.Model) {
		imagesBridgeError(c, http.StatusBadRequest, "Invalid model")
		return true
	}
	if !parsed.Stream {
		defer service.StartBridgedImagesJSONKeepalive(c, openAI.openAIImagesJSONKeepaliveInterval())()
	}
	request, err := openAI.gatewayService.BridgedImageRequest(c.Request.Context(), nil, parsed)
	if err != nil {
		imagesBridgeError(c, http.StatusBadRequest, err.Error())
		return true
	}
	geminiBody, err := request.GeminiBody()
	if err != nil {
		imagesBridgeError(c, http.StatusBadRequest, err.Error())
		return true
	}
	if group.Platform == service.PlatformAntigravity {
		// The Gemini handler serves Antigravity groups only with a forced platform.
		middleware.ForcePlatform(service.PlatformAntigravity)(c)
	}
	serveImagesViaGemini(c, parsed, request, geminiBody, gateway.GeminiV1BetaModels)
	return true
}

func serveImagesViaGemini(c *gin.Context, parsed *service.OpenAIImagesRequest, request imagebridge.Request, geminiBody []byte, serve gin.HandlerFunc) {
	service.MarkBridgedImageRequest(c)
	client, original := c.Writer, c.Request
	defer func() { c.Writer, c.Request = client, original }()
	c.Params = append(c.Params, gin.Param{Key: "modelAction", Value: "/" + request.Model + ":" + gemini.ActionGenerateContent})

	created := time.Now().Unix()
	var merged imagebridge.Result
	for i := range request.N {
		if original.Context().Err() != nil {
			return
		}
		ctx := original.Context()
		if i > 0 {
			// Usage is deduplicated by client request ID. Each picture is a call
			// of its own and needs its own ID to be billed.
			id, _ := ctx.Value(ctxkey.ClientRequestID).(string)
			ctx = context.WithValue(ctx, ctxkey.ClientRequestID, fmt.Sprintf("%s-%d", id, i+1))
		}
		call := original.Clone(ctx)
		call.Header.Set("Content-Type", "application/json")
		requestmodel.ResetRequestBody(call, geminiBody)
		writer := newImageBridgeWriter(client)
		c.Request, c.Writer = call, writer
		serve(c)
		c.Request, c.Writer = original, client

		status, failure := writer.Status(), []byte(nil)
		var result imagebridge.Result
		if status >= http.StatusBadRequest {
			failure = service.BridgedImagesError(status, writer.body.Bytes())
		} else {
			var err error
			var none *imagebridge.NoImageError
			if result, err = imagebridge.ParseGeminiResponse(writer.body.Bytes()); errors.As(err, &none) {
				status, failure = service.BridgedNoImageError(none)
			}
		}
		if failure != nil {
			if len(merged.Images) > 0 {
				break // Deliver the pictures that are already billed.
			}
			writer.copyHeadersTo(client.Header())
			c.Data(status, "application/json; charset=utf-8", failure)
			return
		}
		if i == 0 {
			writer.copyHeadersTo(client.Header())
		}
		if parsed.Stream {
			events, err := result.OpenAIEvents(created, parsed.IsEdits())
			if err != nil {
				return
			}
			if i == 0 {
				client.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				client.Header().Set("Cache-Control", "no-cache")
				client.Header().Set("X-Accel-Buffering", "no")
			}
			if _, err = client.Write(events); err != nil {
				return
			}
			client.Flush()
		}
		merged.Append(result)
		if parsed.Stream {
			// Sent already: keep the count, drop the data.
			for j := range merged.Images {
				merged.Images[j].Data = ""
			}
		}
	}
	if parsed.Stream {
		return
	}
	body, err := merged.OpenAIJSON(created, parsed.ResponseFormat == "url")
	if err != nil {
		imagesBridgeError(c, http.StatusInternalServerError, "Failed to encode the image response")
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

// ServeGeminiViaImages answers a Gemini image request on a platform whose own
// image API is OpenAI Images. It returns false for text requests and when the
// native handler should run.
func ServeGeminiViaImages(c *gin.Context, platform string, openAI *OpenAIGatewayHandler) bool {
	group := imageBridgeGroup(c)
	native := service.NativeImageAPIFormat(platform)
	if group == nil || native != service.APIFormatOpenAIImages || middleware.HasForcePlatform(c) {
		return false
	}
	model, action, err := parseGeminiModelAction(strings.TrimPrefix(c.Param("modelAction"), "/"))
	if err != nil || (action != gemini.ActionGenerateContent && action != gemini.ActionStreamGenerateContent) {
		return false
	}
	body, ok := readImageBridgeBody(c, googleError)
	if !ok {
		return true
	}
	upstreamModel, _ := service.ResolvedUpstreamModelFromContext(c.Request.Context())
	if !service.IsImageGenerationRequest(body, model, upstreamModel) ||
		!openAI.gatewayService.ServesImageModel(c, platform, model) {
		// Text, or a model this group only serves through chat completions.
		requestmodel.ResetRequestBody(c.Request, body)
		return false
	}
	setOpsRequestContext(c, model, action == gemini.ActionStreamGenerateContent)
	if !service.GroupAllowsImageGeneration(group) {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		googleError(c, http.StatusForbidden, service.ImageGenerationPermissionMessage())
		return true
	}
	request, err := imagebridge.ParseGemini(model, body)
	if err != nil {
		googleError(c, http.StatusBadRequest, err.Error())
		return true
	}
	path, contentType, imagesBody, err := request.OpenAIBody()
	if err != nil {
		googleError(c, http.StatusBadRequest, err.Error())
		return true
	}
	stream := action == gemini.ActionStreamGenerateContent
	stopKeepalive := func() {}
	if !stream {
		stopKeepalive = service.StartBridgedImagesJSONKeepalive(c, openAI.openAIImagesJSONKeepaliveInterval())
	}
	defer stopKeepalive()
	serve := openAI.Images
	if platform == service.PlatformGrok {
		serve = openAI.GrokImages
	}
	serveGeminiViaImages(c, model, path, contentType, imagesBody, stream, serve, openAI.gatewayService.InlineBridgedImages)
	return true
}

func serveGeminiViaImages(c *gin.Context, model, path, contentType string, body []byte, stream bool, serve gin.HandlerFunc, inline func(context.Context, *imagebridge.Result)) {
	client, original := c.Writer, c.Request
	defer func() { c.Writer, c.Request = client, original }()
	call := original.Clone(original.Context())
	call.URL.Path = path
	call.URL.RawQuery = "" // The Gemini key and alt parameters mean nothing there.
	call.Header.Set("Content-Type", contentType)
	requestmodel.ResetRequestBody(call, body)
	writer := newImageBridgeWriter(client)
	c.Request, c.Writer = call, writer
	setActualUpstreamEndpoint(c, path) // Unless the forwarder knows better, as with OAuth accounts.
	serve(c)
	c.Request, c.Writer = original, client
	writer.copyHeadersTo(client.Header())

	if status := writer.Status(); status >= http.StatusBadRequest {
		c.Data(status, "application/json; charset=utf-8", service.BridgedGeminiError(status, writer.body.Bytes()))
		return
	}
	result, err := imagebridge.ParseOpenAIResponse(writer.body.Bytes())
	if err != nil {
		if original.Context().Err() == nil {
			c.Data(http.StatusBadGateway, "application/json; charset=utf-8", service.BridgedGeminiError(http.StatusBadGateway, writer.body.Bytes()))
		}
		return
	}
	inline(original.Context(), &result)
	out, err := result.GeminiJSON(model)
	if err != nil {
		googleError(c, http.StatusInternalServerError, "Failed to encode the image response")
		return
	}
	if !stream {
		c.Data(http.StatusOK, "application/json; charset=utf-8", out)
		return
	}
	client.Header().Set("Cache-Control", "no-cache")
	client.Header().Set("X-Accel-Buffering", "no")
	c.Data(http.StatusOK, "text/event-stream; charset=utf-8", bytes.Join([][]byte{[]byte("data: "), out, []byte("\r\n\r\n")}, nil))
}

func readImageBridgeBody(c *gin.Context, fail func(*gin.Context, int, string)) ([]byte, bool) {
	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if middleware.RejectRequestBodyReadError(c, err) {
			return nil, false
		}
		if maxErr, ok := extractMaxBytesError(err); ok {
			fail(c, http.StatusRequestEntityTooLarge, buildBodyTooLargeMessage(maxErr.Limit))
			return nil, false
		}
		fail(c, http.StatusBadRequest, "Failed to read request body")
		return nil, false
	}
	if len(body) == 0 {
		fail(c, http.StatusBadRequest, "Request body is empty")
		return nil, false
	}
	return body, true
}
