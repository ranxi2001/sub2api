//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestIssue1126RecoverableAuthRepositoryCandidatesAndFencedRecovery(t *testing.T) {
	for _, concurrent := range []string{"none", "revoked", "new_event", "new_credentials", "manual_pause"} {
		t.Run(concurrent, func(t *testing.T) {
			ctx := context.Background()
			tx := testEntTx(t)
			cache := &schedulerCacheRecorder{}
			repo := newAccountRepositoryWithSQL(tx.Client(), tx, cache)
			a := mustCreateAccount(t, tx.Client(), &service.Account{Name: "recoverable-auth", Platform: service.PlatformOpenAI,
				Type: service.AccountTypeOAuth, Credentials: map[string]any{"access_token": "fixture-old", "refresh_token": "fixture-refresh"}})
			require.NoError(t, repo.SetSchedulable(ctx, a.ID, true))
			a, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			now := time.Now().UTC()
			f := service.OpenAIRecoverableAuthFailure{CredentialOperationFailure: service.CredentialOperationFailure{
				Category: "recoverable_auth_failure", Code: "invalid_token", Stage: "upstream_auth", Action: "refresh_token", OccurredAt: &now}, EventID: "fixture-event-1"}
			const message = "Authentication failed (401): awaiting credential refresh and validation"
			applied, err := repo.MarkOpenAIRecoverableAuthFailure(ctx, a, f, message)
			require.NoError(t, err)
			require.True(t, applied)
			failed, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			require.Equal(t, service.StatusError, failed.Status)
			require.True(t, failed.Schedulable)
			require.False(t, failed.IsSchedulable())
			options := service.OAuthRefreshPageOptions{Platforms: []string{service.PlatformOpenAI}, Limit: 1000, ActiveOnly: true, RequireRefreshToken: true}
			page, err := repo.ListOAuthRefreshCandidatePage(ctx, options)
			require.NoError(t, err)
			for _, row := range page.Accounts {
				require.NotEqual(t, a.ID, row.ID, "ordinary refresh must exclude error accounts")
			}
			options.IncludeRecoverableAuthFailures = true
			page, err = repo.ListOAuthRefreshCandidatePage(ctx, options)
			require.NoError(t, err)
			found := false
			for _, row := range page.Accounts {
				if row.ID == a.ID {
					found = true
				}
			}
			require.True(t, found)
			newCredentials := map[string]any{"access_token": "fixture-new", "refresh_token": "fixture-new-refresh", "_token_version": 42}
			applied, err = repo.UpdateOpenAIOAuthCredentialsIfUnchanged(ctx, a.ID, a.Credentials, a.ProxyID, newCredentials)
			require.NoError(t, err)
			require.True(t, applied)
			verified, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			switch concurrent {
			case "revoked":
				require.NoError(t, repo.SetError(ctx, a.ID, "Token revoked (401)"))
			case "new_event":
				next := f
				next.EventID = "fixture-event-2"
				applied, err = repo.MarkOpenAIRecoverableAuthFailure(ctx, verified, next, message)
				require.NoError(t, err)
				require.True(t, applied)
			case "new_credentials":
				require.NoError(t, repo.UpdateCredentials(ctx, a.ID, map[string]any{"access_token": "concurrent-new", "refresh_token": "other"}))
			case "manual_pause":
				require.NoError(t, repo.SetSchedulable(ctx, a.ID, false))
			}
			applied, err = repo.ClearOpenAIRecoverableAuthFailure(ctx, verified, f)
			require.NoError(t, err)
			require.Equal(t, concurrent == "none" || concurrent == "manual_pause", applied)
			current, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			if applied {
				require.Equal(t, service.StatusActive, current.Status)
				require.Equal(t, concurrent != "manual_pause", current.Schedulable)
			} else {
				require.Equal(t, service.StatusError, current.Status)
			}
			if concurrent == "revoked" {
				require.NotContains(t, current.Extra, "recoverable_auth_failure")
				page, err = repo.ListOAuthRefreshCandidatePage(ctx, options)
				require.NoError(t, err)
				for _, row := range page.Accounts {
					require.NotEqual(t, a.ID, row.ID)
				}
			}
			require.NotEmpty(t, cache.setAccounts, "state transitions publish scheduler snapshots")
		})
	}
}

func TestIssue1126RecoverableAuthProbeRevocationCAS(t *testing.T) {
	for _, change := range []string{"current", "new_credentials", "new_event", "new_proxy", "manual_pause"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			tx := testEntTx(t)
			cache := &schedulerCacheRecorder{}
			repo := newAccountRepositoryWithSQL(tx.Client(), tx, cache)
			a := mustCreateAccount(t, tx.Client(), &service.Account{Name: "probe-revocation", Platform: service.PlatformOpenAI,
				Type: service.AccountTypeOAuth, Credentials: map[string]any{"access_token": "fixture-C1", "refresh_token": "fixture-R1"}})
			require.NoError(t, repo.SetSchedulable(ctx, a.ID, true))
			now := time.Now().UTC()
			failure := service.OpenAIRecoverableAuthFailure{CredentialOperationFailure: service.CredentialOperationFailure{
				Category: "recoverable_auth_failure", Code: "invalid_token", Stage: "upstream_auth", Action: "refresh_token", OccurredAt: &now}, EventID: "fixture-E1"}
			const message = "Authentication failed (401): awaiting credential refresh and validation"
			applied, err := repo.MarkOpenAIRecoverableAuthFailure(ctx, a, failure, message)
			require.NoError(t, err)
			require.True(t, applied)
			probing, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			switch change {
			case "new_credentials":
				require.NoError(t, repo.UpdateCredentials(ctx, a.ID, map[string]any{"access_token": "fixture-C2", "refresh_token": "fixture-R2"}))
			case "new_event":
				next := failure
				next.EventID = "fixture-E2"
				applied, err = repo.MarkOpenAIRecoverableAuthFailure(ctx, probing, next, message)
				require.NoError(t, err)
				require.True(t, applied)
			case "new_proxy":
				proxy := mustCreateProxy(t, tx.Client(), &service.Proxy{Name: "new-probe-proxy"})
				require.NoError(t, tx.Client().Account.UpdateOneID(a.ID).SetProxyID(proxy.ID).Exec(ctx))
			case "manual_pause":
				require.NoError(t, repo.SetSchedulable(ctx, a.ID, false))
			}
			expected, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			publications := len(cache.setAccounts)
			applied, err = repo.RevokeOpenAIRecoverableAuthFailure(ctx, probing, failure, "Token revoked (401): validation rejected current token")
			require.NoError(t, err)
			require.Equal(t, change == "current" || change == "manual_pause", applied)
			current, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			require.Equal(t, expected.Schedulable, current.Schedulable)
			require.Equal(t, expected.Credentials, current.Credentials)
			require.Equal(t, expected.ProxyID, current.ProxyID)
			if applied {
				require.NotContains(t, current.Extra, "recoverable_auth_failure")
				require.Contains(t, current.ErrorMessage, "Token revoked")
				require.Len(t, cache.setAccounts, publications+1)
			} else {
				require.Equal(t, expected.Status, current.Status)
				require.Equal(t, expected.ErrorMessage, current.ErrorMessage)
				require.Equal(t, expected.Extra, current.Extra)
				require.Len(t, cache.setAccounts, publications, "stale evidence must not publish a health mutation")
			}
		})
	}
}
