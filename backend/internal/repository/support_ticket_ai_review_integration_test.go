//go:build integration

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSupportTicketAIReviewRepositoryRoundTrip(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	ticketRepo := NewSupportTicketRepository(integrationDB)
	reviewRepo := NewSupportTicketAIReviewRepository(integrationDB)
	user := mustCreateUser(t, client, &service.User{Email: "stair-" + uuid.NewString() + "@example.com", Username: "air"})
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, user.ID)
		require.NoError(t, err)
	})

	ticketID, err := ticketRepo.CreateTicket(ctx, service.SupportTicketCreateInput{
		UserID: user.ID, Category: "其他", Title: "无法登录", Body: "登录页一直转圈",
	})
	require.NoError(t, err)

	// No review yet is (nil, nil), not an error.
	missing, err := reviewRepo.GetSupportTicketAIReview(ctx, ticketID)
	require.NoError(t, err)
	require.Nil(t, missing)

	urgency, authenticity, relevance := 85, 90, 95
	review := &service.SupportTicketAIReview{
		TicketID: ticketID, Status: service.SupportTicketAIReviewStatusSuccess,
		Summary: "登录页无法打开", UrgencyScore: &urgency, AuthenticityScore: &authenticity,
		RelevanceScore: &relevance, InjectionRisk: service.SupportTicketAIReviewRiskLow,
		SuggestedCategory: "其他", SuggestedPriority: service.SupportTicketAIReviewPriorityHigh,
		Model: "review-model", GroupID: 5, RawOutput: "{}",
	}
	require.NoError(t, reviewRepo.UpsertSupportTicketAIReview(ctx, review))

	stored, err := reviewRepo.GetSupportTicketAIReview(ctx, ticketID)
	require.NoError(t, err)
	require.NotNil(t, stored)
	require.Equal(t, service.SupportTicketAIReviewStatusSuccess, stored.Status)
	require.NotNil(t, stored.UrgencyScore)
	require.Equal(t, 85, *stored.UrgencyScore)
	require.Equal(t, "review-model", stored.Model)
	require.False(t, stored.CreatedAt.IsZero())

	// A re-review replaces the row wholesale: scores from the old outcome go.
	replacement := &service.SupportTicketAIReview{
		TicketID: ticketID, Status: service.SupportTicketAIReviewStatusPending, Model: "review-model", GroupID: 5,
	}
	require.NoError(t, reviewRepo.UpsertSupportTicketAIReview(ctx, replacement))
	stored, err = reviewRepo.GetSupportTicketAIReview(ctx, ticketID)
	require.NoError(t, err)
	require.Equal(t, service.SupportTicketAIReviewStatusPending, stored.Status)
	require.Nil(t, stored.UrgencyScore)

	byID, err := reviewRepo.ListSupportTicketAIReviews(ctx, []int64{ticketID, ticketID + 1000})
	require.NoError(t, err)
	require.Len(t, byID, 1)
	require.NotNil(t, byID[ticketID])

	empty, err := reviewRepo.ListSupportTicketAIReviews(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, empty)

	// Deleting the ticket cascades to its review.
	deleted, err := ticketRepo.DeleteTicket(ctx, ticketID)
	require.NoError(t, err)
	require.True(t, deleted)
	stored, err = reviewRepo.GetSupportTicketAIReview(ctx, ticketID)
	require.NoError(t, err)
	require.Nil(t, stored)
}
