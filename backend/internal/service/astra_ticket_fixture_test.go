package service

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type astraTicketRepo struct {
	AccountRepository
	mu       sync.Mutex
	accounts map[int64]*Account
	writes   int
	err      error
}

func (r *astraTicketRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a := r.accounts[id]; a != nil {
		copy := *a
		return &copy, nil
	}
	return nil, errors.New("missing fixture")
}
func (r *astraTicketRepo) UpdateExtra(_ context.Context, id int64, extra map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.writes++
	a := *r.accounts[id]
	a.Extra = MergeOpenAICodexTicketExtra(extra, a.Extra)
	// UpdateExtra merges keys; preserve a detached account snapshot in this mock.
	for key, value := range extra {
		a.Extra[key] = value
	}
	r.accounts[id] = &a
	return nil
}

func ownAstraTicketFixture(t *testing.T) (*OpenAIGatewayService, *astraTicketRepo, *openAICodexTicket) {
	t.Helper()
	a, b := ticketTestAccount(1), ticketTestAccount(2)
	a.Credentials = map[string]any{"access_token": "source-token", "chatgpt_account_id": "source-workspace"}
	b.Credentials = map[string]any{"access_token": "target-token", "chatgpt_account_id": "target-workspace"}
	repo := &astraTicketRepo{accounts: map[int64]*Account{1: a, 2: b}}
	s := ticketTestService(t, config.OpenAICodexTicketConfig{Enabled: true, TargetLength: 780, TTLSeconds: 240, Models: []string{"gpt-6-astra"}, HarvestProxyURL: "http://self.invalid:8080", HarvestAttemptTimeoutSeconds: 10}, nil)
	s.accountRepo = repo
	now := time.Now().Add(-5 * time.Second)
	seed := &openAICodexTicket{AccountID: 1, Model: "gpt-6-astra", State: mint780State(now), Length: 780, Blocks: 33, IssuedAt: now, CapturedAt: now, ExpiresAt: now.Add(240 * time.Second), ProbeVerified: true, Transport: "sse", Gateway: "unified-42", HarvestCookies: mint780Pair(time.Now().Add(time.Hour), "unified-42"), HarvestProxyURL: "http://source.invalid:8080"}
	require.NoError(t, s.storeOpenAICodexTicket(t.Context(), a, seed))
	repo.writes = 0
	return s, repo, seed
}

func targetTicketHeaders() http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer target-token")
	h.Set("ChatGPT-Account-ID", "target-workspace")
	h.Set("Cookie", "__oailb=unrelated; __cflb=unrelated")
	h.Set(openAICodexTurnStateHeader, "unrelated")
	return h
}
