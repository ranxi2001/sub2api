package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// These are compatibility observations, not plaintext history or a substitute
// for admission. Redis shares them when available; local adapters expire them
// with affinity. Neither storage mode can reconstruct unknown task contents.
// An old/first-seen payload has no observation and follows ordinary admission.
const openAIAgentRecoveryMaxEntries = 65536

type openAIAgentRecoveryContextKey struct{}

type openAIAgentRecoveryBinding struct {
	accountID  int64
	config     [32]byte
	wire       [32]byte
	expiresAt  time.Time
	conflicted bool
	pending    string
	failed     bool
}

type openAIAgentRecoveryState struct {
	mu         sync.Mutex
	bindings   map[[32]byte]openAIAgentRecoveryBinding
	toolProofs map[string]openAIToolLocalRecord
	toolEpochs map[string]openAIToolLocalRecord
}

type openAIAgentRecoveryRequest struct {
	codexHTTPHistory
	omitted400History    bool // one authorized, same-route HTTP 400 history replacement
	retry400Route        *openAIAgentRecoveryBinding
	omittedHistory       bool // explicit Beta sanitization; preserve the resulting input and prohibit replay
	disableOwnerBinding  bool
	previousResponseID   string
	inputDigest          [32]byte
	replaySource         []byte // immutable pre-builder source, never a retry's mutable wire
	nativeReplayPrepared bool
	nativeAccountID      int64
	replayControlsDigest [32]byte
	apiControlsDigest    [32]byte
	controlFingerprints  openAI409ControlFingerprints
	apiFingerprints      openAI409ControlFingerprints
	apiInputDigest       [32]byte
	apiReplayPrepared    bool
	oauthInputDigest     [32]byte
	oauthControlsDigest  [32]byte
	oauthFingerprints    openAI409ControlFingerprints
	oauthReplayPrepared  bool
	omittedSource        *openAIAgentRecoveryRequest
	shadowModel          string // original requested model, independent of account/channel projection
	shadowReadableIntent bool
	shadowCandidate      *openAIReadableShadow
	shadowOutputSafe     bool
	shadowUnsafeOutput   bool
	shadowFences         map[string]string
	shadowObservation    *openAIReadableShadowObservation
	keyID                int64
	userID               int64
	httpResponsePointer  bool
	discoveryScope       string
	httpDiscoveryTask    string // digest of the authenticated HTTP user history, never the input
	delivery             *openAIAgentRecoveryDelivery
	outputs              [][32]byte
	disallowLearning     bool
	nativeCompaction     bool
	lookupErr            error
	toolResult           bool
	known                map[[32]byte]bool
	keys                 [][32]byte
	items                [][32]byte
	owner                *openAIAgentRecoveryBinding
	conflict             bool
	mixedOwners          bool // different completed producers, not a delivery conflict
	groupID              int64
	model                string
	session              string

	toolProofs             map[string]openAIToolProofSnapshot
	diagnostics            openAIRecoveryDiagnostics
	completedOwners        map[[32]byte]openAIAgentRecoveryBinding
	requireCompletedOwners bool // mixed WS omission retains each original completed route
}

// WithOpenAIAgentMessageRecovery observes only opaque item identities. A route
// becomes eligible for transparent continuation only after this same key,
// group, session and model consumed or generated the intact items on native
// HTTP Responses. Generated ownership routes the first consumption back to its
// producer; it cannot prove a provider will accept its own output in the future.
// Ordinary sticky writes, HTTP 200 and reasoning are not proof.
func (s *OpenAIGatewayService) WithOpenAIAgentMessageRecovery(ctx context.Context, c *gin.Context, body []byte, sessionHash, model string) context.Context {
	if s.openAILegacyCompatibility() {
		// Mask any inherited snapshot; compatibility must not consult or publish
		// agent-owner records, nor create bound/no-replay state.
		return context.WithValue(ctx, openAIAgentRecoveryContextKey{}, (*openAIAgentRecoveryRequest)(nil))
	}
	request := &openAIAgentRecoveryRequest{groupID: getOpenAIGroupIDFromContext(c), model: model, session: sessionHash}
	request.disableOwnerBinding = s != nil && s.cfg != nil && s.cfg.Gateway.DisableEncryptedAgentOwnerBinding
	if request.disableOwnerBinding || (openAI409HasProviderState(body) && s != nil && s.settingService != nil && s.settingService.IsOpenAI409OmitEncryptedHistoryEnabled(ctx)) || openAIAgentRecoveryHTTPUser(c, getAPIKeyIDFromContext(c)) > 0 {
		// An authenticated HTTP response pointer must remain on its actual
		// producer even with Beta off and without any encrypted-agent owner.
		request.previousResponseID = strings.TrimSpace(gjson.GetBytes(body, "previous_response_id").String())
	}
	keyID := getAPIKeyIDFromContext(c)
	request.keyID = keyID
	request.userID = openAIReadableRecoveryUser(c, keyID)
	request.httpResponsePointer = openAIAgentRecoveryHTTPUser(c, keyID) > 0
	request.shadowModel = gjson.GetBytes(body, "model").String()
	if strings.TrimSpace(request.shadowModel) == "" {
		// A follow-up WS frame may legally inherit its client model. Use the
		// authenticated current-frame preflight value, never the mapped model
		// argument or the connection's initial model after an explicit switch.
		request.shadowModel = openAIWSRecoveryClientModelFromContext(c)
	}
	// This view is local to the unchanged body in this call. Do not retain it
	// in the recovery snapshot or reuse it after normalization/rebuilding.
	input := gjson.GetBytes(body, "input")
	items := input.Array()
	request.shadowReadableIntent = openAI409InputHasReadableIntent(body, input, items)
	request.shadowObservation, _ = ctx.Value(openAIReadableShadowContextKey{}).(*openAIReadableShadowObservation)
	if request.shadowObservation != nil {
		request.shadowFences = request.shadowObservation.fences
	}
	if request.httpResponsePointer && request.userID > 0 && keyID > 0 && sessionHash != "" && model != "" &&
		request.shadowObservation == nil && !openAI409HasProviderState(body) && GetOpenAIClientTransport(c) != OpenAIClientTransportWS {
		for _, item := range items {
			request.httpDiscoveryTask = openAIHTTPDiscoveryTask(request.httpDiscoveryTask, item)
		}
	}
	request.nativeCompaction = isOpenAINativeCompactionV2(c)
	request.disallowLearning = isOpenAIResponsesCompactPath(c) || request.nativeCompaction
	request.discoveryScope = request.sameUserScope(c, body)
	if s == nil || keyID <= 0 || sessionHash == "" || model == "" {
		return context.WithValue(ctx, openAIAgentRecoveryContextKey{}, request)
	}
	if (bytes.Contains(body, []byte("agent_message")) || bytes.Contains(body, []byte(`\u`))) &&
		(!utf8.Valid(body) || !openAIEncryptedJSONUnambiguous(body)) {
		request.conflict = true
		request.diagnostics.subreason = "input_invalid"
		return context.WithValue(ctx, openAIAgentRecoveryContextKey{}, request)
	}
	request.items = openAIAgentRecoveryItemDigests(body)
	request.diagnostics.tools, _ = inspectOpenAIWSCompletedToolInput(items)
	request.diagnostics.shadow, _ = ctx.Value(openAIRecoveryShadowStateKey{}).(openAIRecoveryShadowState)
	request.diagnostics.owners = openAIRecoveryOwnerCounts{observed: true, total: len(request.items), unexamined: len(request.items)}
	if request.preservesHistory() {
		request.inputDigest = openAIAgentRecoveryInputDigest(body)
		request.replaySource = append([]byte(nil), body...)
	}
	input.ForEach(func(_, item gjson.Result) bool {
		request.toolResult = request.toolResult || isCodexToolCallOutputItemType(item.Get("type").String())
		return !request.toolResult
	})
	for _, item := range request.items {
		request.keys = append(request.keys, request.itemKey(item))
	}
	state := &s.agentMessageRecovery
	shared, _ := s.cache.(OpenAIAgentRecoveryCache)
	storeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for _, key := range request.keys {
		binding, found, err := s.awaitOpenAIAgentRecovery(storeCtx, shared, state, key)
		request.diagnostics.owners.observe(binding, found, err)
		if err != nil {
			detail := openAIRecoveryOwnerDetail(binding, found)
			var recovery *OpenAIAgentRecoveryError
			if errors.As(err, &recovery) && recovery.Reason == "store_unavailable" {
				detail = "owner_lookup_unavailable"
			}
			request.lookupErr = withOpenAIRecoveryDiagnostics(err, request, detail)
			break
		}
		if !found {
			continue
		}
		if binding.conflicted {
			request.conflict = true
			request.diagnostics.subreason = "owner_record_conflicted"
			break
		}
		if request.ownerBindingRequired() && !sameOpenAIAgentRecoveryRoute(*request.owner, binding) {
			// Keep scanning: a later item may carry a pending/failed/conflict
			// fence. Completed route differences alone may be rebuilt explicitly.
			request.mixedOwners = true
		}
		if request.known == nil {
			request.known = make(map[[32]byte]bool)
		}
		request.known[key] = true
		if request.completedOwners == nil {
			request.completedOwners = make(map[[32]byte]openAIAgentRecoveryBinding)
		}
		request.completedOwners[key] = binding
		copy := binding
		request.owner = &copy
	}
	return context.WithValue(ctx, openAIAgentRecoveryContextKey{}, request)
}

// This proof is private to the before-write route check. A public conflict code,
// a subset of completed items or a last-item owner cannot authorize omission.
func (r *openAIAgentRecoveryRequest) hasCompletedMixedOwners() bool {
	if r == nil || !r.mixedOwners || r.conflict || r.lookupErr != nil || len(r.keys) < 2 {
		return false
	}
	for _, key := range r.keys {
		binding, found := r.completedOwners[key]
		if !found || !r.known[key] || binding.pending != "" || binding.failed || binding.conflicted {
			return false
		}
	}
	return true
}

func (r *openAIAgentRecoveryRequest) completedOwnerUnchanged(key [32]byte, actual openAIAgentRecoveryBinding, found bool) bool {
	if !r.requireCompletedOwners {
		return true
	}
	expected, known := r.completedOwners[key]
	return known && found && actual.pending == "" && !actual.failed && !actual.conflicted && sameOpenAIAgentRecoveryRoute(expected, actual)
}

func openAIAgentRecoveryFromContext(ctx context.Context) *openAIAgentRecoveryRequest {
	request, _ := ctx.Value(openAIAgentRecoveryContextKey{}).(*openAIAgentRecoveryRequest)
	return request
}

func openAIAgentRecoveryBound(ctx context.Context) bool {
	request := openAIAgentRecoveryFromContext(ctx)
	// Evidence still requires native integrity/delivery protection in opt-out
	// mode. This must not be used to decide whether to pin the producer account.
	return request != nil && (request.owner != nil || request.conflict || request.mixedOwners || request.lookupErr != nil || request.preservesHistory() || request.previousResponseID != "")
}

func (r *openAIAgentRecoveryRequest) ownerBindingRequired() bool {
	return r != nil && r.owner != nil && !r.disableOwnerBinding
}

func (r *openAIAgentRecoveryRequest) preservesHistory() bool {
	return r != nil && (r.omitted400History || r.omittedHistory || (r.disableOwnerBinding && len(r.items) > 0))
}

func (r *openAIAgentRecoveryRequest) configureCodexHistory(opts *codexOAuthTransformOptions, httpTransport bool) {
	opts.PreserveReadableReplay = r.preservesHistory()
	if httpTransport && r != nil && r.nativeReplayPrepared && !r.omittedHistory && !r.omitted400History && !r.disallowLearning {
		opts.protectedHistory = &r.codexHTTPHistory
	}
}

func openAIAgentRecoveryPreservesHistory(ctx context.Context) bool {
	return openAIAgentRecoveryFromContext(ctx).preservesHistory()
}

// Keep the complete input, including ordinary history and executed tool
// results. Only JSON object-key ordering is ignored, never array order/numbers.
func openAIAgentRecoveryInputDigest(body []byte) [32]byte {
	decoder := json.NewDecoder(strings.NewReader(gjson.GetBytes(body, "input").Raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return [32]byte{}
	}
	return openAIAgentRecoveryInputValueDigest(value)
}

func (s *OpenAIGatewayService) preserveOpenAIAgentHistory(body []byte) bool {
	return s != nil && !s.openAILegacyCompatibility() && s.cfg != nil && s.cfg.Gateway.DisableEncryptedAgentOwnerBinding && len(openAIAgentRecoveryItemDigests(body)) > 0
}

func openAIAgentRecoveryItemDigests(body []byte) [][32]byte {
	return openAIAgentRecoveryDigests(body, "input")
}

func openAIAgentRecoveryDigests(body []byte, path string) [][32]byte {
	if !bytes.Contains(body, []byte("agent_message")) && !bytes.Contains(body, []byte(`\u`)) {
		return nil
	}
	var items [][32]byte
	visit := func(item gjson.Result) {
		if item.Get("type").String() != "agent_message" {
			return
		}
		opaque := item.Get("encrypted_content").Type == gjson.String && item.Get("encrypted_content").String() != ""
		item.Get("content").ForEach(func(_, part gjson.Result) bool {
			opaque = opaque || part.Get("type").String() == "encrypted_content"
			return true
		})
		if opaque {
			// Hash the entire original item, including author/recipient and the
			// readable envelope. Do not interpret/decrypt the opaque value.
			// Canonicalize JSON object order only; numbers remain exact. Normal
			// request transforms can reorder fields without changing the item.
			decoder := json.NewDecoder(bytes.NewReader([]byte(item.Raw)))
			decoder.UseNumber()
			var value any
			if decoder.Decode(&value) == nil {
				canonical, err := json.Marshal(value)
				if err == nil {
					items = append(items, sha256.Sum256(canonical))
				}
			}
		}
	}
	input := gjson.GetBytes(body, path)
	if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool { visit(item); return true })
	} else if input.IsObject() {
		visit(input)
	}
	return items
}

func sameOpenAIAgentRecoveryRoute(a, b openAIAgentRecoveryBinding) bool {
	return a.accountID == b.accountID && a.config == b.config && a.wire == b.wire
}

func openAIAgentRecoveryConfig(account *Account, model string) [32]byte {
	// Exact routing/auth identity fails closed on rotation or route edits.
	// No credential or digest is logged, serialized externally or decrypted.
	value, _ := json.Marshal([]any{account.ID, account.Type, account.GetMappedModel(model),
		account.GetOpenAIBaseURL(), account.GetAPIProtocol(), account.GetChatGPTAccountID(),
		account.GetCredential("api_key"), account.GetCredential("access_token"),
		account.IsExcelBPSEnabledForModel(model), account.IsPrismBrowserEnabledForModel(model),
		account.IsOpenAIPassthroughEnabled(), account.IsCopilotSDKEnabled(), account.IsSIWCEnabled()})
	return sha256.Sum256(value)
}

func openAIAgentCompletedResponse(body []byte, nested bool) bool {
	if !utf8.Valid(body) || !openAIEncryptedJSONUnambiguous(body) {
		return false
	}
	response := gjson.Parse(openAIWSPayloadStringView(body))
	if nested {
		response = response.Get("response")
	}
	return response.Get("status").String() == "completed" && response.Get("error").Type == gjson.Null
}

func (s *OpenAIGatewayService) checkOpenAIAgentRecoveryAccount(ctx context.Context, account *Account) error {
	request := openAIAgentRecoveryFromContext(ctx)
	if request == nil {
		return nil
	}
	if request.omitted400History && (request.retry400Route == nil || account == nil ||
		account.ID != request.retry400Route.accountID || openAIAgentRecoveryConfig(account, request.model) != request.retry400Route.config) {
		return openAIAgentRecoveryError("route_changed")
	}
	if request.lookupErr != nil {
		return request.lookupErr
	}
	if request.conflict {
		return openAIRecoveryDiagnosticError("owner_conflict", request.diagnostics.subreason, request)
	}
	if request.mixedOwners {
		detail := "owner_delivery_unknown"
		if request.hasCompletedMixedOwners() {
			detail = "mixed_completed_owners"
		}
		return openAIRecoveryDiagnosticError("owner_conflict", detail, request)
	}
	// Provider-side response state is never made portable by the agent policy,
	// even on a pointer-only request with no known opaque item owner.
	if request.previousResponseID != "" {
		owner, err := s.getOpenAIWSStateStore().GetResponseAccount(ctx, request.groupID, request.previousResponseID)
		if err != nil {
			return openAIAgentRecoveryError("store_unavailable")
		}
		if owner <= 0 || account == nil || owner != account.ID {
			return openAIAgentRecoveryError("owner_unavailable")
		}
		if request.httpResponsePointer && !account.IsOpenAIApiKey() {
			return openAIAgentRecoveryError("http_previous_response_unsupported")
		}
	}
	if !request.ownerBindingRequired() {
		return nil
	}
	if account == nil || account.ID != request.owner.accountID {
		return openAIAgentRecoveryError("owner_unavailable")
	}
	if openAIAgentRecoveryConfig(account, request.model) != request.owner.config {
		return openAIAgentRecoveryError("route_changed")
	}
	return nil
}

func (s *OpenAIGatewayService) checkOpenAIAgentRecoveryDispatch(ctx context.Context, c *gin.Context, account *Account, body []byte) error {
	if err := s.checkOpenAIAgentRecoveryAccount(ctx, account); err != nil {
		return err
	}
	if !openAIAgentRecoveryBound(ctx) {
		return nil
	}
	model := gjson.GetBytes(body, "model").String()
	// Native remote compaction v2 stays on the proven HTTP Responses route and is
	// rechecked against the owner's exact wire at send time. The legacy
	// /responses/compact bridge rewrites the body and endpoint, so it remains
	// outside this contract.
	if !account.IsOpenAI() || account.HasManagedOpenAIConnections() || account.AuthConnectionID != "" ||
		(account.IsOpenAIPassthroughEnabled() && !openAI409UsesNativeAPIKey(ctx, account)) || account.IsCopilotSDKEnabled() || account.IsSIWCEnabled() ||
		account.IsExcelBPSEnabledForModel(model) || account.IsPrismBrowserEnabledForModel(model) ||
		isOpenAIResponsesCompactPath(c) ||
		(isOpenAINativeCompactionV2(c) && shouldForwardDeepSeekResponsesCompactViaChatCompletions(account, body)) ||
		shouldForwardDeepSeekResponsesLiteViaChatCompletions(account, body) ||
		s.resolveUpstreamProtocolFor(ctx, account, APIProtocolResponses, upstreamRoutingModel(account, body, "")) != APIProtocolResponses {
		return openAIAgentRecoveryError("route_changed")
	}
	return nil
}

// This gate is called only at the real native HTTP send, after routing,
// transformation, account revalidation and final credential/header selection.
// It captures the exact admitted route; success publication never re-reads a
// possibly changed account or reconstructs a task from an envelope.
func (s *OpenAIGatewayService) prepareOpenAIAgentRecoveryAttempt(ctx context.Context, account *Account, req *http.Request) (func(bool), error) {
	noop := func(bool) {}
	if ctx.Err() != nil {
		return noop, ctx.Err()
	}
	request := openAIAgentRecoveryFromContext(ctx)
	if request == nil || request.keyID <= 0 || request.session == "" || request.model == "" {
		return noop, nil
	}
	if request.disallowLearning {
		if request.nativeCompaction && (request.owner != nil || request.preservesHistory() || request.previousResponseID != "") {
			return noop, s.checkOpenAIAgentRecoveryCompaction(ctx, account, req)
		}
		return noop, nil
	}
	if request.delivery != nil {
		request.delivery.finish(false)
	}
	request.outputs = nil
	request.shadowOutputSafe = false
	request.shadowUnsafeOutput = false
	request.shadowCandidate = nil
	request.delivery = nil
	if err := s.checkOpenAIAgentRecoveryAccount(ctx, account); err != nil {
		return noop, err
	}
	if err := s.checkOpenAIReadableShadowObservation(ctx, request.shadowObservation); err != nil {
		return noop, withOpenAIRecoveryDiagnostics(err, request, "")
	}
	if err := s.recheckOpenAIToolProofs(ctx, request); err != nil {
		return noop, err
	}
	if request.omittedSource != nil {
		// Re-read every original item at the actual send, even though opaque
		// bytes were removed. Losing history must not lose a delivery fence.
		source := *request.omittedSource
		source.disableOwnerBinding = true
		if err := s.checkOpenAIAgentRecoveryRecords(ctx, &source, openAIAgentRecoveryBinding{}); err != nil {
			return noop, err
		}
	}
	// Managed credentials and adapters need their own route ownership contract.
	if !account.IsOpenAI() || account.HasManagedOpenAIConnections() || account.AuthConnectionID != "" ||
		(account.IsOpenAIPassthroughEnabled() && !openAI409UsesNativeAPIKey(ctx, account)) || account.IsCopilotSDKEnabled() || account.IsSIWCEnabled() {
		if request.owner != nil || request.preservesHistory() {
			return noop, openAIAgentRecoveryRefusal(ctx, "unsupported_adapter")
		}
		return noop, nil
	}
	if req.GetBody == nil {
		if !request.preservesHistory() && len(request.items) == 0 && request.owner == nil && request.previousResponseID == "" {
			return noop, nil
		}
		return noop, openAIAgentRecoveryRefusal(ctx, "body_unreadable")
	}
	reader, err := req.GetBody()
	if err != nil {
		if !request.preservesHistory() && len(request.items) == 0 && request.owner == nil && request.previousResponseID == "" {
			return noop, nil
		}
		return noop, openAIAgentRecoveryRefusal(ctx, "body_unreadable")
	}
	body, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		if !request.preservesHistory() && len(request.items) == 0 && request.owner == nil && request.previousResponseID == "" {
			return noop, nil
		}
		return noop, openAIAgentRecoveryRefusal(ctx, "body_unreadable")
	}
	if !utf8.Valid(body) || !openAIEncryptedJSONUnambiguous(body) {
		if !request.preservesHistory() && len(request.items) == 0 && request.owner == nil && request.previousResponseID == "" {
			return noop, nil
		}
		return noop, openAIAgentRecoveryRefusal(ctx, "body_unreadable")
	}
	expectedInput, expectedControls := request.inputDigest, request.replayControlsDigest
	expectedFingerprints, fingerprintSource := request.controlFingerprints, "original_replay"
	if request.nativeReplayPrepared && !request.omittedHistory {
		if request.nativeAccountID != account.ID {
			return noop, openAIAgentRecoveryRefusal(ctx, "route_identity")
		}
		expectedInput = request.nativeInputDigest
		if request.nativeInstructions != "" {
			instructions := gjson.GetBytes(body, "instructions")
			if instructions.Type != gjson.String || instructions.String() != request.nativeInstructions {
				return noop, openAIAgentRecoveryRefusal(ctx, "input_integrity")
			}
		}
	}
	if request.omittedHistory && account.IsOpenAIApiKey() && request.apiReplayPrepared {
		expectedInput, expectedControls = request.apiInputDigest, request.apiControlsDigest
		expectedFingerprints, fingerprintSource = request.apiFingerprints, "api_key_replay"
	}
	if request.omittedHistory && account.UsesOpenAICodexProtocol() {
		if !request.oauthReplayPrepared {
			return noop, openAIAgentRecoveryError("wire_changed")
		}
		expectedInput, expectedControls = request.oauthInputDigest, request.oauthControlsDigest
		expectedFingerprints, fingerprintSource = request.oauthFingerprints, "oauth_replay"
	}
	if request.preservesHistory() && openAIAgentRecoveryInputDigest(body) != expectedInput {
		if request.omittedHistory {
			logger.FromContext(ctx).Warn("openai.encrypted_history_409_refused", zap.String("stage", "input_integrity"))
		}
		return noop, openAIAgentRecoveryRefusal(ctx, "input_integrity")
	}
	if request.omittedHistory {
		previousResponsePresent := gjson.GetBytes(body, "previous_response_id").Exists()
		conversationPresent := gjson.GetBytes(body, "conversation").Exists()
		controlsDigestChanged := openAI409ControlsDigest(body) != expectedControls
		if previousResponsePresent || conversationPresent || controlsDigestChanged {
			report := openAI409ControlDiagnostic(body, expectedFingerprints, fingerprintSource, controlsDigestChanged, previousResponsePresent, conversationPresent)
			return noop, openAIRecoveryControlsWireRefusal(ctx, report)
		}
	}
	if request.previousResponseID != "" && gjson.GetBytes(body, "previous_response_id").String() != request.previousResponseID {
		return noop, openAIAgentRecoveryError("owner_unavailable")
	}
	items := openAIAgentRecoveryItemDigests(body)
	if len(items) != len(request.items) {
		if request.owner != nil || request.preservesHistory() {
			return noop, openAIAgentRecoveryError("wire_changed")
		}
		return noop, nil
	}
	for i := range items {
		if items[i] != request.items[i] {
			if request.owner != nil || request.preservesHistory() {
				return noop, openAIAgentRecoveryError("wire_changed")
			}
			return noop, nil
		}
	}
	wire := openAIAgentRecoveryWireDigest(req.URL.String(), req.Header, gjson.GetBytes(body, "model").String())
	binding := openAIAgentRecoveryBinding{accountID: account.ID, config: openAIAgentRecoveryConfig(account, request.model), wire: wire, expiresAt: time.Now().Add(s.openAIWSSessionStickyTTL())}
	if request.omitted400History && (request.retry400Route == nil || !sameOpenAIAgentRecoveryRoute(*request.retry400Route, binding)) {
		return noop, openAIAgentRecoveryError("wire_changed")
	}
	if request.ownerBindingRequired() && !sameOpenAIAgentRecoveryRoute(*request.owner, binding) {
		return noop, openAIAgentRecoveryRefusal(ctx, "route_identity")
	}
	if err := s.checkOpenAIAgentRecoveryRecords(ctx, request, binding); err != nil {
		return noop, err
	}
	s.prepareOpenAIReadableShadow(ctx, request, body)
	delivery := newOpenAIAgentRecoveryDelivery(s, ctx, request, binding)
	// Reserve only after all immutable-source, final-wire and owner gates.
	if err := delivery.bindDiscoveryResults(); err != nil {
		delivery.finish(false)
		return noop, err
	}
	request.delivery = delivery
	return func(completed bool) {
		delivery.finish(completed && ctx.Err() == nil)
		if !completed || ctx.Err() != nil || request.disableOwnerBinding || request.omitted400History {
			// Consumption is not production. In opt-out mode inputs retain their
			// original records (including concurrent fences); only actual new
			// outputs receive the admitted producer's transactional grant above.
			return
		}
		binding.expiresAt = time.Now().Add(s.openAIWSSessionStickyTTL())
		s.publishOpenAIAgentRecoveryInputs(ctx, request, binding)
	}, nil
}

func (s *OpenAIGatewayService) checkOpenAIAgentRecoveryRecords(ctx context.Context, request *openAIAgentRecoveryRequest, binding openAIAgentRecoveryBinding) error {
	observed := *request
	observed.diagnostics.owners = openAIRecoveryOwnerCounts{observed: true, total: len(request.keys), unexamined: len(request.keys)}
	request = &observed // Actual-send counts must not mutate the original proof.
	shared, _ := s.cache.(OpenAIAgentRecoveryCache)
	if shared != nil {
		storeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		for _, key := range request.keys {
			raw, err := shared.GetOpenAIAgentRecovery(storeCtx, hex.EncodeToString(key[:]))
			if err != nil {
				return openAIRecoveryDiagnosticError("store_unavailable", "owner_lookup_unavailable", request)
			}
			old, found, err := decodeOpenAIAgentRecoveryBinding(raw)
			if err != nil {
				return openAIRecoveryDiagnosticError("store_unavailable", "owner_lookup_unavailable", request)
			}
			request.diagnostics.owners.observe(old, found, nil)
			if !request.completedOwnerUnchanged(key, old, found) {
				return openAIRecoveryDiagnosticError("owner_conflict", openAIRecoveryOwnerDetail(old, found), request)
			}
			if found && (old.conflicted || old.failed || old.pending != "" || (!request.disableOwnerBinding && !sameOpenAIAgentRecoveryRoute(old, binding))) {
				return openAIRecoveryDiagnosticError("owner_conflict", openAIRecoveryOwnerDetail(old, found), request)
			}
			if !found && request.known[key] {
				return openAIRecoveryDiagnosticError("owner_unavailable", "owner_delivery_unknown", request)
			}
		}
	} else {
		state := &s.agentMessageRecovery
		state.mu.Lock()
		defer state.mu.Unlock()
		for _, key := range request.keys {
			old, exists := state.bindings[key]
			found := exists && time.Now().Before(old.expiresAt)
			request.diagnostics.owners.observe(old, found, nil)
			if !request.completedOwnerUnchanged(key, old, found) {
				return openAIRecoveryDiagnosticError("owner_conflict", openAIRecoveryOwnerDetail(old, found), request)
			}
			if found && (old.conflicted || old.failed || old.pending != "" || (!request.disableOwnerBinding && !sameOpenAIAgentRecoveryRoute(old, binding))) {
				return openAIRecoveryDiagnosticError("owner_conflict", openAIRecoveryOwnerDetail(old, found), request)
			}
			if request.disableOwnerBinding && !found && request.known[key] {
				return openAIRecoveryDiagnosticError("owner_unavailable", "owner_delivery_unknown", request)
			}
		}
	}
	return nil
}

func (s *OpenAIGatewayService) publishOpenAIAgentRecoveryInputs(ctx context.Context, request *openAIAgentRecoveryRequest, binding openAIAgentRecoveryBinding) {
	keys := append([][32]byte(nil), request.keys...)
	shared, _ := s.cache.(OpenAIAgentRecoveryCache)
	if shared != nil {
		storeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		for _, key := range keys {
			// After delivery a failed publication cannot be undone. It loses
			// future availability; it never authorizes an unproven owner.
			if err := shared.PublishOpenAIAgentRecovery(storeCtx, hex.EncodeToString(key[:]), encodeOpenAIAgentRecoveryBinding(binding), time.Until(binding.expiresAt)); err != nil {
				logger.L().Warn("openai.agent_recovery_publish_failed", zap.Int64("account_id", binding.accountID), zap.Error(err))
				break
			}
		}
		return
	}
	state := &s.agentMessageRecovery
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.bindings == nil {
		state.bindings = make(map[[32]byte]openAIAgentRecoveryBinding)
	}
	if len(state.bindings) >= openAIAgentRecoveryMaxEntries {
		for key, value := range state.bindings {
			if !time.Now().Before(value.expiresAt) {
				delete(state.bindings, key)
			}
		}
	}
	for _, key := range keys {
		old, exists := state.bindings[key]
		if exists && time.Now().Before(old.expiresAt) && (old.conflicted || old.failed || old.pending != "" || !sameOpenAIAgentRecoveryRoute(old, binding)) {
			old.conflicted = true
			state.bindings[key] = old
			continue
		}
		if !exists && len(state.bindings) >= openAIAgentRecoveryMaxEntries {
			// Saturation loses recovery availability, never task contents.
			continue
		}
		retained := binding
		if exists && old.expiresAt.After(retained.expiresAt) {
			retained.expiresAt = old.expiresAt
		}
		state.bindings[key] = retained
	}
}

func (r *openAIAgentRecoveryRequest) itemKey(item [32]byte) [32]byte {
	scope, _ := json.Marshal([]string{strconv.FormatInt(r.keyID, 10), strconv.FormatInt(r.groupID, 10), r.session, r.model, hex.EncodeToString(item[:])})
	return sha256.Sum256(scope)
}

// Capture only hashes from the final client representation, after terminal
// output reconstruction and tool/name restoration. The attempt's completion
// callback decides whether delivery succeeded; item.done alone grants nothing.
func observeOpenAIAgentRecoveryOutput(c *gin.Context, body []byte, nested bool) error {
	request := openAIAgentRecoveryFromContext(c.Request.Context())
	if request == nil || request.delivery == nil {
		return nil
	}
	if !utf8.Valid(body) || !openAIEncryptedJSONUnambiguous(body) {
		return nil
	}
	path := "output"
	if nested {
		path = "response.output"
	}
	if request.shadowCandidate != nil {
		request.shadowUnsafeOutput = request.shadowUnsafeOutput || !openAIReadableShadowOutputSafe(body, path)
		if nested && gjson.GetBytes(body, "item").IsObject() {
			kind := gjson.GetBytes(body, "item.type").String()
			request.shadowUnsafeOutput = request.shadowUnsafeOutput || (kind != "agent_message" && kind != "message" && kind != "reasoning")
		}
	}
	request.delivery.observeTools(body, nested)
	items := openAIAgentRecoveryDigests(body, path)
	// Even an early item/response event can already contain the entire opaque
	// item. Fence it before any bytes are released, without granting success.
	if nested {
		items = append(items, openAIAgentRecoveryDigests(body, "item")...)
	}
	if openAIAgentCompletedResponse(body, nested) {
		request.outputs = openAIAgentRecoveryDigests(body, path)
		request.shadowOutputSafe = !request.shadowUnsafeOutput && openAIReadableShadowOutputSafe(body, path)
	}
	return request.delivery.reserve(items)
}

// This does not deduplicate client requests or external tools. It only prevents
// the handler from automatically replaying an ambiguous result submission on a
// proven native task route, including pool-mode same-account retry.
func OpenAIAgentToolResultContinuation(ctx context.Context) bool {
	r := openAIAgentRecoveryFromContext(ctx)
	return r != nil && (r.owner != nil || r.preservesHistory()) && r.toolResult
}

// A quota rejection precedes execution. An opted-in full-history request can
// retain its input and use the ordinary account failover budget in that case.
// Account-owned response pointers and ambiguous failures retain their guards.
func openAIAgentQuotaFailoverAllowed(ctx context.Context, account *Account, status int, body []byte) bool {
	request := openAIAgentRecoveryFromContext(ctx)
	if request == nil || !request.disableOwnerBinding || request.previousResponseID != "" ||
		openAI409HasProviderState(request.replaySource) || request.nativeCompaction ||
		request.omittedHistory || request.omitted400History {
		return false
	}
	return (status == http.StatusTooManyRequests && isOpenAIQuotaExhaustedResponse(body)) || isOpenAIWallet403(account, status, body)
}

func OpenAIAgentRecoveryNoReplay(ctx context.Context) bool {
	return OpenAIAgentToolResultContinuation(ctx) || openAIAgentRecoveryPreservesHistory(ctx)
}

// Native remote compaction v2 consumes an already proven task but proves no new
// route, so it is never published. It must reach the recorded owner with the
// same account configuration, URL, identity headers, model and intact opaque
// items. The only tolerated wire difference is the remote_compaction_v2
// negotiation token that the gateway adds to every v2 compaction turn (API key
// routes do not advertise it on ordinary turns).
func (s *OpenAIGatewayService) checkOpenAIAgentRecoveryCompaction(ctx context.Context, account *Account, req *http.Request) error {
	request := openAIAgentRecoveryFromContext(ctx)
	if request == nil || (request.owner == nil && !request.preservesHistory() && request.previousResponseID == "") {
		return nil
	}
	if err := s.checkOpenAIAgentRecoveryAccount(ctx, account); err != nil {
		return err
	}
	if !account.IsOpenAI() || account.HasManagedOpenAIConnections() || account.AuthConnectionID != "" ||
		account.IsOpenAIPassthroughEnabled() || account.IsCopilotSDKEnabled() || account.IsSIWCEnabled() ||
		req == nil || req.URL == nil || req.GetBody == nil {
		return openAIAgentRecoveryError("wire_changed")
	}
	reader, err := req.GetBody()
	if err != nil {
		return openAIAgentRecoveryError("wire_changed")
	}
	body, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil || !utf8.Valid(body) || !openAIEncryptedJSONUnambiguous(body) {
		return openAIAgentRecoveryError("wire_changed")
	}
	if request.preservesHistory() && openAIAgentRecoveryInputDigest(body) != request.inputDigest {
		return openAIAgentRecoveryError("wire_changed")
	}
	if request.previousResponseID != "" && gjson.GetBytes(body, "previous_response_id").String() != request.previousResponseID {
		return openAIAgentRecoveryError("owner_unavailable")
	}
	items := openAIAgentRecoveryItemDigests(body)
	if len(items) != len(request.items) {
		return openAIAgentRecoveryError("wire_changed")
	}
	for i := range items {
		if items[i] != request.items[i] {
			return openAIAgentRecoveryError("wire_changed")
		}
	}
	if request.disableOwnerBinding {
		return s.checkOpenAIAgentRecoveryRecords(ctx, request, openAIAgentRecoveryBinding{})
	}
	// An omitted-history marker is not an owner. A previous recovery may have
	// rebuilt this context without opaque items; never dereference or invent its
	// producer when admitting a native compaction request.
	if request.owner == nil {
		return openAIAgentRecoveryError("owner_unavailable")
	}
	model := gjson.GetBytes(body, "model").String()
	url := req.URL.String()
	if openAIAgentRecoveryWireDigest(url, req.Header, model) == request.owner.wire ||
		openAIAgentRecoveryWireDigest(url, withoutOpenAIRemoteCompactionV2Feature(req.Header), model) == request.owner.wire {
		return nil
	}
	return openAIAgentRecoveryError("wire_changed")
}

func openAIAgentRecoveryWireDigest(url string, header http.Header, model string) [32]byte {
	wire, _ := json.Marshal([]any{url, openAIAgentRecoveryWireHeaders(header), model})
	return sha256.Sum256(wire)
}

// withoutOpenAIRemoteCompactionV2Feature removes only the compaction
// negotiation token; every other beta feature and header stays significant.
func withoutOpenAIRemoteCompactionV2Feature(header http.Header) http.Header {
	stripped := header.Clone()
	for key, values := range stripped {
		if !strings.EqualFold(key, "x-codex-beta-features") {
			continue
		}
		kept := make([]string, 0, len(values))
		for _, value := range values {
			tokens := make([]string, 0, 2)
			for _, token := range strings.Split(value, ",") {
				if token = strings.TrimSpace(token); token != "" && token != openAIRemoteCompactionV2Feature {
					tokens = append(tokens, token)
				}
			}
			if len(tokens) > 0 {
				kept = append(kept, strings.Join(tokens, ","))
			}
		}
		if len(kept) == 0 {
			delete(stripped, key)
		} else {
			stripped[key] = kept
		}
	}
	return stripped
}

// Header overrides may retain wire casing rather than net/http's canonical
// spelling. Header.Get/Values would miss those actual outbound identity fields.
// Include every spelling/value deterministically, including duplicate variants.
func openAIAgentRecoveryWireHeaders(header http.Header) []any {
	var keys []string
	for key := range header {
		switch strings.ToLower(key) {
		case "authorization", "chatgpt-account-id", "openai-organization", "openai-project", "openai-beta", "x-codex-beta-features", strings.ToLower(responsesLiteHeader):
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	values := make([]any, 0, len(keys))
	for _, key := range keys {
		values = append(values, []any{key, header[key]})
	}
	return values
}
