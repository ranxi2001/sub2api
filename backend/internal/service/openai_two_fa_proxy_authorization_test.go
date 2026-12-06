package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTwoFAClaimRequiresProxyBeforePublishingSecrets(t *testing.T) {
	for _, scenario := range []string{"missing_account_proxy", "empty_mihomo", "invalid_mihomo", "remote_service", "valid_account_proxy", "valid_managed_proxy", "valid_mihomo"} {
		t.Run(scenario, func(t *testing.T) {
			svc, reader, repo, _, _, _ := newReauthTestService("acct-1")
			saveRequiredProxyReauthConfig(t, svc)
			ctx := context.Background()
			released := false
			switch scenario {
			case "missing_account_proxy":
				reader.account.ProxyID = nil
				reader.proxy = nil
			case "empty_mihomo", "invalid_mihomo", "valid_mihomo":
				repo.config.ProxySource = OpenAIOAuthReauthProxySourceMihomo
				svc.acquireMihomoProxy = func(context.Context, string) (string, func(), error) {
					proxy := "http://127.0.0.1:19018"
					if scenario == "empty_mihomo" {
						proxy = ""
					}
					if scenario == "invalid_mihomo" {
						proxy = "direct://proxy.test:80"
					}
					return proxy, func() { released = true }, nil
				}
			case "remote_service":
				repo.config.Engine = OpenAIOAuthReauthEngineSessionStudio
			case "valid_managed_proxy":
				repo.config.ProxySource = OpenAIOAuthReauthProxySourceManagedProxy
				repo.config.ProxyID = reader.account.ProxyID
			}
			_, err := svc.CreateTask(ctx, 42)
			require.NoError(t, err)
			claim, err := svc.ClaimTaskWithEngines(ctx, "worker", []string{OpenAIOAuthReauthEngineLocal, OpenAIOAuthReauthEngineSessionStudio})
			if scenario == "missing_account_proxy" {
				require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable)
			} else {
				require.NoError(t, err)
			}
			if scenario == "missing_account_proxy" || scenario == "empty_mihomo" || scenario == "invalid_mihomo" || scenario == "valid_managed_proxy" || scenario == "valid_mihomo" {
				require.Nil(t, claim, "no password/TOTP claim may escape without proxy enforcement")
				require.Equal(t, OpenAIOAuthReauthStatusFailed, repo.task.Status)
				require.Contains(t, repo.task.Error, "proxy")
				require.NotContains(t, repo.task.Error, "password-secret")
				if scenario == "empty_mihomo" || scenario == "invalid_mihomo" {
					require.False(t, released, "override is rejected before acquiring a lease")
				}
			} else {
				require.NotNil(t, claim)
				if scenario == "remote_service" {
					require.Empty(t, claim.ProxyURL)
					require.False(t, reauthClaimProxyRequired(t, claim))
				} else {
					require.NotEmpty(t, claim.ProxyURL)
				}
				require.Equal(t, "password-secret", claim.Password)
				require.Equal(t, "totp-secret", claim.TOTPSecret)
				require.False(t, released)
				svc.releaseMihomoLease(repo.task.ID)
			}
		})
	}
}

func TestTwoFAProxyPolicyErrorsSurviveRedaction(t *testing.T) {
	for _, code := range []string{"remote_2fa_proxy_unsupported", "password_totp_proxy_required"} {
		require.Equal(t, code, sanitizeReauthError(code))
		require.Equal(t, code, safeReauthTask(&OpenAIOAuthReauthTaskRecord{Error: code}).Error)
	}
	require.NotContains(t, sanitizeReauthError("password_totp_proxy_required http://user:secret@private.test:8080"), "secret")
}

func TestTwoFAProxyResolutionNeverUsesDirectOrBackupFallback(t *testing.T) {
	for _, mode := range []string{FallbackModeNone, FallbackModeDirect, FallbackModeProxy} {
		for _, state := range []string{"active", "inactive", "expired"} {
			t.Run(mode+"/"+state, func(t *testing.T) {
				svc, reader, repo, _, _, _ := newReauthTestService("acct-1")
				saveRequiredProxyReauthConfig(t, svc)
				backup := int64(110)
				reader.proxy.FallbackMode = mode
				reader.proxy.BackupProxyID = &backup
				switch state {
				case "inactive":
					reader.proxy.Status = "inactive"
				case "expired":
					expiry := time.Now().Add(-time.Minute)
					reader.proxy.ExpiresAt = &expiry
				}
				_, err := svc.CreateTask(t.Context(), 42)
				require.NoError(t, err)
				claim, err := svc.ClaimTask(t.Context(), "worker")
				require.NoError(t, err)
				if state == "active" {
					require.NotNil(t, claim)
					require.Equal(t, "http://203.0.113.109:8080", claim.ProxyURL, "authorization receives only the primary URL; fallback metadata is not dispatched")
				} else {
					require.Nil(t, claim, "unavailable primary must fail even when direct/backup fallback is configured")
					require.Equal(t, OpenAIOAuthReauthStatusFailed, repo.task.Status)
				}
			})
		}
	}
}

func saveRequiredProxyReauthConfig(t *testing.T, svc *OpenAIOAuthReauthService) {
	t.Helper()
	savePasswordReauthConfig(t, svc)
	reader, ok := svc.accounts.(*reauthTestAccountReader)
	require.True(t, ok)
	id := int64(109)
	reader.account.ProxyID = &id
	reader.proxy = &Proxy{ID: id, Protocol: "http", Host: "203.0.113.109", Port: 8080, Status: StatusActive}
	cfg := DefaultOAuthAutoConfig()
	cfg.Enabled = true
	cfg.AutoProxyEnabled = true
	cfg.GroupIDs = []int64{17}
	cfg.StaticProxyIDs = []int64{id}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	svc.settings = &reauthRuntimeTestSettings{values: map[string]string{SettingKeyOAuthAutoConfig: string(raw)}}
}

func TestTwoFAProxyRequirementFollowsTemplateAndPermanentAccount(t *testing.T) {
	for _, scenario := range []string{"enabled", "template_off", "proxy_off", "other_platform", "permanent_off", "permanent_other_platform"} {
		for _, engine := range []string{OpenAIOAuthReauthEngineLocal, OpenAIOAuthReauthEngineSessionStudio} {
			t.Run(scenario+"/"+engine, func(t *testing.T) {
				svc, reader, repo, _, _, _ := newReauthTestService("acct-1")
				saveRequiredProxyReauthConfig(t, svc)
				cfg := DefaultOAuthAutoConfig()
				cfg.Enabled = true
				cfg.AutoProxyEnabled = true
				cfg.GroupIDs = []int64{17}
				cfg.StaticProxyIDs = []int64{109}
				permanent := false
				switch scenario {
				case "template_off":
					cfg.Enabled = false
				case "proxy_off":
					cfg.AutoProxyEnabled = false
				case "other_platform":
					cfg.Platform = PlatformGemini
				case "permanent_off":
					cfg.Enabled = false
					permanent = true
				case "permanent_other_platform":
					cfg.Platform = PlatformGemini
					permanent = true
				}
				if permanent {
					reader.account.Extra = map[string]any{OAuthInitialProxyRequiredExtraKey: true}
				}
				raw, err := json.Marshal(cfg)
				require.NoError(t, err)
				svc.settings = &reauthRuntimeTestSettings{values: map[string]string{SettingKeyOAuthAutoConfig: string(raw)}}
				repo.config.Engine = engine
				required := scenario == "enabled" || permanent
				if !required {
					reader.account.ProxyID = nil
					reader.proxy = nil
				}
				_, err = svc.CreateTask(t.Context(), 42)
				require.NoError(t, err)
				claim, err := svc.ClaimTaskWithEngines(t.Context(), "worker", []string{engine})
				require.NoError(t, err)
				required = required && engine == OpenAIOAuthReauthEngineLocal
				require.NotNil(t, claim)
				wire, err := json.Marshal(claim)
				require.NoError(t, err)
				var payload map[string]any
				require.NoError(t, json.Unmarshal(wire, &payload))
				require.Equal(t, required, payload["proxy_required"], "the authenticated worker receives the server decision")
				if required {
					require.NotEmpty(t, claim.ProxyURL)
				} else {
					require.Empty(t, claim.ProxyURL, "disabled requirement preserves the legacy direct or remote path")
				}
			})
		}
	}
}

func TestTwoFAProxyPolicyReadFailureDoesNotClaimOrPublish(t *testing.T) {
	svc, _, repo, _, _, _ := newReauthTestService("acct-1")
	saveRequiredProxyReauthConfig(t, svc)
	_, err := svc.CreateTask(t.Context(), 42)
	require.NoError(t, err)
	settings, ok := svc.settings.(*reauthRuntimeTestSettings)
	require.True(t, ok)
	settings.values[SettingKeyOAuthAutoConfig] = "{broken"
	claim, err := svc.ClaimTask(t.Context(), "worker")
	require.Error(t, err)
	require.Nil(t, claim)
	require.Equal(t, OpenAIOAuthReauthStatusFailed, repo.task.Status)
}

func TestTwoFAPermanentProxyCannotBeReplacedByReauthOverride(t *testing.T) {
	for _, source := range []string{OpenAIOAuthReauthProxySourceManagedProxy, OpenAIOAuthReauthProxySourceMihomo} {
		t.Run(source, func(t *testing.T) {
			svc, reader, repo, _, _, _ := newReauthTestService("acct-1")
			saveRequiredProxyReauthConfig(t, svc)
			svc.settings = nil // Template disabled; permanent account guard still applies.
			reader.account.Extra = map[string]any{OAuthInitialProxyRequiredExtraKey: true}
			repo.config.ProxySource = source
			if source == OpenAIOAuthReauthProxySourceManagedProxy {
				repo.config.ProxyID = reader.account.ProxyID
			} else {
				repo.config.ProxyID = nil
			}
			_, err := svc.CreateTask(t.Context(), 42)
			require.NoError(t, err)
			claim, err := svc.ClaimTask(t.Context(), "worker")
			require.NoError(t, err)
			require.Nil(t, claim)
			require.Equal(t, "password_totp_proxy_required", repo.task.Error)
		})
	}
}

func TestTwoFAPermanentProxyStillRequiresValidStaticBinding(t *testing.T) {
	for _, failure := range []string{"missing", "expired", "fallback"} {
		t.Run(failure, func(t *testing.T) {
			svc, reader, repo, _, _, _ := newReauthTestService("acct-1")
			saveRequiredProxyReauthConfig(t, svc)
			svc.settings = nil
			reader.account.Extra = map[string]any{OAuthInitialProxyRequiredExtraKey: true}
			switch failure {
			case "missing":
				reader.account.ProxyID = nil
				reader.proxy = nil
			case "expired":
				expired := time.Now().Add(-time.Hour)
				reader.proxy.ExpiresAt = &expired
			case "fallback":
				reader.proxy.FallbackMode = FallbackModeDirect
			}
			_, err := svc.CreateTask(t.Context(), 42)
			require.NoError(t, err)
			claim, err := svc.ClaimTask(t.Context(), "worker")
			if failure == "missing" {
				require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable)
			} else {
				require.NoError(t, err)
			}
			require.Nil(t, claim)
			require.Equal(t, OpenAIOAuthReauthStatusFailed, repo.task.Status)
		})
	}
}

type reauthBindingUpdater struct {
	*reauthTestUpdater
	reader *reauthTestAccountReader
	calls  int
	fail   error
}

func (u *reauthBindingUpdater) BindInitialOAuthProxy(_ context.Context, id int64, pool []int64) (*Account, error) {
	u.calls++
	if u.fail != nil {
		return nil, u.fail
	}
	if len(pool) == 0 {
		return nil, ErrOAuthInitialProxyPoolExhausted
	}
	p := &Proxy{ID: pool[0], Protocol: "http", Host: "203.0.113.29", Port: 8080, Status: StatusActive}
	u.reader.proxy = p
	u.reader.account.ProxyID = &p.ID
	u.reader.account.Extra = map[string]any{OAuthInitialProxyRequiredExtraKey: true}
	out := *u.reader.account
	out.Proxy = p
	return &out, nil
}
func TestTwoFALocalBindsBeforeClaimRemoteBindsAfterLogin(t *testing.T) {
	for _, engine := range []string{OpenAIOAuthReauthEngineLocal, OpenAIOAuthReauthEngineSessionStudio} {
		t.Run(engine, func(t *testing.T) {
			svc, reader, repo, updater, _, _ := newReauthTestService("acct-1")
			saveRequiredProxyReauthConfig(t, svc)
			repo.config.Engine = engine
			reader.account.ProxyID = nil
			reader.proxy = nil
			binder := &reauthBindingUpdater{reauthTestUpdater: updater, reader: reader}
			svc.credentialUpdater = binder
			_, err := svc.CreateTask(t.Context(), 42)
			require.NoError(t, err)
			claim, err := svc.ClaimTaskWithEngines(t.Context(), "worker", []string{engine})
			require.NoError(t, err)
			require.NotNil(t, claim)
			if engine == OpenAIOAuthReauthEngineLocal {
				require.Equal(t, 1, binder.calls)
				require.NotNil(t, reader.account.ProxyID)
				require.NotEmpty(t, claim.ProxyURL)
			} else {
				require.Zero(t, binder.calls)
				require.Nil(t, reader.account.ProxyID)
				require.Empty(t, claim.ProxyURL)
				require.False(t, reauthClaimProxyRequired(t, claim))
			}
			result, err := svc.SubmitCredentials(t.Context(), claim.TaskID, "worker", directReauthCredentials("acct-1", "user-1", "user@example.com"), nil)
			require.NoError(t, err)
			require.Equal(t, OpenAIOAuthReauthStatusSucceeded, result.Status)
			require.Equal(t, 1, binder.calls)
			require.NotNil(t, reader.account.ProxyID)
		})
	}
}
func TestTwoFALocalPoolExhaustionDoesNotPublishSecrets(t *testing.T) {
	svc, reader, repo, updater, _, _ := newReauthTestService("acct-1")
	saveRequiredProxyReauthConfig(t, svc)
	reader.account.ProxyID = nil
	reader.proxy = nil
	svc.credentialUpdater = &reauthBindingUpdater{reauthTestUpdater: updater, reader: reader, fail: ErrOAuthInitialProxyPoolExhausted}
	_, err := svc.CreateTask(t.Context(), 42)
	require.NoError(t, err)
	claim, err := svc.ClaimTask(t.Context(), "worker")
	require.ErrorIs(t, err, ErrOAuthInitialProxyPoolExhausted)
	require.Nil(t, claim)
	require.Equal(t, OpenAIOAuthReauthStatusFailed, repo.task.Status)
}

func reauthClaimProxyRequired(t *testing.T, claim *OpenAIOAuthReauthClaim) bool {
	t.Helper()
	wire, err := json.Marshal(claim)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(wire, &payload))
	return payload["proxy_required"] == true
}
