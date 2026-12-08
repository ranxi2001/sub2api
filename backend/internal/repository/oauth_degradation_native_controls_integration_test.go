//go:build integration

package repository

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOAuthDegradationNativeModelEditRestoresAccount(t *testing.T) {
	ctx := t.Context()
	repo, cfg := degradationPolicyFixture(t)
	cfg.DegradationAction.Models = []string{"custom", "gpt-6-luna", "blocked"}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE settings SET value=$2 WHERE key=$1", service.SettingKeyOAuthAutoConfig, string(raw))
	require.NoError(t, err)
	original := map[string]any{"custom": "gpt-6-luna", "gpt-6-luna": "gpt-6-luna", "blocked": "gpt-6-astra"}
	a := degradationAccountFixture(t, 30, original, []string{"incorrect"}, time.Minute)
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET credentials=credentials||'{"compact_model_mapping":{"custom":"gpt-6-astra"}}'::jsonb,extra=extra||'{"openai_passthrough":true,"openai_oauth_passthrough":true}'::jsonb WHERE id=$1`, a.ID)
	require.NoError(t, err)
	require.NoError(t, evaluateConfirmedProbe(ctx, repo, a.ID, time.Now()))
	got, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"custom": "custom", "gpt-6-luna": "gpt-6-luna", "blocked": "blocked"}, got.Credentials["model_mapping"], "the selected list replaces old aliases with identity mappings")
	require.Equal(t, "whitelist", got.Credentials["model_mapping_mode"])
	require.NotContains(t, got.Credentials, "compact_model_mapping")
	require.False(t, got.IsOpenAIPassthroughEnabled(), "native whitelist must not be bypassed by a prior passthrough setting")
	require.False(t, got.IsModelSupported("gpt-6-astra"))
	require.True(t, got.IsModelSupported("blocked"))
	require.Equal(t, "blocked", got.GetMappedModel("blocked"), "old alias must not redirect the new whitelist")
	require.True(t, got.IsModelSupported("custom"))
	require.Equal(t, 10, got.Concurrency)

	// The regular account editor is sufficient: no marker-specific unlock API.
	got.Credentials["model_mapping"] = map[string]any{"gpt-6-astra": "gpt-6-astra"}
	got.Concurrency = 30
	got.Schedulable = true
	require.NoError(t, repo.Update(ctx, got))
	require.NoError(t, evaluateConfirmedProbe(ctx, repo, a.ID, time.Now()))
	restored, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.True(t, restored.IsModelSupported("gpt-6-astra"), "manual native mapping change must remove the effective restriction")
	require.True(t, restored.Schedulable)
	require.Equal(t, 30, restored.Concurrency)
	require.True(t, restored.HasOAuthDegradationAction(), "history remains recorded without reapplying its old model scope")
	var hold bool
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COALESCE((extra->'auto_config_concurrency'->>'degradation_hold')::boolean,false) FROM accounts WHERE id=$1", a.ID).Scan(&hold))
	require.False(t, hold, "manual concurrency save releases automatic-upgrade hold")
}

func TestOAuthDegradationReplacesDisjointModelSelection(t *testing.T) {
	ctx := t.Context()
	repo, cfg := degradationPolicyFixture(t)
	cfg.DegradationAction.Models = []string{"gpt-6-luna", "gpt-6.1-terra"}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE settings SET value=$2 WHERE key=$1", service.SettingKeyOAuthAutoConfig, string(raw))
	require.NoError(t, err)
	original := map[string]any{"gpt-6-astra": "gpt-6-astra", "gpt-6.2-sol": "gpt-6.2-sol"}
	a := degradationAccountFixture(t, 30, original, []string{"incorrect"}, time.Minute)
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET credentials=credentials||
 '{"oauth_initial_selected_models":["gpt-6-astra","gpt-6.2-sol"],"compact_model_mapping":{"gpt-6-luna":"gpt-6-astra"}}'::jsonb WHERE id=$1`, a.ID)
	require.NoError(t, err)
	require.NoError(t, evaluateConfirmedProbe(ctx, repo, a.ID, time.Now()))
	got, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.True(t, got.Schedulable, "a disjoint replacement must not pause the account")
	require.Equal(t, map[string]any{"gpt-6-luna": "gpt-6-luna", "gpt-6.1-terra": "gpt-6.1-terra"}, got.Credentials["model_mapping"])
	require.Equal(t, "whitelist", got.Credentials["model_mapping_mode"])
	require.NotContains(t, got.Credentials, service.OAuthInitialModelSelectionKey)
	require.NotContains(t, got.Credentials, "compact_model_mapping")
	for _, model := range cfg.DegradationAction.Models {
		require.True(t, got.IsModelSupported(model), model)
		require.Equal(t, model, got.GetMappedModel(model))
	}
	for model := range original {
		require.False(t, got.IsModelSupported(model), model)
	}
	require.Equal(t, "credential", got.Credentials["keep"])
	require.Equal(t, 10, got.Concurrency)
	raw, err = json.Marshal(got.Extra[service.OAuthDegradationActionExtraKey])
	require.NoError(t, err)
	var action service.OAuthDegradationState
	require.NoError(t, json.Unmarshal(raw, &action))
	require.Equal(t, cfg.DegradationAction.Models, action.Models)
	require.False(t, action.NativeSchedulingPaused)
}
