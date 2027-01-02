package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// OpenAIAudioInputDisabledExtraKey is the per-account opt-out for input_audio.
// Missing, null, false and non-boolean values all keep audio allowed, so
// existing accounts need no migration.
const OpenAIAudioInputDisabledExtraKey = "audio_input_disabled"

// OpenAIAudioInputDisabledReason marks a pre-send refusal by this gateway. The
// upstream never saw the request, so it says nothing about account health.
const OpenAIAudioInputDisabledReason GatewayFailureReason = "openai_audio_input_disabled"

// Neither error wraps ErrNoAvailableAccounts: waiting for capacity cannot make
// these requests succeed, and they must not count as an availability incident.
var (
	ErrOpenAIAudioInputUnavailable        = errors.New("no configured account accepts audio input")
	ErrOpenAIAudioContinuationUnavailable = errors.New("response owner does not accept audio input")
)

// Client messages also serve as WebSocket close reasons, limited to 123 bytes.
const (
	audioInputUnavailableMessage        = "Audio input is not accepted by any account configured for this model in this group"
	audioContinuationUnavailableMessage = "The account that owns previous_response_id does not accept audio input; resend the full context"
)

// IsAudioInputDisabled reports the account's own setting. A shadow account
// keeps its own value and does not inherit its parent's.
func (a *Account) IsAudioInputDisabled() bool {
	return a != nil && a.IsOpenAI() && a.getExtraBool(OpenAIAudioInputDisabledExtraKey)
}

// ValidateOpenAIAudioInputExtra rejects values that would silently read as
// "allowed". Null clears the setting in merging updates.
func ValidateOpenAIAudioInputExtra(extra map[string]any) error {
	if raw := extra[OpenAIAudioInputDisabledExtraKey]; raw != nil {
		if _, ok := raw.(bool); !ok {
			return infraerrors.BadRequest("INVALID_AUDIO_INPUT_DISABLED", "audio_input_disabled must be a boolean")
		}
	}
	return nil
}

// validateAccountSettingsExtra checks the settings shared by every account
// write path: create, full update, partial merge and bulk merge.
func validateAccountSettingsExtra(extra map[string]any) error {
	for _, validate := range []func(map[string]any) error{
		ValidateAccountCostMultiplierExtra, ValidateAccountProbePenaltyExtra, ValidateOpenAIAudioInputExtra,
	} {
		if err := validate(extra); err != nil {
			return err
		}
	}
	return nil
}

// OpenAIAudioInputRejection returns the client message when err is a
// deterministic audio refusal that handlers must answer with HTTP 400.
func OpenAIAudioInputRejection(err error) (string, bool) {
	switch {
	case errors.Is(err, ErrOpenAIAudioInputUnavailable):
		return audioInputUnavailableMessage, true
	case errors.Is(err, ErrOpenAIAudioContinuationUnavailable):
		return audioContinuationUnavailableMessage, true
	}
	return "", false
}

// chatMessagesHaveAudio matches field names the way encoding/json does, because
// that is how the Chat converter reads them. A case-sensitive scan would let
// {"CONTENT":[{"TYPE":"input_audio"}]} reach an account it must avoid.
func chatMessagesHaveAudio(root gjson.Result) bool {
	found := false
	each := func(value gjson.Result, name string, visit func(gjson.Result)) {
		if value.IsObject() {
			value.ForEach(func(key, field gjson.Result) bool {
				if strings.EqualFold(key.String(), name) {
					visit(field)
				}
				return !found
			})
		}
	}
	items := func(value gjson.Result, visit func(gjson.Result)) {
		if value.IsArray() {
			value.ForEach(func(_, item gjson.Result) bool { visit(item); return !found })
		}
	}
	each(root, "messages", func(messages gjson.Result) {
		items(messages, func(message gjson.Result) {
			each(message, "content", func(content gjson.Result) {
				items(content, func(part gjson.Result) {
					each(part, "type", func(kind gjson.Result) { found = found || kind.String() == "input_audio" })
				})
			})
		})
	})
	return found
}

func openAIRequestNeedsAudio(ctx context.Context) bool {
	route, _ := ctx.Value(mediaRouteKey{}).(*mediaRoute)
	return route != nil && route.required&mediaAudio != 0
}

// acceptsAudioInput combines the account setting with what the upstream has
// recently and explicitly refused for this model.
func (s *OpenAIGatewayService) acceptsAudioInput(a *Account, model string) bool {
	if !a.IsOpenAI() {
		return true
	}
	route := &mediaRoute{required: mediaAudio, replayable: true, cache: &s.mediaCapabilities}
	return route.allows(a, normalizeOpenAIModelForUpstream(a, a.GetMappedModel(model)))
}

// openAIMediaSelectionError explains an empty pool after media routing skipped
// an account. It stays a retryable capacity error while any configured account
// could take the audio later; the diagnosis query is cached and ignores
// transient state such as rate limits.
func (s *OpenAIGatewayService) openAIMediaSelectionError(ctx context.Context, groupID *int64, model, platform string, err error) error {
	if !errors.Is(err, ErrNoAvailableAccounts) || !openAIMediaRouteExcluded(ctx) {
		return err
	}
	if openAIRequestNeedsAudio(ctx) {
		diag := s.DiagnoseModelAvailabilityForPlatform(ctx, groupID, model, platform)
		if diag.Complete && diag.ModelSupportedAccounts > 0 && diag.AudioInputAccounts == 0 {
			return ErrOpenAIAudioInputUnavailable
		}
	}
	return fmt.Errorf("%w: %w", err, ErrOpenAIMediaUnavailable)
}

// checkOpenAIAudioContinuation refuses an HTTP continuation whose owner has
// audio disabled. Another account cannot resolve the response ID, and some
// relays ignore an unknown ID and answer without the earlier context. WebSocket
// clients already get previous_response_not_found and resend the full context.
func (s *OpenAIGatewayService) checkOpenAIAudioContinuation(ctx context.Context, groupID *int64, previousResponseID string, transport OpenAIUpstreamTransport) error {
	previousResponseID = strings.TrimSpace(previousResponseID)
	if previousResponseID == "" || !openAIRequestNeedsAudio(ctx) ||
		(transport != OpenAIUpstreamTransportAny && transport != OpenAIUpstreamTransportHTTPSSE) {
		return nil
	}
	store := s.getOpenAIWSStateStore()
	if store == nil {
		return nil
	}
	ownerID, err := store.GetResponseAccount(ctx, derefGroupID(groupID), previousResponseID)
	if err != nil || ownerID <= 0 {
		return nil
	}
	if owner, err := s.getSchedulableAccount(ctx, ownerID); err == nil && owner.IsAudioInputDisabled() {
		return ErrOpenAIAudioContinuationUnavailable
	}
	return nil
}

// rejectDisabledAudioInput is the last check before a send. account must be the
// authoritative row: the scheduler snapshot may predate the administrator's
// change. Nothing has been sent, so HTTP requests can move to another account;
// a WebSocket turn uses the existing rebuild-or-reconnect path.
func (s *OpenAIGatewayService) rejectDisabledAudioInput(ctx context.Context, c *gin.Context, account *Account, payload []byte) error {
	if !account.IsAudioInputDisabled() || openAIMediaRequirements(payload)&mediaAudio == 0 {
		return nil
	}
	if c != nil && GetOpenAIClientTransport(c) == OpenAIClientTransportWS {
		return &OpenAITurnAdmissionError{Reason: "account_ineligible", cause: ErrOpenAIAudioInputUnavailable}
	}
	action := NextAccountRetry
	if gjson.GetBytes(payload, "previous_response_id").String() != "" || isControlledExperiment(ctx) || OpenAIAgentRecoveryNoReplay(ctx) {
		action = NextAccountStop
	}
	return &UpstreamFailoverError{
		StatusCode:        http.StatusBadRequest,
		Stage:             GatewayFailureStageRequestCompatibility,
		Scope:             GatewayFailureScopeRequest,
		Reason:            OpenAIAudioInputDisabledReason,
		NextAccountAction: action,
		ClientStatusCode:  http.StatusBadRequest,
		ClientMessage:     audioInputUnavailableMessage,
	}
}

// restrictCodexModelsManifest applies group-level limits to a manifest fetched
// through one of the group's accounts.
func restrictCodexModelsManifest(body []byte, accounts []Account, group *Group) ([]byte, bool, error) {
	body, bpsChanged, err := restrictExcelBPSCodexModelsManifest(body, accounts, group)
	if err != nil {
		return nil, false, err
	}
	body, audioChanged, err := restrictDisabledAudioCodexModels(body, accounts, group)
	return body, bpsChanged || audioChanged, err
}

// restrictDisabledAudioCodexModels withdraws audio only when every account that
// serves the model has it disabled. Judging by the account that happened to
// serve the manifest would make the capability flicker between refreshes.
func restrictDisabledAudioCodexModels(body []byte, accounts []Account, group *Group) ([]byte, bool, error) {
	if !slices.ContainsFunc(accounts, func(a Account) bool { return a.IsAudioInputDisabled() }) {
		return body, false, nil
	}
	envelope, models, err := modelCatalogEntries(body, "models")
	if err != nil {
		return nil, false, err
	}
	changed := false
	for index, raw := range models {
		var model map[string]json.RawMessage
		var slug string
		var modalities []string
		if json.Unmarshal(raw, &model) != nil || json.Unmarshal(model["slug"], &slug) != nil ||
			json.Unmarshal(model["input_modalities"], &modalities) != nil ||
			!slices.Contains(modalities, "audio") || !codexGroupModelAudioDisabled(strings.TrimSpace(slug), accounts, group) {
			continue
		}
		if model["input_modalities"], err = json.Marshal(codexAudioInputModalities(modalities, false)); err != nil {
			return nil, false, err
		}
		if models[index], err = json.Marshal(model); err != nil {
			return nil, false, err
		}
		changed = true
	}
	if !changed {
		return body, false, nil
	}
	if envelope["models"], err = json.Marshal(models); err != nil {
		return nil, false, err
	}
	body, err = json.Marshal(envelope)
	return body, err == nil, err
}

func codexGroupModelAudioDisabled(model string, accounts []Account, group *Group) bool {
	var groupID *int64
	if group != nil {
		groupID = &group.ID
	}
	routed := codexModelRoutingAccountIDs(group, model)
	disabled := false
	for i := range accounts {
		account := &accounts[i]
		if (len(routed) > 0 && !containsInt64(routed, account.ID)) || !account.IsModelSupportedInGroup(groupID, model) {
			continue
		}
		if !account.IsAudioInputDisabled() {
			return false
		}
		disabled = true
	}
	return disabled
}
