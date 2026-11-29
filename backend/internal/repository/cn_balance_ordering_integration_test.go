//go:build integration

package repository_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type cnGuardedWriter interface {
	CNBalanceObservationTime(context.Context) (time.Time, error)
	UpdateCNBalanceSnapshot(context.Context, *service.Account, time.Time, map[string]any) (bool, error)
}

type cnWriteBarrier struct {
	service.AccountRepository
	cnGuardedWriter
	entered chan time.Time
	release chan struct{}
}

func (r *cnWriteBarrier) UpdateCNBalanceSnapshot(ctx context.Context, a *service.Account, at time.Time, updates map[string]any) (bool, error) {
	select {
	case r.entered <- at:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	select {
	case <-r.release:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	return r.cnGuardedWriter.UpdateCNBalanceSnapshot(ctx, a, at, updates)
}

type cnOrderingHTTP struct {
	status int
	amount float64
}

func (u cnOrderingHTTP) Do(r *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body := fmt.Sprintf(`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"%g"}]}`, u.amount)
	if r.URL.Hostname() == "api.moonshot.cn" {
		body = fmt.Sprintf(`{"code":0,"data":{"available_balance":%g}}`, u.amount)
	}
	return &http.Response{StatusCode: u.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}
func (u cnOrderingHTTP) DoWithTLS(r *http.Request, p string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(r, p, id, n)
}

func TestCNBalanceCrossReplicaObservationAdmission(t *testing.T) {
	for _, tc := range []struct {
		name           string
		old, newer     float64
		failed, rotate bool
	}{
		{"new failure fences old healthy", 100, 0, true, false},
		{"new healthy fences old low", 0, 100, false, false},
		{"new low fences old healthy", 100, 0, false, false},
		{"credential swap fences old identity", 100, 2, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			db, client := repository.UpstreamChannelsTestDatabase(t)
			credentials := map[string]any{"api_key": "old-fixture", "account_mode": "payg", "base_url": service.DefaultDeepseekBaseURL}
			entity, err := client.Account.Create().SetName("ordering fixture").SetPlatform("deepseek").SetType("apikey").SetCredentials(credentials).SetExtra(map[string]any{"unrelated": "preserved"}).Save(ctx)
			require.NoError(t, err)
			// Distinct repositories and services: no shared singleflight domain.
			repoA := repository.NewAccountRepository(client, db, nil)
			repoB := repository.NewAccountRepository(client, db, nil)
			seed := service.NewCNProviderBalanceService(repoB, nil, cnOrderingHTTP{200, 0}, nil)
			seedResult, err := seed.QueryBalance(ctx, entity.ID)
			require.NoError(t, err)
			require.True(t, seedResult.Persisted)
			ops := service.NewAccountOpsService(repository.NewSettingRepository(client), repository.NewAccountOpsRepository(db), nil)
			ops.SetNotificationDependencies(repoB, nil, false, "UTC")
			rule := service.AccountOpsConfig{Enabled: true, Recipient: "fixture@example.test", CooldownMinutes: 60, BalanceThresholds: []service.AccountOpsBalanceRule{{AccountID: entity.ID, Enabled: true, Threshold: 5, Unit: "CNY"}}}
			require.NoError(t, ops.SaveConfig(ctx, rule))
			initial, err := repoB.GetByID(ctx, entity.ID)
			require.NoError(t, err)
			require.NoError(t, ops.ObserveThresholdForTesting(ctx, initial, "balance_threshold", time.Now()))
			barrier := &cnWriteBarrier{AccountRepository: repoA, cnGuardedWriter: repoA.(cnGuardedWriter), entered: make(chan time.Time, 1), release: make(chan struct{}, 1)}
			defer close(barrier.release)
			older := service.NewCNProviderBalanceService(barrier, nil, cnOrderingHTTP{200, tc.old}, nil)
			type result struct {
				value *service.CNProviderBalanceResult
				err   error
			}
			done := make(chan result, 1)
			go func() { v, e := older.QueryBalance(ctx, entity.ID); done <- result{v, e} }()
			var oldTime time.Time
			select {
			case oldTime = <-barrier.entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if tc.rotate {
				credentials["api_key"] = "new-fixture"
				raw, err := json.Marshal(credentials)
				require.NoError(t, err)
				_, err = db.ExecContext(ctx, `UPDATE accounts SET credentials=$1::jsonb WHERE id=$2`, string(raw), entity.ID)
				require.NoError(t, err)
			}
			status := 200
			if tc.failed {
				status = 503
			}
			newer := service.NewCNProviderBalanceService(repoB, nil, cnOrderingHTTP{status, tc.newer}, nil)
			latest, err := newer.QueryBalance(ctx, entity.ID)
			require.NoError(t, err)
			require.Equal(t, !tc.failed, latest.Success)
			before, err := repoB.GetByID(ctx, entity.ID)
			require.NoError(t, err)
			observation := before.Extra["deepseek_balance_observation"].(map[string]any)
			newTime, err := time.Parse(time.RFC3339Nano, observation["observed_at"].(string))
			require.NoError(t, err)
			require.True(t, newTime.After(oldTime))
			if tc.rotate {
				// Prove the identity predicate independently of the time predicate:
				// even an apparently newer timestamp cannot admit the old key.
				applied, err := repoA.(cnGuardedWriter).UpdateCNBalanceSnapshot(ctx, initial, newTime.Add(time.Hour), map[string]any{"deepseek_balance": 999.0})
				require.NoError(t, err)
				require.False(t, applied)
			}
			barrier.release <- struct{}{}
			select {
			case got := <-done:
				require.NoError(t, got.err)
				require.NotNil(t, got.value)
				require.False(t, got.value.Persisted, "rejected old response must not claim persistence")
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			after, err := repoB.GetByID(ctx, entity.ID)
			require.NoError(t, err)
			require.Equal(t, before.Extra, after.Extra, "late write must preserve both observation and legacy history")
			require.Equal(t, "preserved", after.Extra["unrelated"])
			items, err := ops.ThresholdAccounts(ctx)
			require.NoError(t, err)
			require.Len(t, items, 1)
			if tc.failed {
				require.Equal(t, "failed", items[0].BalanceStatus)
				require.Nil(t, items[0].Balance)
				at := time.Now()
				require.NoError(t, ops.ObserveThresholdForTesting(ctx, after, "balance_threshold", at))
				require.NoError(t, ops.ObserveThresholdForTesting(ctx, after, "balance_threshold", at.Add(16*time.Second)))
				var recoveries int
				require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM account_ops_threshold_events WHERE account_id=$1 AND phase='recovery'`, entity.ID).Scan(&recoveries))
				require.Zero(t, recoveries)
			} else {
				require.Equal(t, "ok", items[0].BalanceStatus)
				require.Equal(t, tc.newer, *items[0].Balance)
			}
		})
	}
}
