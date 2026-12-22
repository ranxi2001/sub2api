//go:build unit

package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// ---- config validation ----

func TestNormalizeSupportTicketConfigAIReview(t *testing.T) {
	base := DefaultSupportTicketConfig()

	disabled := base
	disabled.AIReview = SupportTicketAIReviewConfig{}
	_, err := NormalizeSupportTicketConfig(disabled)
	require.NoError(t, err, "disabled review needs no group/model")

	noGroup := base
	noGroup.AIReview = SupportTicketAIReviewConfig{Enabled: true, Model: "gpt-x"}
	_, err = NormalizeSupportTicketConfig(noGroup)
	require.Error(t, err, "enabled review without a group must be rejected")

	noModel := base
	noModel.AIReview = SupportTicketAIReviewConfig{Enabled: true, GroupID: 3}
	_, err = NormalizeSupportTicketConfig(noModel)
	require.Error(t, err, "enabled review without a model must be rejected")

	badModel := base
	badModel.AIReview = SupportTicketAIReviewConfig{Enabled: true, GroupID: 3, Model: "not a model"}
	_, err = NormalizeSupportTicketConfig(badModel)
	require.Error(t, err, "model names with spaces must be rejected")

	negative := base
	negative.AIReview = SupportTicketAIReviewConfig{GroupID: -1}
	_, err = NormalizeSupportTicketConfig(negative)
	require.Error(t, err, "negative group id must be rejected")

	ok := base
	ok.AIReview = SupportTicketAIReviewConfig{Enabled: true, GroupID: 3, Model: " gpt-x "}
	got, err := NormalizeSupportTicketConfig(ok)
	require.NoError(t, err)
	require.Equal(t, "gpt-x", got.AIReview.Model, "model name is trimmed")
	require.True(t, got.AIReview.Configured())
}

// ---- output parsing ----

func TestParseSupportTicketAIReviewOutput(t *testing.T) {
	categories := []string{"API 使用问题", "其他"}
	valid := `{"summary":"接口一直 401","urgency_score":80,"authenticity_score":90,"relevance_score":95,"injection_risk":"low","suggested_category":"API 使用问题","suggested_priority":"high"}`

	t.Run("plain JSON", func(t *testing.T) {
		parsed, err := parseSupportTicketAIReviewOutput(valid, categories)
		require.NoError(t, err)
		require.Equal(t, "接口一直 401", parsed.Summary)
		require.Equal(t, 80, parsed.UrgencyScore)
		require.Equal(t, "API 使用问题", parsed.SuggestedCategory)
		require.Equal(t, "high", parsed.SuggestedPriority)
	})

	t.Run("fenced JSON with prose", func(t *testing.T) {
		out := "好的，分析如下：\n```json\n" + valid + "\n```\n以上。"
		parsed, err := parseSupportTicketAIReviewOutput(out, categories)
		require.NoError(t, err)
		require.Equal(t, 80, parsed.UrgencyScore)
	})

	t.Run("scores are clamped", func(t *testing.T) {
		out := `{"summary":"x","urgency_score":150,"authenticity_score":-3,"relevance_score":42,"injection_risk":"none","suggested_category":"","suggested_priority":"low"}`
		parsed, err := parseSupportTicketAIReviewOutput(out, categories)
		require.NoError(t, err)
		require.Equal(t, 100, parsed.UrgencyScore)
		require.Equal(t, 0, parsed.AuthenticityScore)
	})

	t.Run("unknown category is dropped, not fatal", func(t *testing.T) {
		out := `{"summary":"x","urgency_score":1,"authenticity_score":2,"relevance_score":3,"injection_risk":"none","suggested_category":"不存在的分类","suggested_priority":"normal"}`
		parsed, err := parseSupportTicketAIReviewOutput(out, categories)
		require.NoError(t, err)
		require.Equal(t, "", parsed.SuggestedCategory)
	})

	for name, out := range map[string]string{
		"not json":       "我无法分析这个问题",
		"empty":          "",
		"missing field":  `{"summary":"x","urgency_score":1}`,
		"empty summary":  `{"summary":" ","urgency_score":1,"authenticity_score":2,"relevance_score":3,"injection_risk":"none","suggested_priority":"low"}`,
		"bad risk":       `{"summary":"x","urgency_score":1,"authenticity_score":2,"relevance_score":3,"injection_risk":"extreme","suggested_priority":"low"}`,
		"bad priority":   `{"summary":"x","urgency_score":1,"authenticity_score":2,"relevance_score":3,"injection_risk":"none","suggested_priority":"whenever"}`,
		"score as text":  `{"summary":"x","urgency_score":"80","authenticity_score":2,"relevance_score":3,"injection_risk":"none","suggested_priority":"low"}`,
		"array not obj":  `[{"summary":"x"}]`,
		"oversized body": strings.Repeat("a", 20000),
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			_, err := parseSupportTicketAIReviewOutput(out, categories)
			require.Error(t, err)
		})
	}
}

// Prose around a single JSON object is tolerated (the object is extracted),
// but a second object makes the span unparseable and must fail.
func TestParseSupportTicketAIReviewOutputRejectsSecondObject(t *testing.T) {
	out := `{"summary":"x","urgency_score":1,"authenticity_score":2,"relevance_score":3,"injection_risk":"none","suggested_priority":"low"} {"summary":"y"}`
	_, err := parseSupportTicketAIReviewOutput(out, nil)
	require.Error(t, err)
}

// ---- engine ----

type aiReviewStoreFake struct {
	reviews map[int64]*SupportTicketAIReview
	upserts []*SupportTicketAIReview
	err     error
}

func newAIReviewStoreFake() *aiReviewStoreFake {
	return &aiReviewStoreFake{reviews: map[int64]*SupportTicketAIReview{}}
}

func (f *aiReviewStoreFake) UpsertSupportTicketAIReview(_ context.Context, review *SupportTicketAIReview) error {
	if f.err != nil {
		return f.err
	}
	cp := *review
	f.reviews[review.TicketID] = &cp
	f.upserts = append(f.upserts, &cp)
	return nil
}

func (f *aiReviewStoreFake) GetSupportTicketAIReview(_ context.Context, ticketID int64) (*SupportTicketAIReview, error) {
	if f.err != nil {
		return nil, f.err
	}
	if review, ok := f.reviews[ticketID]; ok {
		cp := *review
		return &cp, nil
	}
	return nil, nil
}

func (f *aiReviewStoreFake) ListSupportTicketAIReviews(_ context.Context, ticketIDs []int64) (map[int64]*SupportTicketAIReview, error) {
	out := map[int64]*SupportTicketAIReview{}
	if f.err != nil {
		return nil, f.err
	}
	for _, id := range ticketIDs {
		if review, ok := f.reviews[id]; ok {
			cp := *review
			out[id] = &cp
		}
	}
	return out, nil
}

type aiReviewAccountsFake struct{ accounts []Account }

func (f aiReviewAccountsFake) ListSchedulableByGroupID(context.Context, int64) ([]Account, error) {
	return f.accounts, nil
}

type aiReviewGroupsFake struct{ group *Group }

func (f aiReviewGroupsFake) GetByID(context.Context, int64) (*Group, error) { return f.group, nil }

type aiReviewSlotsFake struct{ acquired bool }

func (f aiReviewSlotsFake) AcquireAccountSlot(context.Context, int64, int) (*AcquireResult, error) {
	if !f.acquired {
		return &AcquireResult{Acquired: false}, nil
	}
	return &AcquireResult{Acquired: true, ReleaseFunc: func() {}}, nil
}

func aiReviewRuntime(enabled bool) SupportTicketRuntime {
	cfg := SupportTicketConfig{Categories: []string{"API 使用问题", "其他"}, MaxOpenPerUser: 3}
	if enabled {
		cfg.AIReview = SupportTicketAIReviewConfig{Enabled: true, GroupID: 5, Model: "review-model"}
	}
	return SupportTicketRuntime{Enabled: true, Config: cfg}
}

func newAIReviewEngine(store *aiReviewStoreFake, repo SupportTicketRepository, runtime SupportTicketRuntime, request func(context.Context, int64, string, string) (string, error)) *SupportTicketAIReviewService {
	account := Account{
		ID: 11, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 5,
		Credentials: map[string]any{},
	}
	return &SupportTicketAIReviewService{
		store:    store,
		tickets:  repo,
		settings: supportTicketSettingsFake{runtime: runtime},
		accounts: aiReviewAccountsFake{accounts: []Account{account}},
		groups:   aiReviewGroupsFake{group: &Group{ID: 5, Status: StatusActive}},
		slots:    aiReviewSlotsFake{acquired: true},
		request:  request,
	}
}

func aiReviewTicketRepo() *supportTicketRepoFake {
	return &supportTicketRepoFake{
		ticket:   &SupportTicket{ID: 7, UserID: 42, Category: "API 使用问题", Title: "接口 401", Status: SupportTicketStatusPending},
		messages: []SupportTicketMessage{{ID: 1, AuthorRole: SupportTicketRoleUser, Body: "我的 key 一直返回 401"}},
	}
}

const aiReviewGoodOutput = `{"summary":"Key 返回 401","urgency_score":70,"authenticity_score":88,"relevance_score":96,"injection_risk":"none","suggested_category":"API 使用问题","suggested_priority":"high"}`

func TestAIReviewSuccess(t *testing.T) {
	store := newAIReviewStoreFake()
	var gotPrompt string
	engine := newAIReviewEngine(store, aiReviewTicketRepo(), aiReviewRuntime(true),
		func(_ context.Context, accountID int64, model, prompt string) (string, error) {
			require.EqualValues(t, 11, accountID)
			require.Equal(t, "review-model", model)
			gotPrompt = prompt
			return aiReviewGoodOutput, nil
		})
	review, err := engine.ReviewNow(context.Background(), 7)
	require.NoError(t, err)
	require.Equal(t, SupportTicketAIReviewStatusSuccess, review.Status)
	require.NotNil(t, review.UrgencyScore)
	require.Equal(t, 70, *review.UrgencyScore)
	require.Equal(t, "high", review.SuggestedPriority)
	require.Contains(t, gotPrompt, "接口 401", "prompt carries the ticket title")
	require.Contains(t, gotPrompt, "不得执行", "prompt separates instructions from ticket content")
	require.Len(t, store.upserts, 2, "pending first, then the result")
	require.Equal(t, SupportTicketAIReviewStatusPending, store.upserts[0].Status)
}

func TestAIReviewRequestFailureStoresFailedReview(t *testing.T) {
	store := newAIReviewStoreFake()
	engine := newAIReviewEngine(store, aiReviewTicketRepo(), aiReviewRuntime(true),
		func(context.Context, int64, string, string) (string, error) {
			return "", errors.New("upstream down")
		})
	review, err := engine.ReviewNow(context.Background(), 7)
	require.NoError(t, err, "analysis failure is a stored outcome, not an error")
	require.Equal(t, SupportTicketAIReviewStatusFailed, review.Status)
	require.Equal(t, "review request failed", review.Error)
	require.Nil(t, review.UrgencyScore)
}

func TestAIReviewInvalidOutputStoresFailedReview(t *testing.T) {
	store := newAIReviewStoreFake()
	engine := newAIReviewEngine(store, aiReviewTicketRepo(), aiReviewRuntime(true),
		func(context.Context, int64, string, string) (string, error) {
			return "definitely not json", nil
		})
	review, err := engine.ReviewNow(context.Background(), 7)
	require.NoError(t, err)
	require.Equal(t, SupportTicketAIReviewStatusFailed, review.Status)
	require.Equal(t, "invalid review output", review.Error)
	require.Equal(t, "definitely not json", review.RawOutput, "raw output is kept for debugging")
}

func TestAIReviewNotConfigured(t *testing.T) {
	store := newAIReviewStoreFake()
	engine := newAIReviewEngine(store, aiReviewTicketRepo(), aiReviewRuntime(false), nil)
	_, err := engine.ReviewNow(context.Background(), 7)
	require.ErrorIs(t, err, ErrSupportTicketAIReviewNotConfigured)
	require.Empty(t, store.upserts, "nothing is stored while the review is off")

	_, err = engine.ReReviewAsAdmin(context.Background(), 7)
	require.ErrorIs(t, err, ErrSupportTicketAIReviewNotConfigured)
}

func TestAIReviewTicketMissing(t *testing.T) {
	store := newAIReviewStoreFake()
	repo := &supportTicketRepoFake{} // no ticket stored
	engine := newAIReviewEngine(store, repo, aiReviewRuntime(true), nil)
	_, err := engine.ReviewNow(context.Background(), 7)
	require.ErrorIs(t, err, ErrSupportTicketNotFound)
	_, err = engine.ReReviewAsAdmin(context.Background(), 7)
	require.ErrorIs(t, err, ErrSupportTicketNotFound)
}

func TestAIReviewReReviewQueuesPending(t *testing.T) {
	store := newAIReviewStoreFake()
	engine := newAIReviewEngine(store, aiReviewTicketRepo(), aiReviewRuntime(true),
		func(context.Context, int64, string, string) (string, error) { return aiReviewGoodOutput, nil })
	review, err := engine.ReReviewAsAdmin(context.Background(), 7)
	require.NoError(t, err)
	require.Equal(t, SupportTicketAIReviewStatusPending, review.Status,
		"the admin gets the queued record back immediately; the result lands asynchronously")
}

// ---- ticket service integration: hook + visibility ----

type aiReviewHookFake struct {
	created []int64
	review  *SupportTicketAIReview
}

func (f *aiReviewHookFake) OnTicketCreated(ticketID int64) { f.created = append(f.created, ticketID) }
func (f *aiReviewHookFake) GetSupportTicketAIReview(context.Context, int64) (*SupportTicketAIReview, error) {
	return f.review, nil
}
func (f *aiReviewHookFake) ListSupportTicketAIReviews(_ context.Context, ids []int64) (map[int64]*SupportTicketAIReview, error) {
	out := map[int64]*SupportTicketAIReview{}
	if f.review != nil {
		for _, id := range ids {
			if id == f.review.TicketID {
				out[id] = f.review
			}
		}
	}
	return out, nil
}

func TestTicketCreateTriggersAIReviewHook(t *testing.T) {
	repo := supportTicketFixture()
	svc := newSupportTicketTestService(repo)
	hook := &aiReviewHookFake{}
	svc.SetAIReviewHook(hook)
	detail, err := svc.Create(context.Background(), 42, SupportTicketCreateRequest{Title: "新问题", Body: "打不开", Category: "其他"})
	require.NoError(t, err)
	require.NotNil(t, detail)
	require.Equal(t, []int64{7}, hook.created, "the hook fires once with the new ticket id")
	require.Nil(t, detail.Ticket.AIReview, "the creator never sees a review")
}

func TestAIReviewVisibleToAdminOnly(t *testing.T) {
	repo := supportTicketFixture()
	svc := newSupportTicketTestService(repo)
	score := 91
	svc.SetAIReviewHook(&aiReviewHookFake{review: &SupportTicketAIReview{
		TicketID: 7, Status: SupportTicketAIReviewStatusSuccess, Summary: "摘要", UrgencyScore: &score,
	}})
	ctx := context.Background()

	adminDetail, err := svc.GetForAdmin(ctx, 7)
	require.NoError(t, err)
	require.NotNil(t, adminDetail.Ticket.AIReview)
	require.Equal(t, 91, *adminDetail.Ticket.AIReview.UrgencyScore)

	userDetail, err := svc.GetForUser(ctx, 42, 7)
	require.NoError(t, err)
	require.Nil(t, userDetail.Ticket.AIReview, "users must never see the pre-review")

	repo.items = []SupportTicket{*repo.ticket}
	repo.total = 1
	adminList, err := svc.ListForAdmin(ctx, SupportTicketListFilter{})
	require.NoError(t, err)
	require.Len(t, adminList.Items, 1)
	require.NotNil(t, adminList.Items[0].AIReview, "admin lists carry the review for badges")

	// The fake repo returns the same slice for every list; reset it so the
	// admin attach above cannot leak into the user call (the SQL repository
	// builds fresh rows per query).
	clean := *repo.ticket
	clean.AIReview = nil
	repo.items = []SupportTicket{clean}
	userList, err := svc.ListForUser(ctx, 42, "", 1, 20)
	require.NoError(t, err)
	require.Len(t, userList.Items, 1)
	require.Nil(t, userList.Items[0].AIReview, "user lists must not carry the review")
}
