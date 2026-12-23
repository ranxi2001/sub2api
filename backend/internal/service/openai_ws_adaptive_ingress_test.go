package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type openAIWSAdaptiveTestAccountRepo struct {
	AccountRepository
	accounts []Account
}

func (r *openAIWSAdaptiveTestAccountRepo) ListSchedulableByGroupIDAndPlatform(context.Context, int64, string) ([]Account, error) {
	return r.accounts, nil
}

func TestOpenAIWSAdaptiveIngressContextAndHandshakeCooldown(t *testing.T) {
	service := &OpenAIGatewayService{cfg: &config.Config{}}
	ctx := WithOpenAIWSAdaptiveIngress(context.Background())
	require.True(t, service.IsOpenAIWSAdaptiveIngressActive(ctx))
	require.False(t, service.IsOpenAIWSAdaptiveIngressActive(context.Background()))
	service.markOpenAIWSIngressHandshakeCooldown(42, http.StatusUpgradeRequired)
	require.True(t, service.isOpenAIWSIngressHandshakeCooling(42))
	service.clearOpenAIWSIngressHandshakeCooldown(42)
	require.False(t, service.isOpenAIWSIngressHandshakeCooling(42))
	service.markOpenAIWSIngressHandshakeCooldown(43, http.StatusBadGateway)
	require.True(t, service.isOpenAIWSIngressHandshakeCooling(43))
	service.openaiWSIngressHandshakeCooldown.Store(int64(43), time.Now().Add(-time.Second))
	require.False(t, service.isOpenAIWSIngressHandshakeCooling(43))
}

func TestShouldDeclineOpenAIWebSocketUpgradeInAutoModeWhenAllWSAccountsCooling(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	groupID := int64(11)
	wsAccount := Account{
		ID:          201,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 2,
		GroupIDs:    []int64{groupID},
		Credentials: map[string]any{"api_key": "sk-ws"},
		Extra:       map[string]any{"openai_apikey_responses_websockets_v2_enabled": true},
	}
	httpAccount := Account{
		ID:          202,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 2,
		GroupIDs:    []int64{groupID},
		Credentials: map[string]any{"api_key": "sk-http"},
		Extra:       map[string]any{"openai_apikey_responses_websockets_v2_enabled": false},
	}
	repo := &openAIWSAdaptiveTestAccountRepo{accounts: []Account{wsAccount, httpAccount}}
	svc := &OpenAIGatewayService{
		cfg:              cfg,
		accountRepo:      repo,
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
	}
	apiKey := &APIKey{
		ID:      1,
		GroupID: &groupID,
		Group:   &Group{ID: groupID, Platform: PlatformOpenAI},
	}
	require.False(t, svc.ShouldDeclineOpenAIWebSocketUpgradeInAutoMode(context.Background(), apiKey))
	svc.markOpenAIWSIngressHandshakeCooldown(wsAccount.ID, http.StatusUpgradeRequired)
	require.True(t, svc.ShouldDeclineOpenAIWebSocketUpgradeInAutoMode(context.Background(), apiKey))
}

func TestCanBridgeOpenAIWSIngressRejectsSpecialAccounts(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = true
	service := &OpenAIGatewayService{cfg: cfg}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "key"}}
	require.True(t, service.CanBridgeOpenAIWSIngressViaHTTP(account, "gpt-5"))
	account.Platform = PlatformGrok
	require.False(t, service.CanBridgeOpenAIWSIngressViaHTTP(account, "gpt-5"))
}
