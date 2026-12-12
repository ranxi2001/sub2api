//go:build integration

package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPelicanBankRevisionsAtNominalTime(t *testing.T) {
	ctx := t.Context()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	repo := &pelicanQuestionBankRepository{db: tx}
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
	_, err = tx.ExecContext(ctx, `UPDATE pelican_question_banks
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
