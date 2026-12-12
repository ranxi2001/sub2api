//go:build integration

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// These tests commit on independent connections; an outer rollback cannot
// isolate them. Apply the real bank migrations in a private disposable database.
func newPelicanBankDatabase(t *testing.T) *sql.DB {
	t.Helper()
	db := newMigrationCheckDatabase(t)
	for _, name := range []string{"417_pelican_question_banks.sql", "418_pelican_question_bank_rounds.sql"} {
		ddl, err := migrations.FS.ReadFile(name)
		require.NoError(t, err)
		_, err = db.ExecContext(t.Context(), string(ddl))
		require.NoError(t, err)
	}
	return db
}

func pelicanBankFixture(revision int64) *service.PelicanQuestionBank {
	return &service.PelicanQuestionBank{Revision: revision, Questions: []service.PelicanQuestionEntry{
		{ID: "fish", Prompt: fmt.Sprintf("Draw fish revision %d", revision), Criteria: []string{fmt.Sprintf("PRIVATE_RUBRIC_%d", revision)}},
	}}
}

func pelicanBankConnection(t *testing.T, ctx context.Context, db *sql.DB) (*sql.Conn, int) {
	t.Helper()
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	var pid int
	require.NoError(t, conn.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
	return conn, pid
}

func requirePelicanBankBlocked(t *testing.T, ctx context.Context, pid int) {
	t.Helper()
	// Observe from an autocommit connection on the same cluster. Polling from
	// the blocker transaction can reuse a cached pg_stat_activity snapshot.
	require.Eventually(t, func() bool {
		var blocked bool
		err := integrationDB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE pid=$1 AND wait_event_type='Lock' AND cardinality(pg_blocking_pids(pid))>0
			AND query LIKE '%INSERT INTO pelican_question_bank%')`, pid).Scan(&blocked)
		return err == nil && blocked
	}, time.Second, 5*time.Millisecond, "second PostgreSQL connection must reach the conflicting insert")
}

func TestPelicanBankRevisionsAtNominalTime(t *testing.T) {
	ctx := t.Context()
	db := newPelicanBankDatabase(t)
	repo := &pelicanQuestionBankRepository{db: db}
	first := &service.PelicanQuestionBank{Revision: 1, Questions: []service.PelicanQuestionEntry{
		{ID: "fish", Prompt: "鱼", Criteria: []string{"鱼尾摆动"}},
	}}
	second := &service.PelicanQuestionBank{Revision: 2, Questions: []service.PelicanQuestionEntry{
		{ID: "bird", Prompt: "鸟", Criteria: []string{}},
	}}
	require.NoError(t, repo.Publish(ctx, first))
	require.ErrorIs(t, repo.Publish(ctx, first), service.ErrPelicanBankConflict)
	require.NoError(t, repo.Publish(ctx, second))
	// Give each edit a fixed timestamp so the test does not depend on clock precision.
	_, err := db.ExecContext(ctx, `UPDATE pelican_question_banks
		SET published_at = TIMESTAMPTZ '2026-01-01 00:00:00+00' + revision * INTERVAL '1 hour'`)
	require.NoError(t, err)
	due := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		at   time.Time
		want *service.PelicanQuestionBank
	}{
		{due.Add(-time.Microsecond), nil},
		{due, first},
		{due.Add(30 * time.Minute), first},
		{due.Add(time.Hour), second},
		{time.Time{}, second},
	} {
		bank, err := repo.BankAt(ctx, tc.at)
		require.NoError(t, err)
		require.Equal(t, tc.want, bank)
	}
}

func TestPelicanBankRoundMigrationPreservesDataAndRollsBack(t *testing.T) {
	ctx := t.Context()
	db := newMigrationCheckDatabase(t)
	bankDDL, err := migrations.FS.ReadFile("417_pelican_question_banks.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(bankDDL))
	require.NoError(t, err)
	repo := &pelicanQuestionBankRepository{db: db}
	first := pelicanBankFixture(1)
	require.NoError(t, repo.Publish(ctx, first))
	var publishedAt time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT published_at FROM pelican_question_banks WHERE revision=1`).Scan(&publishedAt))
	ddl, err := migrations.FS.ReadFile("418_pelican_question_bank_rounds.sql")
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, string(ddl))
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())
	var exists bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT to_regclass('pelican_question_bank_rounds') IS NOT NULL`).Scan(&exists))
	require.False(t, exists, "failed transactional migration leaves no partial coordination table")
	latest, err := repo.BankAt(ctx, time.Time{})
	require.NoError(t, err)
	require.Equal(t, first, latest)
	_, err = db.ExecContext(ctx, string(ddl))
	require.NoError(t, err)
	pinned, err := repo.BankAt(ctx, publishedAt)
	require.NoError(t, err)
	require.Equal(t, first, pinned)
	_, err = db.ExecContext(ctx, string(ddl))
	require.NoError(t, err, "idempotent DDL preserves existing assignments")
	var revision int64
	var unchangedTime time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT revision FROM pelican_question_bank_rounds WHERE due_at=$1`, publishedAt).Scan(&revision))
	require.EqualValues(t, 1, revision)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT published_at FROM pelican_question_banks WHERE revision=1`).Scan(&unchangedTime))
	require.Equal(t, publishedAt, unchangedTime)
}

func TestPelicanBankPublicationAcrossDueKeepsAccountAndGroupHistory(t *testing.T) {
	for _, previous := range []bool{false, true} {
		t.Run(fmt.Sprintf("previous_admin_bank=%t", previous), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			// This fixture applies the complete embedded migration set, including 418.
			db, client := newImageUpgradeDatabase(t, ctx)
			// Exactly two PostgreSQL connections: the held publisher and a worker
			// running actual bank/plan/lease/history repositories on the other one.
			db.SetMaxOpenConns(2)
			bank := NewPelicanQuestionBankRepository(db)
			accounts := mustCreateAccount(t, client, &service.Account{Name: "bank-history", Platform: service.PlatformOpenAI})
			group := mustCreateGroup(t, client, &service.Group{Name: "bank-history", Platform: service.PlatformOpenAI})
			revision := int64(1)
			if previous {
				require.NoError(t, bank.Publish(ctx, pelicanBankFixture(revision)))
				_, err := db.ExecContext(ctx, `UPDATE pelican_question_banks SET published_at=clock_timestamp()-INTERVAL '1 hour'`)
				require.NoError(t, err)
				revision++
			}
			publication, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = publication.Rollback() }()
			// Use the production INSERT, but keep its transaction uncommitted.
			require.NoError(t, insertPelicanBank(ctx, publication, pelicanBankFixture(revision)))
			var due time.Time
			require.NoError(t, publication.QueryRowContext(ctx, `SELECT GREATEST(clock_timestamp(),
				published_at+INTERVAL '1 microsecond') FROM pelican_question_banks WHERE revision=$1`, revision).Scan(&due))
			require.Eventually(t, func() bool {
				var crossed bool
				err := db.QueryRowContext(ctx, `SELECT clock_timestamp() > $1`, due).Scan(&crossed)
				return err == nil && crossed
			}, time.Second, time.Millisecond, "publication stays uncommitted across D")

			plans := NewScheduledTestPlanRepository(db)
			results := NewScheduledTestResultRepository(db)
			groupPlans := NewPelicanGroupTestRepository(db)
			config := func() *service.PelicanTestConfig {
				return &service.PelicanTestConfig{QuestionKind: "pelican", PromptMode: service.PelicanPromptModeRandom, ReasoningEffort: "medium", ParallelCount: 1}
			}
			accountPlan, err := plans.Create(ctx, &service.ScheduledTestPlan{AccountID: accounts.ID, ModelID: "fixture", CronExpression: "*/30 * * * *", Enabled: true, MaxResults: 50, NextRunAt: &due, PelicanConfig: config()})
			require.NoError(t, err)
			groupPlan, err := groupPlans.CreatePlan(ctx, &service.PelicanGroupTestPlan{GroupID: group.ID, ModelID: "fixture", CronExpression: "*/30 * * * *", Enabled: true, NextRunAt: &due, PelicanConfig: config()})
			require.NoError(t, err)
			execute := func(_ context.Context, _ int64, _ string, cfg *service.PelicanTestConfig) (*service.ScheduledTestResult, error) {
				// This is the offline execution boundary: no production/paid request.
				if cfg.PelicanQuestion == nil || cfg.ActualPrompt == "" {
					return nil, fmt.Errorf("missing frozen question/prompt")
				}
				if strings.Contains(cfg.ActualPrompt, "PRIVATE_RUBRIC") {
					return nil, fmt.Errorf("private criteria reached the execution prompt")
				}
				return &service.ScheduledTestResult{Status: "failed", ErrorMessage: "fixture complete", ResponseText: "<svg></svg>", StartedAt: time.Now(), FinishedAt: time.Now()}, nil
			}
			accountRunner := service.NewPelicanBankRunnerForTesting(service.NewScheduledTestService(plans, results), bank, execute)
			groupRunner := service.NewPelicanBankGroupRunnerForTesting(groupPlans, NewGroupRepository(client, db), bank, accounts, execute)
			runAccount := func() { require.True(t, accountRunner.RunPelicanBankPlanForTesting(ctx, accountPlan)) }
			runGroup := func() { groupRunner.RunPelicanBankPlanForTesting(ctx, groupPlan, time.Now()) }
			before, after := runAccount, runGroup
			if previous {
				before, after = runGroup, runAccount
			}
			before()
			// A completed resolution must already be visible outside its transaction.
			var pinned sql.NullInt64
			require.NoError(t, publication.QueryRowContext(ctx, `SELECT revision FROM pelican_question_bank_rounds WHERE due_at=$1`, due).Scan(&pinned))
			require.Equal(t, previous, pinned.Valid)
			if previous {
				require.EqualValues(t, 1, pinned.Int64)
			}
			require.NoError(t, publication.Commit())
			after()

			accountHistory, err := results.ListByPlanID(ctx, accountPlan.ID, 10)
			require.NoError(t, err)
			require.Len(t, accountHistory, 1)
			groupHistory, count, err := groupPlans.ListResults(ctx, groupPlan.ID, 0, 10)
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
			require.Len(t, groupHistory, 1)
			groupResult, err := groupPlans.GetResult(ctx, groupHistory[0].ID)
			require.NoError(t, err)
			frozen := accountHistory[0].PelicanConfig
			require.Equal(t, "fixture complete", accountHistory[0].ErrorMessage)
			require.Equal(t, "fixture complete", groupResult.ErrorMessage)
			require.Equal(t, frozen.PelicanQuestion, groupResult.PelicanConfig.PelicanQuestion)
			require.Equal(t, frozen.ActualPrompt, groupResult.PelicanConfig.ActualPrompt)
			require.Equal(t, "scheduled:"+due.UTC().Format(time.RFC3339Nano), frozen.PelicanQuestion.RoundID)
			require.Equal(t, due, *accountPlan.NextRunAt)
			require.Equal(t, due, *groupPlan.NextRunAt)
			if previous {
				require.Equal(t, "svg-motion-admin-v1", frozen.PelicanQuestion.Version)
				require.Equal(t, pelicanBankFixture(1).Questions[0].Criteria, frozen.PelicanQuestion.Criteria)
				require.NotContains(t, frozen.ActualPrompt, "PRIVATE_RUBRIC")
			} else {
				require.Equal(t, service.PelicanQuestionBankVersion, frozen.PelicanQuestion.Version)
			}
			// Manual rounds see the committed latest bank; later publications cannot
			// rewrite either history or this due assignment.
			manual := service.NewPelicanBankServiceForTesting(bank)
			latest, err := manual.NewPelicanQuestion(ctx)
			require.NoError(t, err)
			require.Equal(t, fmt.Sprintf("svg-motion-admin-v%d", revision), latest.PelicanQuestion.Version)
			require.NotContains(t, latest.ActualPrompt, "PRIVATE_RUBRIC")
			require.Equal(t, pelicanBankFixture(revision).Questions[0].Criteria, latest.PelicanQuestion.Criteria)
			updated, err := manual.UpdatePelicanQuestionBank(ctx, *pelicanBankFixture(revision))
			require.NoError(t, err)
			require.EqualValues(t, revision, updated.Revision, "saving unchanged content does not publish")
			edit := pelicanBankFixture(revision)
			edit.Questions[0].Prompt = "updated manual question"
			updated, err = manual.UpdatePelicanQuestionBank(ctx, *edit)
			require.NoError(t, err)
			require.EqualValues(t, revision+1, updated.Revision)
			_, err = manual.ResolveManualPelicanQuestion(ctx, latest.PelicanQuestion)
			require.ErrorContains(t, err, "start a new round")
			reloaded, err := results.ListByPlanID(ctx, accountPlan.ID, 10)
			require.NoError(t, err)
			require.Equal(t, frozen, reloaded[0].PelicanConfig)
			reloadedGroup, err := groupPlans.GetResult(ctx, groupResult.ID)
			require.NoError(t, err)
			require.Equal(t, groupResult.PelicanConfig, reloadedGroup.PelicanConfig)
			pinnedBank, err := bank.BankAt(ctx, due)
			require.NoError(t, err)
			if previous {
				require.Equal(t, pelicanBankFixture(1), pinnedBank)
			} else {
				require.Nil(t, pinnedBank)
			}
		})
	}
}

type pelicanBankClaimCounter struct {
	service.ScheduledTestPlanRepository
	claims int
}

func (r *pelicanBankClaimCounter) ClaimPelican(ctx context.Context, plan *service.ScheduledTestPlan, now, until, next time.Time) (bool, error) {
	r.claims++
	return r.ScheduledTestPlanRepository.ClaimPelican(ctx, plan, now, until, next)
}

type pelicanBankGroupClaimCounter struct {
	service.PelicanGroupTestRepository
	claims int
}

func (r *pelicanBankGroupClaimCounter) Claim(ctx context.Context, plan *service.PelicanGroupTestPlan, now, until time.Time, next *time.Time) (bool, error) {
	r.claims++
	return r.PelicanGroupTestRepository.Claim(ctx, plan, now, until, next)
}

func TestPelicanBankCoordinationFailureDoesNotClaimScheduledPlans(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	db, client := newImageUpgradeDatabase(t, ctx)
	account := mustCreateAccount(t, client, &service.Account{Name: "bank-unavailable", Platform: service.PlatformOpenAI})
	group := mustCreateGroup(t, client, &service.Group{Name: "bank-unavailable", Platform: service.PlatformOpenAI})
	due := time.Now().Add(-time.Minute).UTC().Truncate(time.Microsecond)
	cfg := func() *service.PelicanTestConfig {
		return &service.PelicanTestConfig{QuestionKind: "pelican", PromptMode: service.PelicanPromptModeRandom, ReasoningEffort: "medium", ParallelCount: 1}
	}
	plans := &pelicanBankClaimCounter{ScheduledTestPlanRepository: NewScheduledTestPlanRepository(db)}
	groups := &pelicanBankGroupClaimCounter{PelicanGroupTestRepository: NewPelicanGroupTestRepository(db)}
	results := NewScheduledTestResultRepository(db)
	accountPlan, err := plans.Create(ctx, &service.ScheduledTestPlan{AccountID: account.ID, ModelID: "fixture", CronExpression: "*/30 * * * *", Enabled: true, MaxResults: 50, NextRunAt: &due, PelicanConfig: cfg()})
	require.NoError(t, err)
	groupPlan, err := groups.CreatePlan(ctx, &service.PelicanGroupTestPlan{GroupID: group.ID, ModelID: "fixture", CronExpression: "*/30 * * * *", Enabled: true, NextRunAt: &due, PelicanConfig: cfg()})
	require.NoError(t, err)
	var executions atomic.Int32
	execute := func(context.Context, int64, string, *service.PelicanTestConfig) (*service.ScheduledTestResult, error) {
		executions.Add(1)
		return nil, fmt.Errorf("must fail before execution")
	}
	for _, failure := range []string{"missing", "blocked"} {
		t.Run(failure, func(t *testing.T) {
			worker, workerPID := pelicanBankConnection(t, ctx, db)
			bank := &pelicanQuestionBankRepository{db: worker}
			if failure == "missing" {
				_, err := db.ExecContext(ctx, `ALTER TABLE pelican_question_bank_rounds RENAME TO unavailable_bank_rounds`)
				require.NoError(t, err)
				t.Cleanup(func() {
					_, err := db.Exec(`ALTER TABLE unavailable_bank_rounds RENAME TO pelican_question_bank_rounds`)
					require.NoError(t, err)
				})
				_, err = bank.BankAt(ctx, due)
				var pgErr *pq.Error
				require.ErrorAs(t, err, &pgErr)
				require.Equal(t, pq.ErrorCode("42P01"), pgErr.Code)
			} else {
				blocker, err := db.BeginTx(ctx, nil)
				require.NoError(t, err)
				defer func() { _ = blocker.Rollback() }()
				_, err = blocker.ExecContext(ctx, `INSERT INTO pelican_question_bank_rounds (due_at, revision) VALUES ($1, NULL)`, due)
				require.NoError(t, err)
				done := make(chan error, 1)
				go func() {
					_, err := bank.BankAt(ctx, due)
					done <- err
				}()
				requirePelicanBankBlocked(t, ctx, workerPID)
				var pgErr *pq.Error
				require.ErrorAs(t, <-done, &pgErr)
				require.Equal(t, pq.ErrorCode("55P03"), pgErr.Code, "repository lock_timeout bounds the wait without caller cancellation")
			}
			accountRunner := service.NewPelicanBankRunnerForTesting(service.NewScheduledTestService(plans, results), bank, execute)
			groupRunner := service.NewPelicanBankGroupRunnerForTesting(groups, NewGroupRepository(client, db), bank, account, execute)
			require.False(t, accountRunner.RunPelicanBankPlanForTesting(ctx, accountPlan))
			groupRunner.RunPelicanBankPlanForTesting(ctx, groupPlan, time.Now())
			require.Zero(t, plans.claims)
			require.Zero(t, groups.claims)
			require.Zero(t, executions.Load())
			persistedAccount, err := plans.GetByID(ctx, accountPlan.ID)
			require.NoError(t, err)
			require.Equal(t, due, *persistedAccount.NextRunAt)
			require.Nil(t, persistedAccount.RunningUntil)
			persistedGroup, err := groups.GetPlan(ctx, groupPlan.ID)
			require.NoError(t, err)
			require.Equal(t, due, *persistedGroup.NextRunAt)
			require.Nil(t, persistedGroup.RunningUntil)
			var history int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM scheduled_test_results) +
				(SELECT count(*) FROM pelican_group_test_results)`).Scan(&history))
			require.Zero(t, history)
		})
	}
}

func TestPelicanBankConcurrentPublicationCAS(t *testing.T) {
	for _, commit := range []bool{true, false} {
		t.Run(fmt.Sprintf("first_commits=%t", commit), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			db := newPelicanBankDatabase(t)
			first, _ := pelicanBankConnection(t, ctx, db)
			second, secondPID := pelicanBankConnection(t, ctx, db)
			tx, err := first.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			winner, contender := pelicanBankFixture(1), pelicanBankFixture(1)
			contender.Questions[0].Prompt = "concurrent editor"
			require.NoError(t, insertPelicanBank(ctx, tx, winner))
			repo := &pelicanQuestionBankRepository{db: second}
			done := make(chan error, 1)
			go func() { done <- repo.Publish(ctx, contender) }()
			requirePelicanBankBlocked(t, ctx, secondPID)
			if commit {
				require.NoError(t, tx.Commit())
				require.ErrorIs(t, <-done, service.ErrPelicanBankConflict)
			} else {
				require.NoError(t, tx.Rollback())
				require.NoError(t, <-done)
				winner = contender
			}
			latest, err := repo.BankAt(ctx, time.Time{})
			require.NoError(t, err)
			require.Equal(t, winner, latest)
			require.ErrorIs(t, repo.Publish(ctx, contender), service.ErrPelicanBankConflict)
			updatedService := service.NewPelicanBankServiceForTesting(repo)
			edit := pelicanBankFixture(1)
			edit.Questions[0].Prompt = "save against latest"
			updated, err := updatedService.UpdatePelicanQuestionBank(ctx, *edit)
			require.NoError(t, err)
			require.EqualValues(t, 2, updated.Revision)
		})
	}
}

func TestPelicanBankConcurrentDueAssignmentUsesCommittedWinner(t *testing.T) {
	for _, previous := range []bool{false, true} {
		for _, commit := range []bool{true, false} {
			t.Run(fmt.Sprintf("previous_admin_bank=%t/first_commits=%t", previous, commit), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				db := newPelicanBankDatabase(t)
				first, _ := pelicanBankConnection(t, ctx, db)
				second, secondPID := pelicanBankConnection(t, ctx, db)
				repo := &pelicanQuestionBankRepository{db: second}
				due := time.Date(2026, 12, 12, 1, 0, 0, 0, time.UTC)
				var winner *service.PelicanQuestionBank
				revision := int64(1)
				if previous {
					winner = pelicanBankFixture(revision)
					require.NoError(t, repo.Publish(ctx, winner))
					_, err := second.ExecContext(ctx, `UPDATE pelican_question_banks SET published_at=$1`, due.Add(-time.Hour))
					require.NoError(t, err)
					revision++
				}
				tx, err := first.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
				require.NoError(t, err)
				defer func() { _ = tx.Rollback() }()
				// Run the production resolution statements but hold its commit.
				candidate, err := assignPelicanBankRound(ctx, tx, due)
				require.NoError(t, err)
				require.Equal(t, winner, candidate)
				newBank := pelicanBankFixture(revision)
				require.NoError(t, repo.Publish(ctx, newBank))
				_, err = second.ExecContext(ctx, `UPDATE pelican_question_banks SET published_at=$1 WHERE revision=$2`, due.Add(-time.Minute), revision)
				require.NoError(t, err)
				type resolution struct {
					bank *service.PelicanQuestionBank
					err  error
				}
				done := make(chan resolution, 1)
				go func() {
					bank, err := repo.BankAt(ctx, due)
					done <- resolution{bank, err}
				}()
				requirePelicanBankBlocked(t, ctx, secondPID)
				if commit {
					require.NoError(t, tx.Commit())
				} else {
					require.NoError(t, tx.Rollback())
					winner = newBank
				}
				resolved := <-done
				require.NoError(t, resolved.err)
				require.Equal(t, winner, resolved.bank, "read the committed winner, or insert the candidate after winner rollback")
				again, err := repo.BankAt(ctx, due)
				require.NoError(t, err)
				require.Equal(t, resolved.bank, again)
			})
		}
	}
}
