//go:build unit

package handler

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Independent handlers share only Redis. The second has no access to the
// original account. Authentication and usage persistence are fixtures.
func TestOpenAI409SameUserContinuationHTTP(t *testing.T) {
	const (
		task   = `{"role":"user","content":"Find the demo tool"}`
		call   = `{"type":"tool_search_call","call_id":"fixture-search","status":"completed","execution":"client","arguments":{"query":"demo"}}`
		result = `{"type":"tool_search_output","call_id":"fixture-search","execution":"client","tools":[{"type":"function","name":"demo","parameters":{"type":"object"}}]}`
	)
	for _, stream := range []bool{true, false} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			clients := issue805Redis(t)
			usage := &readable409UsageRepo{}
			var mu sync.Mutex
			var sent [][]byte
			var auth []string
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				sent = append(sent, body)
				auth = append(auth, r.Header.Get("Authorization"))
				n := len(sent)
				mu.Unlock()
				output := call
				if n > 1 {
					output = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"continued"}]}`
				}
				response := fmt.Sprintf(`{"id":"resp_fixture_%d","status":"completed","model":"gpt-5.1","output":[%s],"usage":{"input_tokens":5,"output_tokens":3}}`, n, output)
				if gjson.GetBytes(body, "stream").Bool() {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":%s}\n\ndata: [DONE]\n\n", response)
				} else {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, response)
				}
			}))
			defer provider.Close()
			request := func(node int, enabled bool, input string) *httptest.ResponseRecorder {
				cfg := &config.Config{RunMode: config.RunModeSimple}
				cfg.Security.URLAllowlist.AllowInsecureHTTP = true
				settings := service.NewSettingService(&issue842Settings{values: map[string]string{
					service.SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "true",
					service.SettingKeyOpenAISameUserContinuationEnabled:    fmt.Sprint(enabled),
				}}, cfg)
				account := issue715AccountsOfType(service.AccountTypeAPIKey)[node]
				account.Credentials["base_url"] = provider.URL
				h := newOpenAIResponsesFailoverTestHandlerWithUsage(t, testutil.NewRealHTTPUpstream(cfg), repository.NewGatewayCache(clients()), settings, usage, account)
				h.cfg.Security.URLAllowlist.AllowInsecureHTTP = true
				c, rec := newIssue715Context(t, fmt.Sprintf(`{"model":"gpt-5.1","stream":%t,"input":[%s]}`, stream, input))
				c.Request.Header.Set("session_id", "fixture-explicit-session")
				key := c.MustGet(string(middleware.ContextKeyAPIKey)).(*service.APIKey)
				key.UserID = key.User.ID
				key.ID += int64(node)
				key.Group.ID += int64(node)
				key.GroupID = &key.Group.ID
				h.Responses(c)
				return rec
			}
			first := request(0, true, task)
			require.Equal(t, http.StatusOK, first.Code, first.Body.String())
			require.Contains(t, first.Body.String(), "fixture-search")
			history := strings.Join([]string{task, issue715Agent, call, result}, ",")
			require.Equal(t, http.StatusConflict, request(1, false, history).Code)
			next := request(1, true, history)
			require.Equal(t, http.StatusOK, next.Code, next.Body.String())
			require.Contains(t, next.Body.String(), "continued")
			changed := strings.Replace(history, `"name":"demo"`, `"name":"altered"`, 1)
			require.Equal(t, http.StatusConflict, request(1, true, changed).Code)
			require.Equal(t, http.StatusConflict, request(0, true, changed).Code)
			require.Eventually(t, func() bool { return len(usage.snapshot()) == 2 }, 3*time.Second, 10*time.Millisecond)
			rows := usage.snapshot()
			require.Len(t, rows, 2)
			for _, row := range rows {
				require.NotNil(t, row.GroupID)
				require.Equal(t, int64(98)+row.AccountID, row.APIKeyID)
				require.Equal(t, int64(3131)+row.AccountID, *row.GroupID)
			}
			mu.Lock()
			defer mu.Unlock()
			require.Equal(t, []string{"Bearer fixture-key-1", "Bearer fixture-key-2"}, auth)
			require.Len(t, sent, 2)
			require.NotContains(t, string(sent[1]), "fixture-task-reference-715")
			require.JSONEq(t, call, gjson.GetBytes(sent[1], "input.2").Raw)
			require.JSONEq(t, result, gjson.GetBytes(sent[1], "input.3").Raw)
		})
	}
}
