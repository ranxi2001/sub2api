package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/transporttrace"
	"github.com/stretchr/testify/require"
)

func TestApplyUsageTransportTrace_WSTurnFallbackAndHost(t *testing.T) {
	t.Parallel()

	connCtx, _ := transporttrace.Start(context.Background(), "hk.example.com", time.Now(), nil, nil)
	turnCtx := transporttrace.StartTurn(connCtx, time.Now())

	queueWait := 14
	firstToken := 420
	usageLog := &UsageLog{QueueWaitMs: &queueWait}
	account := &Account{Credentials: map[string]any{"base_url": "https://upstream.example.com/v1"}}

	applyUsageTransportTrace(turnCtx, usageLog, true, account, &firstToken, 1850)

	require.NotNil(t, usageLog.InboundHost)
	require.Equal(t, "hk.example.com", *usageLog.InboundHost)
	require.NotNil(t, usageLog.TransportTiming)
	require.Equal(t, "websocket", usageLog.TransportTiming.UpstreamTransport)
	require.Equal(t, "upstream.example.com", usageLog.TransportTiming.UpstreamHost)
	require.NotNil(t, usageLog.TransportTiming.UpstreamReused)
	require.True(t, *usageLog.TransportTiming.UpstreamReused)
	require.NotNil(t, usageLog.TransportTiming.UpstreamConnectMs)
	require.Equal(t, 0, *usageLog.TransportTiming.UpstreamConnectMs)
	require.NotNil(t, usageLog.TransportTiming.UpstreamTTFBMs)
	require.Equal(t, 420, *usageLog.TransportTiming.UpstreamTTFBMs)
	require.NotNil(t, usageLog.TransportTiming.UpstreamDurationMs)
	require.Equal(t, 1850, *usageLog.TransportTiming.UpstreamDurationMs)
	require.NotNil(t, usageLog.TransportTiming.SiteDispatchMs)
	require.Equal(t, 14, *usageLog.TransportTiming.SiteDispatchMs)
}

func TestApplyUsageTransportTrace_NoTracerLeavesNil(t *testing.T) {
	t.Parallel()

	usageLog := &UsageLog{}
	applyUsageTransportTrace(context.Background(), usageLog, false, nil, nil, 100)
	require.Nil(t, usageLog.InboundHost)
	require.Nil(t, usageLog.TransportTiming)
}
