package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGroupFailoverBodyEligibility(t *testing.T) {
	for _, body := range []string{
		`{"model":"fixture","input":"hello"}`,
		`{"model":"fixture","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}],"stream":true,"store":false,"reasoning":{"effort":"low"}}`,
	} {
		require.True(t, SafeGroupFailoverBody([]byte(body)), body)
	}
	for _, body := range []string{
		`{}`, `null`, `[]`, `{"model":"fixture","input":"hi"} {}`,
		`{"model":"fixture","input":"hi","previous_response_id":"resp_a"}`,
		`{"model":"fixture","input":"hi","conversation":"c"}`,
		`{"model":"fixture","input":"hi","prompt_cache_key":"session"}`,
		`{"model":"fixture","input":"hi","tools":[]}`,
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
		`{"model":"fixture","input":"` + strings.Repeat("x", APIKeyGroupFailoverBodyLimit) + `"}`,
	} {
		require.False(t, SafeGroupFailoverBody([]byte(body)), body[:min(len(body), 180)])
	}
}

func TestGroupFailoverLifecycle(t *testing.T) {
	body := []byte(`{"model":"fixture","input":"hello"}`)
	id := int64(1)
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2, 3, 4}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
	s := NewAPIKeyGroupFailover()
	require.False(t, s.Activate(key, body, false))
	require.False(t, s.CapacityMiss(context.Background()))
	for i := int64(1); i <= 3; i++ {
		id = i
		key.Group.ID = i
		require.True(t, s.Activate(key, body, true))
		s.Select(key)
		require.True(t, s.CapacityMiss(context.Background()))
		require.True(t, s.Excludes(i))
		require.False(t, s.CapacityMiss(context.Background()), "a group cannot be revisited")
		if i < 3 {
			require.Equal(t, body, s.Next(context.Background()))
		} else {
			require.Nil(t, s.Next(context.Background()))
		}
	}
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
