//go:build integration

package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestCNBalanceOrdinarySavePreservesCommittedObservation(t *testing.T) {
	for _, platform := range []string{"deepseek", "kimi"} {
		for _, change := range []string{"new failure", "authoritative absence", "credential change"} {
			t.Run(platform+"/"+change, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				db, client := repository.UpstreamChannelsTestDatabase(t)
				base := service.DefaultDeepseekBaseURL
				if platform == "kimi" {
					base = service.DefaultKimiPayGBaseURL
				}
				entity, err := client.Account.Create().SetName("ordinary save fixture").SetPlatform(platform).SetType("apikey").SetCredentials(map[string]any{"api_key": "fixture-old", "account_mode": "payg", "base_url": base}).SetExtra(map[string]any{"operator_setting": "original"}).Save(ctx)
				require.NoError(t, err)
				editor := repository.NewAccountRepository(client, db, nil)
				collector := repository.NewAccountRepository(client, db, nil)
				probe := func(status int, amount float64) {
					t.Helper()
					result, err := service.NewCNProviderBalanceService(collector, nil, cnOrderingHTTP{status, amount}, nil).QueryBalance(ctx, entity.ID)
					require.NoError(t, err)
					require.Equal(t, status == 200, result.Success)
					if result.Success {
						require.True(t, result.Persisted)
					}
				}
				probe(200, 0)
				ops := service.NewAccountOpsService(repository.NewSettingRepository(client), repository.NewAccountOpsRepository(db), nil)
				ops.SetNotificationDependencies(collector, nil, false, "UTC")
				require.NoError(t, ops.SaveConfig(ctx, service.AccountOpsConfig{Enabled: true, Recipient: "fixture@example.test", CooldownMinutes: 60, BalanceThresholds: []service.AccountOpsBalanceRule{{AccountID: entity.ID, Enabled: true, Threshold: 5, Unit: "CNY"}}}))
				low, err := collector.GetByID(ctx, entity.ID)
				require.NoError(t, err)
				require.NoError(t, ops.ObserveThresholdForTesting(ctx, low, "balance_threshold", time.Now()))
				probe(200, 100)
				stale, err := editor.GetByID(ctx, entity.ID)
				require.NoError(t, err)
				key := platform + "_balance_observation"
				oldObservation := stale.Extra[key]
				require.NotNil(t, oldObservation)
				// The editor has finished reading O1 and cannot write until B has
				// committed O2 (or its deletion) and the main goroutine read it back.
				stale.Name, stale.Priority = "operator renamed", 17
				stale.Extra["operator_setting"] = "operator edited"
				if change == "credential change" {
					stale.Credentials["api_key"] = "fixture-new"
				}
				release, done := make(chan struct{}), make(chan error, 1)
				go func() {
					select {
					case <-release:
						done <- editor.Update(ctx, stale)
					case <-ctx.Done():
						done <- ctx.Err()
					}
				}()
				defer close(release)
				if change == "new failure" {
					probe(503, 0)
				}
				if change == "authoritative absence" {
					_, err = db.ExecContext(ctx, `UPDATE accounts SET extra=extra-$1 WHERE id=$2`, key, entity.ID)
					require.NoError(t, err)
				}
				before, err := collector.GetByID(ctx, entity.ID)
				require.NoError(t, err)
				if change == "new failure" {
					require.Equal(t, "failed", before.Extra[key].(map[string]any)["status"])
				}
				if change == "authoritative absence" {
					require.NotContains(t, before.Extra, key)
				}
				select {
				case release <- struct{}{}:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				select {
				case err = <-done:
					require.NoError(t, err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				after, err := collector.GetByID(ctx, entity.ID)
				require.NoError(t, err)
				if observation, exists := before.Extra[key]; exists {
					require.Equal(t, observation, after.Extra[key])
				} else {
					require.NotContains(t, after.Extra, key, "ordinary saves cannot resurrect an absent observation")
				}
				require.Equal(t, "operator renamed", after.Name)
				require.Equal(t, 17, after.Priority)
				require.Equal(t, "operator edited", after.Extra["operator_setting"])
				require.Equal(t, before.Extra[platform+"_balance"], after.Extra[platform+"_balance"], "leave legacy fields under their existing semantics")
				items, err := ops.ThresholdAccounts(ctx)
				require.NoError(t, err)
				require.Len(t, items, 1)
				require.Nil(t, items[0].Balance)
				if change == "new failure" {
					require.Equal(t, "failed", items[0].BalanceStatus)
				}
				if change == "credential change" {
					require.Equal(t, "fixture-new", after.Credentials["api_key"])
					require.Equal(t, "unknown", items[0].BalanceStatus)
				}
				at := time.Now()
				require.NoError(t, ops.ObserveThresholdForTesting(ctx, after, "balance_threshold", at))
				require.NoError(t, ops.ObserveThresholdForTesting(ctx, after, "balance_threshold", at.Add(16*time.Second)))
				var recoveries int
				require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM account_ops_threshold_events WHERE account_id=$1 AND phase='recovery'`, entity.ID).Scan(&recoveries))
				require.Zero(t, recoveries)
			})
		}
	}
}
