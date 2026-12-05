package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestInitialProxyTicketGateRemainsClosed(t *testing.T) {
	a := initialProxyAccountFixture()
	model := openAICodexTicketDefaultModel
	s := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{OpenAICodexTicket: config.OpenAICodexTicketConfig{Enabled: true, FailClosed: false, Models: []string{model}}}}}
	require.True(t, isOpenAICodexTicketAccount(a, model), "do not disable classification and accidentally bypass ticket gate")
	h := make(http.Header)
	h.Set(openAICodexTurnStateHeader, "synthetic")
	require.ErrorIs(t, s.applyOpenAICodexTicket(context.Background(), a, model, h), ErrOAuthInitialProxyRouteConflict)
	require.Empty(t, h.Get(openAICodexTurnStateHeader))
	require.True(t, s.openAICodexTicketBlocksAccount(a, model))
	require.False(t, s.openAICodexTicketReadyForRequest(a, model, false))
	delete(a.Extra, OAuthInitialProxyRequiredExtraKey)
	require.NoError(t, s.applyOpenAICodexTicket(context.Background(), a, model, h), "legacy fail-open setting is unchanged")
}

func TestInitialProxyRejectsHarvestBeforeLeasesAndReservations(t *testing.T) {
	a := initialProxyAccountFixture()
	s := &OpenAIGatewayService{}
	ctx := context.Background()
	reserve := func() bool { t.Fatal("blocked harvest must not reserve or dial"); return false }
	results := []codexHarvestProbeResult{
		s.executeCodexHarvestProbe(ctx, a, "synthetic", "gpt-6-astra", "", time.Second, reserve, ""),
		s.requestCodexHarvestProbe(ctx, a, "synthetic", "gpt-6-astra", "", reserve, ""),
		s.requestCodex780Probe(ctx, a, "synthetic", "gpt-6-astra", "", reserve, ""),
		s.requestCodex780Shot(ctx, a, "synthetic", "gpt-6-astra", "", reserve, "", "", nil, CodexHarvestControls{}),
	}
	for _, result := range results {
		require.ErrorIs(t, result.Err, ErrOAuthInitialProxyRouteConflict)
		require.False(t, result.Sent)
		require.True(t, result.Terminal)
	}
	_, ok := s.prepareHarvestAttempt(ctx, a, "gpt-6-astra", "", nil, CodexHarvestControls{})
	require.False(t, ok)
	require.False(t, s.reserveHarvestRequest(ctx, a, "gpt-6-astra", nil, false))
	_, ok = s.freshHarvestAccount(ctx, a, "gpt-6-astra")
	require.False(t, ok)
	s.huntCodexHarvestTicket(ctx, a, "gpt-6-astra")
	s.probeOnceOpenAICodexTicket(ctx, a, "gpt-6-astra")
	attempted, result := s.tryBorrowStoredAstraTicket(ctx, a, "gpt-6-astra", time.Second, reserve)
	require.True(t, attempted)
	require.ErrorIs(t, result.Err, ErrOAuthInitialProxyRouteConflict)
	require.False(t, astraTicketAccountEligible(ctx, a))
	require.NotEmpty(t, openAICodexStateProbeUnsupportedReason(a, "gpt-6-astra", true))
}

func TestInitialProxyRejectsStoredAndHeaderTicketExit(t *testing.T) {
	a := initialProxyAccountFixture()
	s := &OpenAIGatewayService{}
	ctx := context.Background()
	ticket := &openAICodexTicket{HarvestProxyURL: "http://192.0.2.80:8080", HarvestNodeProvider: "managed", HarvestNodeID: "synthetic"}
	proxy, release, err := s.pinStoredCodexTicketEgress(ctx, a, ticket, a.Proxy.URL())
	require.ErrorIs(t, err, ErrOAuthInitialProxyRouteConflict)
	require.Empty(t, proxy)
	release()
	h := http.Header{}
	h.Set(openAICodexTurnStateHeader, "synthetic")
	proxy, release, err = s.pinCodexTicketEgressFromHeader(ctx, h, a, a.Proxy.URL())
	require.ErrorIs(t, err, ErrOAuthInitialProxyRouteConflict)
	require.Empty(t, proxy)
	release()
	s.observeScheduledAstraCandy(ctx, h, a, ticket)
	require.Zero(t, s.astraCandyRunning)
	// The same stored explicit exit remains available to legacy accounts.
	delete(a.Extra, OAuthInitialProxyRequiredExtraKey)
	ticket.HarvestNodeID = ""
	ticket.HarvestNodeProvider = ""
	proxy, release, err = s.pinStoredCodexTicketEgress(ctx, a, ticket, "")
	require.NoError(t, err)
	require.Equal(t, ticket.HarvestProxyURL, proxy)
	release()
}

func TestInitialProxyRejectsManagedAuthorizationExit(t *testing.T) {
	a := initialProxyAccountFixture()
	a.AuthConnectionID = "synthetic"
	require.ErrorIs(t, (&OpenAIOAuthReauthService{}).ValidateAuthConnectionSend(context.Background(), a), ErrOAuthInitialProxyRouteConflict)
	require.ErrorIs(t, (&OpenAIGatewayService{}).fenceAuthConnectionEgress(context.Background(), nil, a), ErrOAuthInitialProxyRouteConflict)
	a.Extra["openai_connections_managed"] = true
	_, err := (&OpenAIGatewayService{}).prepareAuthConnection(context.Background(), nil, a, a, "gpt-6-astra")
	require.ErrorIs(t, err, ErrOAuthInitialProxyRouteConflict)
}
