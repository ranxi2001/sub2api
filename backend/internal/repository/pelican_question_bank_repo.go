package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type pelicanQuestionBankRepository struct {
	db pelicanBankDB
}

// Both the production pool and a pinned integration-test connection own their
// transactions. An outer *sql.Tx cannot provide the required fresh snapshots.
type pelicanBankDB interface {
	planRowQuerier
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

func NewPelicanQuestionBankRepository(db *sql.DB) service.PelicanQuestionBankRepository {
	return &pelicanQuestionBankRepository{db: db}
}

func (r *pelicanQuestionBankRepository) BankAt(ctx context.Context, at time.Time) (*service.PelicanQuestionBank, error) {
	if at.IsZero() {
		return scanPelicanBank(r.db.QueryRowContext(ctx, `SELECT revision, questions
			FROM pelican_question_banks ORDER BY revision DESC LIMIT 1`))
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '2s'`); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL statement_timeout = '4s'`); err != nil {
		return nil, err
	}
	bank, err := assignPelicanBankRound(ctx, tx, at)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return bank, nil
}

// The caller must commit before exposing the resolved bank to a worker.
func assignPelicanBankRound(ctx context.Context, tx *sql.Tx, at time.Time) (*service.PelicanQuestionBank, error) {
	// First resolution permanently assigns this original due time, including a
	// NULL revision for the built-in bank. Publication may be uncommitted here;
	// its later commit must never change an assignment already returned to a worker.
	if _, err := tx.ExecContext(ctx, `INSERT INTO pelican_question_bank_rounds (due_at, revision)
		VALUES ($1, (SELECT revision FROM pelican_question_banks
			WHERE published_at <= $1 ORDER BY revision DESC LIMIT 1))
		ON CONFLICT (due_at) DO NOTHING`, at); err != nil {
		return nil, err
	}
	// Separate READ COMMITTED statement: a conflicting insert may have waited for
	// a winner absent from the INSERT's snapshot. Never return our losing candidate.
	return scanPelicanBank(tx.QueryRowContext(ctx, `SELECT b.revision, b.questions
		FROM pelican_question_bank_rounds r
		JOIN pelican_question_banks b ON b.revision = r.revision
		WHERE r.due_at = $1`, at))
}

func scanPelicanBank(row *sql.Row) (*service.PelicanQuestionBank, error) {
	var bank service.PelicanQuestionBank
	var raw []byte
	err := row.Scan(&bank.Revision, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &bank.Questions); err != nil {
		return nil, err
	}
	return &bank, nil
}

// Concurrent editors of the same revision compete for the same primary key.
func (r *pelicanQuestionBankRepository) Publish(ctx context.Context, bank *service.PelicanQuestionBank) error {
	return insertPelicanBank(ctx, r.db, bank)
}

func insertPelicanBank(ctx context.Context, q planRowQuerier, bank *service.PelicanQuestionBank) error {
	raw, err := json.Marshal(bank.Questions)
	if err != nil {
		return err
	}
	var revision int64
	err = q.QueryRowContext(ctx, `INSERT INTO pelican_question_banks (revision, questions)
		VALUES ($1, $2) ON CONFLICT (revision) DO NOTHING RETURNING revision`, bank.Revision, raw).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrPelicanBankConflict
	}
	return err
}
