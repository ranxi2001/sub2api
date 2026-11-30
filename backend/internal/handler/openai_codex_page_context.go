package handler

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

// Keep the established handler entry points for compact and recovery callers.
func normalizeCodexPageContext(body []byte) ([]byte, bool) {
	return normalizeCodexUntrustedContext(body)
}

func normalizeCodexUntrustedContext(body []byte) ([]byte, bool) {
	ctx := apicompat.WithCodexLegacyContextSource(context.Background(), body)
	return apicompat.ApplyCodexLegacyContext(ctx, body)
}
