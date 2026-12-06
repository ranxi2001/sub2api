//go:build unit

package repository

import (
	"context"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDeepseekToolsAccountEditUsesLockedBase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored any
	}{
		{"changed base clears stale form marker", nil}, {"unchanged base retains current probe", []byte(`{"deepseek_tools_supported":false}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
			defer client.Close()
			mock.ExpectQuery(`(?s)CASE WHEN \$2 = 'deepseek'.*credentials -> 'base_url' IS DISTINCT FROM \$4::jsonb -> 'base_url'.*credentials -> 'api_base_urls' IS DISTINCT FROM.*FOR NO KEY UPDATE`).
				WillReturnRows(sqlmock.NewRows(openCodeGoMergeMockColumns()).
					AddRow(false, false, true, nil, nil, nil, nil, nil, nil, false, nil, nil, tc.stored, 3))
			account := &service.Account{ID: 7, Platform: service.PlatformDeepseek, Type: service.AccountTypeAPIKey,
				Credentials: map[string]any{"base_url": "https://relay.test"}, Extra: map[string]any{"deepseek_tools_supported": true, "deepseek_tools_mode": "auto"}}
			extra, err := lockAndMergeAccountProbeExtra(context.Background(), client, account, service.AccountBillingSettingsUpdate{})
			require.NoError(t, err)
			marker, exists := extra["deepseek_tools_supported"]
			require.Equal(t, tc.stored != nil, exists)
			if exists {
				require.Equal(t, false, marker)
			}
			require.Equal(t, "auto", extra["deepseek_tools_mode"])
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestDeepseekToolsBulkEditInvalidatesBaseInSameWrite(t *testing.T) {
	for _, key := range []string{"base_url", "api_protocol", "api_base_urls", "account_mode", "api_key"} {
		t.Run(key, func(t *testing.T) {
			exec := &recordingSQLExecutor{result: rowsAffectedResult(2)}
			repo := newAccountRepositoryWithSQL(nil, exec, nil)
			_, err := repo.BulkUpdate(context.Background(), []int64{1, 2}, service.AccountBulkUpdate{
				Credentials: map[string]any{key: "edited"}, Extra: map[string]any{"deepseek_tools_supported": true},
			})
			require.NoError(t, err)
			require.NotEmpty(t, exec.execQueries)
			query := normalizeSQLWhitespace(exec.execQueries[0])
			if key == "api_key" {
				require.NotContains(t, query, "deepseek_tools_supported")
				return
			}
			require.Contains(t, query, "credentials = COALESCE(credentials, '{}'::jsonb) || $1::jsonb")
			require.Contains(t, query, "CASE WHEN platform = 'deepseek'")
			require.Contains(t, query, "credentials -> '"+key+"' IS DISTINCT FROM (COALESCE(credentials, '{}'::jsonb) || $1::jsonb) -> '"+key+"'")
			require.Contains(t, query, "THEN cleaned - 'deepseek_tools_supported' ELSE cleaned END")
		})
	}
}

func TestDeepseekToolsLateProbeCannotOverwriteEditedBase(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer client.Close()
	repo := newAccountRepositoryWithSQL(client, nil, nil)
	account := &service.Account{ID: 7, Credentials: map[string]any{"base_url": "https://old.test"}}
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE accounts SET extra = .*WHERE id = \$2.*platform = 'deepseek'.*credentials = \$3::jsonb AND proxy_id IS NOT DISTINCT FROM \$4`).
		WithArgs(`{"deepseek_tools_supported":true}`, int64(7), `{"base_url":"https://old.test"}`, nil).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	require.NoError(t, repo.UpdateDeepseekToolsSupport(context.Background(), account, new(true)))
	require.NoError(t, mock.ExpectationsWereMet())
}

// Both credential writers must bypass JSONB key deletion on legacy scalar,
// JSON null and SQL NULL values, including the older provider probe cleanups.
func TestDeepseekCredentialUpdatesGuardLegacyExtra(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
		t.Cleanup(func() { _ = client.Close() })
		repo := newAccountRepositoryWithSQL(client, db, nil)
		mock.ExpectBegin()
		mock.ExpectExec(`(?s)UPDATE accounts.*extra = CASE WHEN jsonb_typeof\(extra\) IS DISTINCT FROM 'object' THEN extra ELSE .*CASE WHEN platform = 'deepseek'.*api_protocol' IS DISTINCT FROM .*THEN cleaned - 'deepseek_tools_supported' ELSE cleaned END`).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO scheduler_outbox").WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()
		creds := map[string]any{"api_protocol": "chat_completions"}
		if bulk {
			_, err = repo.BulkUpdate(t.Context(), []int64{7}, service.AccountBulkUpdate{Credentials: creds})
		} else {
			err = repo.UpdateCredentials(t.Context(), 7, creds)
		}
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	}
}

func TestDeepseekSchedulerSelectsProjectedRelay(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.Scheduling.LoadBatchEnabled = true
	cache := newSchedulerCacheUnit(t)
	account := service.Account{ID: 42, Type: service.AccountTypeAPIKey, Platform: service.PlatformDeepseek, GroupIDs: []int64{7}, Status: service.StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"base_url": "https://relay.test", "api_protocol": "adaptive", "account_mode": "deepseek", "api_base_urls": map[string]any{"chat_completions": "https://relay.test/chat"}},
		Extra:       map[string]any{"deepseek_tools_supported": true, "deepseek_tools_mode": "auto"}}
	ctx := t.Context()
	for _, mode := range []string{service.SchedulerModeSingle, service.SchedulerModeForced} {
		bucket := service.SchedulerBucket{GroupID: 7, Platform: service.PlatformDeepseek, Mode: mode}
		token, err := cache.CaptureBucketWriteToken(ctx, bucket)
		require.NoError(t, err)
		require.NoError(t, cache.SetSnapshot(ctx, bucket, token, []service.Account{account}))
		candidates, hit, err := cache.GetSnapshot(ctx, bucket)
		require.NoError(t, err)
		require.True(t, hit)
		require.Len(t, candidates, 1)
		require.Equal(t, account.Credentials, candidates[0].Credentials)
		require.Equal(t, account.Extra, candidates[0].Extra)
		require.True(t, candidates[0].SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityDeepseekTools))
	}
	snapshot := service.NewSchedulerSnapshotService(cache, nil, nil, nil, cfg)
	slots := service.NewConcurrencyService(NewConcurrencyCache(cache.rdb, 1, 60))
	gateway := service.NewOpenAIGatewayService(nil, nil, nil, nil, nil, nil, nil, nil, cfg, snapshot, slots, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	selected, _, err := gateway.SelectAccountWithSchedulerForCapability(ctx, new(int64(7)), "", "", "", nil, service.OpenAIUpstreamTransportHTTPSSE, service.OpenAIEndpointCapabilityDeepseekTools, false, false, false, service.PlatformDeepseek)
	require.NoError(t, err)
	require.Equal(t, account.ID, selected.Account.ID)
	if selected.ReleaseFunc != nil {
		selected.ReleaseFunc()
	}
}
