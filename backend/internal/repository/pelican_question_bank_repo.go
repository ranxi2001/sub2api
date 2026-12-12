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
	db planRowQuerier
}

func NewPelicanQuestionBankRepository(db *sql.DB) service.PelicanQuestionBankRepository {
	return &pelicanQuestionBankRepository{db: db}
}

func (r *pelicanQuestionBankRepository) BankAt(ctx context.Context, at time.Time) (*service.PelicanQuestionBank, error) {
	var cutoff *time.Time
	if !at.IsZero() {
		cutoff = &at
	}
	var bank service.PelicanQuestionBank
	var raw []byte
	err := r.db.QueryRowContext(ctx, `SELECT revision, questions FROM pelican_question_banks
		WHERE published_at <= COALESCE($1::timestamptz, 'infinity')
		ORDER BY revision DESC LIMIT 1`, cutoff).Scan(&bank.Revision, &raw)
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
	raw, err := json.Marshal(bank.Questions)
	if err != nil {
		return err
	}
	var revision int64
	err = r.db.QueryRowContext(ctx, `INSERT INTO pelican_question_banks (revision, questions)
		VALUES ($1, $2) ON CONFLICT (revision) DO NOTHING RETURNING revision`, bank.Revision, raw).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrPelicanBankConflict
	}
	return err
}
