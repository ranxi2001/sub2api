package service

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/transporttrace"
)

// UsageTransportTiming aliases the bounded client<->site / site<->upstream
// transport breakdown captured per request.
type UsageTransportTiming = transporttrace.Summary

// applyUsageTransportTrace attaches the sanitized inbound site host and
// bounded transport timing snapshot from ctx onto usageLog.
func applyUsageTransportTrace(
	ctx context.Context,
	usageLog *UsageLog,
	openAIWSMode bool,
	account *Account,
	firstTokenMs *int,
	durationMs int,
) {
	if usageLog == nil {
		return
	}
	inboundHost, summary := transporttrace.Snapshot(ctx, time.Now())
	if inboundHost != "" {
		usageLog.InboundHost = optionalTrimmedStringPtr(inboundHost)
	}
	if summary == nil && openAIWSMode && inboundHost != "" {
		summary = &UsageTransportTiming{Version: 1}
	}
	if summary == nil {
		return
	}
	if summary.SiteDispatchMs == nil && usageLog.QueueWaitMs != nil && *usageLog.QueueWaitMs >= 0 {
		v := *usageLog.QueueWaitMs
		summary.SiteDispatchMs = &v
	}
	if openAIWSMode {
		if summary.UpstreamTransport == "" {
			summary.UpstreamTransport = "websocket"
		}
		if summary.UpstreamHost == "" {
			summary.UpstreamHost = resolveAccountUpstreamHost(account)
		}
		if summary.UpstreamAttempts == 0 {
			summary.UpstreamAttempts = 1
		}
		if summary.UpstreamReused == nil {
			reused := true
			summary.UpstreamReused = &reused
			zero := 0
			if summary.UpstreamConnectMs == nil {
				summary.UpstreamConnectMs = &zero
			}
		}
		if summary.UpstreamTTFBMs == nil && firstTokenMs != nil && *firstTokenMs >= 0 {
			v := *firstTokenMs
			summary.UpstreamTTFBMs = &v
		}
		if summary.UpstreamDurationMs == nil && durationMs >= 0 {
			v := durationMs
			summary.UpstreamDurationMs = &v
		}
	}
	usageLog.TransportTiming = summary
}

func resolveAccountUpstreamHost(account *Account) string {
	if account == nil {
		return ""
	}
	raw := strings.TrimSpace(account.GetCredential("base_url"))
	if raw == "" {
		raw = strings.TrimSpace(account.GetBaseURL())
	}
	if raw == "" && account.Type == AccountTypeOAuth && account.Platform == PlatformOpenAI {
		raw = "https://chatgpt.com"
	}
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil {
		return ""
	}
	return transporttrace.NormalizeHost(parsed.Host)
}
