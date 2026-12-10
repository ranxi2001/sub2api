//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestVideoTaskDelayedObservationDoesNotInventDuration(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	owner := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: owner.ID, Key: "sk-fixture-" + uuid.NewString(), Name: "video duration"})
	repo := NewVideoTaskRepository(db)
	var submitted time.Time
	require.NoError(t, db.QueryRowContext(ctx, "SELECT NOW() - INTERVAL '2 days'").Scan(&submitted))
	videoSeconds := 8.0
	for _, status := range []string{"completed", "failed", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			task := service.VideoTask{ID: uuid.NewString(), TaskID: "video-duration-" + uuid.NewString(),
				UserID: owner.ID, APIKeyID: key.ID, AccountID: 123, Model: "fixture-video", Protocol: "openai_video_create",
				Endpoint: "/v1/videos", CreatedAt: submitted}
			require.NoError(t, repo.Create(ctx, &task))
			receipt := &service.VideoTaskReceipt{Status: status, Outputs: []service.VideoTaskOutput{}}
			if status == "completed" {
				receipt.DurationSeconds = &videoSeconds
			}
			require.NoError(t, repo.SaveReceipt(ctx, owner.ID, task.ID, receipt, ""))
			var observed time.Time
			require.NoError(t, db.QueryRowContext(ctx, "SELECT completed_at FROM video_tasks WHERE id=$1", task.ID).Scan(&observed))
			require.Greater(t, observed.Sub(submitted), 24*time.Hour, "fixture must exercise a delayed first terminal observation")
			assertDuration := func(got *service.VideoTask) {
				t.Helper()
				require.NotNil(t, got)
				require.Nil(t, got.GenerationDurationMS, "poll observation delay is not actual generation duration")
				if status == "completed" {
					require.NotNil(t, got.VideoDurationSeconds)
					require.Equal(t, videoSeconds, *got.VideoDurationSeconds, "known media seconds must stay separate")
				} else {
					require.Nil(t, got.VideoDurationSeconds)
				}
				body, err := json.Marshal(got)
				require.NoError(t, err)
				var fields map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(body, &fields))
				require.Equal(t, "null", string(fields["generation_duration_ms"]), "unknown must serialize as null, not zero")
				require.NotContains(t, fields, "completed_at")
				require.NotContains(t, fields, "first_observed_terminal_at")
			}
			got, err := repo.Get(ctx, owner.ID, task.ID)
			require.NoError(t, err)
			assertDuration(got)
			rows, total, err := repo.List(ctx, service.VideoTaskFilter{UserID: owner.ID, TaskID: "video_" + task.ID, Page: 1, PageSize: 20})
			require.NoError(t, err)
			require.Equal(t, int64(1), total)
			require.Len(t, rows, 1)
			assertDuration(&rows[0])
			require.NoError(t, repo.SaveReceipt(ctx, owner.ID, task.ID, receipt, ""))
			got, err = repo.Get(ctx, owner.ID, task.ID)
			require.NoError(t, err)
			assertDuration(got)
		})
	}
}
