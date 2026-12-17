package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// DeepseekFile is the gateway's upload record. AccountID, Origin and Format stay internal.
type DeepseekFile struct {
	ID        string
	AccountID int64 `json:"account_id,string"`
	Format    string
	Origin    string
	Filename  string
	Bytes     int64
	CreatedAt time.Time
	Purpose   string
	ExpiresAt int64
	MIMEType  string
}

type DeepseekFileStore interface {
	SaveDeepseekFile(ctx context.Context, userID int64, file DeepseekFile) error
	LookupDeepseekFiles(ctx context.Context, userID int64, ids []string) (map[string]DeepseekFile, error)
	ListDeepseekFiles(ctx context.Context, userID int64, page DeepseekFilePage) ([]DeepseekFile, error)
	DeleteDeepseekFile(ctx context.Context, userID, accountID int64, id string) error
}

var (
	errDeepseekFileStore    = infraerrors.ServiceUnavailable("api_error", "File ownership store is temporarily unavailable")
	errDeepseekFileNotFound = infraerrors.NotFound("not_found_error", "File not found")
)

func (s *OpenAIGatewayService) deepseekFileStore() (DeepseekFileStore, error) {
	if s != nil {
		if store, ok := s.cache.(DeepseekFileStore); ok {
			return store, nil
		}
	}
	return nil, errDeepseekFileStore
}

// Inspect every matching field, including repeated or escaped JSON keys. Upstream
// decoders can otherwise interpret a different occurrence from the gateway.
func eachFileField(object gjson.Result, name string, visit func(gjson.Result)) {
	object.ForEach(func(key, value gjson.Result) bool {
		if strings.EqualFold(key.String(), name) {
			visit(value)
		}
		return true
	})
}

func eachFilePart(array gjson.Result, visit func(gjson.Result)) {
	if array.IsArray() {
		array.ForEach(func(_, item gjson.Result) bool {
			visit(item)
			return true
		})
	}
}

func deepseekFileBlockType(block gjson.Result, types ...string) bool {
	matches := false
	block.ForEach(func(key, value gjson.Result) bool {
		matches = strings.EqualFold(key.String(), "type") && slices.Contains(types, value.String())
		return !matches
	})
	return matches
}

// Only rule out references. A possible match still needs the full traversal and
// ownership checks. Ordinary escaped tool output cannot hide file_id or the
// optional, case-sensitive ASCII block types. Escaped letters and '_' can.
func deepseekMayHaveFileID(body []byte, blockTypes ...string) bool {
	if JSONMayEscapePlainASCII(body) {
		return true
	}
	if !containsLiteralFileID(body) {
		return false
	}
	return len(blockTypes) == 0 || slices.ContainsFunc(blockTypes, func(kind string) bool {
		return bytes.Contains(body, []byte(kind))
	})
}

// Match every ASCII case variant without lowercasing the whole body.
func containsLiteralFileID(body []byte) bool {
	for offset := 0; offset < len(body); {
		i := bytes.IndexByte(body[offset:], '_')
		if i < 0 {
			return false
		}
		i += offset
		if i >= 4 && i+2 < len(body) &&
			body[i-4]|0x20 == 'f' && body[i-3]|0x20 == 'i' &&
			body[i-2]|0x20 == 'l' && body[i-1]|0x20 == 'e' &&
			body[i+1]|0x20 == 'i' && body[i+2]|0x20 == 'd' {
			return true
		}
		offset = i + 1
	}
	return false
}

func deepseekFileIDs(body []byte, protocol string) []string {
	if !deepseekMayHaveFileID(body) {
		return nil
	}
	return deepseekFileIDsFromView(parseRawJSONView(body), protocol)
}

// The view is only shared synchronously while its source bytes are unchanged.
// Keep the byte entry point for callers that have not prefiltered their body.
func deepseekFileIDsFromView(view gjson.Result, protocol string) []string {
	var ids []string
	seen := make(map[string]bool)
	add := func(v gjson.Result) {
		id := v.String()
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	readID := func(v gjson.Result) { eachFileField(v, "file_id", add) }
	visitPart := func(block gjson.Result) {
		switch protocol {
		case APIProtocolAnthropic:
			if deepseekFileBlockType(block, "image", "document") {
				eachFileField(block, "source", func(source gjson.Result) {
					if deepseekFileBlockType(source, "file") {
						readID(source)
					}
				})
			}
		case APIProtocolChatCompletions:
			if deepseekFileBlockType(block, "file") {
				readID(block)
				eachFileField(block, "file", readID)
			}
		case APIProtocolResponses:
			if deepseekFileBlockType(block, "input_file", "input_image") {
				readID(block)
			}
		}
	}
	content := func(parts gjson.Result) {
		eachFilePart(parts, func(block gjson.Result) {
			visitPart(block)
			if protocol == APIProtocolAnthropic && deepseekFileBlockType(block, "tool_result") {
				eachFileField(block, "content", func(nested gjson.Result) { eachFilePart(nested, visitPart) })
			}
		})
	}
	field := "messages"
	if protocol == APIProtocolResponses {
		field = "input"
	}
	eachFileField(view, field, func(messages gjson.Result) {
		eachFilePart(messages, func(message gjson.Result) {
			eachFileField(message, "content", content)
			if protocol == APIProtocolResponses {
				visitPart(message)
				eachFileField(message, "output", content)
			}
		})
	})
	return ids
}

type deepseekFileBinding struct {
	accountID int64
	origin    string
}

func lookupDeepseekFileBinding(ctx context.Context, cache GatewayCache, userID int64, ids []string) (deepseekFileBinding, error) {
	var owner deepseekFileBinding
	for _, id := range ids {
		if userID <= 0 || !isValidDeepseekFileID(id) {
			return owner, errDeepseekFileNotFound
		}
	}
	store, ok := cache.(DeepseekFileStore)
	if !ok {
		return owner, errDeepseekFileStore
	}
	files, err := store.LookupDeepseekFiles(ctx, userID, ids)
	if err != nil {
		return owner, errDeepseekFileStore.WithCause(err)
	}
	for _, id := range ids {
		f := files[id]
		if f.AccountID <= 0 || f.Origin == "" || (IsOpenAIFileScope(ctx) && f.ExpiresAt != 0 && f.ExpiresAt <= time.Now().Unix()) {
			return deepseekFileBinding{}, errDeepseekFileNotFound
		}
	}
	for _, id := range ids {
		f := files[id]
		binding := deepseekFileBinding{f.AccountID, f.Origin}
		if owner.accountID != 0 && owner != binding {
			return deepseekFileBinding{}, invalidFileRequest("Referenced files belong to different upstreams")
		}
		owner = binding
	}
	return owner, nil
}

type deepseekFileAccountKey struct{}

type deepseekReferences struct {
	userID                int64
	ids                   []string
	binding               deepseekFileBinding
	legacyMaxOutputTokens int
}
type deepseekReferencesKey struct{}

type deepseekDestinationError struct{ error }

func writeDeepseekReferenceError(c *gin.Context, err error) error {
	e := infraerrors.FromError(err)
	write := writeResponsesError
	switch path := c.Request.URL.Path; {
	case strings.Contains(path, "/messages"):
		write = writeAnthropicError
	case strings.Contains(path, "/chat/completions"):
		write = writeChatCompletionsError
	}
	write(c, int(e.Code), e.Reason, e.Message)
	MarkResponseCommitted(c)
	return fmt.Errorf("%w: %w", errInvalidGatewayRequest, err)
}

// Ordinary Anthropic API-key accounts can be configured against DeepSeek too.
// Inspect the final Messages body at request construction, including retries.
func (s *GatewayService) verifyAnthropicDeepseekFiles(ctx context.Context, c *gin.Context, account *Account, dest *url.URL, body []byte) error {
	if !isDeepseekOfficialHost(dest.String()) {
		return nil
	}
	ids := deepseekFileIDs(body, APIProtocolAnthropic)
	if len(ids) == 0 {
		return nil
	}
	user, _ := ctx.Value(ctxkey.UserID).(int64)
	ref := deepseekReferences{userID: user, ids: ids}
	if err := verifyDeepseekFileDestination(context.WithValue(ctx, deepseekReferencesKey{}, ref), s.cache, account, dest); err != nil {
		return writeDeepseekReferenceError(c, err)
	}
	return nil
}

func hasTopLevelJSONField(body []byte, name string) bool {
	return hasTopLevelJSONViewField(parseRawJSONView(body), name)
}

func hasTopLevelJSONViewField(view gjson.Result, name string) bool {
	found := false
	view.ForEach(func(key, _ gjson.Result) bool {
		found = strings.EqualFold(key.String(), name)
		return !found
	})
	return found
}

func chatUsesResponsesShape(body []byte) bool {
	return !hasTopLevelJSONField(body, "messages") && hasTopLevelJSONField(body, "input")
}

// Resolve the same history shape that forwarding will consume. Native input
// takes precedence over an accompanying legacy Messages history.
func (s *OpenAIGatewayService) PrepareDeepseekFileIngress(ctx context.Context, platform, protocol string, userID int64, body []byte) (context.Context, []byte, error) {
	// No history-shape normalization can reveal a file_id absent from the
	// original bytes. Re-evaluate for each supplied body, including rewrites.
	if !deepseekMayHaveFileID(body) {
		return ctx, body, nil
	}
	view := parseRawJSONView(body)
	fileView := view
	var legacyMaxOutputTokens int
	if protocol == APIProtocolResponses && hasTopLevelJSONViewField(view, "messages") {
		if len(deepseekFileIDsFromView(view, APIProtocolChatCompletions)) > 0 {
			var originalMaxOutputTokens int
			normalized, _, err := normalizeResponsesLegacyIngress(body, legacyResponsesIngressOptions{
				minOutputTokens:         configuredMinOutputTokens(s.cfg),
				originalMaxOutputTokens: &originalMaxOutputTokens,
			})
			if err != nil {
				return ctx, body, invalidFileRequest("Invalid legacy Responses file input")
			}
			// Normalization invalidates the original view. Reapply the negative
			// guard and parse only the bytes that ownership will consume.
			fileView = gjson.Result{}
			if deepseekMayHaveFileID(normalized) {
				fileView = parseRawJSONView(normalized)
			}
			if !hasDeepSeekCatalog(body) && !deepSeekChatWebHistory(body) {
				body = normalized
				legacyMaxOutputTokens = originalMaxOutputTokens
			}
		}
	}
	if protocol == APIProtocolChatCompletions && !hasTopLevelJSONViewField(view, "messages") && hasTopLevelJSONViewField(view, "input") {
		protocol = APIProtocolResponses
	}
	ids := deepseekFileIDsFromView(fileView, protocol)
	if len(ids) == 0 {
		return ctx, body, nil
	}
	ref := deepseekReferences{userID: userID, ids: ids, legacyMaxOutputTokens: legacyMaxOutputTokens}
	if platform == PlatformDeepseek {
		var err error
		ref.binding, err = lookupDeepseekFileBinding(ctx, s.cache, userID, ids)
		if err != nil {
			return ctx, body, deepseekReferenceError(err)
		}
		ctx = withDeepseekFileAccount(ctx, ref.binding.accountID)
	}
	return context.WithValue(ctx, deepseekReferencesKey{}, ref), body, nil
}

func deepseekReferenceError(err error) error {
	if errors.Is(err, errDeepseekFileNotFound) {
		return invalidFileRequest("Referenced file not found")
	}
	return err
}

// Verify the final URL on each attempt. An OpenAI-platform mapping can also
// serve the official DeepSeek endpoint.
func withDeepseekWireFiles(req *http.Request, account *Account, protocol string, body []byte) *http.Request {
	if account.Platform != PlatformDeepseek && !isDeepseekOfficialHost(req.URL.String()) {
		return req
	}
	ids := deepseekFileIDs(body, protocol)
	if len(ids) == 0 {
		return req
	}
	if protocol == APIProtocolAnthropic {
		// Header overrides and client betas can use different wire casing and multiple lines.
		var betas []string
		for key, values := range req.Header {
			if strings.EqualFold(key, "anthropic-beta") {
				betas = append(betas, values...)
				delete(req.Header, key)
			}
		}
		setHeaderRaw(req.Header, "anthropic-beta", mergeAnthropicBeta([]string{deepseekFilesBetaHeader}, strings.Join(betas, ",")))
	}
	ctx := req.Context()
	ref, ok := ctx.Value(deepseekReferencesKey{}).(deepseekReferences)
	if !ok {
		ref.userID, _ = ctx.Value(ctxkey.UserID).(int64)
	}
	ref.ids = ids
	return req.WithContext(context.WithValue(ctx, deepseekReferencesKey{}, ref))
}

func verifyDeepseekFileDestination(ctx context.Context, cache GatewayCache, account *Account, dest *url.URL) error {
	ref, ok := ctx.Value(deepseekReferencesKey{}).(deepseekReferences)
	if !ok || (account.Platform != PlatformDeepseek && !isDeepseekOfficialHost(dest.String())) {
		return nil
	}
	owner, err := lookupDeepseekFileBinding(ctx, cache, ref.userID, ref.ids)
	if err != nil {
		return deepseekReferenceError(err)
	}
	if owner.accountID != account.ID || owner.origin != deepseekStorageOrigin(dest) {
		return invalidFileRequest("Referenced file not found")
	}
	return nil
}

func withDeepseekFileAccount(ctx context.Context, accountID int64) context.Context {
	if accountID == 0 {
		return ctx
	}
	return context.WithValue(ctx, deepseekFileAccountKey{}, accountID)
}

var errInvalidGatewayRequest = errors.New("invalid client request")

// Mark local request errors at the point of decoding or validation. Upstream
// JSON and transport errors may have the same underlying Go error type.
func rejectGatewayRequest(c *gin.Context, writeError compatErrorWriter, message string, cause error) error {
	writeError(c, http.StatusBadRequest, "invalid_request_error", message)
	return fmt.Errorf("%w: %w", errInvalidGatewayRequest, cause)
}

func (s *OpenAIGatewayService) selectPinnedOpenAIAccount(ctx context.Context, req OpenAIAccountScheduleRequest) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error) {
	decision := OpenAIAccountScheduleDecision{Layer: openAIAccountScheduleLayerSessionSticky}
	if req.StickyAccountID <= 0 || strings.TrimSpace(req.SessionHash) == "" {
		return nil, decision, ErrNoAvailableAccounts
	}
	req.PreserveStickyBinding = true
	req.DisableStickyEscape = true
	scheduler := &defaultOpenAIAccountScheduler{service: s}
	selection, _, err := scheduler.selectBySessionHash(ctx, req)
	if err != nil {
		return nil, decision, err
	}
	if selection == nil || selection.Account == nil {
		return nil, decision, ErrNoAvailableAccounts
	}
	decision.StickySessionHit = true
	decision.SelectedAccountID = selection.Account.ID
	decision.SelectedAccountType = selection.Account.Type
	return selection, decision, nil
}

// DeepseekToolsGroupKind identifies model-less standalone routes during multi-group auth.
const DeepseekToolsGroupKind = "deepseek_tools"

func IsDeepseekToolsRoute(route string) bool {
	switch route {
	case "/v1/tools/search", "/v1/tools/fetch", "/v1/tools/ocr", "/v1/tools/asr", "/v1/tools/tts", "/v1/files", "/v1/files/:file_id", "/v1/files/:file_id/content":
		return true
	}
	return false
}

type deepseekGroupFileKey struct{}

func WithDeepseekGroupFile(ctx context.Context, fileID string) context.Context {
	return context.WithValue(ctx, deepseekGroupFileKey{}, fileID)
}
