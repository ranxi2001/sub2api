//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/accounttimer"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func recoveryBalanceSnapshot() *service.UpstreamBillingProbeSnapshot {
	now := time.Now().UTC()
	fresh := now.Add(time.Hour)
	return &service.UpstreamBillingProbeSnapshot{Status: "ok", LastAttemptAt: now, Balance: &service.UpstreamBalanceSnapshot{
		Status: "ok", LastAttemptAt: now, ReceivedAt: &now, FreshUntil: &fresh,
		Data: map[string]any{"is_valid": true, "remaining": 10.0, "wallet_balance": 10.0},
	}}
}

func TestUpstreamBalanceRecoveryPreservesAdministrativeAndNewerState(t *testing.T) {
	for _, scenario := range []string{"recover", "manual pause before error", "manual pause during probe", "new auth error", "new balance error", "disabled", "expired", "credentials changed", "stale positive", "other cooldown"} {
		t.Run(scenario, func(t *testing.T) {
			tx := testEntTx(t)
			ctx := dbent.NewTxContext(context.Background(), tx)
			repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
			a := mustCreateAccount(t, tx.Client(), &service.Account{Name: "balance-recovery", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "fixture-key", "base_url": "https://relay.example"},
				Extra:       map[string]any{service.UpstreamBillingProbeEnabledExtraKey: true}})
			require.NoError(t, repo.SetSchedulable(ctx, a.ID, true))
			if scenario == "manual pause before error" {
				require.NoError(t, repo.SetSchedulable(ctx, a.ID, false))
			}
			require.NoError(t, repo.SetUpstreamBalanceError(ctx, a))
			observed, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			if scenario == "manual pause before error" {
				require.False(t, observed.Schedulable)
				require.False(t, service.IsUpstreamBalanceRecoveryPending(observed))
				return
			}
			require.True(t, observed.Schedulable)
			require.False(t, observed.IsSchedulable())
			snapshot := recoveryBalanceSnapshot()
			switch scenario {
			case "manual pause during probe":
				require.NoError(t, repo.SetSchedulable(ctx, a.ID, false))
			case "new auth error":
				require.NoError(t, repo.SetError(ctx, a.ID, "Authentication failed (401)"))
			case "new balance error":
				require.NoError(t, repo.SetUpstreamBalanceError(ctx, observed))
			case "disabled":
				require.NoError(t, tx.Client().Account.UpdateOneID(a.ID).SetStatus(service.StatusDisabled).Exec(ctx))
			case "expired":
				require.NoError(t, tx.Client().Account.UpdateOneID(a.ID).SetAutoPauseOnExpired(true).SetExpiresAt(time.Now().Add(-time.Hour)).Exec(ctx))
			case "credentials changed":
				require.NoError(t, tx.Client().Account.UpdateOneID(a.ID).SetCredentials(map[string]any{"api_key": "rotated"}).Exec(ctx))
			case "stale positive":
				snapshot.LastAttemptAt = snapshot.LastAttemptAt.Add(time.Minute)
			case "other cooldown":
				require.NoError(t, repo.SetTempUnschedulable(ctx, a.ID, time.Now().Add(time.Hour), "independent limit"))
				observed, err = repo.GetByID(ctx, a.ID)
				require.NoError(t, err)
			}
			err = repo.UpdateUpstreamBillingProbeSnapshot(ctx, observed, snapshot, nil, service.BillingGroupInfo{})
			if scenario == "credentials changed" {
				require.ErrorIs(t, err, service.ErrUpstreamBillingProbeIdentityChanged)
			} else {
				require.NoError(t, err)
			}
			got, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			if scenario == "recover" {
				require.Equal(t, service.StatusActive, got.Status)
				require.Empty(t, got.ErrorMessage)
				require.True(t, got.IsSchedulable())
			} else if scenario == "other cooldown" {
				require.Equal(t, service.StatusActive, got.Status)
				require.False(t, got.IsSchedulable())
				require.Equal(t, "independent limit", got.TempUnschedulableReason)
			} else {
				require.NotEqual(t, service.StatusActive, got.Status)
				require.False(t, got.IsSchedulable())
			}
			if scenario == "manual pause during probe" {
				require.False(t, got.Schedulable)
			}
			if scenario == "new auth error" {
				require.Equal(t, "Authentication failed (401)", got.ErrorMessage)
			}
		})
	}
}

func TestUpstreamBalanceRecoveryOrdinaryEditPreservesCurrentIntent(t *testing.T) {
	for _, pause := range []bool{true, false} {
		tx := testEntTx(t)
		ctx := dbent.NewTxContext(context.Background(), tx)
		repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
		a := mustCreateAccount(t, tx.Client(), &service.Account{Name: "balance-edit", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey})
		require.NoError(t, repo.SetSchedulable(ctx, a.ID, true))
		stale, err := repo.GetByID(ctx, a.ID)
		require.NoError(t, err)
		require.NoError(t, repo.SetUpstreamBalanceError(ctx, stale))
		if pause {
			require.NoError(t, repo.SetSchedulable(ctx, a.ID, false))
		}
		stale.Name = "renamed"
		editCtx := service.WithPreservedAccountStatus(accounttimer.WithPreservedSchedulable(ctx))
		require.NoError(t, repo.Update(editCtx, stale))
		got, err := repo.GetByID(ctx, a.ID)
		require.NoError(t, err)
		require.Equal(t, service.StatusError, got.Status)
		require.Equal(t, service.UpstreamBalanceExhaustedError, got.ErrorMessage)
		require.Equal(t, !pause, got.Schedulable)
		got.Name = "rename errored row"
		require.NoError(t, repo.Update(editCtx, got))
		current, err := repo.GetByID(ctx, a.ID)
		require.NoError(t, err)
		require.Equal(t, !pause, current.Schedulable)
	}
}

func TestUpstreamBalanceRecoveryDueSelection(t *testing.T) {
	tx := testEntTx(t)
	ctx := context.Background()
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	_, err := tx.ExecContext(ctx, `UPDATE accounts SET extra=extra-'upstream_billing_probe_enabled'`)
	require.NoError(t, err)
	for i, scenario := range []string{"recoverable", "manual", "legacy", "disabled", "probe disabled"} {
		a := mustCreateAccount(t, tx.Client(), &service.Account{Name: scenario, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Extra: map[string]any{service.UpstreamBillingProbeEnabledExtraKey: true}})
		update := tx.Client().Account.UpdateOneID(a.ID).SetStatus(service.StatusError).SetErrorMessage(service.UpstreamBalanceExhaustedError).SetSchedulable(true)
		switch scenario {
		case "manual":
			update.SetSchedulable(false)
		case "legacy":
			update.SetErrorMessage("Access forbidden (403): insufficient balance")
		case "disabled":
			update.SetStatus(service.StatusDisabled)
		case "probe disabled":
			update.SetExtra(map[string]any{})
		}
		require.NoError(t, update.Exec(ctx))
		if i == 0 {
			defer func() {
				due, err := repo.ListDueUpstreamBillingProbeAccounts(ctx, time.Now(), 20)
				require.NoError(t, err)
				require.Len(t, due, 1)
				require.Equal(t, a.ID, due[0].ID)
			}()
		}
	}
}

func TestNewAPIUpstreamBalanceRecoveryAndManualPause(t *testing.T) {
	for _, paused := range []bool{false, true} {
		ctx := context.Background()
		a, _, site := newAPIIntegrationAccounts(t)
		auth := NewNewAPIAuthorizationRepository(integrationDB)
		require.NoError(t, auth.Save(ctx, &service.NewAPISiteAuthorization{SiteURL: site, UserID: 7, Ciphertext: "fixture-encrypted"}, []service.NewAPIBindingSave{{Account: a, TokenID: 3, Group: "default"}}))
		repo := newAccountRepositoryWithSQL(testEntClient(t), integrationDB, nil)
		require.NoError(t, repo.SetUpstreamBalanceError(ctx, a))
		observed, err := repo.GetByID(ctx, a.ID)
		require.NoError(t, err)
		binding, err := auth.GetBinding(ctx, a.ID)
		require.NoError(t, err)
		if paused {
			require.NoError(t, repo.SetSchedulable(ctx, a.ID, false))
		}
		snapshot := recoveryBalanceSnapshot()
		snapshot.Balance.Data["source"] = "new_api"
		snapshot.Balance.Data["recovery_ready"] = true
		require.NoError(t, auth.WriteSnapshot(ctx, observed, binding, snapshot))
		got, err := repo.GetByID(ctx, a.ID)
		require.NoError(t, err)
		if paused {
			require.False(t, got.Schedulable)
			require.Equal(t, service.StatusError, got.Status)
		} else {
			require.True(t, got.IsSchedulable())
			require.Empty(t, got.ErrorMessage)
		}
	}
}
