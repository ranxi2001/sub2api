package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

func TestGroupFailoverBodyEligibility(t *testing.T) {
	for _, body := range []string{
		`{"model":"fixture","input":"hello"}`,
		`{"model":"fixture","input":"hi","prompt_cache_key":"session"}`,
		`{"model":"fixture","input":"hi","tools":[]}`,
		`{"model":"fixture","input":"hi","tools":[{"type":"function","name":"local","parameters":{"type":"object"}}],"tool_choice":"auto","parallel_tool_calls":true,"text":{"format":{"type":"text"},"verbosity":"low"}}`,
		`{"model":"fixture","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}],"stream":true,"store":false,"reasoning":{"effort":"low"}}`,
	} {
		require.True(t, SafeGroupFailoverBody([]byte(body)), body)
	}
	for _, body := range []string{
		``, `{}`, `null`, `[]`, `{"model":"fixture","input":"hi"} {}`,
		`{"model":"fixture","input":"hi","previous_response_id":"resp_a"}`,
		`{"model":"fixture","input":"hi","conversation":"c"}`,
		`{"model":"fixture","input":"hi","tools":[{"type":"web_search"}]}`,
		`{"model":"fixture","input":"hi","tools":[{"type":"function","name":"x","type":"web_search"}]}`,
		`{"model":"fixture","input":[{"type":"function_call_output","call_id":"a","output":"ok"}]}`,
		`{"model":"fixture","input":"hi","store":true}`,
		`{"model":"fixture","input":"hi","background":true}`,
		`{"model":"fixture","input":"hi","unknown":false}`,
		`{"model":"fixture","model":"other","input":"hi"}`,
		`{"model":"fixture","input":"hi","input":[]}`,
		`{"model":"fixture","input":[{"role":"user","content":[{"type":"input_image","image_url":"x"}]}]}`,
		`{"model":"fixture","input":[{"type":"item_reference","id":"item_a"}]}`,
		`{"model":"fixture","input":[{"role":"user","content":"hi","content":"duplicate"}]}`,
		`{"model":"fixture","input":[{"role":"tool","content":"hi"}]}`,
		`{"model":"fixture","input":[{"role":"user","content":"hi","id":"msg_a"}]}`,
	} {
		require.False(t, SafeGroupFailoverBody([]byte(body)), body[:min(len(body), 180)])
	}
}

func TestGroupFailoverReplayMemoryLifetime(t *testing.T) {
	const path = "/v1/responses"
	id := int64(1)
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
	body := []byte(`{"model":"fixture","input":"hello"}`)
	n := int64(len(body))
	budget := pkghttputil.NewBodyMemoryBudget(4 * n)
	ctx, endAttempt := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer endAttempt()
	state := NewAPIKeyGroupFailover()
	defer state.Close()
	require.NoError(t, pkghttputil.ReserveRequestBodyMemory(ctx, 1))
	require.False(t, state.ActivateForPath(ctx, key, body, true, path), "no headroom for replay: keep ordinary routing")
	pkghttputil.ReleaseRequestBodyMemory(ctx, 1)
	require.True(t, state.ActivateForPath(ctx, key, body, true, path))
	state.Select(key)
	changed := []byte(`{"model":"fixture","input":"world"}`)
	require.True(t, state.SafeResponsesBody(ctx, changed))
	require.False(t, state.SafeResponsesBody(ctx, []byte(`{"model":"m","input":1}`)))
	require.NoError(t, pkghttputil.ReserveRequestBodyMemory(ctx, 1))
	require.False(t, state.SafeResponsesBody(ctx, changed), "a changed body must have decoder headroom")
	require.True(t, state.SafeResponsesBody(ctx, body), "the unmodified input was already checked")
	body[0] = '!'
	require.True(t, state.CapacityMiss(ctx))
	endAttempt()
	other, release := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	require.NoError(t, pkghttputil.ReserveRequestBodyMemory(other, 3*n))
	require.ErrorIs(t, pkghttputil.ReserveRequestBodyMemory(other, 1), pkghttputil.ErrRequestBodyMemoryBudget)
	retry := state.Next(other)
	require.Equal(t, byte('{'), retry[0])
	require.True(t, state.ActivateForPath(other, key, retry, true, path), "reuse the one retained copy")
	state.Close()
	state.Close()
	require.NoError(t, pkghttputil.ReserveRequestBodyMemory(other, n))
	require.ErrorIs(t, pkghttputil.ReserveRequestBodyMemory(other, 1), pkghttputil.ErrRequestBodyMemoryBudget)
}

func TestGroupFailoverLifecycle(t *testing.T) {
	body := []byte(`{"model":"fixture","input":"hello"}`)
	id := int64(1)
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2, 3, 4}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
	s := NewAPIKeyGroupFailover()
	require.False(t, s.Activate(key, body, false))
	require.False(t, s.CapacityMiss(context.Background()))
	for i := int64(1); i <= 4; i++ {
		id = i
		key.Group.ID = i
		require.True(t, s.Activate(key, body, true))
		s.Select(key)
		require.True(t, s.CapacityMiss(context.Background()))
		require.True(t, s.Excludes(i))
		require.False(t, s.CapacityMiss(context.Background()), "a group cannot be revisited")
		if i < 4 {
			require.Equal(t, body, s.Next(context.Background()))
		} else {
			require.Nil(t, s.Next(context.Background()))
		}
	}
}

func TestGroupFailoverNoArtificialAttemptLimit(t *testing.T) {
	ctx := context.Background()
	ids := make([]int64, 20)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupIDs: ids}
	state := NewAPIKeyGroupFailover()
	body := []byte(`{"model":"fixture","input":"hello","stream":true}`)
	for i, id := range ids {
		key.GroupID, key.Group = &id, &Group{ID: id, Platform: PlatformOpenAI}
		require.True(t, state.Activate(key, body, true))
		state.Select(key)
		require.Equal(t, i+1 < len(ids), state.HasAlternative())
		require.Equal(t, i+1 < len(ids), state.SuppressHeartbeat(), "only a real alternative postpones the heartbeat")
		state.observeUpstreamResult(ctx, &http.Response{StatusCode: 502}, nil)
		require.True(t, state.ForwardFailure(ctx))
		if i+1 < len(ids) {
			require.Equal(t, body, state.Next(ctx))
		} else {
			require.Nil(t, state.Next(ctx))
			require.False(t, state.SuppressHeartbeat(), "the last group keeps its normal heartbeat")
		}
	}
}

// A group with an authorized alternative must not send the failed account its
// request again under a renewed session: the handler replays the whole request
// in another group instead. On the last group the ordinary last-chance retry
// of the only account is kept.
func TestGroupFailoverChooseDoesNotRetryFailedAccountWithAlternative(t *testing.T) {
	newFlow := func(ctx context.Context) (*RequestFailover, *failoverPool) {
		pool := &failoverPool{accounts: []Account{*relayTestAccount(1, "https://a.example")}}
		flow := enabledTestFailover()
		selection, _, err := flow.choose(ctx, pool.choice(nil))
		require.NoError(t, err)
		require.EqualValues(t, 1, selection.Account.ID)
		flow.RecordFailure(1, upstreamFailure(502), false)
		return flow, pool
	}
	t.Run("alternative group: the failed account is not replayed", func(t *testing.T) {
		state := NewAPIKeyGroupFailover()
		id := int64(1)
		key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
		require.True(t, state.Activate(key, []byte(`{"model":"fixture","input":"hello"}`), true))
		state.Select(key)
		ctx := WithAPIKeyGroupFailover(context.Background(), state)
		flow, pool := newFlow(ctx)
		_, _, err := flow.choose(ctx, pool.choice(map[int64]struct{}{1: {}}))
		require.ErrorIs(t, err, ErrNoAvailableAccounts, "nothing is left in this group: move to the next one")
		require.Empty(t, pool.acquired, "the failed account must not be sent the request again")
	})
	t.Run("last group: the only account is retried once as before", func(t *testing.T) {
		state := NewAPIKeyGroupFailover()
		id := int64(2)
		key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 2, Platform: PlatformOpenAI}}
		require.True(t, state.Activate(key, []byte(`{"model":"fixture","input":"hello"}`), true))
		state.visited[1] = true
		state.Select(key)
		require.False(t, state.HasAlternative())
		ctx := WithAPIKeyGroupFailover(context.Background(), state)
		flow, pool := newFlow(ctx)
		selection, _, err := flow.choose(ctx, pool.choice(map[int64]struct{}{1: {}}))
		require.NoError(t, err)
		require.EqualValues(t, 1, selection.Account.ID)
		require.Equal(t, []int64{1}, pool.acquired)
	})
}

func TestGroupFailoverBufferedProgressAndReauthorization(t *testing.T) {
	body := []byte(`{"model":"gpt-5.1","input":"ok"}`)
	id := int64(1)
	key := &APIKey{ID: 1, UserID: 8, User: &User{ID: 8}, GroupIDs: []int64{1, 2}, GroupID: &id, Group: &Group{ID: id, Platform: PlatformOpenAI}}
	for _, semantic := range []bool{true, false} {
		s := NewAPIKeyGroupFailover()
		require.True(t, s.Activate(key, body, true))
		s.Select(key)
		s.observeUpstreamResult(context.Background(), &http.Response{StatusCode: 200}, nil)
		if semantic {
			s.observeProgress(nil, true)
		} else {
			s.observeProgress(&OpenAIUsage{InputTokens: 1}, false)
		}
		require.False(t, s.HasAlternative())
		require.False(t, s.ForwardFailure(context.Background()))
	}
	s := NewAPIKeyGroupFailover()
	require.True(t, s.Activate(key, body, true))
	s.Select(key)
	require.True(t, s.CapacityMiss(context.Background()))
	require.NotNil(t, s.Next(context.Background()))
	key.GroupIDs = []int64{1, 2, 3}
	require.True(t, s.Activate(key, body, true))
	require.True(t, s.Excludes(1))
	require.True(t, s.Excludes(3))
	require.False(t, s.Excludes(2))
	require.False(t, s.ActivateForPath(context.Background(), key, body, true, "/v1/chat/completions"))
}

func TestGroupFailoverClosedCanceledOrChanged(t *testing.T) {
	for _, mode := range []string{"output", "closed", "cancel", "changed-user", "disabled", "changed-body"} {
		t.Run(mode, func(t *testing.T) {
			body := []byte(`{"model":"fixture","input":"hello"}`)
			id := int64(1)
			key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
			s := NewAPIKeyGroupFailover()
			require.True(t, s.Activate(key, body, true))
			s.Select(key)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "output":
				s.OutputStarted()
			case "closed":
				s.Close()
			case "cancel":
				cancel()
			case "changed-user":
				key.UserID++
				require.False(t, s.Activate(key, body, true))
			case "disabled":
				require.False(t, s.Activate(key, body, false))
			case "changed-body":
				require.False(t, s.Activate(key, []byte(`{"model":"fixture","input":"changed"}`), true))
			}
			require.False(t, s.CapacityMiss(ctx))
			require.Nil(t, s.Next(ctx))
		})
	}
}

func TestGroupFailoverUpstreamEvidenceAndAccounting(t *testing.T) {
	newState := func() *APIKeyGroupFailover {
		id := int64(1)
		key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
		s := NewAPIKeyGroupFailover()
		require.True(t, s.Activate(key, []byte(`{"model":"fixture","input":"hi"}`), true))
		s.Select(key)
		return s
	}
	ctx := context.Background()
	s := newState()
	require.False(t, s.ForwardFailure(ctx), "Forward entry alone is not upstream evidence")
	s.observeUpstreamResult(ctx, nil, errors.New("local auth/ledger dependency failed"))
	require.False(t, s.ForwardFailure(ctx))
	s.observeUpstreamResult(ctx, &http.Response{StatusCode: 503}, nil)
	s.beginUpstreamAttempt()
	require.False(t, s.ForwardFailure(ctx), "earlier upstream error cannot license later local denial")
	s.observeUpstreamResult(ctx, nil, io.EOF)
	require.False(t, s.CapacityMiss(ctx), "cannot reclassify an upstream attempt as pre-dispatch")
	require.True(t, s.ForwardFailure(ctx))
	s.MarkUserRPMCounted(8)
	s.AddHeaderTimeoutRetries(1)
	require.NotNil(t, s.Next(ctx))
	require.True(t, s.UserRPMCounted(8))
	require.False(t, s.UserRPMCounted(9))
	require.Equal(t, 1, s.HeaderTimeoutRetries())
	s = newState()
	s.observeUpstreamResult(ctx, nil, &firstOutputTimeoutError{limit: time.Second, model: "fixture"})
	require.True(t, s.ForwardFailure(ctx), "a silent upstream did receive the request")
	for _, close := range []func(*APIKeyGroupFailover){(*APIKeyGroupFailover).Close, (*APIKeyGroupFailover).OutputStarted} {
		s = newState()
		s.observeUpstreamResult(ctx, &http.Response{StatusCode: 503}, nil)
		close(s)
		require.False(t, s.ForwardFailure(ctx))
	}
}

func TestGroupFailoverEgressAdmissionResetsEvidence(t *testing.T) {
	state := NewAPIKeyGroupFailover()
	id := int64(1)
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
	require.True(t, state.Activate(key, []byte(`{"model":"fixture","input":"hi"}`), true))
	state.Select(key)
	ctx := WithAPIKeyGroupFailover(context.Background(), state)
	state.observeUpstreamResult(ctx, nil, io.EOF)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.test/v1/responses", strings.NewReader(`{}`))
	require.NoError(t, err)
	account := &Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{"base_rpm": 1}}
	require.Positive(t, account.GetBaseRPM())
	svc := &OpenAIGatewayService{}
	_, err = svc.doOpenAIProxyAttempt(req, account, runtimeProxyEgress{proxyID: 0})
	require.ErrorIs(t, err, ErrOpenAIRPMUnavailable)
	require.False(t, state.ForwardFailure(ctx), "previous egress EOF must not license this egress RPM denial")
}

func TestGroupFailoverSessionHeaders(t *testing.T) {
	for _, name := range []string{"Session-Id", "Session_id", "X-Session-Id", "X-Session_id", "Conversation-Id", "Conversation_id"} {
		h := http.Header{}
		h.Set(name, "session-fixture")
		require.True(t, SafeGroupFailoverHeaders(h), name)
		id, kind, valid := GroupFailoverClientSession(h)
		require.True(t, valid)
		require.Equal(t, "session-fixture", id)
		require.NotEmpty(t, kind)
	}
	for _, h := range []http.Header{
		{"Session-Id": {"a", "a"}}, {"Session-Id": {"a"}, "X-Session-Id": {"b"}},
		{"Session-Id": {"a"}, "Conversation-Id": {"a"}}, {"Session-Id": {strings.Repeat("a", 257)}},
		{"Session-Id": {""}}, {"Session-Id": {"a\nb"}}, {"Session-Id": {"bad\x7ftoken"}},
	} {
		require.False(t, SafeGroupFailoverHeaders(h), h)
	}
	h := http.Header{"Session-Id": {"a"}, "Session_id": {"a"}}
	require.True(t, SafeGroupFailoverHeaders(h), "identical aliases are unambiguous")
}

func TestGroupFailoverHeaders(t *testing.T) {
	require.True(t, SafeGroupFailoverHeaders(http.Header{"Authorization": {"Bearer fixture"}, "Content-Type": {"application/json"}}))
	for _, header := range []string{"Idempotency-Key", "Content-Encoding", "X-Sub2api-Pod", "Openai-Beta"} {
		require.False(t, SafeGroupFailoverHeaders(http.Header{header: {"fixture"}}), header)
	}
}
