//go:build unit && issue1077

package service

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type issue1126CredentialOwnerRepo struct {
	rateLimitAccountRepoStub
	owner *Account
}

func (r *issue1126CredentialOwnerRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.owner, nil
}

func (r *issue1126CredentialOwnerRepo) SetError(ctx context.Context, id int64, message string) error {
	if err := r.rateLimitAccountRepoStub.SetError(ctx, id, message); err != nil {
		return err
	}
	if id == r.owner.ID {
		r.owner.Status, r.owner.ErrorMessage = StatusError, message
	}
	return nil
}

func TestIssue1126CredentialStatusOwner(t *testing.T) {
	for _, code := range []string{"invalid_credentials", "credential_invalid", "invalid_api_key", "api_key_disabled"} {
		for _, refresh := range []bool{true, false} {
			name := "with_refresh"
			if !refresh {
				name = "without_refresh"
			}
			t.Run(code+"/"+name, func(t *testing.T) {
				owner := wsSSETestAccount()
				owner.Schedulable = false // An error must never rewrite manual pause.
				if refresh {
					owner.Credentials["refresh_token"] = "fixture-owner-refresh"
				}
				ownerID := owner.ID
				shadow := &Account{ID: ownerID + 1, ParentAccountID: &ownerID, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true}
				repo := &issue1126CredentialOwnerRepo{owner: owner}
				invalidator := &tokenCacheInvalidatorRecorder{}
				rates := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
				rates.SetTokenCacheInvalidator(invalidator)
				gateway := &OpenAIGatewayService{rateLimitService: rates}
				rates.SetAccountRuntimeBlocker(gateway)
				ctx, cancel := context.WithCancel(t.Context())
				cancel() // Already-observed credential evidence survives disconnect.
				gateway.handleOpenAIWSDialTransientFailure(ctx, shadow, "gpt-5.1", &openAIWSDialError{
					StatusCode: http.StatusUnauthorized, ResponseBody: []byte(fmt.Sprintf(`{"error":{"code":%q}}`, code)),
				})
				require.Equal(t, StatusError, owner.Status, "ISSUE1126_CREDENTIAL_OWNER_VISIBLE_ERROR")
				require.NotEmpty(t, owner.ErrorMessage)
				require.False(t, owner.Schedulable)
				require.Equal(t, StatusActive, shadow.Status, "the shadow owns no rejected credentials")
				require.Equal(t, 1, repo.setErrorCalls)
				require.Equal(t, owner.ID, repo.lastErrorID)
				require.Zero(t, repo.tempCalls)
				require.Len(t, invalidator.accounts, 1)
				require.Equal(t, owner.ID, invalidator.accounts[0].ID)
				require.Nil(t, openAIRecoverableAuthFailure(owner), "no unsupported automatic refresh recovery")
				require.NotContains(t, owner.Extra, openAIRecoverableAuthKey)
				require.True(t, gateway.isOpenAIAccountRuntimeBlocked(owner))
			})
		}
	}
}
