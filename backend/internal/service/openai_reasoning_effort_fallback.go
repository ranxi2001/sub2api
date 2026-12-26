package service

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const defaultFallbackEffort = "medium"

func normalizeFallbackEffort(raw string) string {
	if effort := NormalizeMaxReasoningEffort(raw); effort != "" {
		return effort
	}
	return defaultFallbackEffort
}

func ClampReasoningEffortToAccepted(effort string, accepted []string) (string, bool) {
	target, _ := reasoningEffortRank(normalizeFallbackEffort(effort))
	best, distance := 0, len(openAIReasoningEffortValues)
	for _, candidate := range accepted {
		rank, ok := reasoningEffortRank(candidate)
		if !ok {
			continue
		}
		delta := rank - target
		if delta < 0 {
			delta = -delta
		}
		if delta < distance || delta == distance && rank < best {
			best, distance = rank, delta
		}
	}
	if best == 0 {
		return "", false
	}
	return openAIReasoningEffortValues[best-1], true
}

const effortFieldPattern = `\breasoning[ _.\-]+effort\b`

var (
	effortRejection = regexp.MustCompile(`(?:\b(?:choose|select|specify|provide|requires?) (?:a |an |the |valid )*|\b(?:unsupported|invalid) (?:value:? (?:for )?)?)` + effortFieldPattern + `|` +
		effortFieldPattern + `(?: value)?(?: (?:minimal|low|medium|high|xhigh|max|ultra))? (?:is required|is invalid|is unsupported|is not supported|not supported|must be|should be one of|only supports|does not support)\b`)
	effortListStart  = regexp.MustCompile(`\b(?:(?:supported|allowed|accepted|valid) (?:reasoning[ _.\-]+effort )?(?:values?|levels?|options?|efforts?)|(?:must be |should be )?one of|only supports|choose from|instead use)\b`)
	effortChoice     = regexp.MustCompile(`\b(?:choose|select|specify|provide) (?:a |an |the |valid )*` + effortFieldPattern + `|` + effortFieldPattern + ` must be\b`)
	effortOtherError = regexp.MustCompile(`context[_ ](?:length|window|limit)|too many tokens|authenticat|unauthorized|permission|api[_ ]key|access denied|forbidden|quota|rate[_ ]limit|invalid[_ ]token`)
	effortQuotes     = strings.NewReplacer("'", "", "\"", "", "`", " ")
)

func ClassifyReasoningEffortRejection(status int, body []byte) ([]string, bool) {
	if status != http.StatusBadRequest {
		return nil, false
	}
	message := strings.ToLower(extractUpstreamErrorMessage(body))
	if message == "" && !gjson.ValidBytes(body) {
		message = strings.ToLower(string(body))
	}
	message = strings.Join(strings.Fields(effortQuotes.Replace(message)), " ")
	if effortOtherError.MatchString(message+" "+strings.ToLower(extractUpstreamErrorCode(body)+" "+gjson.GetBytes(body, "error.type").String())) || !effortRejection.MatchString(message) {
		return nil, false
	}
	marker := effortListStart.FindStringIndex(message)
	if marker == nil {
		marker = effortChoice.FindStringIndex(message)
	}
	if marker == nil {
		return nil, true
	}
	var accepted []string
	for _, word := range strings.FieldsFunc(message[marker[1]:], func(char rune) bool { return strings.ContainsRune(" ,:;[]()/|.\"", char) }) {
		switch word {
		case "or", "and", "from", "are", "is":
			continue
		}
		value := NormalizeMaxReasoningEffort(word)
		if value == "" {
			break
		}
		if !slices.Contains(accepted, value) {
			accepted = append(accepted, value)
		}
	}
	return accepted, true
}

type effortFallbackSettings struct {
	enabled bool
	effort  string
	expires time.Time
}

func parseEffortFallbackSettings(values map[string]string) effortFallbackSettings {
	return effortFallbackSettings{enabled: !strings.EqualFold(strings.TrimSpace(values[SettingKeyReasoningEffortFallbackEnabled]), "false"), effort: normalizeFallbackEffort(values[SettingKeyReasoningEffortFallbackDefault])}
}

func (service *SettingService) getEffortFallbackSettings(ctx context.Context) effortFallbackSettings {
	if service == nil || service.settingRepo == nil {
		return parseEffortFallbackSettings(nil)
	}
	previous := service.effortFallbackSettings.Load()
	if previous != nil && time.Now().Before(previous.expires) {
		return *previous
	}
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Read via GetValue (the same pattern as the priority-scheduling runtime
	// config): several SettingRepository implementations only provide
	// GetValue, and a settings read on the gateway hot path must never panic.
	enabled, enabledErr := service.settingRepo.GetValue(dbCtx, SettingKeyReasoningEffortFallbackEnabled)
	def, defErr := service.settingRepo.GetValue(dbCtx, SettingKeyReasoningEffortFallbackDefault)
	if (enabledErr != nil && !errors.Is(enabledErr, ErrSettingNotFound)) || (defErr != nil && !errors.Is(defErr, ErrSettingNotFound)) {
		if previous != nil {
			return *previous
		}
		return effortFallbackSettings{}
	}
	settings := parseEffortFallbackSettings(map[string]string{SettingKeyReasoningEffortFallbackEnabled: enabled, SettingKeyReasoningEffortFallbackDefault: def})
	settings.expires = time.Now().Add(5 * time.Second)
	service.effortFallbackSettings.CompareAndSwap(previous, &settings)
	return settings
}

type effortFallbackKey struct {
	accountID int64
	model     string
}
type effortFallbackEntry struct {
	accepted []string
	expires  time.Time
}
type effortFallbackCache struct {
	mu      sync.Mutex
	entries map[effortFallbackKey]effortFallbackEntry
}

func (cache *effortFallbackCache) learn(key effortFallbackKey, accepted []string) {
	if key.model == "" || len(key.model) > maxReasoningEffortModelLen {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.entries == nil {
		cache.entries = make(map[effortFallbackKey]effortFallbackEntry)
	}
	if _, exists := cache.entries[key]; !exists && len(cache.entries) >= 4096 {
		for victim := range cache.entries {
			delete(cache.entries, victim)
			break
		}
	}
	cache.entries[key] = effortFallbackEntry{accepted: accepted, expires: time.Now().Add(30 * time.Minute)}
}

func (cache *effortFallbackCache) lookup(key effortFallbackKey) ([]string, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	entry, ok := cache.entries[key]
	if ok && !time.Now().Before(entry.expires) {
		delete(cache.entries, key)
		return nil, false
	}
	return entry.accepted, ok
}

type effortFallbackAttempt struct {
	cache     *effortFallbackCache
	settings  effortFallbackSettings
	accountID int64
}

func (service *OpenAIGatewayService) prepareEffortFallback(ctx context.Context, account *Account, body []byte) (effortFallbackAttempt, []byte) {
	var attempt effortFallbackAttempt
	if isControlledExperiment(ctx) || account.IsCopilotSDKEnabled() {
		return attempt, body
	}
	attempt = effortFallbackAttempt{&service.effortFallbackCache, service.settingService.getEffortFallbackSettings(ctx), account.ID}
	if attempt.settings.enabled {
		if accepted, ok := attempt.cache.lookup(attempt.key(body)); ok {
			if updated := attempt.rewrite(ctx, body, accepted, false); updated != nil {
				return attempt, updated
			}
		}
	}
	return attempt, body
}

func (attempt effortFallbackAttempt) key(body []byte) effortFallbackKey {
	return effortFallbackKey{attempt.accountID, gjson.GetBytes(body, "model").String()}
}

func (attempt effortFallbackAttempt) retry(ctx context.Context, client *gin.Context, body []byte, status int, response []byte) []byte {
	if !attempt.settings.enabled || status != 400 || ctx.Err() != nil || client == nil || client.Writer == nil || client.Writer.Written() || IsResponseCommitted(client) || client.GetBool("reasoning_effort_retry_used") || OpenAIAgentRecoveryNoReplay(ctx) {
		return nil
	}
	accepted, ok := ClassifyReasoningEffortRejection(status, response)
	if !ok || openAIWSRawPayloadHasToolCallOutput(body) || openAI409HasProviderState(body) {
		return nil
	}
	attempt.cache.learn(attempt.key(body), accepted)
	updated := attempt.rewrite(ctx, body, accepted, true)
	if updated != nil {
		client.Set("reasoning_effort_retry_used", true)
	}
	return updated
}

func (attempt effortFallbackAttempt) rewrite(ctx context.Context, body []byte, accepted []string, rejected bool) []byte {
	current := explicitRequestedReasoningEffortFromBody(body)
	target := current
	if current == "" {
		target = attempt.settings.effort
	}
	policy, ok := ctx.Value(openAIReasoningEffortPolicyContextKey{}).(openAIReasoningEffortPolicy)
	if !ok {
		if group, _ := ctx.Value(ctxkey.Group).(*Group); IsGroupContextValid(group) {
			policy.maxEffort, policy.overLimit = group.MaxReasoningEffort, group.MaxReasoningEffortOverLimit
		}
	}
	if len(accepted) > 0 {
		if limit, limited := reasoningEffortRank(policy.maxEffort); limited {
			accepted = slices.DeleteFunc(slices.Clone(accepted), func(value string) bool { rank, _ := reasoningEffortRank(value); return rank > limit })
		}
		target, ok = ClampReasoningEffortToAccepted(target, accepted)
		if !ok {
			return nil
		}
	} else if current != "" {
		rank, _ := reasoningEffortRank(current)
		if !rejected || rank <= 1 {
			return nil
		}
		target = openAIReasoningEffortValues[rank-2]
	}
	if target == NormalizeMaxReasoningEffort(current) {
		return nil
	}
	updated, changed, err := ApplyAPIKeyOpenAIReasoningEffortPolicy(body, target, policy.maxEffort, nil, policy.overLimit, policy.requestModel)
	if err != nil || !changed {
		return nil
	}
	return updated
}
