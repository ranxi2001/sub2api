package handler

import (
	"bytes"
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

// Keep the established handler entry points for compact and recovery callers.
func normalizeCodexPageContext(body []byte) ([]byte, bool) {
	if !mayContainCodexLegacyContext(body) {
		return body, false
	}
	ctx := apicompat.WithCodexLegacyContextSource(context.Background(), body)
	return apicompat.ApplyCodexLegacyContext(ctx, body)
}

func normalizeCodexUntrustedContext(body []byte) ([]byte, bool) {
	return normalizeCodexPageContext(body)
}

// Keep ordinary tool results and tool declarations on the zero-allocation path.
func mayContainCodexLegacyContext(body []byte) bool {
	if !service.JSONMayEscapePlainASCII(body) &&
		(!bytes.Contains(body, []byte("function_call_output")) || !bytes.Contains(body, []byte("agent"))) {
		return false
	}
	return service.ResponsesInputHasAgentFunctionCallOutput(body)
}
