package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

type openAIWSAdaptiveIngressContextKey struct{}

var errOpenAIWSIngressFallbackToHTTPBridge = errors.New("openai ws ingress fallback to http bridge")

func WithOpenAIWSAdaptiveIngress(ctx context.Context) context.Context {
	return context.WithValue(ctx, openAIWSAdaptiveIngressContextKey{}, true)
}

func (s *OpenAIGatewayService) IsOpenAIWSAdaptiveIngressActive(ctx context.Context) bool {
	if ctx != nil {
		if active, ok := ctx.Value(openAIWSAdaptiveIngressContextKey{}).(bool); ok && active {
			return true
		}
	}
	return s != nil && s.settingService != nil && s.settingService.ResolveOpenAIWebSocketIngressMode(ctx) == OpenAIWebSocketIngressModeAuto
}

func (s *OpenAIGatewayService) isOpenAIWSIngressHandshakeCooling(accountID int64) bool {
	if s == nil || accountID == 0 {
		return false
	}
	value, ok := s.openaiWSIngressHandshakeCooldown.Load(accountID)
	if !ok {
		return false
	}
	until, ok := value.(time.Time)
	if !ok || !until.After(time.Now()) {
		s.openaiWSIngressHandshakeCooldown.Delete(accountID)
		return false
	}
	return true
}

func (s *OpenAIGatewayService) markOpenAIWSIngressHandshakeCooldown(accountID int64, statusCode int) {
	if s == nil || accountID == 0 {
		return
	}
	ttl := s.openAIWSFallbackCooldown()
	if ttl < 30*time.Second {
		ttl = 30 * time.Second
	}
	switch statusCode {
	case http.StatusBadRequest,
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusUpgradeRequired,
		http.StatusNotImplemented:
		ttl = 10 * time.Minute
	}
	s.openaiWSIngressHandshakeCooldown.Store(accountID, time.Now().Add(ttl))
}

func (s *OpenAIGatewayService) clearOpenAIWSIngressHandshakeCooldown(accountID int64) {
	if s != nil {
		s.openaiWSIngressHandshakeCooldown.Delete(accountID)
	}
}

func (s *OpenAIGatewayService) CanBridgeOpenAIWSIngressViaHTTP(account *Account, requestedModels ...string) bool {
	if s == nil || account == nil || !account.IsOpenAI() {
		return false
	}
	if account.HasManagedOpenAIConnections() || account.IsSIWCEnabled() || account.IsCopilotSDKEnabled() {
		return false
	}
	model := ""
	if len(requestedModels) > 0 {
		model = requestedModels[0]
	}
	if model != "" && (account.IsExcelBPSEnabledForModel(model) || account.IsPrismBrowserEnabledForModel(model)) {
		return false
	}
	if resolveUpstreamProtocol(account, APIProtocolResponses, model, nil) != APIProtocolResponses {
		return false
	}
	if shouldForwardOpenAIResponsesViaRawChatCompletions(account) {
		return false
	}
	if model != "" && openAIModelProtocolOverride(openAIAccountForModelProtocol(account, model)) == "chat_completions" {
		return false
	}
	return true
}

func (s *OpenAIGatewayService) ShouldDeclineOpenAIWebSocketUpgradeInAutoMode(ctx context.Context, apiKey *APIKey) bool {
	if s == nil || apiKey == nil || apiKey.Group == nil || apiKey.Group.Platform != PlatformOpenAI || (s.schedulerSnapshot == nil && s.accountRepo == nil) {
		return false
	}
	accounts, err := s.listSchedulableAccounts(ctx, apiKey.GroupID, PlatformOpenAI)
	if err != nil {
		return false
	}
	schedulableCount := 0
	for i := range accounts {
		if !accounts[i].IsSchedulable() {
			continue
		}
		schedulableCount++
		if s.isOpenAIAccountTransportCompatible(&accounts[i], OpenAIUpstreamTransportResponsesWebsocketV2Ingress) && !s.isOpenAIWSIngressHandshakeCooling(accounts[i].ID) {
			return false
		}
	}
	return schedulableCount > 0
}

func (s *OpenAIGatewayService) canFallbackOpenAIWSIngressHandshakeToHTTP(ctx context.Context, account *Account, model, previousResponseID string, ownerProtected, smartStrict bool, err error) (int, bool) {
	if ctx == nil || ctx.Err() != nil || !s.IsOpenAIWSAdaptiveIngressActive(ctx) || ownerProtected || smartStrict || strings.TrimSpace(previousResponseID) != "" || !s.CanBridgeOpenAIWSIngressViaHTTP(account, model) {
		return 0, false
	}
	var dialErr *openAIWSDialError
	if !errors.As(err, &dialErr) {
		return 0, false
	}
	statusCode := dialErr.StatusCode
	switch statusCode {
	case 0,
		http.StatusBadRequest,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusUpgradeRequired,
		http.StatusNotImplemented,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return statusCode, true
	default:
		return statusCode, false
	}
}
