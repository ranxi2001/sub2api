package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func relayTestAccount(id int64, baseURL string) *Account {
	return &Account{
		ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive,
		Schedulable: true, Concurrency: 5, Credentials: map[string]any{"base_url": baseURL},
	}
}

func TestRelaySite(t *testing.T) {
	for base, want := range map[string]string{
		"https://Relay.example.com/v1":                     "relay.example.com",
		"https://relay.example.com.:443":                   "relay.example.com",
		"http://10.0.0.8:3000/v1":                          "10.0.0.8:3000",
		"https://api.openai.com/v1":                        "",
		"https://api.anthropic.com":                        "",
		"https://generativelanguage.googleapis.com":        "",
		"https://notopenai.com":                            "notopenai.com",
		"https://openai.com.relay.example":                 "openai.com.relay.example",
		"":                                                 "",
		"::not a url":                                      "",
		"https://dashscope.aliyuncs.com/compatible-mode":   "",
		"https://relay.example.com:8443/openai/v1/ignored": "relay.example.com:8443",
	} {
		require.Equal(t, want, relaySite(relayTestAccount(1, base)), base)
	}
	oauth := relayTestAccount(1, "https://relay.example.com")
	oauth.Type = AccountTypeOAuth
	require.Empty(t, relaySite(oauth))
	require.Empty(t, relaySite(nil))
}

// failoverPool is a small scheduler: it returns the first allowed account.
type failoverPool struct {
	accounts []Account
	full     map[int64]bool
	// sticky is returned even if the candidate list hides it.
	sticky   int64
	released []int64
	acquired []int64
}

func (p *failoverPool) choice(excluded map[int64]struct{}) failoverChoice {
	list := func(ctx context.Context) []Account { return withoutAvoidedSites(ctx, p.accounts) }
	return failoverChoice{
		excluded:     excluded,
		conversation: "1:abc",
		pick: func(ctx context.Context, excluded map[int64]struct{}) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error) {
			candidates := list(ctx)
			for i := range p.accounts {
				if p.accounts[i].ID == p.sticky {
					candidates = append([]Account{p.accounts[i]}, candidates...)
				}
			}
			var queued *AccountSelectionResult
			for i := range candidates {
				account := candidates[i]
				if _, skip := excluded[account.ID]; skip {
					continue
				}
				if p.full[account.ID] {
					if queued == nil {
						queued = &AccountSelectionResult{Account: &account, WaitPlan: &AccountWaitPlan{AccountID: account.ID}}
					}
					continue
				}
				return &AccountSelectionResult{Account: &account, Acquired: true, ReleaseFunc: func() { p.released = append(p.released, account.ID) }},
					OpenAIAccountScheduleDecision{Layer: "test"}, nil
			}
			if queued != nil {
				return queued, OpenAIAccountScheduleDecision{}, nil
			}
			return nil, OpenAIAccountScheduleDecision{}, ErrNoAvailableAccounts
		},
		acquire: func(_ context.Context, id int64, _ int) (*AcquireResult, error) {
			p.acquired = append(p.acquired, id)
			return &AcquireResult{Acquired: !p.full[id], ReleaseFunc: func() { p.released = append(p.released, id) }}, nil
		},
		alternatives: list,
	}
}

func upstreamFailure(status int) *UpstreamFailoverError {
	return &UpstreamFailoverError{StatusCode: status}
}

func enabledTestFailover() *RequestFailover {
	settings := DefaultRequestFailoverSettings()
	settings.Enabled = true
	return newRequestFailover(settings, 10)
}

func TestRequestFailoverChoosesAnotherProviderFirst(t *testing.T) {
	newPool := func() *failoverPool {
		return &failoverPool{full: map[int64]bool{}, accounts: []Account{
			*relayTestAccount(1, "https://a.example/v1"),
			*relayTestAccount(2, "https://a.example/v1"),
			*relayTestAccount(3, "https://b.example/v1"),
		}}
	}
	pick := func(t *testing.T, state *RequestFailover, pool *failoverPool, excluded ...int64) int64 {
		t.Helper()
		set := map[int64]struct{}{}
		for _, id := range excluded {
			set[id] = struct{}{}
		}
		selection, _, err := state.choose(t.Context(), pool.choice(set))
		require.NoError(t, err)
		return selection.Account.ID
	}
	state := enabledTestFailover

	t.Run("busy or broken provider is left alone", func(t *testing.T) {
		for _, status := range []int{429, 500, 502, 503, 504, 529} {
			s, pool := state(), newPool()
			require.EqualValues(t, 1, pick(t, s, pool))
			s.RecordFailure(1, upstreamFailure(status), false)
			require.EqualValues(t, 3, pick(t, s, pool, 1), status)
		}
	})
	t.Run("a bad key says nothing about the provider's other keys", func(t *testing.T) {
		for _, failure := range []*UpstreamFailoverError{
			upstreamFailure(401), upstreamFailure(403), upstreamFailure(402),
			{StatusCode: 429, ResponseBody: []byte(`{"error":{"code":"insufficient_user_quota","message":"用户额度不足"}}`)},
		} {
			s, pool := state(), newPool()
			pick(t, s, pool)
			s.RecordFailure(1, failure, false)
			require.EqualValues(t, 2, pick(t, s, pool, 1))
		}
	})
	t.Run("same provider when nothing else is left", func(t *testing.T) {
		s, pool := state(), newPool()
		pick(t, s, pool)
		s.RecordFailure(1, upstreamFailure(502), false)
		pool.accounts = pool.accounts[:2]
		require.EqualValues(t, 2, pick(t, s, pool, 1))
	})
	t.Run("a free account beats a queue elsewhere", func(t *testing.T) {
		s, pool := state(), newPool()
		pick(t, s, pool)
		s.RecordFailure(1, upstreamFailure(502), false)
		pool.full[3] = true
		require.EqualValues(t, 2, pick(t, s, pool, 1))
		pool.full[2] = true
		require.EqualValues(t, 3, pick(t, s, pool, 1))
	})
	t.Run("a sticky binding does not bring the provider back", func(t *testing.T) {
		s, pool := state(), newPool()
		pick(t, s, pool)
		s.RecordFailure(1, upstreamFailure(502), false)
		pool.sticky = 2
		require.EqualValues(t, 3, pick(t, s, pool, 1))
		require.Equal(t, []int64{2}, pool.released, "the rejected pick must give its slot back")
	})
	t.Run("a pinned request keeps the normal order", func(t *testing.T) {
		s, pool := state(), newPool()
		pick(t, s, pool)
		s.RecordFailure(1, upstreamFailure(502), false)
		choice := pool.choice(map[int64]struct{}{1: {}})
		choice.pinned = true
		selection, _, err := s.choose(t.Context(), choice)
		require.NoError(t, err)
		require.EqualValues(t, 2, selection.Account.ID)
	})
	t.Run("disabled", func(t *testing.T) {
		var s *RequestFailover
		pool := newPool()
		require.EqualValues(t, 1, pick(t, s, pool))
		s.RecordFailure(1, upstreamFailure(502), false)
		require.EqualValues(t, 2, pick(t, s, pool, 1))
	})
}

func TestRequestFailoverRetriesTheOnlyAccountOnce(t *testing.T) {
	pool := &failoverPool{full: map[int64]bool{}, accounts: []Account{*relayTestAccount(1, "https://a.example/v1")}}
	excluded := map[int64]struct{}{1: {}}
	start := func(t *testing.T, failure *UpstreamFailoverError) *RequestFailover {
		t.Helper()
		pool.acquired = nil
		s := enabledTestFailover()
		_, _, err := s.choose(t.Context(), pool.choice(nil))
		require.NoError(t, err)
		s.RecordFailure(1, failure, false)
		return s
	}

	s := start(t, upstreamFailure(502))
	selection, decision, err := s.choose(t.Context(), pool.choice(excluded))
	require.NoError(t, err)
	require.EqualValues(t, 1, selection.Account.ID)
	require.True(t, selection.Acquired)
	require.NotNil(t, selection.ReleaseFunc)
	require.Equal(t, "test", decision.Layer)
	require.Equal(t, []int64{1}, pool.acquired, "the retry needs its own slot")
	require.True(t, s.currentTurn().lastChance)

	s.RecordFailure(1, upstreamFailure(502), false)
	_, _, err = s.choose(t.Context(), pool.choice(excluded))
	require.ErrorIs(t, err, ErrNoAvailableAccounts, "only one extra try per request")

	t.Run("not for a rejected key", func(t *testing.T) {
		s := start(t, upstreamFailure(401))
		_, _, err := s.choose(t.Context(), pool.choice(excluded))
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
	})
	t.Run("not for a pinned request", func(t *testing.T) {
		s := start(t, upstreamFailure(502))
		choice := pool.choice(excluded)
		choice.pinned = true
		_, _, err := s.choose(t.Context(), choice)
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
	})
	t.Run("not when the account is full", func(t *testing.T) {
		s := start(t, upstreamFailure(502))
		pool.full[1] = true
		defer delete(pool.full, 1)
		_, _, err := s.choose(t.Context(), pool.choice(excluded))
		require.ErrorIs(t, err, ErrNoAvailableAccounts)
	})
	t.Run("not after another kind of selection error", func(t *testing.T) {
		s := start(t, upstreamFailure(502))
		choice := pool.choice(excluded)
		boom := errors.New("database is down")
		choice.pick = func(context.Context, map[int64]struct{}) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error) {
			return nil, OpenAIAccountScheduleDecision{}, boom
		}
		_, _, err := s.choose(t.Context(), choice)
		require.ErrorIs(t, err, boom)
	})
}

type renewedSessions map[string]string

func (m renewedSessions) GetRenewedSession(_ context.Context, _ int64, conversation string, _ time.Duration) (string, error) {
	return m[conversation], nil
}
func (m renewedSessions) SetRenewedSession(_ context.Context, _ int64, conversation, session string, _ time.Duration) error {
	m[conversation] = session
	return nil
}

func generationRequest(t *testing.T, ctx context.Context, path, body string, header http.Header) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://a.example"+path, strings.NewReader(body))
	require.NoError(t, err)
	for name, values := range header {
		req.Header[name] = values
	}
	return req
}

func sentBody(t *testing.T, req *http.Request) string {
	t.Helper()
	raw, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.EqualValues(t, len(raw), req.ContentLength)
	return string(raw)
}

func TestRequestFailoverDoesNotReuseEarlierCandidateAfterAmbiguousSend(t *testing.T) {
	for _, err := range []error{io.EOF, io.ErrUnexpectedEOF, nil} {
		s := enabledTestFailover()
		pool := &failoverPool{accounts: []Account{
			*relayTestAccount(1, "https://a.example"), *relayTestAccount(2, "https://b.example"),
		}}
		_, _, pickErr := s.choose(t.Context(), pool.choice(nil))
		require.NoError(t, pickErr)
		s.RecordFailure(1, upstreamFailure(502), false)
		selection, _, pickErr := s.choose(t.Context(), pool.choice(map[int64]struct{}{1: {}}))
		require.NoError(t, pickErr)
		require.EqualValues(t, 2, selection.Account.ID)
		req := generationRequest(t, WithRequestFailover(t.Context(), s), "/v1/responses", `{"stream":true}`, nil)
		resp, sendErr := sendWithFailover(req, selection.Account, func(*http.Request) (*http.Response, error) {
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		})
		require.ErrorIs(t, sendErr, err)
		if resp != nil {
			require.NoError(t, resp.Body.Close())
		}
		// Both transport EOF and a later stream failure can become a 502.
		s.RecordFailure(2, upstreamFailure(502), false)
		_, _, pickErr = s.choose(t.Context(), pool.choice(map[int64]struct{}{1: {}, 2: {}}))
		require.ErrorIs(t, pickErr, ErrNoAvailableAccounts)
		require.Empty(t, pool.acquired)
	}
}

func TestRequestFailoverRenewsTheUpstreamSession(t *testing.T) {
	const userID = `{"device_id":"d1","account_uuid":"","session_id":"11111111-2222-4333-8444-555555555555"}`
	const legacyUserID = "user_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa_account__session_11111111-2222-4333-8444-555555555555"
	sessions := renewedSessions{}
	// send runs one customer request. failures is how many attempts at the relay
	// failed before.
	send := func(t *testing.T, failures int, baseURL, path, body string, header http.Header) (*http.Request, string) {
		t.Helper()
		pool := &failoverPool{accounts: []Account{*relayTestAccount(1, baseURL)}}
		s := enabledTestFailover()
		choice := pool.choice(nil)
		choice.sessions = sessions
		selection, _, err := s.choose(t.Context(), choice)
		require.NoError(t, err)
		for range failures {
			s.RecordFailure(1, upstreamFailure(502), true)
		}
		var sent *http.Request
		original := generationRequest(t, WithRequestFailover(t.Context(), s), path, body, header)
		before := original.Header.Clone()
		_, err = sendWithFailover(original, selection.Account, func(req *http.Request) (*http.Response, error) {
			sent = req
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody}, nil
		})
		require.NoError(t, err)
		require.Equal(t, before, original.Header, "the original request must stay as it was")
		return sent, sentBody(t, sent)
	}
	const relay = "https://a.example"

	t.Run("unchanged without a failure", func(t *testing.T) {
		body := `{"model":"gpt-5.4","prompt_cache_key":"key-1"}`
		req, got := send(t, 0, relay, "/v1/responses", body, http.Header{"session_id": {"s1"}})
		require.Equal(t, body, got)
		require.Equal(t, "s1", getHeaderRaw(req.Header, "session_id"))
	})

	t.Run("OpenAI headers and cache key, then remembered", func(t *testing.T) {
		clear(sessions)
		body := `{"model":"gpt-5.4","prompt_cache_key":"s1","input":"hi"}`
		header := http.Header{"session_id": {"s1"}, "X-Client-Request-Id": {"s1"}, "Authorization": {"Bearer k"}}
		req, got := send(t, 1, relay, "/v1/responses", body, header)
		renewed := getHeaderRaw(req.Header, "session_id")
		require.NotEqual(t, "s1", renewed)
		require.Equal(t, renewed, req.Header.Get("X-Client-Request-Id"), "copies of the ID change with it")
		require.Equal(t, renewed, gjson.Get(got, "prompt_cache_key").String())
		require.Equal(t, "hi", gjson.Get(got, "input").String())
		require.Equal(t, "Bearer k", req.Header.Get("Authorization"))
		require.Len(t, sessions, 1)

		next, nextBody := send(t, 0, relay, "/v1/responses", body, header)
		require.Equal(t, renewed, getHeaderRaw(next.Header, "session_id"), "the conversation stays on its new session")
		require.Equal(t, renewed, gjson.Get(nextBody, "prompt_cache_key").String())

		again, _ := send(t, 1, relay, "/v1/responses", body, header)
		require.NotEqual(t, renewed, getHeaderRaw(again.Header, "session_id"), "a new failure needs another session")
	})

	t.Run("OpenAI without any session", func(t *testing.T) {
		clear(sessions)
		req, _ := send(t, 1, relay, "/v1/chat/completions", `{"model":"gpt-5.4","messages":[]}`, nil)
		require.NotEmpty(t, getHeaderRaw(req.Header, "session_id"))
		require.Equal(t, getHeaderRaw(req.Header, "session_id"), req.Header.Get("X-Session-Id"))
	})

	t.Run("Claude keeps the format of the user ID", func(t *testing.T) {
		for _, original := range []string{userID, legacyUserID} {
			clear(sessions)
			body := `{"model":"claude-sonnet-5","metadata":{"user_id":` + strconv.Quote(original) + `},"messages":[]}`
			req, got := send(t, 1, relay, "/v1/messages", body, http.Header{"X-Claude-Code-Session-Id": {"11111111-2222-4333-8444-555555555555"}})
			before, after := ParseMetadataUserID(original), ParseMetadataUserID(gjson.Get(got, "metadata.user_id").String())
			require.NotNil(t, after)
			require.NotEqual(t, before.SessionID, after.SessionID)
			require.Equal(t, before.DeviceID, after.DeviceID)
			require.Equal(t, before.IsNewFormat, after.IsNewFormat)
			require.Equal(t, after.SessionID, req.Header.Get("X-Claude-Code-Session-Id"))
		}
	})

	t.Run("never at the vendor itself", func(t *testing.T) {
		clear(sessions)
		req, _ := send(t, 1, "https://api.openai.com", "/v1/responses", `{"model":"gpt-5.4"}`, http.Header{"session_id": {"s1"}})
		require.Equal(t, "s1", getHeaderRaw(req.Header, "session_id"))
		require.Empty(t, sessions)
	})
}

// scriptedStream sends its chunks after the given delays and then stays silent
// until it is closed or its request is canceled.
type scriptedChunk struct {
	after time.Duration
	data  string
}

func scriptedStream(req *http.Request, end error, chunks ...scriptedChunk) *http.Response {
	reader, writer := io.Pipe()
	go func() {
		for _, chunk := range chunks {
			select {
			case <-time.After(chunk.after):
			case <-req.Context().Done():
				_ = writer.CloseWithError(req.Context().Err())
				return
			}
			if _, err := writer.Write([]byte(chunk.data)); err != nil {
				return
			}
		}
		if end == nil {
			<-req.Context().Done()
			end = req.Context().Err()
		}
		_ = writer.CloseWithError(end)
	}()
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}, Body: reader}
}

func TestFirstOutputTimeout(t *testing.T) {
	const (
		opening = "event: response.created\ndata: {\"type\":\"response.created\"}\n\n"
		output  = "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n"
		silent  = `{"model":"gpt-5.4","stream":true}`
	)
	type attempt struct {
		path, body string
		official   bool
		others     bool
		pinned     bool
		lastChance bool
		timeouts   int
		answer     func(req *http.Request) (*http.Response, error)
	}
	run := func(t *testing.T, a attempt) (body string, elapsed time.Duration, err error) {
		t.Helper()
		base := "https://a.example"
		if a.official {
			base = "https://api.openai.com"
		}
		pool := &failoverPool{accounts: []Account{*relayTestAccount(1, base)}}
		if a.others {
			pool.accounts = append(pool.accounts, *relayTestAccount(2, base))
		}
		s := enabledTestFailover()
		choice := pool.choice(nil)
		choice.pinned = a.pinned
		selection, _, err := s.choose(t.Context(), choice)
		require.NoError(t, err)
		s.turn.lastChance = a.lastChance
		s.timeouts = a.timeouts
		if a.path == "" {
			a.path = "/v1/responses"
		}
		if a.body == "" {
			a.body = silent
		}
		ctx, stop := context.WithTimeout(WithRequestFailover(t.Context(), s), time.Hour)
		defer stop()
		begin := time.Now()
		resp, err := sendWithFailover(generationRequest(t, ctx, a.path, a.body, nil), selection.Account, a.answer)
		elapsed = time.Since(begin)
		if err != nil {
			return "", elapsed, err
		}
		raw, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return string(raw), elapsed, err
	}
	noHeaders := func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	noOutput := func(req *http.Request) (*http.Response, error) {
		return scriptedStream(req, nil, scriptedChunk{time.Second, opening}, scriptedChunk{time.Second, ": ping\n\n"}), nil
	}
	slow := func(after time.Duration) func(req *http.Request) (*http.Response, error) {
		return func(req *http.Request) (*http.Response, error) {
			return scriptedStream(req, io.EOF, scriptedChunk{time.Second, opening}, scriptedChunk{after, output}, scriptedChunk{time.Minute, output}), nil
		}
	}
	var timeout *firstOutputTimeoutError

	for name, tc := range map[string]struct {
		attempt attempt
		want    time.Duration
	}{
		"no response headers":           {attempt{answer: noHeaders}, 30 * time.Second},
		"headers and pings only":        {attempt{answer: noOutput}, 30 * time.Second},
		"high effort waits longer":      {attempt{answer: noOutput, body: `{"model":"gpt-5.4","stream":true,"reasoning":{"effort":"high"}}`}, 120 * time.Second},
		"official with another account": {attempt{answer: noOutput, official: true, others: true}, 30 * time.Second},
	} {
		t.Run("gives up/"+name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, elapsed, err := run(t, tc.attempt)
				require.ErrorAs(t, err, &timeout)
				require.Equal(t, tc.want, elapsed)
				require.NotErrorIs(t, err, context.Canceled)
				require.Equal(t, upstreamTransportTransient, classifyUpstreamTransportError(err))
			})
		})
	}

	for name, a := range map[string]attempt{
		"last chance":                 {lastChance: true},
		"no switches left":            {timeouts: 2},
		"pinned to its account":       {pinned: true},
		"nowhere else to go":          {official: true},
		"not streaming":               {body: `{"model":"gpt-5.4"}`},
		"image model":                 {body: `{"model":"gpt-image-2","stream":true}`},
		"compaction":                  {body: `{"model":"gpt-5.4","stream":true,"input":[{"type":"compaction_trigger"}]}`},
		"not a generation request":    {path: "/v1/responses/compact"},
		"output arrives after 29 sec": {answer: slow(28 * time.Second)},
	} {
		t.Run("keeps waiting/"+name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if a.answer == nil {
					a.answer = slow(5 * time.Minute)
				}
				body, _, err := run(t, a)
				require.NoError(t, err)
				require.Equal(t, opening+output+output, body, "nothing may be lost or reordered")
			})
		})
	}

	t.Run("a client that leaves is not a timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			pool := &failoverPool{accounts: []Account{*relayTestAccount(1, "https://a.example")}}
			s := enabledTestFailover()
			selection, _, err := s.choose(t.Context(), pool.choice(nil))
			require.NoError(t, err)
			ctx, leave := context.WithTimeout(WithRequestFailover(t.Context(), s), 10*time.Second)
			defer leave()
			_, err = sendWithFailover(generationRequest(t, ctx, "/v1/responses", silent, nil), selection.Account, noHeaders)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			require.NotErrorAs(t, err, &timeout)
		})
	})

	t.Run("a stream that breaks after its opening event", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			start := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\n"
			broken := func(req *http.Request) (*http.Response, error) {
				return scriptedStream(req, io.EOF, scriptedChunk{0, start}), nil
			}
			body, _, err := run(t, attempt{path: "/v1/messages", answer: broken})
			require.NoError(t, err)
			require.Equal(t, start, body, "the opening must reach the stream handler even on EOF")

			body, _, err = run(t, attempt{path: "/v1/messages", answer: func(req *http.Request) (*http.Response, error) {
				return scriptedStream(req, io.ErrUnexpectedEOF, scriptedChunk{0, start}), nil
			}})
			require.Equal(t, start, body)
			require.ErrorIs(t, err, io.ErrUnexpectedEOF)

			// The Responses relay handles this itself.
			body, _, err = run(t, attempt{answer: broken})
			require.NoError(t, err)
			require.Equal(t, start, body)

			failed := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n\n"
			body, _, err = run(t, attempt{path: "/v1/messages", answer: func(req *http.Request) (*http.Response, error) {
				return scriptedStream(req, io.EOF, scriptedChunk{0, start + failed}), nil
			}})
			require.NoError(t, err)
			require.Equal(t, failed, body, "the relay must see the error as the first event")
		})
	})
}

func TestFirstOutputBodyPassesEverythingThrough(t *testing.T) {
	for _, stream := range []string{
		"data: {\"type\":\"content_block_delta\"}\r\n\r\ndata: {\"type\":\"message_stop\"}\r\n\r\n",
		": comment\n\nid: 1\nretry: 5\ndata: {\"type\":\"ping\"}\n\ndata: [DONE]\n\n",
		"{\"error\":\"plain JSON\"}",
		"data: " + strings.Repeat("x", 10000) + "\n\n",
		strings.Repeat(": keepalive\n\n", 40000),
		"",
	} {
		for _, step := range []int{1, 7, 4096} {
			if step == 1 && len(stream) > 20000 {
				continue
			}
			source := io.NopCloser(&stepReader{data: []byte(stream), step: step})
			body := &firstOutputBody{source: source, cancel: func() {}}
			body.waitForOutput()
			got, err := io.ReadAll(body)
			require.NoError(t, err)
			require.True(t, stream == string(got), "step %d changed the stream", step)
		}
	}
}

type stepReader struct {
	data []byte
	step int
}

func (r *stepReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), r.step)], r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestStreamEventHasOutput(t *testing.T) {
	for event, want := range map[string]bool{
		`{"type":"ping"}`:                              false,
		`{"type":"message_start","message":{}}`:        false,
		`{"type":"response.created"}`:                  false,
		`{"type":"response.in_progress"}`:              false,
		`{"type":"content_block_start"}`:               true,
		`{"type":"response.output_item.added"}`:        true,
		`{"type":"something.new"}`:                     true,
		`{"type":"error"}`:                             true,
		`[DONE]`:                                       true,
		`{"candidates":[]}`:                            true,
		`{"error":{"message":"x"}}`:                    true,
		`{"choices":[{"delta":{"role":"assistant"}}]}`: false,
		`{"choices":[]}`:                               false,
		`{"choices":[{"delta":{"content":"","role":"assistant","refusal":null},"finish_reason":null}]}`: false,
		`{"choices":[{"delta":{"content":"a"}}]}`:                                                       true,
		`{"choices":[{"delta":{"reasoning_content":"a"}}]}`:                                             true,
		`{"choices":[{"delta":{"tool_calls":[{"index":0}]}}]}`:                                          true,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`:                                             true,
	} {
		require.Equal(t, want, streamEventHasOutput([]byte(event)), event)
	}
}

func TestReadFailoverRequest(t *testing.T) {
	for _, tc := range []struct {
		path, body string
		high       bool
	}{
		{"/v1/responses", `{"model":"gpt-5.4","reasoning":{"effort":"xhigh"}}`, true},
		{"/v1/responses", `{"model":"gpt-5.4","reasoning":{"effort":"medium"}}`, false},
		{"/v1/responses", `{"model":"gpt-5.4"}`, false},
		{"/v1/responses", `{"model":"gpt-5.4-pro"}`, true},
		{"/v1/chat/completions", `{"model":"gpt-5.4","reasoning_effort":"high"}`, true},
		{"/v1/messages", `{"model":"claude","thinking":{"type":"enabled","budget_tokens":4000}}`, true},
		{"/v1/messages", `{"model":"claude","thinking":{"type":"adaptive"},"output_config":{"effort":"low"}}`, false},
		{"/v1/messages", `{"model":"claude","thinking":{"type":"disabled"}}`, false},
		{"/v1/messages", `{"model":"claude","messages":[{"content":"\"thinking\":{\"type\":\"enabled\"}"}]}`, false},
		{"/v1beta/models/gemini-3-pro-preview:streamGenerateContent", `{}`, true},
		{"/v1beta/models/gemini-3-pro-preview:streamGenerateContent", `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"LOW"}}}`, false},
		{"/v1beta/models/gemini-3-flash:streamGenerateContent", `{}`, false},
	} {
		body := strings.Replace(tc.body, "{", `{"stream":true,`, 1)
		if tc.body == `{}` {
			body = `{"stream":true}`
		}
		req := generationRequest(t, t.Context(), tc.path, body, nil)
		request := readFailoverRequest(req, failoverProtocol(req), []byte(body))
		require.True(t, request.stream)
		require.False(t, request.slowStart, tc.body)
		require.Equal(t, tc.high, request.highEffort, "%s %s", tc.path, tc.body)
		require.NotEmpty(t, request.model)
	}

	req := generationRequest(t, WithOpenAIImageGenerationIntent(t.Context()), "/v1/responses", ``, nil)
	require.True(t, readFailoverRequest(req, failoverProtocolResponses, []byte(`{"model":"gpt-5.4","stream":true}`)).slowStart)
	require.False(t, readFailoverRequest(req, failoverProtocolResponses, nil).stream)
	require.False(t, readFailoverRequest(req, failoverProtocolResponses, []byte(`not json`)).stream)
}

func TestFirstOutputTimeoutPingsTheClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	synctest.Test(t, func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		pool := &failoverPool{accounts: []Account{*relayTestAccount(1, "https://a.example")}}
		s := enabledTestFailover()
		s.pinger = newFailoverPinger(c, ": keepalive\n\n")
		selection, _, err := s.choose(t.Context(), pool.choice(nil))
		require.NoError(t, err)
		ctx := WithRequestFailover(t.Context(), s)
		_, err = sendWithFailover(generationRequest(t, ctx, "/v1/messages", `{"stream":true}`, nil), selection.Account, func(req *http.Request) (*http.Response, error) {
			return scriptedStream(req, nil), nil
		})
		var timeout *firstOutputTimeoutError
		require.ErrorAs(t, err, &timeout)
		require.Equal(t, strings.Repeat(": keepalive\n\n", 2), rec.Body.String(), "pings after 15 and 25 seconds")
		require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
		require.Equal(t, -1, OpenAICompactKeepaliveAdjustedWrittenSize(c), "pings must not block the switch")

		failover := firstOutputTimeoutFailover(ctx, c, selection.Account, nil, err)
		var failure *UpstreamFailoverError
		require.ErrorAs(t, failover, &failure)
		require.Equal(t, FirstOutputTimeoutReason, failure.Reason)
		require.False(t, failure.RetryableOnSameAccount)
		require.NoError(t, firstOutputTimeoutFailover(ctx, c, selection.Account, nil, io.EOF))
	})
}

func TestTransportErrorHandlersReportTheFirstOutputTimeout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	timeout := &firstOutputTimeoutError{limit: 30 * time.Second, model: "m"}
	account := relayTestAccount(1, "https://a.example")
	account.Credentials["pool_mode"] = true
	account.Credentials["pool_mode_retry_status_codes"] = []any{float64(503)}
	for name, handle := range map[string]func(c *gin.Context) error{
		"openai": func(c *gin.Context) error {
			return (&OpenAIGatewayService{}).handleOpenAIUpstreamTransportError(t.Context(), c, account, &runtimeProxyEgressError{error: timeout}, false)
		},
		"claude": func(c *gin.Context) error {
			return (&GatewayService{}).handleUpstreamTransportError(t.Context(), c, account, timeout, OpsUpstreamErrorEvent{})
		},
		"gemini": func(c *gin.Context) error {
			return (&GeminiMessagesCompatService{}).handleUpstreamTransportError(t.Context(), c, account, timeout)
		},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		var failure *UpstreamFailoverError
		require.ErrorAs(t, handle(c), &failure, name)
		require.Equal(t, FirstOutputTimeoutReason, failure.Reason, name)
		require.False(t, failure.RetryableOnSameAccount, name)
		require.False(t, c.Writer.Written(), name)
	}
}

func TestIsRelayAccountUnusable(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   bool
	}{
		{401, `{"code":"INVALID_API_KEY","message":"Invalid API key"}`, true},
		{403, `{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}`, true},
		{403, `{"error":{"code":"insufficient_user_quota","message":"x"}}`, true},
		{401, `{"error":{"message":"无效的令牌 (request id: 1)","type":"new_api_error"}}`, true},
		{402, ``, true},
		{401, `{"error":{"code":"invalid_api_key","message":"Incorrect API key provided"}}`, false},
		{401, `{"error":{"message":"Unauthorized"}}`, false},
		{403, `<html>blocked</html>`, false},
		{429, `{"error":{"message":"Too many requests"}}`, false},
		{500, `{"code":"INVALID_API_KEY"}`, false},
	} {
		require.Equal(t, tc.want, isRelayAccountUnusable(tc.status, []byte(tc.body)), "%d %s", tc.status, tc.body)
	}
}

type unusableRelayRepo struct {
	AccountRepository
	until  time.Time
	reason string
}

func (r *unusableRelayRepo) SetTempUnschedulable(_ context.Context, _ int64, until time.Time, reason string) error {
	r.until, r.reason = until, reason
	return nil
}

func TestPoolModePausesAKeyTheRelayRejects(t *testing.T) {
	account := relayTestAccount(1, "https://a.example")
	account.Credentials["pool_mode"] = true
	handle := func(settings string, status int, body string) (*unusableRelayRepo, bool) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/responses", nil)
		startRequestFailover(c, &SettingService{settingRepo: &failoverSettingRepoStub{value: settings}}, RequestFailoverOptions{})
		repo := &unusableRelayRepo{}
		stop := NewRateLimitService(repo, nil, nil, nil, nil).HandleUpstreamError(c.Request.Context(), account, status, http.Header{}, []byte(body))
		return repo, stop
	}
	const enabled = `{"enabled":true}`
	for status, body := range map[int]string{
		401: `{"code":"INVALID_API_KEY","message":"Invalid API key"}`,
		402: "",
		429: `{"error":{"message":"余额不足"}}`,
	} {
		for _, settings := range []string{"", `{"enabled":false}`} {
			repo, stop := handle(settings, status, body)
			require.False(t, stop, "status %d, settings %q", status, settings)
			require.True(t, repo.until.IsZero())
		}
		repo, stop := handle(enabled, status, body)
		require.True(t, stop, "status %d", status)
		require.Equal(t, relayAccountUnusableReason, repo.reason)
		require.WithinDuration(t, time.Now().Add(relayAccountUnusableCooldown), repo.until, time.Second)
	}

	// The relay's own account failed. The relay can pick another one.
	repo, stop := handle(enabled, 401, `{"error":{"code":"invalid_api_key","message":"Incorrect API key provided"}}`)
	require.False(t, stop)
	require.Empty(t, repo.reason)
}

func TestSendWithFailoverIgnoresOtherRequests(t *testing.T) {
	pool := &failoverPool{accounts: []Account{*relayTestAccount(1, "https://a.example")}}
	s := enabledTestFailover()
	_, _, err := s.choose(t.Context(), pool.choice(nil))
	require.NoError(t, err)
	s.RecordFailure(1, upstreamFailure(502), true)
	ctx := WithRequestFailover(t.Context(), s)

	for name, req := range map[string]*http.Request{
		"other account": generationRequest(t, ctx, "/v1/responses", `{}`, nil),
		"other path":    generationRequest(t, ctx, "/v1/models", `{}`, nil),
		"no state":      generationRequest(t, t.Context(), "/v1/responses", `{}`, nil),
	} {
		account := relayTestAccount(1, "https://a.example")
		if name == "other account" {
			account.ID = 2
		}
		_, err := sendWithFailover(req, account, func(sent *http.Request) (*http.Response, error) {
			require.Same(t, req, sent, name)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(nil))}, nil
		})
		require.NoError(t, err)
	}
}
