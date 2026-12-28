package service

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	OpenAIVideoEndpointCreate      GrokMediaEndpoint        = "openai_video_create"
	OpenAIVideoEndpointStatus      GrokMediaEndpoint        = "openai_video_status"
	OpenAIVideoEndpointContent     GrokMediaEndpoint        = "openai_video_content"
	OpenAIEndpointCapabilityVideos OpenAIEndpointCapability = "videos"
	openAIVideoTaskPrefix                                   = "video_proxy_"
)

func (e GrokMediaEndpoint) IsOpenAIVideo() bool {
	return e == OpenAIVideoEndpointCreate || e == OpenAIVideoEndpointStatus || e == OpenAIVideoEndpointContent
}

func IsOpenAIVideoTaskID(id string) bool {
	raw, ok := strings.CutPrefix(id, openAIVideoTaskPrefix)
	if !ok || len(raw) != 36 {
		return false
	}
	_, err := uuid.Parse(raw)
	return err == nil
}

// Only fields identifying the validated upstream task are aliases. Providers
// also use request_id for independent tracing and id in unrelated metadata.
func rewriteOpenAIVideoTask(body []byte, upstreamID, publicID, contentURL string) ([]byte, error) {
	root := gjson.ParseBytes(body)
	for _, prefix := range []string{"", "data."} {
		obj := root
		if prefix != "" {
			obj = root.Get("data")
			if !obj.IsObject() {
				continue
			}
		}
		for _, key := range []string{"id", "task_id", "request_id", "url", "status_url", "poll_url", "task_url"} {
			v := obj.Get(key)
			if v.Type != gjson.String {
				continue
			}
			replacement := publicID
			switch key {
			case "id", "task_id", "request_id":
				if v.Str != upstreamID {
					continue
				}
			default:
				u, err := url.Parse(v.Str)
				if err != nil || contentURL == "" {
					continue
				}
				path := strings.TrimSuffix(u.Path, "/")
				if !strings.HasSuffix(path, "/videos/"+upstreamID) && !strings.HasSuffix(path, "/videos/generations/"+upstreamID) {
					continue
				}
				replacement = strings.TrimSuffix(contentURL, "/content")
			}
			var err error
			body, err = sjson.SetBytes(body, prefix+key, replacement)
			if err != nil {
				return nil, err
			}
		}
	}
	return rewriteGrokMediaVideoContentURLs(body, upstreamID, contentURL), nil
}

func (s *OpenAIGatewayService) HasOpenAIVideoAccount(ctx context.Context, groupID *int64, platform string) (bool, error) {
	accounts, err := s.listSchedulableAccounts(ctx, groupID, platform)
	if err != nil {
		return false, err
	}
	for i := range accounts {
		if accounts[i].SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
			return true, nil
		}
	}
	return false, nil
}

func ParseOpenAIVideoRequest(contentType string, body []byte) (GrokMediaRequestInfo, error) {
	info := GrokMediaRequestInfo{N: 1}
	mediaType, _, err := mime.ParseMediaType(contentType)
	isMultipart := err == nil && mediaType == "multipart/form-data"
	fields := make(map[string]string)
	capture := func(name, value string, isFile bool) error {
		canonical := openAIVideoFieldName(name, "model", "seconds", "duration", "n", "size", "resolution", "resolution_name",
			"prompt", "image", "images", "reference_images", "image_url", "mask", "mask_image_url", "input_reference", "first_frame", "last_frame", "metadata")
		if prefix, _, indexed := strings.Cut(name, "["); isMultipart && indexed && strings.EqualFold(prefix, "image") {
			if prefix != "image" || !isFile {
				return fmt.Errorf("invalid video image field name")
			}
			return nil
		}
		if canonical == "" {
			return nil
		}
		// Multipart image parts accumulate in the moderation input. JSON keys and
		// scalar multipart fields must be unique: upstream decoders may pick a
		// different occurrence than the moderation parser.
		repeatable := isMultipart && (canonical == "image" || canonical == "image_url" ||
			(isFile && (canonical == "images" || canonical == "input_reference" || canonical == "first_frame" || canonical == "last_frame")))
		seenName := canonical
		if canonical == "mask_image_url" {
			seenName = "mask"
		}
		if _, duplicate := fields[seenName]; canonical != name || (duplicate && !repeatable) {
			return fmt.Errorf("invalid or repeated video field %q", canonical)
		}
		fields[seenName] = strings.TrimSpace(value)
		if isFile {
			switch canonical {
			case "image", "images", "mask", "input_reference", "first_frame", "last_frame":
				return nil
			default:
				return fmt.Errorf("video field %q must be a text part", canonical)
			}
		}
		if isMultipart {
			switch canonical {
			case "input_reference", "metadata":
				nested := gjson.Parse(value)
				if !gjson.Valid(value) || !nested.IsObject() {
					return fmt.Errorf("video field %q must be a JSON object", canonical)
				}
				return parseOpenAIVideoNestedImages(canonical, nested, &info)
			case "images", "reference_images", "first_frame", "last_frame":
				return fmt.Errorf("video field %q requires an image upload", canonical)
			}
		}
		return nil
	}

	switch {
	case contentType == "" || mediaType == "application/json":
		request := gjson.ParseBytes(body)
		if !gjson.ValidBytes(body) || !request.IsObject() || request.Get("model").Type != gjson.String {
			return info, fmt.Errorf("video request must be a JSON object with a string model")
		}
		request.ForEach(func(key, value gjson.Result) bool {
			err = capture(key.String(), value.String(), false)
			return err == nil
		})
		if err != nil {
			return info, err
		}
		parseGrokMediaJSONRequest(body, &info)
		for _, name := range []string{"image", "images", "reference_images", "mask"} {
			value := request.Get(name)
			images := []gjson.Result{value}
			if name != "mask" && value.IsArray() {
				images = value.Array()
			}
			for _, image := range images {
				if err := validateOpenAIVideoImageJSON(image); err != nil {
					return info, err
				}
			}
		}
		for _, name := range []string{"input_reference", "metadata"} {
			if err := parseOpenAIVideoNestedImages(name, request.Get(name), &info); err != nil {
				return info, err
			}
		}
	case err == nil && mediaType == "multipart/form-data":
		if err := parseGrokMediaMultipartRequest(contentType, body, &info, capture); err != nil {
			return info, err
		}
	default:
		return info, fmt.Errorf("video request requires JSON or multipart/form-data")
	}
	if info.Model == "" {
		return info, fmt.Errorf("model is required")
	}
	if n, present := fields["n"]; present && n != "1" {
		return info, fmt.Errorf("only one video per request is supported")
	}
	if seconds, duration := fields["seconds"], fields["duration"]; seconds != "" && duration != "" && seconds != duration {
		return info, fmt.Errorf("seconds and duration must agree")
	}
	// Video usage stores seconds as an integer. Keep the relay's duration intact
	// rather than applying the xAI-specific 15 second limit.
	duration := fields["seconds"]
	if duration == "" {
		duration = fields["duration"]
	}
	seconds, err := strconv.ParseInt(duration, 10, 32)
	if err != nil || seconds <= 0 {
		return info, fmt.Errorf("seconds must be a positive integer")
	}
	info.DurationSeconds = int(seconds)
	// This tier is for quoting only. ForwardOpenAIVideo preserves the client's
	// resolution (including its absence) in the request body.
	info.Resolution = openAIVideoResolution(info.Model, fields["resolution"], fields["resolution_name"], info.Size)
	if strings.Contains(strings.ToLower(info.Model), "seedance") {
		info.Resolution, err = seedanceVideoResolution(info.Model, fields["resolution"], fields["resolution_name"], info.Size)
		if err != nil {
			return info, err
		}
	}
	return info, nil
}

func openAIVideoFieldName(name string, fields ...string) string {
	for _, field := range fields {
		if strings.EqualFold(name, field) {
			return field
		}
	}
	return ""
}

// Check only keys used by moderation, leaving unrelated relay metadata intact.
func validateOpenAIVideoJSONFields(object gjson.Result, fields ...string) error {
	if !object.IsObject() {
		return nil
	}
	seen := make(map[string]bool)
	var err error
	object.ForEach(func(key, _ gjson.Result) bool {
		name := key.String()
		if canonical := openAIVideoFieldName(name, fields...); canonical != "" {
			if canonical != name || seen[canonical] {
				err = fmt.Errorf("invalid or repeated video field %q", canonical)
				return false
			}
			seen[canonical] = true
		}
		return true
	})
	return err
}

func validateOpenAIVideoImageJSON(value gjson.Result) error {
	if err := validateOpenAIVideoJSONFields(value, "url", "image_url"); err != nil {
		return err
	}
	return validateOpenAIVideoJSONFields(value.Get("image_url"), "url")
}

func parseOpenAIVideoNestedImages(name string, value gjson.Result, info *GrokMediaRequestInfo) error {
	images := []gjson.Result{}
	switch name {
	case "input_reference":
		if err := validateOpenAIVideoJSONFields(value, "image_url"); err != nil {
			return err
		}
		images = append(images, value.Get("image_url"))
	case "metadata":
		if err := validateOpenAIVideoJSONFields(value, "content"); err != nil {
			return err
		}
		for _, item := range value.Get("content").Array() {
			if err := validateOpenAIVideoJSONFields(item, "image_url"); err != nil {
				return err
			}
			images = append(images, item.Get("image_url"))
		}
	}
	for _, image := range images {
		if err := validateOpenAIVideoImageJSON(image); err != nil {
			return err
		}
		if imageURL := extractGrokMediaImageURL(image); imageURL != "" {
			info.InputImageURLs = append(info.InputImageURLs, imageURL)
		}
	}
	return nil
}

func openAIVideoResolution(model string, values ...string) string {
	// Prefer the explicit resolution over aliases and inferred dimensions.
	for _, value := range values {
		if candidate, ok := LookupVideoBillingResolution(value); ok {
			return candidate
		}
		width, height, ok := strings.Cut(strings.ToLower(strings.TrimSpace(value)), "x")
		if !ok {
			continue
		}
		w, widthErr := strconv.Atoi(width)
		h, heightErr := strconv.Atoi(height)
		if widthErr != nil || heightErr != nil || min(w, h) <= 0 {
			continue
		}
		switch {
		case min(w, h) >= 1080:
			return VideoBillingResolution1080P
		case min(w, h) >= 720:
			return VideoBillingResolution720P
		default:
			return VideoBillingResolution480P
		}
	}
	switch strings.ToLower(model) {
	case "kling-4.0", "muse-video-2.0":
		return VideoBillingResolution720P
	default:
		return VideoBillingResolution480P
	}
}

// Seedance compatible providers default to 720p. Explicit fields agree; a
// resolution encoded in the model supplies the default when fields are absent.
func seedanceVideoResolution(model string, values ...string) (string, error) {
	tier, modelTier := "", ""
	accept := func(candidate string) error {
		if tier != "" && tier != candidate {
			return fmt.Errorf("video resolution fields must agree")
		}
		tier = candidate
		return nil
	}
	for _, part := range strings.FieldsFunc(strings.ToLower(model), func(r rune) bool { return r == '-' || r == '_' || r == '/' }) {
		switch part {
		case "480p", "720p", "1080p", "4k":
			modelTier = part
		}
	}
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		candidate, ok := LookupVideoBillingResolution(value)
		if value == "4k" || value == "2160p" || value == "2160" {
			candidate, ok = "4k", true
		}
		if !ok {
			w, h, pixels := strings.Cut(value, "x")
			width, ew := strconv.Atoi(w)
			height, eh := strconv.Atoi(h)
			if !pixels || ew != nil || eh != nil || width <= 0 || height <= 0 {
				return "", fmt.Errorf("unsupported video resolution")
			}
			switch min(width, height) {
			case 480:
				candidate = "480p"
			case 720:
				candidate = "720p"
			case 1080:
				candidate = "1080p"
			case 2160:
				candidate = "4k"
			default:
				return "", fmt.Errorf("unsupported video resolution")
			}
		}
		if err := accept(candidate); err != nil {
			return "", err
		}
	}
	if tier == "" {
		tier = modelTier
	}
	if tier == "" {
		tier = VideoBillingResolution720P
	}
	return tier, nil
}

// VideoBillingResolution preserves the compatible Videos 4K tier without
// widening the legacy xAI resolution configuration or its defaults.
func (r *OpenAIForwardResult) VideoBillingResolution() string {
	if IsOpenAIVideoTaskID(r.ResponseID) && r.VideoResolution == "4k" {
		return "4k"
	}
	return NormalizeVideoBillingResolutionOrDefault(r.VideoResolution)
}

func (r *OpenAIForwardResult) VideoBillingDuration() int {
	if IsOpenAIVideoTaskID(r.ResponseID) && r.VideoDurationSeconds > 0 {
		return r.VideoDurationSeconds
	}
	return NormalizeVideoBillingDurationSecondsOrDefault(r.VideoDurationSeconds)
}

// OpenAIVideoCreation defers the acknowledgement until the task binding and
// billing snapshot are saved. A client may start polling as soon as it has an ID.
type OpenAIVideoCreation struct {
	UpstreamTaskID string
	WriteResponse  func()
}

// The creation dialect belongs to the account, not the caller's route alias.
// Restrict it to fixed paths and keep legacy accounts on the original endpoint.
func openAIVideoCreatePath(account *Account) (string, error) {
	raw := account.Credentials["openai_video_create_path"]
	if raw == nil {
		return "/v1/videos", nil
	}
	path, ok := raw.(string)
	if ok {
		switch strings.TrimSpace(path) {
		case "", "/v1/videos":
			return "/v1/videos", nil
		case "/v1/videos/generations":
			return "/v1/videos/generations", nil
		}
	}
	return "", fmt.Errorf("invalid openai_video_create_path: expected /v1/videos or /v1/videos/generations")
}

func (s *OpenAIGatewayService) ForwardOpenAIVideo(
	ctx context.Context, c *gin.Context, account *Account, endpoint GrokMediaEndpoint,
	taskID, upstreamTaskID string, body []byte, contentType string, info GrokMediaRequestInfo,
) (*OpenAIForwardResult, *OpenAIVideoCreation, error) {
	if !accountAllowedByAPIKeyGroup(ctx, account) {
		return nil, nil, denyOpenAITurn("group_membership_changed")
	}
	if err := CheckUpstreamModeration(ctx, c, account); err != nil {
		return nil, nil, err
	}
	if !endpoint.IsOpenAIVideo() || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
		return nil, nil, fmt.Errorf("OpenAI Videos requires an enabled API Key account")
	}
	if account.Platform == PlatformQwen {
		return s.forwardWanVideo(ctx, c, account, endpoint, taskID, upstreamTaskID, body, info)
	}
	base, err := s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return nil, nil, err
	}
	upstreamEndpoint := "/v1/videos"
	if endpoint == OpenAIVideoEndpointCreate {
		upstreamEndpoint, err = openAIVideoCreatePath(account)
		if err != nil {
			return nil, nil, err
		}
	}
	target, err := url.Parse(buildOpenAIEndpointURL(base, upstreamEndpoint))
	if err != nil {
		return nil, nil, err
	}
	result := &OpenAIForwardResult{ResponseID: taskID}
	method := http.MethodGet
	if endpoint == OpenAIVideoEndpointCreate {
		method = http.MethodPost
		result.Model, result.BillingModel = info.Model, info.Model
		result.UpstreamModel = account.GetMappedModel(info.Model)
		result.VideoResolution, result.VideoDurationSeconds = info.Resolution, info.DurationSeconds
		if result.UpstreamModel != info.Model {
			body, contentType, err = rewriteOpenAIImagesModel(body, contentType, result.UpstreamModel)
			if err != nil {
				return nil, nil, err
			}
		}
	} else {
		if err := validateUpstreamPathSegment("video task ID", upstreamTaskID); err != nil {
			return nil, nil, err
		}
		target.Path += "/" + upstreamTaskID
		if endpoint == OpenAIVideoEndpointContent {
			target.Path += "/content"
		}
	}
	token := strings.TrimSpace(account.GetCredential("api_key"))
	if token == "" {
		return nil, nil, fmt.Errorf("OpenAI Videos account missing api_key")
	}

	start := time.Now()
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	account.ApplyHeaderOverridesWithContext(req.Context(), req.Header)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPost {
		if contentType == "" {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
	}
	if endpoint == OpenAIVideoEndpointContent {
		req.Header.Set("Accept", "video/*, application/octet-stream")
		if value := c.GetHeader("Range"); value != "" {
			req.Header.Set("Range", value)
		}
	}
	proxy := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxy = account.Proxy.URL()
	}
	SetActualOpenAIUpstreamEndpoint(c, upstreamEndpoint)
	dispatch, _ := ctx.Value(videoDispatchKey{}).(*VideoDispatch)
	if dispatch != nil && endpoint == OpenAIVideoEndpointCreate {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err := dispatch.BeforeSend(); err != nil {
			return nil, nil, err
		}
		dispatch.Sent = true
		req.Header.Set("X-Request-ID", dispatch.TaskID)
		// Even an upstream idempotency header must not make a POST transport-replayable.
		req.GetBody = nil
	}
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(start).Milliseconds())
	if err != nil {
		// The relay may already have accepted a paid job. Do not retry the POST.
		return nil, nil, fmt.Errorf("OpenAI Videos upstream transport failed")
	}
	defer func() { _ = resp.Body.Close() }()
	result.Duration, result.ResponseHeaders = time.Since(start), resp.Header.Clone()
	c.Header("Cache-Control", "private, no-store")
	if endpoint == OpenAIVideoEndpointContent {
		switch resp.StatusCode {
		case http.StatusOK, http.StatusPartialContent:
			mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
			if !strings.HasPrefix(mediaType, "video/") && mediaType != "application/octet-stream" {
				return nil, nil, fmt.Errorf("invalid OpenAI Videos content type")
			}
			result.VideoCount = 1
			return result, nil, writeGrokMediaContentResponse(c, resp)
		case http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect:
			location, err := resp.Location()
			if err != nil || location.Scheme != "https" || location.Hostname() == "" || location.User != nil {
				return nil, nil, fmt.Errorf("invalid OpenAI Videos content redirect")
			}
			// Do not follow the redirect with the upstream API key.
			c.Header("Location", location.String())
			c.Status(resp.StatusCode)
			result.VideoCount = 1
			return result, nil, nil
		}
	}
	responseBody, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode >= 400 {
		if dispatch != nil && endpoint == OpenAIVideoEndpointCreate {
			dispatch.Rejected = videoRejected(resp.StatusCode, responseBody)
		}
		writeGrokMediaResponse(c, resp, responseBody, s.responseHeaderFilter)
		return nil, nil, fmt.Errorf("OpenAI Videos upstream status %d", resp.StatusCode)
	}
	if resp.StatusCode >= 300 || endpoint == OpenAIVideoEndpointContent ||
		!gjson.ValidBytes(responseBody) || !gjson.ParseBytes(responseBody).IsObject() {
		return nil, nil, fmt.Errorf("invalid OpenAI Videos response")
	}

	id := gjson.GetBytes(responseBody, "id")
	if id.Type != gjson.String || id.String() != strings.TrimSpace(id.String()) || validateUpstreamPathSegment("video task ID", id.String()) != nil {
		return nil, nil, fmt.Errorf("invalid OpenAI Videos task ID")
	}
	if endpoint == OpenAIVideoEndpointCreate {
		if dispatch != nil {
			result.ResponseID = dispatch.TaskID
			dispatch.UpstreamID = id.String()
		} else {
			result.ResponseID = openAIVideoTaskPrefix + uuid.NewString()
		}
		upstreamTaskID = id.String()
	} else if id.String() != upstreamTaskID {
		return nil, nil, fmt.Errorf("OpenAI Videos returned a different task ID")
	}

	result.VideoTaskTerminalStatus = videoTerminal(responseBody, upstreamTaskID)
	contentURL := grokMediaContentProxyURL(c, result.ResponseID)
	responseBody, err = rewriteOpenAIVideoTask(responseBody, upstreamTaskID, result.ResponseID, contentURL)
	if err != nil {
		return nil, nil, err
	}
	result.VideoTaskReceiptBody = responseBody
	resp.Header.Del("Content-Length")
	if resp.Header.Get("Location") != "" {
		resp.Header.Set("Location", strings.TrimSuffix(contentURL, "/content"))
	}
	if endpoint == OpenAIVideoEndpointCreate {
		return result, &OpenAIVideoCreation{
			UpstreamTaskID: upstreamTaskID,
			WriteResponse: func() {
				// The handler may do bounded bookkeeping after flushing this reply.
				// Frame the complete JSON so clients need not await handler return.
				c.Header("Content-Length", strconv.Itoa(len(responseBody)))
				writeGrokMediaResponse(c, resp, responseBody, s.responseHeaderFilter)
			},
		}, nil
	}
	if gjson.GetBytes(responseBody, "status").String() == "completed" {
		result.VideoCount = 1
	}
	writeGrokMediaResponse(c, resp, responseBody, s.responseHeaderFilter)
	return result, nil, nil
}

func videoRejected(code int, body []byte) bool {
	switch code {
	case 400, 401, 403, 404, 405, 413, 415, 422, 429:
	default:
		return false
	}
	if !gjson.ValidBytes(body) || !gjson.GetBytes(body, "error").Exists() {
		return false
	}
	for _, path := range []string{"id", "task_id", "data.id", "data.task_id", "request_id", "data.request_id", "status", "data.status"} {
		if gjson.GetBytes(body, path).Exists() {
			return false
		}
	}
	return true
}

func videoTerminal(body []byte, id string) string {
	if id == "" || !gjson.ValidBytes(body) || gjson.GetBytes(body, "id").String() != id {
		return ""
	}
	for _, path := range []string{"task_id", "data.id", "data.task_id"} {
		if v := gjson.GetBytes(body, path); v.Exists() && v.String() != id {
			return ""
		}
	}
	status := gjson.GetBytes(body, "status").String()
	if nested := gjson.GetBytes(body, "data.status"); nested.Exists() && nested.String() != status {
		return ""
	}
	switch status {
	case "completed", "succeeded", "done":
		return "completed"
	case "failed", "error":
		return "failed"
	case "cancelled", "canceled":
		if gjson.GetBytes(body, "billable").Type == gjson.False {
			return "failed"
		}
	}
	return ""
}
