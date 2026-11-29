//go:build integration

package repository

import (
	"context"
	"database/sql"
	"net/url"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Independent one-connection pools make each observed PostgreSQL PID belong to
// the actual production operation, including its transaction and adapter.
func mcpLifecycleReplica(t *testing.T, ctx context.Context) (*service.MCPOAuthService, service.UserRepository, *dbent.Client, int) {
	t.Helper()
	db, err := sql.Open("postgres", integrationPostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	var pid int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
	repo := NewMCPOAuthRepository(client, db)
	_, err = repo.ClientIDKey(ctx)
	require.NoError(t, err)
	users := NewUserRepository(client, db)
	return service.NewMCPOAuthService(repo, users), users, client, pid
}

func mcpLifecycleBlocked(t *testing.T, ctx context.Context, pid int, query string) {
	t.Helper()
	require.Eventually(t, func() bool {
		var blocked bool
		err := integrationDB.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE pid=$1 AND wait_event_type='Lock'
			AND query LIKE $2 AND cardinality(pg_blocking_pids(pid))>0
		)`, pid, query).Scan(&blocked)
		return err == nil && blocked
	}, 5*time.Second, 10*time.Millisecond, "production PostgreSQL pid=%d must enter %s", pid, query)
}

func mcpLifecycleConsent(f mcpOAuthIntegrationFixture, scope string) service.MCPOAuthConsentInput {
	// The original code retains the verifier's S256 challenge in the database.
	return service.MCPOAuthConsentInput{Approved: true, Scope: scope, Authorization: service.MCPOAuthAuthorizeInput{
		ResponseType: "code", ClientID: f.input.ClientID, RedirectURI: f.input.RedirectURI,
		Scope: "mcp", Resource: mcpIntegrationResource, CodeChallengeMethod: "S256",
	}}
}

func mcpLifecycleCode(t *testing.T, f mcpOAuthIntegrationFixture, redirect string) service.MCPOAuthTokenInput {
	t.Helper()
	u, err := url.Parse(redirect)
	require.NoError(t, err)
	input := f.input
	input.Code = u.Query().Get("code")
	require.NotEmpty(t, input.Code)
	return input
}

func requireMCPLifecycleDenied(t *testing.T, err error) {
	t.Helper()
	var oauthErr *service.MCPOAuthError
	require.ErrorAs(t, err, &oauthErr)
	require.Equal(t, "access_denied", oauthErr.Code)
}

func TestMCPOAuthIntegrationCreationLifecycleCommitOrders(t *testing.T) {
	for _, change := range []string{"disable", "downgrade"} {
		for _, order := range []string{"creation_first", "update_first", "update_and_restore_first"} {
			t.Run(change+"/"+order, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
				defer cancel()
				f := newMCPOAuthIntegrationFixture(t, ctx)
				creator, _, _, creatorPID := mcpLifecycleReplica(t, ctx)
				_, users, updateClient, updaterPID := mcpLifecycleReplica(t, ctx)
				user, err := users.GetByID(ctx, f.userID)
				require.NoError(t, err)
				scope := service.MCPScopeUser
				fields := service.UserUpdateFields{Status: true}
				if change == "downgrade" {
					user.Role = service.RoleAdmin
					require.NoError(t, users.Update(ctx, user, service.UserUpdateFields{Role: true}))
					scope = service.MCPScopeAdmin
					fields = service.UserUpdateFields{Role: true}
				}
				consent := mcpLifecycleConsent(f, scope)
				code, err := f.repo.GetCode(ctx, mcpIntegrationDigest(f.input.Code))
				require.NoError(t, err)
				consent.Authorization.CodeChallenge = code.CodeChallenge

				// Keep both an unconsumed code and a live credential family from
				// before the transition. All must stay dead after restoration.
				redirect, err := creator.Decide(ctx, f.userID, consent, mcpIntegrationResource)
				require.NoError(t, err)
				staleCode := mcpLifecycleCode(t, f, redirect)
				redirect, err = creator.Decide(ctx, f.userID, consent, mcpIntegrationResource)
				require.NoError(t, err)
				issued, err := creator.Token(ctx, mcpLifecycleCode(t, f, redirect), mcpIntegrationResource)
				require.NoError(t, err)
				_, err = creator.Authenticate(ctx, issued.AccessToken)
				require.NoError(t, err, "credential must work before the race")

				mutate := func() {
					if change == "disable" {
						user.Status = service.StatusDisabled
					} else {
						user.Role = service.RoleUser
					}
				}
				restore := func() {
					user.Status = service.StatusActive
					if change == "downgrade" {
						user.Role = service.RoleAdmin
					}
				}
				type decision struct {
					redirect string
					err      error
				}
				created := make(chan decision, 1)
				create := func() {
					redirect, err := creator.Decide(ctx, f.userID, consent, mcpIntegrationResource)
					created <- decision{redirect, err}
				}
				if order == "creation_first" {
					gate, err := integrationDB.BeginTx(ctx, nil)
					require.NoError(t, err)
					defer func() { _ = gate.Rollback() }()
					// Creation owns the user lock and has inserted its grant before
					// this code-table barrier. No goroutine scheduling assumption.
					_, err = gate.ExecContext(ctx, `LOCK TABLE mcp_oauth_codes IN SHARE MODE`)
					require.NoError(t, err)
					go create()
					mcpLifecycleBlocked(t, ctx, creatorPID, "INSERT INTO mcp_oauth_codes%")
					mutate()
					updated := make(chan error, 1)
					go func() { updated <- users.Update(ctx, user, fields) }()
					mcpLifecycleBlocked(t, ctx, updaterPID, "%users%FOR UPDATE%")
					require.NoError(t, gate.Commit())
					result := <-created
					require.NoError(t, result.err)
					require.NoError(t, <-updated)
					staleCode = mcpLifecycleCode(t, f, result.redirect)
					restore()
					require.NoError(t, users.Update(ctx, user, fields))
				} else {
					// Use the real update adapter in an externally owned transaction
					// so the service sees old committed eligibility, then waits on
					// the exact owner row changed by the updater.
					tx, err := updateClient.Tx(ctx)
					require.NoError(t, err)
					defer func() { _ = tx.Rollback() }()
					txCtx := dbent.NewTxContext(ctx, tx)
					mutate()
					require.NoError(t, users.Update(txCtx, user, fields))
					go create()
					mcpLifecycleBlocked(t, ctx, creatorPID, "%FROM users%FOR UPDATE%")
					if order == "update_and_restore_first" {
						restore()
						require.NoError(t, users.Update(txCtx, user, fields))
					}
					require.NoError(t, tx.Commit())
					result := <-created
					requireMCPLifecycleDenied(t, result.err)
					require.Empty(t, result.redirect, "failed consent must not return a code")
					if order == "update_first" {
						restore()
						require.NoError(t, users.Update(ctx, user, fields))
					}
				}
				_, err = creator.Token(ctx, staleCode, mcpIntegrationResource)
				requireMCPIntegrationInvalidGrant(t, err)
				_, err = creator.Authenticate(ctx, issued.AccessToken)
				require.ErrorIs(t, err, service.ErrMCPOAuthInvalidToken)
				_, err = creator.Token(ctx, service.MCPOAuthTokenInput{
					GrantType: "refresh_token", ClientID: f.input.ClientID, RefreshToken: issued.RefreshToken,
				}, mcpIntegrationResource)
				requireMCPIntegrationInvalidGrant(t, err)
				grants, err := f.repo.ListGrants(ctx, f.userID)
				require.NoError(t, err)
				for _, grant := range grants {
					if change == "disable" || grant.Scope == service.MCPScopeAdmin {
						require.NotNil(t, grant.RevokedAt, "restoration must not revive family %s", grant.ID)
					}
				}
				// Fresh consent after restoration still works.
				_, err = creator.Decide(ctx, f.userID, consent, mcpIntegrationResource)
				require.NoError(t, err)
			})
		}
	}
}

func TestMCPOAuthIntegrationRawUserWritersFenceConsent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	f := newMCPOAuthIntegrationFixture(t, ctx)
	creator, _, _, pid := mcpLifecycleReplica(t, ctx)
	consent := mcpLifecycleConsent(f, service.MCPScopeUser)
	code, err := f.repo.GetCode(ctx, mcpIntegrationDigest(f.input.Code))
	require.NoError(t, err)
	consent.Authorization.CodeChallenge = code.CodeChallenge
	issued, err := creator.Token(ctx, f.input, mcpIntegrationResource)
	require.NoError(t, err)
	redirect, err := creator.Decide(ctx, f.userID, consent, mcpIntegrationResource)
	require.NoError(t, err)
	staleCode := mcpLifecycleCode(t, f, redirect)

	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	var original, disabled, restored time.Time
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT updated_at FROM users WHERE id=$1 FOR UPDATE`, f.userID).Scan(&original))
	// Real direct SQL paths must persist revocation and advance the revision,
	// even if they reuse transaction time or try to write an older timestamp.
	require.NoError(t, tx.QueryRowContext(ctx, `UPDATE users SET status='disabled',updated_at=$2 WHERE id=$1 RETURNING updated_at`, f.userID, original).Scan(&disabled))
	done := make(chan error, 1)
	go func() {
		_, err := creator.Decide(ctx, f.userID, consent, mcpIntegrationResource)
		done <- err
	}()
	mcpLifecycleBlocked(t, ctx, pid, "%FROM users%FOR UPDATE%")
	require.NoError(t, tx.QueryRowContext(ctx, `UPDATE users SET status='active',updated_at=$2 WHERE id=$1 RETURNING updated_at`, f.userID, original).Scan(&restored))
	require.True(t, disabled.After(original))
	require.True(t, restored.After(disabled))
	require.NoError(t, tx.Commit())
	requireMCPLifecycleDenied(t, <-done)
	_, err = creator.Token(ctx, staleCode, mcpIntegrationResource)
	requireMCPIntegrationInvalidGrant(t, err)
	_, err = creator.Authenticate(ctx, issued.AccessToken)
	require.ErrorIs(t, err, service.ErrMCPOAuthInvalidToken)
	_, err = creator.Token(ctx, service.MCPOAuthTokenInput{
		GrantType: "refresh_token", ClientID: f.input.ClientID, RefreshToken: issued.RefreshToken,
	}, mcpIntegrationResource)
	requireMCPIntegrationInvalidGrant(t, err)
}

func TestMCPOAuthIntegrationBulkRevocationFencesWaitingConsent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	f := newMCPOAuthIntegrationFixture(t, ctx)
	creator, _, _, pid := mcpLifecycleReplica(t, ctx)
	consent := mcpLifecycleConsent(f, service.MCPScopeUser)
	code, err := f.repo.GetCode(ctx, mcpIntegrationDigest(f.input.Code))
	require.NoError(t, err)
	consent.Authorization.CodeChallenge = code.CodeChallenge

	// Hold the revoker immediately before its grant UPDATE. It must already
	// own the user lock, so stale creation waits until revocation commits.
	gate, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = gate.Rollback() }()
	_, err = gate.ExecContext(ctx, `LOCK TABLE mcp_oauth_grants IN SHARE MODE`)
	require.NoError(t, err)
	db, err := sql.Open("postgres", integrationPostgresDSN)
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	var revokerPID int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&revokerPID))
	revoked := make(chan error, 1)
	go func() { revoked <- NewMCPOAuthRepository(nil, db).RevokeUserGrants(ctx, f.userID, time.Now().UTC()) }()
	mcpLifecycleBlocked(t, ctx, revokerPID, "UPDATE mcp_oauth_grants%")
	// Creation's retention DELETE also needs the grant table: after release
	// it reads the new owner revision and must reject the pre-revocation read.
	created := make(chan error, 1)
	go func() {
		_, err := creator.Decide(ctx, f.userID, consent, mcpIntegrationResource)
		created <- err
	}()
	mcpLifecycleBlocked(t, ctx, pid, "DELETE FROM mcp_oauth_grants%")
	require.NoError(t, gate.Commit())
	require.NoError(t, <-revoked)
	requireMCPLifecycleDenied(t, <-created)
}

func TestMCPOAuthIntegrationFingerprintRestoreDoesNotReviveConsent(t *testing.T) {
	for _, field := range []string{"email", "password_hash"} {
		t.Run(field, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			f := newMCPOAuthIntegrationFixture(t, ctx)
			creator, users, _, pid := mcpLifecycleReplica(t, ctx)
			consent := mcpLifecycleConsent(f, service.MCPScopeUser)
			code, err := f.repo.GetCode(ctx, mcpIntegrationDigest(f.input.Code))
			require.NoError(t, err)
			consent.Authorization.CodeChallenge = code.CodeChallenge
			user, err := users.GetByID(ctx, f.userID)
			require.NoError(t, err)
			issued, err := creator.Token(ctx, f.input, mcpIntegrationResource)
			require.NoError(t, err)
			redirect, err := creator.Decide(ctx, f.userID, consent, mcpIntegrationResource)
			require.NoError(t, err)
			staleCode := mcpLifecycleCode(t, f, redirect)
			tx, err := integrationDB.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			// Fixed identifiers only; never interpolate request input into SQL.
			query, original, changed := `UPDATE users SET email=$2 WHERE id=$1`, user.Email, "changed-"+user.Email
			if field == "password_hash" {
				query, original, changed = `UPDATE users SET password_hash=$2 WHERE id=$1`, user.PasswordHash, "changed-password-hash"
			}
			_, err = tx.ExecContext(ctx, query, f.userID, changed)
			require.NoError(t, err)
			done := make(chan error, 1)
			go func() {
				_, err := creator.Decide(ctx, f.userID, consent, mcpIntegrationResource)
				done <- err
			}()
			mcpLifecycleBlocked(t, ctx, pid, "%FROM users%FOR UPDATE%")
			_, err = tx.ExecContext(ctx, query, f.userID, original)
			require.NoError(t, err)
			require.NoError(t, tx.Commit())
			requireMCPLifecycleDenied(t, <-done)
			_, err = creator.Token(ctx, staleCode, mcpIntegrationResource)
			requireMCPIntegrationInvalidGrant(t, err)
			_, err = creator.Authenticate(ctx, issued.AccessToken)
			require.ErrorIs(t, err, service.ErrMCPOAuthInvalidToken)
			_, err = creator.Token(ctx, service.MCPOAuthTokenInput{
				GrantType: "refresh_token", ClientID: f.input.ClientID, RefreshToken: issued.RefreshToken,
			}, mcpIntegrationResource)
			requireMCPIntegrationInvalidGrant(t, err)
		})
	}
}

func TestMCPOAuthIntegrationLifecycleFencePreservesOrdinaryUpdateTimestamps(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	f := newMCPOAuthIntegrationFixture(t, ctx)
	var original time.Time
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT updated_at FROM users WHERE id=$1`, f.userID).Scan(&original))
	// These real raw SQL writes must not acquire lifecycle timestamp behavior.
	// Even naming a security column with an unchanged value is not a transition.
	for _, query := range []string{
		`UPDATE users SET balance=balance+1 WHERE id=$1 RETURNING updated_at`,
		`UPDATE users SET notes='timestamp regression setting' WHERE id=$1 RETURNING updated_at`,
		`UPDATE users SET status=status,role=role,email=email,password_hash=password_hash,deleted_at=deleted_at WHERE id=$1 RETURNING updated_at`,
	} {
		var got time.Time
		require.NoError(t, integrationDB.QueryRowContext(ctx, query, f.userID).Scan(&got))
		require.True(t, got.Equal(original), "ordinary update must retain caller timestamp: %s", query)
	}
	explicit := original.Add(-time.Hour)
	var got time.Time
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`UPDATE users SET balance=balance+1,notes='explicit timestamp',updated_at=$2 WHERE id=$1 RETURNING updated_at`, f.userID, explicit).Scan(&got))
	require.True(t, got.Equal(explicit), "ordinary writers retain explicit timestamp changes")
	grant, err := f.repo.GetGrant(ctx, f.grantID)
	require.NoError(t, err)
	require.Nil(t, grant.RevokedAt, "balance/settings updates must not revoke grants")

	// The lifecycle transition advances beyond the old timestamp even if the
	// caller tries to reuse it, and restoration never clears revocation.
	var disabled, restored time.Time
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`UPDATE users SET status='disabled',updated_at=$2 WHERE id=$1 RETURNING updated_at`, f.userID, explicit).Scan(&disabled))
	require.True(t, disabled.After(explicit))
	grant, err = f.repo.GetGrant(ctx, f.grantID)
	require.NoError(t, err)
	require.NotNil(t, grant.RevokedAt)
	revokedAt := *grant.RevokedAt
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`UPDATE users SET status='active',updated_at=$2 WHERE id=$1 RETURNING updated_at`, f.userID, explicit).Scan(&restored))
	require.True(t, restored.After(disabled))
	grant, err = f.repo.GetGrant(ctx, f.grantID)
	require.NoError(t, err)
	require.NotNil(t, grant.RevokedAt)
	require.True(t, grant.RevokedAt.Equal(revokedAt), "restoration must preserve persistent revocation")
	_, err = f.oauth.Token(ctx, f.input, mcpIntegrationResource)
	requireMCPIntegrationInvalidGrant(t, err)
}
