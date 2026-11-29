package handler

import (
	"context"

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
	return mayContainCodexCallOutputCandidate(body, "codex_apps_open_page", "codex_apps_selected_page_part_", "browser_info", "browser_tabs", "terminal_info", "goal_objective", "untrusted_context", "ide_context", "untrusted_content", "proposed_plan")
}
