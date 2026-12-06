//go:build integration

package qqbot

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestQQBotQueueWorkersFollowSavedConfig(t *testing.T) {
	h := newModerationHarness(t)
	ctx := t.Context()
	writer := h.s
	worker := newMatureFixtureService(repairIndependentPool(t, h.db), testEncryptor{}, true, nil)
	h.configure(worker)
	enabled := h.c
	disabled := enabled
	disabled.Enabled = false
	_, err := writer.SaveConfig(ctx, disabled)
	require.NoError(t, err)
	worker.Start()
	t.Cleanup(worker.Stop)

	// Simulate work left by the previous version during the disabled period.
	_, err = h.db.ExecContext(ctx, `INSERT INTO qq_bot_jobs(id,app_id,event_key,event_type,group_id,member_id,payload)
 VALUES('legacy-job',$1,'legacy-event','GROUP_MEMBER_ADD','group','old-member','{"legacy":true}')`, enabled.AppID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(ctx, `INSERT INTO qq_bot_moderation_incidents
 (id,app_id,sandbox,group_id,member_id,policy_hash,reason,mute_seconds)
 VALUES('legacy-incident',$1,$2,'group','old-member',$3,'repeat',300)`, enabled.AppID, enabled.Sandbox, moderationPolicy(enabled))
	require.NoError(t, err)
	_, err = h.db.ExecContext(ctx, `INSERT INTO qq_bot_moderation_operations(incident_id,kind,expires_at)
 VALUES('legacy-incident','mute',NOW()+INTERVAL '1 minute')`)
	require.NoError(t, err)
	_, err = worker.claimJob(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows)
	worker.runModeration(ctx)
	var status string
	require.NoError(t, h.db.QueryRow(`SELECT status FROM qq_bot_moderation_operations WHERE incident_id='legacy-incident'`).Scan(&status))
	require.Equal(t, "queued", status)

	_, err = writer.SaveConfig(ctx, enabled)
	require.NoError(t, err)
	require.Eventually(t, worker.workersEnabled.Load, 8*time.Second, 20*time.Millisecond)
	var detail, payload string
	require.NoError(t, h.db.QueryRow(`SELECT status,error,payload::text FROM qq_bot_jobs WHERE event_key='legacy-event'`).Scan(&status, &detail, &payload))
	require.Equal(t, "failed", status)
	require.Equal(t, ErrDisabled.Error(), detail)
	require.JSONEq(t, `{}`, payload)
	require.NoError(t, h.db.QueryRow(`SELECT status FROM qq_bot_moderation_operations WHERE incident_id='legacy-incident'`).Scan(&status))
	require.Equal(t, "cancelled", status)

	// Fresh jobs reach both workers through their normal background loops.
	newMember := Payload{ID: "fresh-event", Type: "GROUP_MEMBER_ADD",
		Data: json.RawMessage(fmt.Sprintf(`{"group_openid":"group","member_openid":"new-member","timestamp":%d}`, time.Now().Unix()))}
	require.NoError(t, writer.Enqueue(ctx, enabled, newMember))
	h.spam(t, "fresh-moderation")
	require.Eventually(t, func() bool {
		var jobStatus string
		var successfulMutes int
		err := h.db.QueryRow(`SELECT status,(SELECT count(*) FROM qq_bot_moderation_operations WHERE kind='mute' AND status='succeeded')
 FROM qq_bot_jobs WHERE event_key='fresh-event'`).Scan(&jobStatus, &successfulMutes)
		return err == nil && jobStatus == "completed" && successfulMutes == 1
	}, 4*time.Second, 20*time.Millisecond)

	// Disabling through the running instance wakes it immediately after commit.
	_, err = worker.SaveConfig(ctx, disabled)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return !worker.workersEnabled.Load() }, 2*time.Second, 20*time.Millisecond)

	newMember.ID = "stale-webhook"
	require.NoError(t, writer.Enqueue(ctx, enabled, newMember))
	var count int
	require.NoError(t, h.db.QueryRow(`SELECT count(*) FROM qq_bot_jobs WHERE event_key='stale-webhook'`).Scan(&count))
	require.Zero(t, count)
}

func TestQQBotWorkerConfigReadFailurePausesPolling(t *testing.T) {
	db := testDB(t)
	bot := savedBot(t, db)
	ctx := t.Context()
	bot.Start()
	t.Cleanup(bot.Stop)
	require.Eventually(t, bot.workersEnabled.Load, 2*time.Second, 20*time.Millisecond)
	var validConfig string
	require.NoError(t, db.QueryRow(`SELECT value FROM settings WHERE key=$1`, configKey).Scan(&validConfig))
	_, err := db.ExecContext(ctx, `UPDATE settings SET value='invalid-json' WHERE key=$1`, configKey)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return !bot.workersEnabled.Load() }, 8*time.Second, 20*time.Millisecond)
	_, err = db.ExecContext(ctx, `UPDATE settings SET value=$2 WHERE key=$1`, configKey, validConfig)
	require.NoError(t, err)
	require.Eventually(t, bot.workersEnabled.Load, 8*time.Second, 20*time.Millisecond)
}

func TestQQBotDisabledJobCannotReturnToQueue(t *testing.T) {
	h := newModerationHarness(t)
	db, bot := h.db, h.s
	ctx := t.Context()
	c := h.c
	enqueueSharedTestEvent(t, bot, c, sharedTestEvent("defer-while-disabled", "group", "member", "queued"), groupAtMessageCreate)
	job, err := bot.claimJob(ctx)
	require.NoError(t, err)
	pending := Payload{ID: "queued-member", Type: "GROUP_MEMBER_ADD",
		Data: json.RawMessage(fmt.Sprintf(`{"group_openid":"group","member_openid":"new-member","timestamp":%d}`, time.Now().Unix()))}
	require.NoError(t, bot.Enqueue(ctx, c, pending))
	h.spam(t, "queued-moderation")
	countOperations := func(status string) int {
		t.Helper()
		var n int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM qq_bot_moderation_operations WHERE status=$1`, status).Scan(&n))
		return n
	}
	pendingOperations := countOperations("queued")
	require.Positive(t, pendingOperations)
	c.Enabled = false
	rolledBack := errors.New("rollback test config change")
	_, err = bot.saveConfigTransaction(ctx, func(*sql.Tx, Config) (Config, error) {
		return c, nil
	}, "", func(*sql.Tx, Config) error { return rolledBack })
	require.ErrorIs(t, err, rolledBack)
	current, err := bot.Config(ctx)
	require.NoError(t, err)
	require.True(t, current.Enabled)
	var status string
	require.NoError(t, db.QueryRow(`SELECT status FROM qq_bot_jobs WHERE event_key=$1`, pending.ID).Scan(&status))
	require.Equal(t, "queued", status)
	require.Equal(t, pendingOperations, countOperations("queued"))

	_, err = bot.SaveConfig(ctx, c)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT status FROM qq_bot_jobs WHERE event_key=$1`, pending.ID).Scan(&status))
	require.Equal(t, "failed", status)
	require.Equal(t, pendingOperations, countOperations("cancelled"))
	require.ErrorIs(t, bot.deferAutonomous(ctx, c, &job, "group_cooldown"), ErrDisabled)
	require.NoError(t, db.QueryRow(`SELECT status FROM qq_bot_jobs WHERE id=$1`, job.ID).Scan(&status))
	require.Equal(t, "running", status, "in-flight result finalization belongs to the worker")

	_, err = bot.SaveConfig(ctx, current)
	require.NoError(t, err)
	require.NoError(t, bot.Enqueue(ctx, current, pending))
	_, err = bot.claimJob(ctx)
	require.ErrorIs(t, err, sql.ErrNoRows, "the existing event key prevents requeue on redelivery")
	bot.runModeration(ctx)
	require.Equal(t, pendingOperations, countOperations("cancelled"))
}
