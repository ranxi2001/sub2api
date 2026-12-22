package repository

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type supportTicketAIReviewRepository struct{ db *sql.DB }

func NewSupportTicketAIReviewRepository(db *sql.DB) service.SupportTicketAIReviewStore {
	return &supportTicketAIReviewRepository{db: db}
}

const supportTicketAIReviewColumns = `ticket_id, status, summary, urgency_score, authenticity_score,
	relevance_score, injection_risk, suggested_category, suggested_priority, model, group_id, error,
	raw_output, created_at, updated_at`

func scanSupportTicketAIReview(row interface{ Scan(...any) error }) (*service.SupportTicketAIReview, error) {
	var review service.SupportTicketAIReview
	var urgency, authenticity, relevance sql.NullInt64
	if err := row.Scan(&review.TicketID, &review.Status, &review.Summary, &urgency, &authenticity,
		&relevance, &review.InjectionRisk, &review.SuggestedCategory, &review.SuggestedPriority,
		&review.Model, &review.GroupID, &review.Error, &review.RawOutput, &review.CreatedAt, &review.UpdatedAt); err != nil {
		return nil, err
	}
	if urgency.Valid {
		value := int(urgency.Int64)
		review.UrgencyScore = &value
	}
	if authenticity.Valid {
		value := int(authenticity.Int64)
		review.AuthenticityScore = &value
	}
	if relevance.Valid {
		value := int(relevance.Int64)
		review.RelevanceScore = &value
	}
	return &review, nil
}

func supportTicketAIReviewScore(score *int) any {
	if score == nil {
		return nil
	}
	return *score
}

// UpsertSupportTicketAIReview keeps one current review per ticket: a re-review
// replaces the previous outcome wholesale.
func (r *supportTicketAIReviewRepository) UpsertSupportTicketAIReview(ctx context.Context, review *service.SupportTicketAIReview) error {
	row := r.db.QueryRowContext(ctx, `INSERT INTO support_ticket_ai_reviews
		(ticket_id, status, summary, urgency_score, authenticity_score, relevance_score,
		 injection_risk, suggested_category, suggested_priority, model, group_id, error, raw_output)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (ticket_id) DO UPDATE SET
			status = EXCLUDED.status, summary = EXCLUDED.summary,
			urgency_score = EXCLUDED.urgency_score, authenticity_score = EXCLUDED.authenticity_score,
			relevance_score = EXCLUDED.relevance_score, injection_risk = EXCLUDED.injection_risk,
			suggested_category = EXCLUDED.suggested_category, suggested_priority = EXCLUDED.suggested_priority,
			model = EXCLUDED.model, group_id = EXCLUDED.group_id, error = EXCLUDED.error,
			raw_output = EXCLUDED.raw_output, updated_at = NOW()
		RETURNING `+supportTicketAIReviewColumns,
		review.TicketID, review.Status, review.Summary,
		supportTicketAIReviewScore(review.UrgencyScore), supportTicketAIReviewScore(review.AuthenticityScore),
		supportTicketAIReviewScore(review.RelevanceScore), review.InjectionRisk, review.SuggestedCategory,
		review.SuggestedPriority, review.Model, review.GroupID, review.Error, review.RawOutput)
	stored, err := scanSupportTicketAIReview(row)
	if err != nil {
		return err
	}
	*review = *stored
	return nil
}

func (r *supportTicketAIReviewRepository) GetSupportTicketAIReview(ctx context.Context, ticketID int64) (*service.SupportTicketAIReview, error) {
	review, err := scanSupportTicketAIReview(r.db.QueryRowContext(ctx,
		`SELECT `+supportTicketAIReviewColumns+` FROM support_ticket_ai_reviews WHERE ticket_id = $1`, ticketID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return review, nil
}

func (r *supportTicketAIReviewRepository) ListSupportTicketAIReviews(ctx context.Context, ticketIDs []int64) (map[int64]*service.SupportTicketAIReview, error) {
	reviews := make(map[int64]*service.SupportTicketAIReview, len(ticketIDs))
	if len(ticketIDs) == 0 {
		return reviews, nil
	}
	placeholders := make([]string, len(ticketIDs))
	args := make([]any, len(ticketIDs))
	for i, id := range ticketIDs {
		placeholders[i] = "$" + strconv.Itoa(i+1)
		args[i] = id
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+supportTicketAIReviewColumns+
		` FROM support_ticket_ai_reviews WHERE ticket_id IN (`+strings.Join(placeholders, ", ")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		review, err := scanSupportTicketAIReview(rows)
		if err != nil {
			return nil, err
		}
		reviews[review.TicketID] = review
	}
	return reviews, rows.Err()
}
