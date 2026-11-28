//go:build integration

package repository

import (
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Exercise both Redis 6.0 lexicographic commands with exclusive cursor bounds.
func TestDeepseekFileStoreOrderedPagesRealRedis(t *testing.T) {
	cache := NewGatewayCache(testRedis(t)).(service.DeepseekFileStore)
	ctx := t.Context()
	now := time.Now().Truncate(time.Second).UTC()
	for i, id := range []string{"c", "b", "a", "d", "e"} {
		f := service.DeepseekFile{ID: id, AccountID: 11, Origin: service.DefaultDeepseekBaseURL, Format: "openai", CreatedAt: now, Purpose: "user_data"}
		if i == 0 {
			f.Purpose = "text_recognition"
		}
		if i == 4 {
			f.ExpiresAt = now.Add(-time.Minute).Unix()
		}
		require.NoError(t, cache.SaveDeepseekFile(ctx, 7, f))
	}
	pageIDs := func(page service.DeepseekFilePage) []string {
		t.Helper()
		files, err := cache.ListDeepseekFiles(ctx, 7, page)
		require.NoError(t, err)
		ids := []string{}
		for _, f := range files {
			ids = append(ids, f.ID)
		}
		return ids
	}
	require.Equal(t, []string{"a", "b", "c", "d"}, pageIDs(service.DeepseekFilePage{Limit: 10}))
	require.Equal(t, []string{"d", "c", "b", "a"}, pageIDs(service.DeepseekFilePage{Limit: 10, Descending: true}))
	require.Equal(t, []string{"a", "b"}, pageIDs(service.DeepseekFilePage{Limit: 1}))
	require.Equal(t, []string{"d"}, pageIDs(service.DeepseekFilePage{Limit: 1, Cursor: "b", Purpose: "user_data"}))
	require.Equal(t, []string{"b", "a"}, pageIDs(service.DeepseekFilePage{Limit: 1, Descending: true, Cursor: "c"}))
	require.Equal(t, []string{"c", "d"}, pageIDs(service.DeepseekFilePage{Limit: 1, Descending: true, Before: true, Cursor: "b"}))
	require.Equal(t, []string{"b", "a"}, pageIDs(service.DeepseekFilePage{Limit: 1, Before: true, Cursor: "c"}))
	require.Equal(t, []string{"c"}, pageIDs(service.DeepseekFilePage{Limit: 10, Purpose: "text_recognition"}))
	_, err := cache.ListDeepseekFiles(ctx, 7, service.DeepseekFilePage{Limit: 1, Cursor: "e"})
	require.ErrorIs(t, err, service.ErrDeepseekFileCursor)
}

func TestDeepseekCredentialEditsPreserveLegacyExtraPostgres(t *testing.T) {
	tx := testEntTx(t)
	ctx := dbent.NewTxContext(t.Context(), tx)
	client := tx.Client()
	repo := newAccountRepositoryWithSQL(client, client, nil)
	for _, extra := range []string{"null", "42", `"legacy"`, `{"deepseek_tools_supported":true,"keep":7}`} {
		account, err := client.Account.Create().SetName("legacy extra").SetType(service.AccountTypeAPIKey).SetPlatform(service.PlatformDeepseek).Save(ctx)
		require.NoError(t, err)
		for _, bulk := range []bool{false, true} {
			_, err = client.ExecContext(ctx, `UPDATE accounts SET extra=$1::jsonb, credentials='{"api_protocol":"anthropic"}' WHERE id=$2`, extra, account.ID)
			require.NoError(t, err)
			creds := map[string]any{"api_protocol": "chat_completions"}
			if bulk {
				_, err = repo.BulkUpdate(ctx, []int64{account.ID}, service.AccountBulkUpdate{Credentials: creds})
			} else {
				err = repo.UpdateCredentials(ctx, account.ID, creds)
			}
			require.NoError(t, err)
			rows, err := client.QueryContext(ctx, `SELECT extra FROM accounts WHERE id=$1`, account.ID)
			require.NoError(t, err)
			require.True(t, rows.Next())
			var value string
			require.NoError(t, rows.Scan(&value))
			require.NoError(t, rows.Close())
			want := extra
			if extra[0] == '{' {
				want = `{"keep":7}`
			}
			require.JSONEq(t, want, value)
		}
	}
}
