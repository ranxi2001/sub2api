//go:build integration

package repository

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDeepseekUploadQuotaAtomicAcrossGateways(t *testing.T) {
	rdb := testRedis(t)
	ctx := t.Context()
	a := NewGatewayCache(rdb).(service.DeepseekFileUploadStore)
	b := NewGatewayCache(rdb).(service.DeepseekFileUploadStore)
	// An old-format live record already consumes one slot and four bytes.
	f := service.DeepseekFile{ID: "old", AccountID: 9, Origin: service.DefaultDeepseekBaseURL, Bytes: 4, CreatedAt: time.Now()}
	require.NoError(t, a.SaveDeepseekFile(ctx, 7, f))
	var wg sync.WaitGroup
	results := make(chan string, 20)
	failures := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			store := a
			if i%2 == 1 {
				store = b
			}
			token, err := store.ReserveDeepseekFileUpload(ctx, 7, 3, 3, 10)
			if err != nil {
				failures <- err
			} else {
				results <- token
			}
		}(i)
	}
	wg.Wait()
	close(results)
	close(failures)
	var tokens []string
	for token := range results {
		tokens = append(tokens, token)
	}
	require.Len(t, tokens, 2, "old files plus concurrent uploads share the limit")
	for err := range failures {
		require.ErrorIs(t, err, service.ErrDeepseekFileQuota)
	}
	require.NoError(t, b.ReleaseDeepseekFileUpload(ctx, 7, tokens[0]))
	require.NoError(t, b.ReleaseDeepseekFileUpload(ctx, 7, tokens[0]), "release is idempotent")
	replacement, err := a.ReserveDeepseekFileUpload(ctx, 7, 3, 3, 10)
	require.NoError(t, err)
	f.ID = "committed"
	f.Bytes = 3
	require.Error(t, b.CommitDeepseekFileUpload(ctx, 8, f, replacement), "a hold is scoped to its user")
	require.NoError(t, b.CommitDeepseekFileUpload(ctx, 7, f, replacement))
	require.EqualValues(t, 1, rdb.HLen(ctx, deepseekUploadHolds(7)).Val(), "commit atomically consumes its hold")
	_, err = a.ReserveDeepseekFileUpload(ctx, 7, 1, 3, 10)
	require.ErrorIs(t, err, service.ErrDeepseekFileQuota)
	require.NoError(t, a.DeleteDeepseekFile(ctx, 7, 9, "committed"))
	_, err = b.ReserveDeepseekFileUpload(ctx, 7, 3, 3, 10)
	require.NoError(t, err, "confirmed deletion frees both count and bytes")
	other, err := b.ReserveDeepseekFileUpload(ctx, 8, 10, 1, 10)
	require.NoError(t, err, "users remain isolated")
	require.NotEmpty(t, other)
}

func TestDeepseekUploadQuotaExpiryAndInventoryFailure(t *testing.T) {
	for _, scenario := range []string{"expired", "missing", "negative", "over_count", "over_bytes"} {
		t.Run(scenario, func(t *testing.T) {
			rdb := testRedis(t)
			store := NewGatewayCache(rdb).(service.DeepseekFileUploadStore)
			ctx := t.Context()
			f := service.DeepseekFile{ID: "historical", AccountID: 9, Origin: service.DefaultDeepseekBaseURL, Bytes: 10, CreatedAt: time.Now()}
			if scenario == "expired" {
				f.ExpiresAt = time.Now().Add(-time.Second).Unix()
			}
			require.NoError(t, store.SaveDeepseekFile(ctx, 7, f))
			if scenario == "missing" {
				require.NoError(t, rdb.Del(ctx, deepseekUserFileIndex(7)+":historical").Err())
			}
			if scenario == "negative" {
				require.NoError(t, rdb.Set(ctx, deepseekUserFileIndex(7)+":historical", `{"Bytes":-1}`, 0).Err())
			}
			maxCount, maxBytes := 1, int64(20)
			if scenario == "over_bytes" {
				maxCount, maxBytes = 2, 10
			}
			token, err := store.ReserveDeepseekFileUpload(ctx, 7, 1, maxCount, maxBytes)
			if scenario == "expired" {
				require.NoError(t, err)
				require.NotEmpty(t, token)
			} else {
				require.Error(t, err)
				require.Empty(t, token)
			}
		})
	}
}

func TestDeepseekUploadQuotaSurvivesLostWriterAndRejectsUnreservedCommit(t *testing.T) {
	rdb := testRedis(t)
	store := NewGatewayCache(rdb).(service.DeepseekFileUploadStore)
	ctx := t.Context()
	token, err := store.ReserveDeepseekFileUpload(ctx, 7, 5, 1, 5)
	require.NoError(t, err)
	require.Equal(t, time.Duration(-1), rdb.TTL(ctx, deepseekUploadHolds(7)).Val(), "unknown uploads cannot expire into free quota")
	f := service.DeepseekFile{ID: "fixture", AccountID: 9, Origin: service.DefaultDeepseekBaseURL, Bytes: 6, CreatedAt: time.Now()}
	require.Error(t, store.CommitDeepseekFileUpload(ctx, 7, f, token))
	f.Bytes = 5
	require.Error(t, store.CommitDeepseekFileUpload(ctx, 7, f, "missing"))
	_, err = NewGatewayCache(rdb).(service.DeepseekFileUploadStore).ReserveDeepseekFileUpload(ctx, 7, 0, 1, 5)
	require.ErrorIs(t, err, service.ErrDeepseekFileQuota)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.Error(t, store.ReleaseDeepseekFileUpload(cancelled, 7, token))
	require.NoError(t, store.CommitDeepseekFileUpload(ctx, 7, f, token))
	require.Empty(t, rdb.HGetAll(ctx, deepseekUploadHolds(7)).Val())
	files, err := store.LookupDeepseekFiles(ctx, 7, []string{f.ID})
	require.NoError(t, err)
	require.EqualValues(t, 5, files[f.ID].Bytes, fmt.Sprint(files))
}
