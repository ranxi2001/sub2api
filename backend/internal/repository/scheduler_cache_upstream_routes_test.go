//go:build unit

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Candidates are chosen on this projection. Without the routes, an image model
// that only a route approves would look unsupported.
func TestFilterSchedulerExtraKeepsUpstreamRoutes(t *testing.T) {
	routes := []any{map[string]any{"to": service.APIProtocolGemini}}
	require.Equal(t, map[string]any{service.AccountExtraUpstreamRoutes: routes},
		filterSchedulerExtra(map[string]any{service.AccountExtraUpstreamRoutes: routes, "note": "dropped"}))
}
