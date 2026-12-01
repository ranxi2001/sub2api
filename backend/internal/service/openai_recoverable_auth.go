package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
)

const openAIRecoverableAuthKey = "recoverable_auth_failure"
const openAIRecoverableAuthMessage = "Authentication failed (401): awaiting credential refresh and validation"

// Keep the existing safe credential failure DTO, with an event fence separate
// from credential versioning. Neither tokens nor provider prose belong here.
type OpenAIRecoverableAuthFailure struct {
	CredentialOperationFailure
	EventID string `json:"event_id"`
}

type OpenAIRecoverableAuthRepository interface {
	MarkOpenAIRecoverableAuthFailure(context.Context, *Account, OpenAIRecoverableAuthFailure, string) (bool, error)
	ClearOpenAIRecoverableAuthFailure(context.Context, *Account, OpenAIRecoverableAuthFailure) (bool, error)
}

// Recovery probes return evidence to the event owner; the ordinary directory
// handler must not mutate account health from their potentially stale snapshot.
type openAIRecoverableAuthValidationKey struct{}

func isOpenAIRecoverableAuthValidation(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	validation, _ := ctx.Value(openAIRecoverableAuthValidationKey{}).(bool)
	return validation
}

type OpenAIRecoverableAuthRevocationRepository interface {
	RevokeOpenAIRecoverableAuthFailure(context.Context, *Account, OpenAIRecoverableAuthFailure, string) (bool, error)
}

func (s *TokenRefreshService) recordRecoverableOpenAIAuthProbeFailure(ctx context.Context, current *Account, failure OpenAIRecoverableAuthFailure, probeErr error) {
	var upstream *codexModelsManifestUpstreamError
	if !errors.As(probeErr, &upstream) ||
		!isOpenAIExplicitAccountCredential401(upstream.statusCode, upstream.headers, upstream.body) {
		return
	}
	code := strings.ToLower(strings.TrimSpace(extractUpstreamErrorCode(upstream.body)))
	if code != "token_revoked" && code != "token_invalidated" {
		return
	}
	repo, ok := s.accountRepo.(OpenAIRecoverableAuthRevocationRepository)
	if !ok {
		return
	} // The existing visible error and scheduling block remain.
	stateCtx, cancel := openAIAccountStateContext(ctx)
	defer cancel()
	// No unconditional runtime/cache mutation: E1 was already blocked, and
	// the repository publishes only an actually matched durable transition.
	if _, err := repo.RevokeOpenAIRecoverableAuthFailure(stateCtx, current, failure,
		"Token revoked (401): credential refresh validation rejected the current token"); err != nil {
		slog.Warn("token_refresh.recoverable_auth_revocation_persist_failed", "account_id", current.ID)
	}
}

func openAIRecoverableAuthFailure(account *Account) *OpenAIRecoverableAuthFailure {
	if account == nil || !account.IsOpenAIOAuth() || account.IsCredentialShadow() ||
		account.IsOpenAIPersonalAccessToken() || account.Status != StatusError ||
		account.ErrorMessage != openAIRecoverableAuthMessage ||
		strings.TrimSpace(account.GetCredential("refresh_token")) == "" {
		return nil
	}
	raw, err := json.Marshal(account.Extra[openAIRecoverableAuthKey])
	if err != nil {
		return nil
	}
	var failure OpenAIRecoverableAuthFailure
	if json.Unmarshal(raw, &failure) != nil || failure.Category != openAIRecoverableAuthKey ||
		failure.EventID == "" || failure.Stage != "upstream_auth" || failure.Action != "refresh_token" ||
		(failure.Code != "invalid_token" && failure.Code != "access_token_invalid") {
		return nil
	}
	return &failure
}

func (s *RateLimitService) markOpenAIRecoverableAuth(ctx context.Context, account *Account, headers http.Header, body []byte) (bool, bool) {
	if account == nil || !account.IsOpenAIOAuth() || account.IsCredentialShadow() || account.IsOpenAIPersonalAccessToken() ||
		strings.TrimSpace(account.GetCredential("refresh_token")) == "" ||
		!isOpenAIExplicitAccountCredential401(http.StatusUnauthorized, headers, body) {
		return false, false
	}
	code := strings.ToLower(strings.TrimSpace(extractUpstreamErrorCode(body)))
	if code != "invalid_token" && code != "access_token_invalid" {
		return false, false
	}
	now := time.Now().UTC()
	failure := OpenAIRecoverableAuthFailure{
		CredentialOperationFailure: CredentialOperationFailure{Category: openAIRecoverableAuthKey,
			Code: code, Stage: "upstream_auth", Action: "refresh_token", OccurredAt: &now},
		EventID: uuid.NewString(),
	}
	repo, ok := s.accountRepo.(OpenAIRecoverableAuthRepository)
	if !ok {
		// Fail closed if a repository does not support fenced recovery. Keep a
		// visible auth error, never leave rejected credentials active.
		s.handleAuthError(ctx, account, "Authentication failed (401): credential refresh recovery unavailable")
		return true, true
	}
	applied, err := repo.MarkOpenAIRecoverableAuthFailure(ctx, account, failure, openAIRecoverableAuthMessage)
	if err != nil {
		s.notifyAccountSchedulingBlocked(account, time.Time{}, "recoverable_auth_persist_failed")
		return true, true
	}
	if applied {
		s.notifyAccountSchedulingBlocked(account, time.Time{}, openAIRecoverableAuthKey)
		if s.tokenCacheInvalidator != nil {
			_ = s.tokenCacheInvalidator.InvalidateToken(ctx, account)
		}
	}
	return true, applied
}

// This path never clears state on refresh success alone, and never invokes the
// broad postRefreshActions cleanup. All failure exits retain the visible error.
func (s *TokenRefreshService) refreshRecoverableOpenAIAuth(ctx context.Context, account *Account, executor OAuthRefreshExecutor, refreshWindow time.Duration, gate refreshAttemptGate) error {
	failure := openAIRecoverableAuthFailure(account)
	repo, ok := s.accountRepo.(OpenAIRecoverableAuthRepository)
	probe, probeOK := s.runtimeBlocker.(interface {
		FetchOpenAIModelsListFresh(context.Context, *Account) (*OpenAIModelsResponse, error)
	})
	if failure == nil || !ok || !probeOK || s.refreshAPI == nil || executor == nil {
		return errors.New("recoverable authentication refresh dependencies unavailable")
	}
	gateway, _ := s.runtimeBlocker.(*OpenAIGatewayService)
	var blockSnapshot openAIAccountRuntimeBlockSnapshot
	if gateway != nil {
		blockSnapshot = gateway.peekOpenAIAccountRuntimeBlock(account)
	}
	release := func() {}
	actualExecutor := executor
	if providerGate, ok := gate.(providerRefreshAttemptGate); ok {
		var err error
		release, err = providerGate.acquire(ctx)
		if err != nil {
			return err
		}
		actualExecutor = &rateLimitedOAuthRefreshExecutor{OAuthRefreshExecutor: executor, acquireRate: providerGate.acquireRate}
	}
	defer release()
	attemptCtx, cancel := context.WithTimeout(ctx, s.attemptTimeout())
	defer cancel()
	result, err := s.refreshAPI.RefreshIfNeeded(attemptCtx, account, actualExecutor, refreshWindow)
	if err != nil {
		return err
	}
	if result == nil || result.LockHeld || result.Account == nil {
		return errRefreshSkipped
	}
	current := result.Account
	currentFailure := openAIRecoverableAuthFailure(current)
	if currentFailure == nil || !reflect.DeepEqual(failure, currentFailure) || current.ErrorMessage != account.ErrorMessage {
		return errRefreshSkipped
	}
	// A failed probe on an earlier run may leave rotated credentials behind.
	// They may be validated again, but the original rejected version may not.
	if reflect.DeepEqual(current.Credentials, account.Credentials) && !result.Refreshed {
		return errRefreshSkipped
	}
	validationCtx := context.WithValue(attemptCtx, openAIRecoverableAuthValidationKey{}, true)
	if _, err := probe.FetchOpenAIModelsListFresh(validationCtx, current); err != nil {
		s.recordRecoverableOpenAIAuthProbeFailure(attemptCtx, current, *failure, err)
		return err
	}
	if err := attemptCtx.Err(); err != nil {
		return err
	}
	applied, err := repo.ClearOpenAIRecoverableAuthFailure(attemptCtx, current, *failure)
	if err != nil {
		return err
	}
	if !applied {
		return errRefreshSkipped
	}
	if gateway != nil {
		gateway.clearOpenAIAccountRuntimeBlockIfUnchanged(account.ID, blockSnapshot)
	}
	// The repository publishes the durable row. Publishing `current` here
	// would put the pre-clear error (or a stale success) back into the scheduler.
	if s.cacheInvalidator != nil {
		_ = s.cacheInvalidator.InvalidateToken(attemptCtx, current)
	}
	return nil
}
