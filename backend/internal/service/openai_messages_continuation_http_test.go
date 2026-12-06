package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Both ingress and upstream use real HTTP. Only account selection/auth are
// fixtures; conversion, continuation recovery and response parsing are real.
type continuationHTTPUpstream struct {
	HTTPUpstream
	client *http.Client
}

func (u *continuationHTTPUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return u.client.Do(req)
}

type continuationHTTPFixture struct {
	svc     *OpenAIGatewayService
	account *Account
	server  *httptest.Server
	mu      sync.Mutex
	bodies  [][]byte
}

const continuationHTTPKey = "continuation-http-session"

func newContinuationHTTPFixture(t *testing.T, respond func(http.ResponseWriter, []byte, int)) *continuationHTTPFixture {
	t.Helper()
	f := &continuationHTTPFixture{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected upstream route", http.StatusNotFound)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read upstream body: %v", err)
			http.Error(w, "read body", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		n := len(f.bodies)
		f.mu.Unlock()
		respond(w, body, n)
	}))
	t.Cleanup(upstream.Close)
	f.svc = &OpenAIGatewayService{
		cfg: &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{
			Enabled: false, AllowInsecureHTTP: true,
		}}},
		httpUpstream: &continuationHTTPUpstream{client: upstream.Client()},
	}
	f.account = &Account{
		ID:          1178,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 2,
		Credentials: map[string]any{"api_key": "synthetic-key", "base_url": upstream.URL + "/v1"},
	}
	router := gin.New()
	router.POST("/v1/messages", func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			writeAnthropicError(c, http.StatusBadRequest, "invalid_request_error", "read body")
			return
		}
		_, err = f.svc.ForwardAsAnthropic(c.Request.Context(), c, f.account, body, continuationHTTPKey, "gpt-5.3-codex")
		if err != nil && !c.Writer.Written() {
			writeAnthropicError(c, http.StatusBadGateway, "api_error", "gateway forward failed")
		}
	})
	f.server = httptest.NewServer(router)
	t.Cleanup(f.server.Close)
	return f
}

func (f *continuationHTTPFixture) captured() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.bodies...)
}

type continuationHTTPReply struct {
	status int
	body   []byte
	err    error
}

func (f *continuationHTTPFixture) post(body []byte) continuationHTTPReply {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(f.server.URL+"/v1/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		return continuationHTTPReply{err: err}
	}
	data, err := io.ReadAll(resp.Body)
	if closeErr := resp.Body.Close(); err == nil {
		err = closeErr
	}
	return continuationHTTPReply{status: resp.StatusCode, body: data, err: err}
}

func continuationHTTPCompleted(w http.ResponseWriter, id string) {
	resp := openAICompatSSECompletedResponse(id, "gpt-5.3-codex")
	defer func() { _ = resp.Body.Close() }() // Fixture body is an io.NopCloser.
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.Copy(w, resp.Body)
}

// 19 messages: the early text and paired parallel tool calls are entirely
// outside the normal 12-message tail. Expected input is spelled out independently.
func continuationHTTPLongHistory(t *testing.T, last string) ([]byte, []string) {
	t.Helper()
	messages := []json.RawMessage{
		json.RawMessage(`{"role":"user","content":"early-key-fact"}`),
		json.RawMessage(`{"role":"assistant","content":[{"type":"tool_use","id":"call_early_a","name":"lookup","input":{"q":"alpha"}},{"type":"tool_use","id":"call_early_b","name":"lookup","input":{"q":"beta"}}]}`),
		json.RawMessage(`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_early_a","content":"early-result-alpha"},{"type":"tool_result","tool_use_id":"call_early_b","content":"early-result-beta"},{"type":"text","text":"early-tool-followup"}]}`),
	}
	texts := []string{"early-key-fact", "early-tool-followup"}
	for i := 0; i < 15; i++ {
		role := "assistant"
		if i%2 == 1 {
			role = "user"
		}
		text := fmt.Sprintf("history-%02d", i)
		msg, err := json.Marshal(map[string]string{"role": role, "content": text})
		require.NoError(t, err)
		messages = append(messages, msg)
		texts = append(texts, text)
	}
	msg, err := json.Marshal(map[string]string{"role": "user", "content": last})
	require.NoError(t, err)
	messages = append(messages, msg)
	texts = append(texts, last)
	body, err := json.Marshal(map[string]any{
		"model": "claude-sonnet-4-5", "max_tokens": 32, "stream": false,
		"messages": messages,
		"tools":    []json.RawMessage{json.RawMessage(`{"name":"lookup","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}`)},
	})
	require.NoError(t, err)
	return body, texts
}

func requireContinuationHTTPFullHistory(t *testing.T, body []byte, texts []string) {
	t.Helper()
	require.False(t, gjson.GetBytes(body, "previous_response_id").Exists())
	items := gjson.GetBytes(body, "input").Array()
	require.Len(t, items, 23, "19 messages plus three extra tool items and todo guard")
	require.Equal(t, "developer", items[0].Get("role").String())
	require.Contains(t, items[0].Get("content.0.text").String(), "<sub2api-claude-code-todo-guard>")
	var gotTexts []string
	for _, item := range items[1:] {
		if item.Get("type").String() == "message" {
			gotTexts = append(gotTexts, item.Get("content.0.text").String())
		}
	}
	require.Equal(t, texts, gotTexts, "all historical text must retain its order")
	for i, suffix := range []string{"a", "b"} {
		call, output := items[2+i], items[4+i]
		require.Equal(t, "function_call", call.Get("type").String())
		require.Equal(t, "call_early_"+suffix, call.Get("call_id").String())
		require.Equal(t, "lookup", call.Get("name").String())
		query := []string{"alpha", "beta"}[i]
		require.JSONEq(t, `{"q":"`+query+`"}`, call.Get("arguments").String())
		require.Equal(t, "function_call_output", output.Get("type").String())
		require.Equal(t, call.Get("call_id").String(), output.Get("call_id").String())
		require.Equal(t, "early-result-"+query, output.Get("output").String())
	}
	require.Equal(t, "lookup", gjson.GetBytes(body, "tools.0.name").String())
}

func TestForwardAsAnthropicHTTP_AnchorLossReplaysCompleteHistory(t *testing.T) {
	positives := []string{
		"The previous response is unavailable for continuation. Resend the complete conversation context.",
		"previous response is no longer available",
		"the previous response has expired",
		"previous response not found",
		"the previous response cannot be found",
		"the previous response does not exist",
		"previous_response_not_found",
	}
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound} {
		for _, message := range positives {
			t.Run(fmt.Sprintf("%d/%s", status, message), func(t *testing.T) {
				f := newContinuationHTTPFixture(t, func(w http.ResponseWriter, _ []byte, n int) {
					if n == 1 {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(status)
						_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": message}})
						return
					}
					continuationHTTPCompleted(w, "resp_recovered")
				})
				f.svc.bindOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey, "resp_lost")
				body, texts := continuationHTTPLongHistory(t, "latest-user-turn")
				reply := f.post(body)
				require.NoError(t, reply.err)
				require.Equal(t, http.StatusOK, reply.status, string(reply.body))
				require.Equal(t, "message", gjson.GetBytes(reply.body, "type").String())
				require.Equal(t, "ok", gjson.GetBytes(reply.body, "content.0.text").String())
				bodies := f.captured()
				require.Len(t, bodies, 2)
				require.Equal(t, "resp_lost", gjson.GetBytes(bodies[0], "previous_response_id").String())
				require.Equal(t, int64(2), gjson.GetBytes(bodies[0], "input.#").Int(), "initial continuation contains only guard and latest turn")
				requireContinuationHTTPFullHistory(t, bodies[1], texts)
			})
		}
	}
}

func TestForwardAsAnthropicHTTP_UnrelatedErrorsKeepBinding(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"ToolDefinitionMissing", `{"error":{"message":"The previous response contains a tool call whose definition is missing"}}`},
		{"AnchorMissingToolDefinition", `{"error":{"message":"The previous response is missing a tool definition."}}`},
		{"SplitJSONFields", `{"error":{"message":"The requested model is unavailable"},"context":"previous response"}`},
		{"SameMessageDifferentSubject", `{"error":{"message":"The previous response contains context; the requested model is unavailable."}}`},
		{"ObjectMessageFields", `{"error":{"message":{"subject":"previous response","detail":"unavailable"}}}`},
		{"EncodedJSONMessage", `{"error":{"message":"{\"error\":{\"message\":\"The requested model is unavailable\"},\"context\":\"previous response\"}"}}`},
		{"UnsupportedSplitJSONFields", `{"error":{"message":"The requested model is not supported"},"context":{"parameter":"previous_response_id"}}`},
		{"UnsupportedModelSameMessage", `{"error":{"message":"The requested model is not supported when previous_response_id is provided."}}`},
		{"UnsupportedToolSameMessage", `{"error":{"message":"previous_response_id contains a tool call whose tool is not supported."}}`},
		{"UnsupportedModelSubject", `{"error":{"message":"The model referenced by previous_response_id is not supported."}}`},
		{"UnsupportedToolSubject", `{"error":{"message":"The tool in previous_response_id is not supported."}}`},
		{"UnsupportedOtherParameter", `{"error":{"message":"Unsupported parameter: tools; previous_response_id is valid."}}`},
		{"UnsupportedObjectMessage", `{"error":{"message":{"subject":"previous_response_id","detail":"not supported"}}}`},
		{"ObjectCode", `{"error":{"code":{"value":"previous_response_not_found"},"message":"Continuation rejected"}}`},
		{"ErrorStringModel", `{"error":"The model referenced by previous_response_id is not supported."}`},
		{"ErrorStringTool", `{"error":"The previous response contains a tool call whose definition is missing."}`},
		{"ErrorStringUnsupportedTool", `{"error":"The tool in previous_response_id is not supported."}`},
		{"ErrorStringSplitFields", `{"error":"The requested model is not supported","context":{"parameter":"previous_response_id"}}`},
		{"ErrorStringIgnoresOuterCode", `{"error":"The requested model is not supported","code":"previous_response_not_found","message":"previous_response_id is not supported"}`},
		{"EncodedErrorStringModel", `{"error":"{\"error\":\"The model referenced by previous_response_id is not supported.\"}"}`},
		{"EncodedErrorStringTool", `{"error":"{\"error\":\"The tool in previous_response_id is not supported.\"}"}`},
		{"EncodedStringModel", `{"error":"\"The model referenced by previous_response_id is not supported.\""}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newContinuationHTTPFixture(t, func(w http.ResponseWriter, _ []byte, n int) {
				if n > 1 {
					continuationHTTPCompleted(w, "resp_unexpected_replay")
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, tc.body)
			})
			f.svc.bindOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey, "resp_valid")
			reply := f.post([]byte(`{"model":"claude-sonnet-4-5","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":false}`))
			require.NoError(t, reply.err)
			require.Equal(t, http.StatusBadRequest, reply.status, string(reply.body))
			require.Equal(t, "error", gjson.GetBytes(reply.body, "type").String())
			bodies := f.captured()
			require.Len(t, bodies, 1, "unrelated errors must not replay the POST")
			require.Equal(t, "resp_valid", gjson.GetBytes(bodies[0], "previous_response_id").String())
			require.Equal(t, "resp_valid", f.svc.getOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey))
		})
	}
}

func TestForwardAsAnthropicHTTP_AnchorLossErrorFormats(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"StructuredCode", `{"error":{"code":"previous_response_not_found","message":"Continuation rejected"}}`},
		{"NestedMessage", `{"error":{"message":"{\"error\":{\"message\":\"The previous response is unavailable for continuation. Resend the complete conversation context.\"}}"}}`},
		{"NullCode", `{"error":{"code":null,"message":"The previous response is unavailable for continuation."}}`},
		{"NullMessage", `{"error":{"code":"previous_response_not_found","message":null}}`},
		{"NestedNullCode", `{"error":{"code":null,"message":"{\"error\":{\"code\":\"previous_response_not_found\",\"message\":\"Continuation rejected\"}}"}}`},
		{"PlainText", "The previous response is unavailable for continuation. Resend the complete conversation context."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newContinuationHTTPFixture(t, func(w http.ResponseWriter, _ []byte, n int) {
				if n == 1 {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, tc.body)
					return
				}
				continuationHTTPCompleted(w, "resp_format_recovered")
			})
			f.svc.bindOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey, "resp_lost")
			body, texts := continuationHTTPLongHistory(t, "latest-user-turn")
			reply := f.post(body)
			require.NoError(t, reply.err)
			require.Equal(t, http.StatusOK, reply.status, string(reply.body))
			bodies := f.captured()
			require.Len(t, bodies, 2)
			require.Equal(t, "resp_lost", gjson.GetBytes(bodies[0], "previous_response_id").String())
			requireContinuationHTTPFullHistory(t, bodies[1], texts)
		})
	}
}

func TestForwardAsAnthropicHTTP_NestedAnchorLossCodeReplaysCompleteHistory(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f := newContinuationHTTPFixture(t, func(w http.ResponseWriter, _ []byte, n int) {
				if n == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					_, _ = io.WriteString(w, `{"error":{"message":"{\"error\":{\"code\":\"previous_response_not_found\",\"message\":\"Continuation rejected\"}}"}}`)
					return
				}
				continuationHTTPCompleted(w, "resp_nested_code_recovered")
			})
			f.svc.bindOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey, "resp_lost")
			body, texts := continuationHTTPLongHistory(t, "latest-user-turn")
			reply := f.post(body)
			require.NoError(t, reply.err)
			require.Equal(t, http.StatusOK, reply.status, string(reply.body))
			require.Equal(t, "ok", gjson.GetBytes(reply.body, "content.0.text").String())
			bodies := f.captured()
			require.Len(t, bodies, 2)
			require.Equal(t, "resp_lost", gjson.GetBytes(bodies[0], "previous_response_id").String())
			requireContinuationHTTPFullHistory(t, bodies[1], texts)
		})
	}
}

func TestForwardAsAnthropicHTTP_UnsupportedContinuationWording(t *testing.T) {
	for _, message := range []string{
		"Unsupported parameter: 'previous_response_id'.",
		"Unsupported parameter: 'previous_response_id' is not supported with this model.",
		"previous_response_id is not supported",
		"The parameter 'previous_response_id' is not supported by this provider.",
		"previous_response_id is only supported on Responses WebSocket v2",
		"previous_response_id is not available for this user",
		"previous_response_id requires an OpenAI API-key account for HTTP requests",
	} {
		t.Run(message, func(t *testing.T) {
			f := newContinuationHTTPFixture(t, func(w http.ResponseWriter, _ []byte, n int) {
				if n == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": message}})
					return
				}
				continuationHTTPCompleted(w, "resp_unsupported_recovered")
			})
			f.svc.bindOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey, "resp_unsupported")
			body, texts := continuationHTTPLongHistory(t, "latest-user-turn")
			reply := f.post(body)
			require.NoError(t, reply.err)
			require.Equal(t, http.StatusOK, reply.status, string(reply.body))
			bodies := f.captured()
			require.Len(t, bodies, 2)
			require.Equal(t, "resp_unsupported", gjson.GetBytes(bodies[0], "previous_response_id").String())
			requireContinuationHTTPFullHistory(t, bodies[1], texts)
			require.True(t, f.svc.isOpenAICompatSessionContinuationDisabled(context.Background(), nil, f.account, continuationHTTPKey))
		})
	}
}

func TestForwardAsAnthropicHTTP_ErrorStringContinuation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		disabled bool
	}{
		{"Unsupported", `{"error":"previous_response_id is not supported"}`, true},
		{"EncodedUnsupported", `{"error":"{\"error\":\"previous_response_id is not supported\"}"}`, true},
		{"EncodedStringUnsupported", `{"error":"\"previous_response_id is not supported\""}`, true},
		{"EncodedBodyUnsupported", `"{\"error\":\"previous_response_id is not supported\"}"`, true},
		{"EncodedEnvelopeCode", `{"error":"{\"error\":{\"code\":\"previous_response_not_found\",\"message\":\"Continuation rejected\"}}"}`, false},
		{"AnchorUnavailable", `{"error":"The previous response is unavailable for continuation."}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newContinuationHTTPFixture(t, func(w http.ResponseWriter, _ []byte, n int) {
				if n == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, tc.body)
					return
				}
				continuationHTTPCompleted(w, "resp_string_recovered")
			})
			f.svc.bindOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey, "resp_lost")
			body, texts := continuationHTTPLongHistory(t, "latest-user-turn")
			reply := f.post(body)
			require.NoError(t, reply.err)
			require.Equal(t, http.StatusOK, reply.status, string(reply.body))
			require.Equal(t, "ok", gjson.GetBytes(reply.body, "content.0.text").String())
			bodies := f.captured()
			require.Len(t, bodies, 2)
			require.Equal(t, "resp_lost", gjson.GetBytes(bodies[0], "previous_response_id").String())
			requireContinuationHTTPFullHistory(t, bodies[1], texts)
			require.Equal(t, tc.disabled, f.svc.isOpenAICompatSessionContinuationDisabled(context.Background(), nil, f.account, continuationHTTPKey))
		})
	}
}

func TestForwardAsAnthropicHTTP_DefaultReplayGuardStillTrims(t *testing.T) {
	f := newContinuationHTTPFixture(t, func(w http.ResponseWriter, _ []byte, _ int) {
		continuationHTTPCompleted(w, "resp_default")
	})
	body, texts := continuationHTTPLongHistory(t, "latest-user-turn")
	reply := f.post(body)
	require.NoError(t, reply.err)
	require.Equal(t, http.StatusOK, reply.status, string(reply.body))
	bodies := f.captured()
	require.Len(t, bodies, 1)
	require.False(t, gjson.GetBytes(bodies[0], "previous_response_id").Exists())
	items := gjson.GetBytes(bodies[0], "input").Array()
	require.Len(t, items, 13, "default guard keeps 12 messages plus todo guard")
	var got []string
	for _, item := range items[1:] {
		got = append(got, item.Get("content.0.text").String())
	}
	require.Equal(t, texts[len(texts)-12:], got)
	require.NotContains(t, string(bodies[0]), "early-key-fact")
	require.NotContains(t, string(bodies[0]), "call_early_")
}

type continuationHTTPAdmissionRepo struct {
	AccountRepository
	account *Account
	reads   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (r *continuationHTTPAdmissionRepo) GetOpenAITurnAdmission(ctx context.Context, _ int64) (*Account, *Account, error) {
	if r.reads.Add(1) == 2 {
		close(r.entered)
		select {
		case <-r.release:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	return cloneOpenAITurnAdmissionAccount(r.account), nil, nil
}

func TestForwardAsAnthropicHTTP_RecoveryOnceDespiteConcurrentRebinding(t *testing.T) {
	f := newContinuationHTTPFixture(t, func(w http.ResponseWriter, body []byte, _ int) {
		if strings.Contains(string(body), "turn-B") {
			continuationHTTPCompleted(w, "resp_concurrent")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"The previous response is unavailable for continuation. Resend the complete conversation context."}}`)
	})
	repo := &continuationHTTPAdmissionRepo{account: f.account, entered: make(chan struct{}), release: make(chan struct{})}
	f.svc.accountRepo = repo
	var once sync.Once
	release := func() { once.Do(func() { close(repo.release) }) }
	defer release()
	f.svc.bindOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey, "resp_lost")
	bodyA, texts := continuationHTTPLongHistory(t, "turn-A")
	done := make(chan continuationHTTPReply, 1)
	go func() { done <- f.post(bodyA) }()
	select {
	case <-repo.entered:
	case reply := <-done:
		t.Fatalf("request A did not reach recovery admission: status=%d err=%v body=%s", reply.status, reply.err, reply.body)
	case <-time.After(2 * time.Second):
		t.Fatal("request A did not reach recovery admission")
	}
	require.Empty(t, f.svc.getOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey), "A has cleared the old shared binding")
	replyB := f.post([]byte(`{"model":"claude-sonnet-4-5","max_tokens":32,"messages":[{"role":"user","content":"turn-B"}],"stream":false}`))
	require.NoError(t, replyB.err)
	require.Equal(t, http.StatusOK, replyB.status, string(replyB.body))
	require.Equal(t, "resp_concurrent", f.svc.getOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey))
	release()
	var replyA continuationHTTPReply
	select {
	case replyA = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("request A exceeded its recovery bound")
	}
	require.NoError(t, replyA.err)
	require.Equal(t, http.StatusBadRequest, replyA.status, string(replyA.body))
	require.Equal(t, "error", gjson.GetBytes(replyA.body, "type").String())
	bodies := f.captured()
	require.Len(t, bodies, 3, "A sends exactly twice; concurrent B sends once")
	require.Equal(t, "resp_lost", gjson.GetBytes(bodies[0], "previous_response_id").String())
	require.Contains(t, string(bodies[1]), "turn-B")
	requireContinuationHTTPFullHistory(t, bodies[2], texts)
	require.Equal(t, "resp_concurrent", f.svc.getOpenAICompatSessionResponseID(context.Background(), nil, f.account, continuationHTTPKey), "failed recovery must preserve B's new binding")
}
