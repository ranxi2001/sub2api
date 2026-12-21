//go:build unit

package service

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// The search is delivered before the first encrypted agent item exists.
// A later HTTP request carries the completed pair plus an unknown old item.
func TestHTTPDiscoveryHistory(t *testing.T) {
	const (
		model   = "fixture-model"
		session = "fixture-session"
		task    = `{"role":"user","content":"Find the demo tool"}`
		call    = `{"type":"tool_search_call","call_id":"tsc_demo","execution":"client","status":"completed","arguments":{"query":"demo"}}`
		result  = `{"type":"tool_search_output","call_id":"tsc_demo","execution":"client","status":"completed","tools":[{"type":"function","name":"demo","parameters":{"type":"object","properties":{}}}]}`
		opaque  = `{"type":"agent_message","encrypted_content":"fixture-opaque"}`
	)
	for _, tc := range []string{
		"completed", "failed_write", "incomplete", "missing", "different_user", "different_key",
		"different_session", "different_group", "different_model", "different_task", "changed_call",
		"unpaired", "reissued", "changed_before_send", "failed_receipt", "different_catalog", "ws",
		"beta_off", "function_only", "previous_response", "conversation", "expired", "other_tool",
		"nonstream", "rebuild_search", "terminal_excludes", "account_conflict",
		"switch_key", "switch_group", "switch_both",
	} {
		t.Run(tc, func(t *testing.T) {
			makeBody := func(items ...string) []byte {
				return []byte(fmt.Sprintf(`{"model":"fixture-model","stream":%t,"input":[%s]}`, tc != "nonstream", strings.Join(items, ",")))
			}
			settings := &codexPolicyMigrationRepoStub{values: map[string]string{SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "true"}}
			if strings.HasPrefix(tc, "switch_") {
				settings.values[SettingKeyOpenAISameUserContinuationEnabled] = "true"
			}
			s := &OpenAIGatewayService{cfg: &config.Config{}, settingService: NewSettingService(settings, nil)}
			c, _ := newTurnStateTestContext(t, 715, session)
			c.Request.Method = http.MethodPost
			c.Request.URL.Path = "/v1/responses"
			setScope := func(user, key, group int64) {
				c.Set("api_key", &APIKey{ID: key, UserID: user, GroupID: &group})
				SetOpenAIHTTPResponseOwner(c, user, key)
			}
			setScope(715, 715, 715)
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			prepare := func(ctx context.Context, body []byte) (func(bool), error) {
				req, err := http.NewRequest(http.MethodPost, "https://example.invalid/v1/responses", bytes.NewReader(body))
				require.NoError(t, err)
				c.Request = c.Request.WithContext(ctx)
				return s.prepareOpenAIAgentRecoveryAttempt(ctx, account, req)
			}
			terminal := func(items string) {
				if tc == "nonstream" {
					require.NoError(t, observeOpenAIAgentRecoveryOutput(c, []byte(`{"status":"completed","output":[`+items+`]}`), false))
					return
				}
				require.NoError(t, observeOpenAIAgentRecoveryOutput(c, []byte(`{"type":"response.completed","response":{"status":"completed","output":[`+items+`]}}`), true))
			}
			seed := makeBody(task)
			if tc == "rebuild_search" {
				seed = makeBody(task, opaque)
			}
			deliver := func() {
				prior := s.WithOpenAIAgentMessageRecovery(context.Background(), c, seed, session, model)
				prior, prepared, rebuilt, err := s.PrepareOpenAI409ReadableContinuation(prior, c, seed, session, model)
				require.NoError(t, err)
				require.Equal(t, tc == "rebuild_search", rebuilt)
				finish, err := prepare(prior, prepared)
				require.NoError(t, err)
				if tc == "incomplete" || tc == "terminal_excludes" {
					require.NoError(t, observeOpenAIAgentRecoveryOutput(c, []byte(`{"type":"response.output_item.done","item":`+call+`}`), true))
					if tc == "terminal_excludes" {
						terminal(`{"type":"message","role":"assistant","content":"done"}`)
					}
				} else if tc == "other_tool" {
					terminal(`{"type":"function_call","name":"demo","call_id":"tsc_demo","arguments":"{}"}`)
				} else {
					terminal(call)
				}
				finish(tc != "failed_write")
				if tc == "completed" {
					raw, readErr := s.toolProofGet(prior, openAIAgentRecoveryFromContext(prior).toolKey("tsc_demo"))
					require.NoError(t, readErr)
					require.True(t, gjson.Get(raw, "search").Bool(), "completed HTTP search did not retain its proof")
					for _, secret := range []string{"Find the demo tool", "tsc_demo", "fixture-session", "fixture-opaque"} {
						require.NotContains(t, raw, secret)
					}
				}
			}
			if tc != "missing" {
				deliver()
			}
			body := makeBody(task, opaque, call, result)
			currentSession, currentModel := session, model
			switch tc {
			case "switch_both":
				setScope(715, 716, 716)
			case "different_key", "switch_key":
				setScope(715, 716, 715)
			case "different_user":
				setScope(716, 715, 715)
			case "different_group", "switch_group":
				setScope(715, 715, 716)
			case "different_session":
				currentSession += "-other"
			case "different_model":
				currentModel += "-other"
			case "different_task":
				body = makeBody(`{"role":"user","content":"unrelated"}`, opaque, call, result)
			case "changed_call":
				body = makeBody(task, opaque, strings.Replace(call, `"query":"demo"`, `"query":"other"`, 1), result)
			case "previous_response", "conversation":
				field := "previous_response_id"
				if tc == "conversation" {
					field = "conversation"
				}
				body = []byte(`{"` + field + `":"fixture",` + string(body[1:]))
			case "expired":
				for key, record := range s.agentMessageRecovery.toolProofs {
					record.until = time.Now().Add(-time.Minute)
					s.agentMessageRecovery.toolProofs[key] = record
				}
			case "account_conflict":
				r := openAIAgentRecoveryFromContext(s.WithOpenAIAgentMessageRecovery(context.Background(), c, body, session, model))
				require.Len(t, r.keys, 1)
				s.agentMessageRecovery.bindings = map[[32]byte]openAIAgentRecoveryBinding{r.keys[0]: {conflicted: true, expiresAt: time.Now().Add(time.Minute)}}
			case "unpaired":
				body = makeBody(task, opaque, call)
			case "reissued":
				deliver()
			case "beta_off":
				settings.values[SettingKeyOpenAI409OmitEncryptedHistoryEnabled] = "false"
			case "function_only":
				body = makeBody(task, opaque, `{"type":"function_call","name":"demo","call_id":"call_plain","arguments":"{}"}`, `{"type":"function_call_output","call_id":"call_plain","output":"done"}`)
			}
			rebuild := func(b []byte) (context.Context, []byte, bool, error) {
				ctx := s.WithOpenAIAgentMessageRecovery(context.Background(), c, b, currentSession, currentModel)
				if tc == "ws" {
					ctx = s.WithOpenAIWSAgentRecovery(context.Background(), c, b, currentSession, currentModel)
				}
				return s.PrepareOpenAI409ReadableContinuation(ctx, c, b, currentSession, currentModel)
			}
			next, clean, changed, err := rebuild(body)
			switch tc {
			case "beta_off":
				require.NoError(t, err)
				require.False(t, changed)
				require.Equal(t, body, clean)
				return
			case "switch_key", "switch_group", "switch_both", "completed", "nonstream", "rebuild_search", "different_catalog", "changed_before_send", "failed_receipt", "function_only":
				require.NoError(t, err)
				require.True(t, changed)
			default:
				var recovery *OpenAIAgentRecoveryError
				require.ErrorAs(t, err, &recovery)
				require.Equal(t, 409, recovery.HTTPStatus())
				require.False(t, changed)
				require.Equal(t, body, clean)
				if tc == "account_conflict" {
					require.Contains(t, recovery.ClientMessage(), "conflicting compatible owners")
				}
				if tc == "missing" || tc == "failed_write" {
					require.Equal(t, "encrypted_agent_recovery_owner_conflict", recovery.ClientCode())
					require.Contains(t, recovery.ClientMessage(), "tool history")
				}
				return
			}
			require.NotContains(t, string(clean), "fixture-opaque")
			if tc == "function_only" {
				return
			}
			require.JSONEq(t, call, gjson.GetBytes(clean, "input.2").Raw)
			require.JSONEq(t, result, gjson.GetBytes(clean, "input.3").Raw)
			if tc == "changed_before_send" {
				deliver()
			}
			finish, err := prepare(next, clean)
			if tc == "changed_before_send" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			terminal("")
			finish(tc != "failed_receipt")
			later := makeBody(task, opaque, call, result, `{"role":"user","content":"Continue"}`)
			if tc == "different_catalog" {
				later = bytes.Replace(later, []byte(`"name":"demo"`), []byte(`"name":"other"`), 1)
			}
			again, body2, rebuilt, err := rebuild(later)
			if tc == "different_catalog" || tc == "failed_receipt" {
				require.Error(t, err)
				require.False(t, rebuilt)
				return
			}
			require.NoError(t, err)
			require.True(t, rebuilt)
			finish, err = prepare(again, body2)
			require.NoError(t, err)
			finish(false)
		})
	}
}
