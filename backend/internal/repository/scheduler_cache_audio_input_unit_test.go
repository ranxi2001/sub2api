//go:build unit

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Candidates are filtered on the cached projection, before the full account is
// loaded. Losing the key there, or not refreshing it, would leave the switch
// without effect until an unrelated change rebuilt the snapshot.
func TestAudioInputSwitchReachesTheSchedulerSnapshot(t *testing.T) {
	disabled := map[string]any{service.OpenAIAudioInputDisabledExtraKey: true}
	projected := &service.Account{Platform: service.PlatformOpenAI, Extra: filterSchedulerExtra(disabled)}
	require.True(t, projected.IsAudioInputDisabled())
	for _, value := range []any{true, false, nil} {
		require.True(t, shouldEnqueueSchedulerOutboxForExtraUpdates(map[string]any{service.OpenAIAudioInputDisabledExtraKey: value}), "%v", value)
	}
}
