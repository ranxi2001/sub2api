//go:build integration && qqbotpoll

package qqbot

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Run alone against a disposable database with pg_stat_statements preloaded.
// The database's counters include all sessions, including both service pools.
func TestQQBotPollingQueryCounts(t *testing.T) {
	for _, name := range []string{"default_disabled", "cross_instance_disable"} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			var postgresVersion string
			require.NoError(t, db.QueryRow("SHOW server_version").Scan(&postgresVersion))
			_, err := db.Exec("CREATE EXTENSION IF NOT EXISTS pg_stat_statements WITH SCHEMA public")
			require.NoError(t, err)
			// Clear records from other tests in this fixture database. The
			// extension's entry limit is shared by all databases on the server.
			_, err = db.Exec("SELECT public.pg_stat_statements_reset(0, oid, 0) FROM pg_database WHERE datname=current_database()")
			require.NoError(t, err)

			if name == "cross_instance_disable" {
				writer := savedBot(t, db)
				worker := newMatureFixtureService(repairIndependentPool(t, db), testEncryptor{}, true, nil)
				worker.Start()
				t.Cleanup(worker.Stop)

				// Confirm the filters detect each actual poll while the workers
				// are running, before disabling through the separate writer.
				before, err := readPollingQueryCounts(t.Context(), db)
				require.NoError(t, err)
				require.Eventually(t, func() bool {
					after, err := readPollingQueryCounts(t.Context(), db)
					delta := after.since(before)
					return err == nil && delta.jobCounts > 0 && delta.jobCandidates > 0 && delta.moderationCandidates > 0
				}, 8*time.Second, 100*time.Millisecond)
				config, err := writer.Config(t.Context())
				require.NoError(t, err)
				config.Enabled = false
				_, err = writer.SaveConfig(t.Context(), config)
				require.NoError(t, err)
				// Allow the remote 5-second watcher and its 2-second read
				// deadline to settle before sampling steady state.
				time.Sleep(8 * time.Second)
			} else {
				worker := newMatureFixtureService(db, testEncryptor{}, true, nil)
				worker.Start()
				t.Cleanup(worker.Stop)
				time.Sleep(2 * time.Second)
			}

			const duration = 90 * time.Second
			before, err := readPollingQueryCounts(t.Context(), db)
			require.NoError(t, err)
			t.Logf("PostgreSQL %s, collecting %s of SQL execution counts", postgresVersion, duration)
			time.Sleep(duration)
			after, err := readPollingQueryCounts(t.Context(), db)
			require.NoError(t, err)
			delta := after.since(before)
			t.Logf("SQL_CALLS sample=%s seconds=%.0f job_counts=%d job_candidates=%d moderation_candidates=%d settings_reads=%d job_expirations=%d moderation_expirations=%d",
				name, duration.Seconds(), delta.jobCounts, delta.jobCandidates, delta.moderationCandidates, delta.settingsReads, delta.jobExpirations, delta.moderationExpirations)
			require.Equal(t, before.dealloc, after.dealloc, "pg_stat_statements evicted entries during sampling")
			require.Zero(t, delta.jobCounts, "ordinary running-job count")
			require.Zero(t, delta.jobCandidates, "ordinary queued-job lookup")
			require.Zero(t, delta.moderationCandidates, "moderation queue lookup")
			// The 5-second watcher accounts for about 18 reads. The two
			// minute-based ranking and growth monitors use the same SQL.
			require.InDelta(t, 20, delta.settingsReads, 5, "settings reads per 90 seconds")
			require.Positive(t, delta.jobExpirations, "ordinary minute maintenance")
			require.Positive(t, delta.moderationExpirations, "moderation minute maintenance")
		})
	}
}

type pollingQueryCounts struct {
	jobCounts, jobCandidates, moderationCandidates       int64
	settingsReads, jobExpirations, moderationExpirations int64
	dealloc                                              int64
}

func readPollingQueryCounts(ctx context.Context, db *sql.DB) (pollingQueryCounts, error) {
	var counts pollingQueryCounts
	err := db.QueryRowContext(ctx, `
SELECT
 COALESCE(SUM(calls) FILTER (WHERE statement LIKE 'select count(*) from qq_bot_jobs where status=%'), 0),
 COALESCE(SUM(calls) FILTER (WHERE statement LIKE '%from qq_bot_jobs q where status=%' AND statement LIKE '%limit $% for update skip locked%'), 0),
 COALESCE(SUM(calls) FILTER (WHERE statement LIKE '%from qq_bot_moderation_operations o join qq_bot_moderation_incidents i on i.id=o.incident_id%'
   AND statement LIKE '%left join qq_bot_moderation_rates r%'), 0),
 COALESCE(SUM(calls) FILTER (WHERE statement LIKE 'select value from settings where key=%'), 0),
 COALESCE(SUM(calls) FILTER (WHERE statement LIKE 'update qq_bot_jobs set status=% where status=% and created_at<now()-interval % and event_type in %'), 0),
 COALESCE(SUM(calls) FILTER (WHERE statement LIKE 'update qq_bot_moderation_operations o set status=%' AND statement LIKE '%and o.expires_at<now()'), 0),
 (SELECT dealloc FROM public.pg_stat_statements_info)
FROM (
 SELECT lower(trim(query)) AS statement, calls
 FROM public.pg_stat_statements
 WHERE dbid = (SELECT oid FROM pg_database WHERE datname=current_database())
) AS stats`).Scan(&counts.jobCounts, &counts.jobCandidates, &counts.moderationCandidates,
		&counts.settingsReads, &counts.jobExpirations, &counts.moderationExpirations, &counts.dealloc)
	return counts, err
}

func (after pollingQueryCounts) since(before pollingQueryCounts) pollingQueryCounts {
	return pollingQueryCounts{
		jobCounts:             after.jobCounts - before.jobCounts,
		jobCandidates:         after.jobCandidates - before.jobCandidates,
		moderationCandidates:  after.moderationCandidates - before.moderationCandidates,
		settingsReads:         after.settingsReads - before.settingsReads,
		jobExpirations:        after.jobExpirations - before.jobExpirations,
		moderationExpirations: after.moderationExpirations - before.moderationExpirations,
	}
}
