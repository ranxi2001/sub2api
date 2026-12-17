package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	// OpenAIEndpointCapabilityDeepseekTools 表示上游提供 DeepSeek 独立工具接口
	// （/v1/tools/* 与 /v1/files*）。官方 api.deepseek.com 支持；ollama /
	// crazyhub 等第三方中转通常只有对话端点，不支持这些路径。支持状态来自
	// accounts.extra 的自动探测标记（deepseek_tools_supported）与运维强制覆盖
	// （deepseek_tools_mode）；未探测时按 base_url host 兜底：官方域名视为
	// 支持，第三方默认不支持（避免把请求调度到 404 的账号）。
	OpenAIEndpointCapabilityDeepseekTools OpenAIEndpointCapability = "deepseek_tools"
)

const (
	deepseekToolsModeExtraKey      = "deepseek_tools_mode"
	deepseekToolsSupportedExtraKey = "deepseek_tools_supported"
)

// deepseek_tools_mode 的取值。
const (
	deepseekToolsModeForceSupported   = "force_supported"
	deepseekToolsModeForceUnsupported = "force_unsupported"
)

// Explicit overrides take precedence over the official host and the last probe.
func (a *Account) supportsDeepseekTools() bool {
	if a == nil || a.Platform != PlatformDeepseek {
		return false
	}
	if mode, ok := a.Extra[deepseekToolsModeExtraKey].(string); ok {
		switch strings.TrimSpace(mode) {
		case deepseekToolsModeForceSupported:
			return true
		case deepseekToolsModeForceUnsupported:
			return false
		}
	}
	baseURL, _ := deepseekToolsBase(a, false)
	supported, _ := a.Extra[deepseekToolsSupportedExtraKey].(bool)
	return baseURL != "" && (isDeepseekOfficialHost(baseURL) || supported)
}

// isDeepseekOfficialHost 报告 base_url 是否指向 DeepSeek 官方域名
// （api.deepseek.com）。空值由调用方按"官方默认"处理。
func isDeepseekOfficialHost(rawBaseURL string) bool {
	host := ""
	if parsed, err := url.Parse(strings.TrimSpace(rawBaseURL)); err == nil {
		host = strings.ToLower(parsed.Hostname())
	}
	return host == "api.deepseek.com"
}

// DeepseekToolsUsage measures successful calls, pages, whole seconds or billing characters.
type DeepseekToolsUsage struct {
	Endpoint string
	Units    int
}

func (u DeepseekToolsUsage) Model() string {
	return "deepseek-tools-" + u.Endpoint
}

type DeepseekToolsForwardResult struct {
	StatusCode      int
	Usage           DeepseekToolsUsage
	UpstreamHeaders http.Header
}

// A prepared request carries the verified file owner through scheduling and forwarding.
type DeepseekToolsRequest struct {
	endpoint, fileID string
	userID           int64
	owner            deepseekFileBinding
	anthropicFiles   bool
	openAIFiles      bool
	upload           deepseekUploadMetadata
	body             []byte
	contentType      string
}

func (r *DeepseekToolsRequest) SchedulingContext(ctx context.Context, key *APIKey) context.Context {
	// A model-less multi-group route is priced and probed for one particular group.
	// Keep this selection even in simple mode, whose normal pool spans a platform.
	if _, restricted := primaryOnlyGroupFromContext(ctx); !restricted && key != nil && key.GroupID != nil && len(key.ConfiguredGroupIDs()) > 1 {
		ctx = context.WithValue(ctx, apiKeyGroupConstraintKey{}, *key.GroupID)
	}
	return withDeepseekFileAccount(ctx, r.owner.accountID)
}

func (s *OpenAIGatewayService) PrepareDeepseekToolsRequest(ctx context.Context, c *gin.Context, userID int64, endpoint string, body []byte, contentType string) (*DeepseekToolsRequest, error) {
	endpoint, fileID, _ := strings.Cut(endpoint, "/")
	r := &DeepseekToolsRequest{endpoint: endpoint, fileID: fileID, userID: userID, body: body, contentType: contentType,
		anthropicFiles: strings.HasPrefix(endpoint, "files_") && IsDeepseekFilesAnthropicRequest(c)}
	r.openAIFiles = IsOpenAIFileScope(ctx)
	if r.openAIFiles && (r.anthropicFiles || !strings.HasPrefix(endpoint, "files_")) {
		return nil, invalidFileRequest("Unsupported OpenAI Files request")
	}
	switch endpoint {
	case "files_get", "files_delete", "files_content":
		owner, err := lookupDeepseekFileBinding(ctx, s.cache, userID, []string{fileID})
		if err != nil {
			return nil, err
		}
		r.owner = owner
	case "files_create":
		if c != nil && c.Request != nil {
			for _, purpose := range c.Request.URL.Query()["purpose"] {
				if err := s.checkDeepseekUploadPurpose(strings.TrimSpace(purpose)); err != nil {
					return nil, err
				}
			}
		}
		meta, err := s.deepseekUploadMetadata(body, contentType)
		if err != nil {
			return nil, err
		}
		if _, err := s.deepseekFileStore(); err != nil || userID <= 0 {
			return nil, errDeepseekFileStore
		}
		if r.openAIFiles && (meta.purpose != "user_data" || meta.bytes == 0) {
			return nil, invalidFileRequest("OpenAI Files requires non-empty user_data")
		}
		r.upload = meta
	case "ocr", "asr":
		if err := validateDeepseekMultipartSize(body, contentType, endpoint); err != nil {
			return nil, err
		}
	case "search", "fetch", "tts":
	default:
		return nil, invalidFileRequest("Unsupported DeepSeek tools endpoint")
	}
	return r, nil
}

// RefreshDeepseekToolsAccount checks authoritative state after waiting for capacity.
func (s *OpenAIGatewayService) RefreshDeepseekToolsAccount(ctx context.Context, groupID *int64, id int64) (*Account, error) {
	var fresh *Account
	var err error
	switch {
	case s.schedulerSnapshot != nil && s.schedulerSnapshot.localSnapshotReader != nil:
		fresh, err = s.schedulerSnapshot.GetAccount(ctx, id)
	case s.accountRepo != nil:
		fresh, err = s.accountRepo.GetByID(ctx, id)
	}
	if err != nil || fresh == nil || fresh.ID != id {
		return nil, denyOpenAITurn("latest_state_unavailable")
	}
	if !s.openAIAccountMatchesRequestGroup(ctx, fresh, groupID) {
		return nil, denyOpenAITurn("group_membership_changed")
	}
	capability := OpenAIEndpointCapabilityDeepseekTools
	if IsOpenAIFileScope(ctx) {
		capability = OpenAIEndpointCapabilityFiles
	}
	if !fresh.IsSchedulable() || !fresh.SupportsOpenAIEndpointCapability(capability) ||
		(s.openAIGroupRequiresPrivacySet(ctx, groupID) && !fresh.IsPrivacySet()) {
		return nil, denyOpenAITurn("account_unavailable")
	}
	return fresh, nil
}

func (s *OpenAIGatewayService) ForwardDeepseekTools(ctx context.Context, c *gin.Context, account *Account, r *DeepseekToolsRequest) (*DeepseekToolsForwardResult, error) {
	if !accountAllowedByAPIKeyGroup(ctx, account) {
		return nil, denyOpenAITurn("group_membership_changed")
	}
	if err := CheckUpstreamModeration(ctx, c, account); err != nil {
		return nil, err
	}
	if s == nil || account == nil || r == nil {
		return nil, fmt.Errorf("deepseek tools service, account and request are required")
	}
	if !r.openAIFiles && account.Platform != PlatformDeepseek {
		return nil, fmt.Errorf("account platform %s is not supported for deepseek tools", account.Platform)
	}
	if r.openAIFiles != IsOpenAIFileScope(ctx) || (r.openAIFiles && !account.supportsOpenAIFiles()) {
		return nil, denyOpenAITurn("unsupported_file_account")
	}
	if c == nil || c.Writer == nil || c.Writer.Written() || IsResponseCommitted(c) {
		return nil, fmt.Errorf("DeepSeek tools request requires an uncommitted response writer")
	}
	endpoint, body, contentType := r.endpoint, r.body, r.contentType

	targetURL, err := buildDeepseekToolsURL(account, endpoint, r.fileID, r.anthropicFiles, s.validateUpstreamBaseURL)
	if err != nil {
		return nil, infraerrors.New(http.StatusBadGateway, "api_error", "Invalid DeepSeek upstream URL").WithCause(err)
	}
	if (endpoint == "files_get" || endpoint == "files_delete" || endpoint == "files_content") && (account.ID != r.owner.accountID || r.owner.origin != deepseekStorageOrigin(targetURL)) {
		return nil, errDeepseekFileNotFound
	}
	// These HTTP operations take their arguments in the body or path. Only
	// the locally answered list endpoint accepts client query parameters.
	apiKey, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, infraerrors.New(http.StatusBadGateway, "upstream_error", "Upstream authentication failed").WithCause(err)
	}

	method := http.MethodPost
	switch endpoint {
	case "files_get", "files_content":
		method = http.MethodGet
	case "files_delete":
		method = http.MethodDelete
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	upstreamCtx := ctx
	if endpoint == "ocr" || endpoint == "tts" {
		drain := 180 * time.Second
		if endpoint == "tts" {
			drain = 30 * time.Minute
		}
		var release context.CancelFunc
		upstreamCtx, release = deepseekUpstreamContext(ctx, drain)
		defer release()
	}
	var reader io.Reader
	if method == http.MethodPost {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(upstreamCtx), method, targetURL.String(), reader)
	if err != nil {
		return nil, infraerrors.New(http.StatusBadGateway, "upstream_error", "Failed to build upstream request").WithCause(err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	if r.anthropicFiles {
		// 官方 /anthropic/v1/files 要求透传 anthropic-beta（files-api-2025-04-14），
		// anthropic-version 一并保留以贴近客户端原始请求。
		for _, beta := range c.Request.Header.Values("anthropic-beta") {
			req.Header.Add("anthropic-beta", beta)
		}
		if version := strings.TrimSpace(c.GetHeader("anthropic-version")); version != "" {
			req.Header.Set("anthropic-version", version)
		}
	}
	if method == http.MethodPost {
		if strings.TrimSpace(contentType) == "" {
			contentType = "application/json"
		}
		// multipart 时必须保留原 boundary，body 已由 handler 原样读入。
		req.Header.Set("Content-Type", contentType)
	}
	account.ApplyHeaderOverridesWithContext(req.Context(), req.Header)

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	var uploadStore DeepseekFileUploadStore
	var reservation string
	retainReservation := false
	if endpoint == "files_create" {
		uploadStore, reservation, err = s.deepseekUploadQuota(ctx, r.userID, r.upload.bytes)
		if err != nil {
			return nil, err
		}
		defer func() {
			if !retainReservation {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				defer cancel()
				_ = uploadStore.ReleaseDeepseekFileUpload(cleanup, r.userID, reservation)
			}
		}()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// From dispatch onward an ambiguous outcome may already own upstream
		// storage. Keep the hold and refuse failover until it is reconciled.
		retainReservation = true
	}
	resp, err := s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		if endpoint == "files_create" {
			return nil, infraerrors.New(http.StatusBadGateway, "upload_outcome_unknown", "File upload outcome is unknown; storage remains reserved").WithCause(err)
		}
		if upstreamCtx.Err() != nil {
			return nil, upstreamCtx.Err()
		}
		// 网络层错误统一走既有 transport error 通道，供 handler 按需 failover。
		return nil, s.handleOpenAIUpstreamTransportError(ctx, c, account, err, false)
	}
	originalBody := resp.Body
	defer func() { _ = originalBody.Close() }()

	if resp.StatusCode == http.StatusNotFound && endpoint == "files_delete" {
		// A previous delete may have succeeded upstream before local cleanup failed.
		data := s.readUpstreamErrorBody(resp)
		if deepseekMissingFileResponse(data) {
			store, err := s.deepseekFileStore()
			if err != nil {
				return nil, err
			}
			if err := deleteDeepseekFileRecord(upstreamCtx, store, r.userID, account.ID, r.fileID); err != nil {
				return nil, errDeepseekFileStore.WithCause(err)
			}
			c.Status(http.StatusNoContent)
			return &DeepseekToolsForwardResult{StatusCode: http.StatusNoContent}, nil
		}
		resp.Body = io.NopCloser(bytes.NewReader(data))
	}
	if r.openAIFiles && endpoint == "files_create" {
		var rejectedBody []byte
		if resp.StatusCode == http.StatusBadRequest {
			data, complete := s.readUpstreamErrorBodyWithIntegrity(resp)
			if complete {
				rejectedBody = data
			}
		}
		if openAIFileCreateUnsupported(resp.StatusCode, rejectedBody) {
			retainReservation = false
			return nil, s.mediaFailover(ctx, c, account, "", mediaUpload, resp.StatusCode, resp.Header, true)
		}
	}
	if endpoint == "files_create" && (resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout || (resp.StatusCode >= 300 && resp.StatusCode < 400)) {
		return nil, infraerrors.New(http.StatusBadGateway, "upload_outcome_unknown", "File upload outcome is unknown; storage remains reserved")
	}
	if endpoint == "files_create" && resp.StatusCode >= 400 {
		retainReservation = false // Explicit upstream rejection did not create a file.
	}
	if r.openAIFiles && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		status := resp.StatusCode
		if status < 400 || status >= 500 || status == http.StatusUnauthorized || status == http.StatusForbidden {
			status = http.StatusBadGateway
		}
		return nil, infraerrors.New(status, "upstream_error", "OpenAI Files request rejected")
	}
	if resp.StatusCode >= 400 {
		return nil, s.deepseekToolsUpstreamError(ctx, c, account, resp, endpoint)
	}
	success := resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices
	if endpoint == "files_content" && success {
		// Stream only the authenticated, origin-bound API response. Receipt URLs
		// in stored metadata are never fetched or used as download destinations.
		writeOpenAIPassthroughResponseHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
		streamDeepseekToolsResponse(c, resp, endpoint)
		return &DeepseekToolsForwardResult{StatusCode: resp.StatusCode, UpstreamHeaders: resp.Header}, nil
	}
	if endpoint == "tts" && success {
		if err := validateDeepseekAudioResponse(resp); err != nil {
			return nil, err
		}
	}
	if (endpoint == "tts" || endpoint == "ocr") && resp.StatusCode == http.StatusOK {
		if endpoint == "ocr" {
			writeOpenAIPassthroughResponseHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
		}
		data := streamDeepseekToolsResponse(c, resp, endpoint)
		return &DeepseekToolsForwardResult{
			StatusCode:      resp.StatusCode,
			Usage:           extractDeepseekToolsUsage(endpoint, body, data, resp.StatusCode),
			UpstreamHeaders: resp.Header,
		}, nil
	}

	data, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, nil)
	if err != nil {
		message := "Failed to read upstream response"
		if errors.Is(err, ErrUpstreamResponseBodyTooLarge) {
			message = "Upstream response too large"
		}
		return nil, infraerrors.New(http.StatusBadGateway, "upstream_error", message).WithCause(err)
	}
	if success && (endpoint == "files_create" || endpoint == "files_delete") {
		store, err := s.deepseekFileStore()
		if err != nil {
			return nil, err
		}
		if endpoint == "files_create" {
			file, err := deepseekUploadedFile(data, account.ID, r.anthropicFiles, r.upload)
			if err != nil {
				return nil, infraerrors.New(http.StatusBadGateway, "api_error", "Invalid upstream file metadata").WithCause(err)
			}
			if r.openAIFiles && file.Purpose != "user_data" {
				return nil, infraerrors.New(http.StatusBadGateway, "api_error", "Unexpected file purpose")
			}
			file.Origin = deepseekStorageOrigin(targetURL)
			// Charge the locally measured single file, not a provider's claim.
			file.Bytes = r.upload.bytes
			commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			if err := uploadStore.CommitDeepseekFileUpload(commitCtx, r.userID, file, reservation); err != nil {
				return nil, errDeepseekFileStore.WithCause(err)
			}
			retainReservation = false
		} else {
			if resp.StatusCode != http.StatusNoContent && !deepseekFileDeleted(data, r.fileID, r.anthropicFiles) {
				return nil, infraerrors.New(http.StatusBadGateway, "api_error", "Upstream did not confirm file deletion")
			}
			if err := deleteDeepseekFileRecord(upstreamCtx, store, r.userID, account.ID, r.fileID); err != nil {
				return nil, errDeepseekFileStore.WithCause(err)
			}
		}
	}
	writeGrokMediaResponse(c, resp, data, s.responseHeaderFilter)
	return &DeepseekToolsForwardResult{
		StatusCode:      resp.StatusCode,
		Usage:           extractDeepseekToolsUsage(endpoint, body, data, resp.StatusCode),
		UpstreamHeaders: resp.Header,
	}, nil
}

// The upstream deletion is final. Retry only the idempotent local operation.
func deleteDeepseekFileRecord(ctx context.Context, store DeepseekFileStore, userID, accountID int64, fileID string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = store.DeleteDeepseekFile(ctx, userID, accountID, fileID); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return err
}

func (s *OpenAIGatewayService) deepseekToolsUpstreamError(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, endpoint string) error {
	body := s.readUpstreamErrorBody(resp)
	msg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	status := resp.StatusCode
	detail := ""
	if s.cfg != nil && s.cfg.Gateway.LogUpstreamErrorBody {
		maxBytes := s.cfg.Gateway.LogUpstreamErrorBodyMaxBytes
		if maxBytes <= 0 {
			maxBytes = 2048
		}
		detail = truncateString(string(body), maxBytes)
	}
	setOpsUpstreamError(c, status, msg, detail)
	clientStatus, errType, clientMsg, matched := applyErrorPassthroughRule(c, account.Platform, status, body, status, grokMediaErrorType(status), msg)
	// Fetch 403 is a URL policy refusal. Other request errors (including
	// invalid inputs, missing files and oversized uploads) also apply to every account.
	fetchPolicyRefusal := endpoint == "fetch" && status == http.StatusForbidden
	accountError := s.shouldFailoverUpstreamError(status) && !fetchPolicyRefusal
	retry := false
	if accountError {
		disable := s.handleOpenAIAccountUpstreamError(ctx, account, status, resp.Header, body, "deepseek-tools-"+endpoint)
		retry = !matched && account.ShouldHandleErrorCode(status) && (disable || s.shouldFailoverOpenAIUpstreamResponse(account, status, msg, body))
	}
	kind := "http_error"
	if retry {
		kind = "failover"
	}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
		Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
		UpstreamStatusCode: status, UpstreamRequestID: resp.Header.Get("x-request-id"),
		Kind: kind, Message: msg, Detail: detail,
	})
	if retry {
		failover := newOpenAIUpstreamFailoverError(status, resp.Header, body, msg, false)
		if status == http.StatusRequestTimeout || (status == http.StatusTooManyRequests && failover.ClientStatusCode == 0) {
			failover.ClientStatusCode = status
			failover.ClientMessage = http.StatusText(status)
			if msg != "" && gjson.ValidBytes(body) {
				failover.ClientMessage = msg
			}
		}
		return failover
	}
	if accountError && !matched && !account.ShouldHandleErrorCode(status) {
		return infraerrors.New(http.StatusBadGateway, "upstream_error", "Upstream gateway error")
	}
	if clientMsg == "" || (!matched && !gjson.ValidBytes(body)) {
		clientMsg = "Upstream rejected the request"
	}
	return infraerrors.New(clientStatus, errType, sanitizeUpstreamErrorMessage(clientMsg))
}

func deepseekAudioError(data []byte) error {
	message := sanitizeUpstreamErrorMessage(strings.TrimSpace(gjson.GetBytes(data, "error.message").String()))
	if message == "" {
		message = "DeepSeek did not return synthesized audio"
	}
	return infraerrors.New(http.StatusBadGateway, "upstream_error", message)
}

// A JSON decoder can consume a read error while probing raw PCM. Keep the
// terminal error observable when the inspected bytes are replayed downstream.
type deepseekAudioReader struct {
	source io.Reader
	err    error
}

func (r *deepseekAudioReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	n, err := r.source.Read(p)
	r.err = err
	return n, err
}

func validateDeepseekAudioResponse(resp *http.Response) error {
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	const maxError = 64 << 10
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(mediaType, "audio/") {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxError))
		return deepseekAudioError(data)
	}
	// Some relays retain the audio Content-Type on JSON errors. Probe only
	// JSON-looking prefixes and replay all inspected bytes for genuine PCM.
	reader := bufio.NewReader(&deepseekAudioReader{source: resp.Body})
	resp.Body = io.NopCloser(reader)
	for n := 1; n <= reader.Size(); n++ {
		start, err := reader.Peek(n)
		if err != nil {
			return nil
		} // Stream copying handles EOF and read failures.
		switch start[n-1] {
		case ' ', '\r', '\n', '\t':
			continue
		case '{':
			var prefix bytes.Buffer
			var envelope struct {
				Error json.RawMessage `json:"error"`
			}
			probe := io.TeeReader(io.LimitReader(reader, maxError), &prefix)
			if err := json.NewDecoder(probe).Decode(&envelope); err == nil && len(envelope.Error) != 0 && string(envelope.Error) != "null" {
				return deepseekAudioError(prefix.Bytes())
			}
			resp.Body = io.NopCloser(io.MultiReader(&prefix, reader))
		}
		break
	}
	return nil
}

func streamDeepseekToolsResponse(c *gin.Context, resp *http.Response, endpoint string) []byte {
	for _, name := range []string{
		"Content-Type",
		"Content-Length",
		"Content-Range",
		"Accept-Ranges",
		"Content-Disposition",
	} {
		if value := strings.TrimSpace(resp.Header.Get(name)); value != "" {
			c.Header(name, value)
		}
	}
	if strings.TrimSpace(c.Writer.Header().Get("Content-Length")) == "" && resp.ContentLength > 0 {
		c.Header("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	if strings.TrimSpace(c.Writer.Header().Get("Content-Type")) == "" {
		contentType := "application/octet-stream"
		if endpoint == "ocr" {
			contentType = "application/json"
		}
		c.Header("Content-Type", contentType)
	}
	c.Status(resp.StatusCode)
	MarkResponseCommitted(c)
	c.Writer.Flush()
	downstream := &deepseekStreamWriter{writer: c.Writer}
	var dest io.Writer = downstream
	var capture deepseekOCRBillingCapture
	if endpoint == "ocr" {
		dest = io.MultiWriter(downstream, &capture)
	}
	n, err := io.Copy(dest, resp.Body)
	if err != nil || (resp.ContentLength > 0 && n != resp.ContentLength) || (endpoint == "tts" && resp.StatusCode == http.StatusOK && n == 0) {
		setOpsUpstreamError(c, http.StatusBadGateway, "Incomplete upstream "+endpoint+" response", "")
		panic(http.ErrAbortHandler)
	}
	return capture.body
}

// Downstream write failures stop delivery, but the same upstream read must
// continue to EOF to distinguish completed billable work from truncation.
type deepseekStreamWriter struct {
	writer gin.ResponseWriter
}

func (w *deepseekStreamWriter) Write(p []byte) (int, error) {
	if w.writer != nil {
		if n, err := w.writer.Write(p); err != nil || n != len(p) {
			w.writer = nil
		} else {
			w.writer.Flush()
		}
	}
	return len(p), nil
}

// Search, fetch and OCR require a completed HTTP 200 result. OCR can return
// an error object after sending keepalive newlines and a 200 status.
func extractDeepseekToolsUsage(endpoint string, reqBody, respBody []byte, status int) DeepseekToolsUsage {
	if status < http.StatusOK || status >= http.StatusMultipleChoices || status == http.StatusNoContent || status == http.StatusResetContent {
		return DeepseekToolsUsage{}
	}
	switch endpoint {
	case "tts":
		if status != http.StatusOK {
			return DeepseekToolsUsage{}
		}
		return DeepseekToolsUsage{Endpoint: endpoint, Units: DeepseekTTSBillingChars(reqBody)}
	case "search", "fetch", "ocr":
		if status != http.StatusOK {
			return DeepseekToolsUsage{}
		}
	case "asr":
	default:
		return DeepseekToolsUsage{}
	}

	if !gjson.ValidBytes(respBody) || gjson.GetBytes(respBody, "error").Type != gjson.Null {
		return DeepseekToolsUsage{}
	}
	units := 0
	switch endpoint {
	case "search":
		if results := gjson.GetBytes(respBody, "results"); results.IsArray() {
			results.ForEach(func(_, item gjson.Result) bool {
				if deepseekHasResultText(item, "url", "link", "title", "snippet", "content", "text") {
					units = 1
					return false
				}
				return true
			})
		}
	case "fetch":
		if content := gjson.GetBytes(respBody, "content"); content.Type == gjson.String && strings.TrimSpace(content.Str) != "" {
			units = 1
		}
	case "ocr":
		object := gjson.GetBytes(respBody, "object")
		if object.Exists() && object.String() != "ocr.result" {
			return DeepseekToolsUsage{}
		}
		if !object.Exists() && !gjson.GetBytes(respBody, "pages").IsArray() {
			return DeepseekToolsUsage{}
		}
		const maxPages = 1000
		if pages := gjson.GetBytes(respBody, "page_count"); pages.Exists() {
			if n, err := strconv.Atoi(pages.Raw); err == nil && pages.Type == gjson.Number && n > 0 && n <= maxPages {
				units = n
			}
		} else if pages := gjson.GetBytes(respBody, "pages"); pages.IsArray() {
			pages.ForEach(func(_, page gjson.Result) bool {
				if deepseekHasResultText(page, "text", "markdown", "content") || deepseekFinishedOCRPage(page) {
					units++
				}
				return units < maxPages
			})
		}
	case "asr":
		if ms := gjson.GetBytes(respBody, "duration_ms"); ms.Type == gjson.Number {
			units = int(math.Ceil(ms.Float() / 1000))
		}
	}
	if units < 0 {
		units = 0
	}
	return DeepseekToolsUsage{Endpoint: endpoint, Units: units}
}

func deepseekHasResultText(item gjson.Result, fields ...string) bool {
	if item.IsObject() {
		for _, field := range fields {
			if v := item.Get(field); v.Type == gjson.String && strings.TrimSpace(v.Str) != "" {
				return true
			}
		}
	}
	return false
}

// A successfully recognized blank page can legitimately contain an empty text string.
func deepseekFinishedOCRPage(page gjson.Result) bool {
	index := page.Get("index")
	number, err := strconv.Atoi(index.Raw)
	reason := page.Get("finish_reason").String()
	return index.Type == gjson.Number && err == nil && number >= 0 && number < 1000 &&
		page.Get("text").Type == gjson.String && (reason == "stop" || reason == "length")
}

// DeepseekTTSBillingChars reads the exact text sent to the synthesis endpoint.
func DeepseekTTSBillingChars(body []byte) int {
	text := gjson.GetBytes(body, "text")
	if !text.Exists() {
		text = gjson.GetBytes(body, "input")
	}
	if text.Type != gjson.String {
		return 0
	}
	return countTTSBillableChars(text.Str)
}

func countTTSBillableChars(text string) int {
	count := 0
	for _, r := range text {
		count++
		if unicode.Is(unicode.Han, r) {
			count++
		}
	}
	return count
}

// deepseekFilesBetaHeader 是官方 Anthropic 兼容 Files API 的 beta 标志。
const deepseekFilesBetaHeader = "files-api-2025-04-14"

// IsDeepseekFilesAnthropicRequest identifies the Anthropic Files API beta token.
func IsDeepseekFilesAnthropicRequest(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	for _, value := range c.Request.Header.Values("anthropic-beta") {
		for token := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), deepseekFilesBetaHeader) {
				return true
			}
		}
	}
	return false
}

// Standalone usage is server-measured and belongs to this settlement call only.
type deepseekSettlementKey struct{}

func (s *OpenAIGatewayService) RecordDeepseekToolUsage(ctx context.Context, input *OpenAIRecordUsageInput, usage DeepseekToolsUsage) error {
	return s.RecordUsage(context.WithValue(ctx, deepseekSettlementKey{}, &usage), input)
}

func deepseekSettlementUsage(ctx context.Context) *DeepseekToolsUsage {
	usage, _ := ctx.Value(deepseekSettlementKey{}).(*DeepseekToolsUsage)
	return usage
}

// Start the drain budget on client disconnect. The API key lease can still revoke the attempt immediately.
func deepseekUpstreamContext(client context.Context, drain time.Duration) (context.Context, context.CancelFunc) {
	parent, release := detachAPIKeyUpstreamContext(client)
	upstream, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(client, func() {
		timer := time.NewTimer(drain)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancel()
		case <-upstream.Done():
		}
	})
	return upstream, func() {
		stop()
		cancel()
		release()
	}
}
