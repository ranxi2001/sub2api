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
)

func TestSameUserDiscoveryGuards(t *testing.T) {
	const (
		model  = "fixture-model"
		task   = `{"role":"user","content":"find-demo"}`
		agent  = `{"type":"agent_message","encrypted_content":"private-opaque"}`
		call   = `{"type":"tool_search_call","call_id":"fixture-id","arguments":{"query":"demo"}}`
		result = `{"type":"tool_search_output","call_id":"fixture-id","tools":[{"type":"function","name":"demo"}]}`
	)
	body := func(items ...string) []byte {
		return []byte(fmt.Sprintf(`{"model":"fixture-model","input":[%s]}`, strings.Join(items, ",")))
	}
	for _, tc := range []string{"anchored", "wrong_anchor", "other_user", "team", "model", "requested_model", "session", "implicit", "session_conflict",
		"task", "call", "unpaired", "ws", "pointer", "disabled_at_delivery", "failed_delivery", "disabled_before_send",
		"target_conflict", "late_target", "late_link", "source_expired", "source_changed", "receipt_failed", "racing_catalog"} {
		t.Run(tc, func(t *testing.T) {
			repo := &codexPolicyMigrationRepoStub{values: map[string]string{
				SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "true",
				SettingKeyOpenAISameUserContinuationEnabled:    fmt.Sprint(tc != "disabled_at_delivery"),
			}}
			s := &OpenAIGatewayService{cfg: &config.Config{}, settingService: NewSettingService(repo, nil)}
			c, _ := newTurnStateTestContext(t, 1, "fixture-session")
			setScope := func(user, key, group int64) *APIKey {
				k := &APIKey{ID: key, UserID: user, GroupID: &group}
				c.Set("api_key", k)
				SetOpenAIHTTPResponseOwner(c, user, key)
				return k
			}
			prepare := func(ctx context.Context, payload []byte, accountID int64) (func(bool), error) {
				req, err := http.NewRequest(http.MethodPost, "https://example.invalid/v1/responses", bytes.NewReader(payload))
				require.NoError(t, err)
				c.Request = c.Request.WithContext(ctx)
				return s.prepareOpenAIAgentRecoveryAttempt(ctx, &Account{ID: accountID, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, req)
			}
			terminal := func(output string) {
				require.NoError(t, observeOpenAIAgentRecoveryOutput(c, []byte(`{"status":"completed","output":[`+output+`]}`), false))
			}
			setScope(11, 1, 1)
			ctx := s.WithOpenAIAgentMessageRecovery(t.Context(), c, body(task), "same-hash", model)
			src := openAIAgentRecoveryFromContext(ctx)
			finish, err := prepare(ctx, body(task), 1)
			require.NoError(t, err)
			if tc == "anchored" || tc == "wrong_anchor" {
				terminal(agent + "," + call)
			} else {
				terminal(call)
			}
			finish(tc != "failed_delivery")
			index, source := src.discoveryIndex("fixture-id"), src.toolKey("fixture-id")
			records := s.agentMessageRecovery.toolProofs
			if tc == "disabled_at_delivery" {
				require.NotContains(t, records, index)
				repo.values[SettingKeyOpenAISameUserContinuationEnabled] = "true"
			} else if tc != "failed_delivery" {
				require.Contains(t, records, index)
				for _, v := range []string{"private-opaque", "fixture-id", "fixture-session", "find-demo", "demo"} {
					require.NotContains(t, records[index].raw, v)
				}
			}
			key := setScope(11, 2, 2)
			input := body(task, agent, call, result)
			currentModel := model
			switch tc {
			case "other_user":
				setScope(12, 2, 2)
			case "team":
				team := int64(1)
				key.TeamID = &team
			case "session":
				c.Request.Header.Set("session_id", "other")
			case "implicit":
				c.Request.Header.Del("session_id")
			case "session_conflict":
				c.Request.Header.Set("session-id", "other")
			case "model":
				currentModel = "other"
			case "requested_model":
				input = bytes.Replace(input, []byte(model), []byte("other"), 1)
			case "wrong_anchor":
				input = bytes.Replace(input, []byte("private-opaque"), []byte("other"), 1)
			case "task":
				input = bytes.Replace(input, []byte("find-demo"), []byte("other"), 1)
			case "call":
				input = bytes.Replace(input, []byte(`"query":"demo"`), []byte(`"query":"other"`), 1)
			case "unpaired":
				input = body(task, agent, call)
			case "pointer":
				input = append([]byte(`{"previous_response_id":"fixture",`), input[1:]...)
			case "source_expired":
				records[source] = openAIToolLocalRecord{raw: records[source].raw, until: time.Now().Add(-time.Minute)}
			case "source_changed":
				records[source] = openAIToolLocalRecord{raw: "conflict", until: time.Now().Add(time.Minute)}
			}
			rebuild := func(data []byte) (context.Context, []byte, bool, error) {
				next := s.WithOpenAIAgentMessageRecovery(t.Context(), c, data, "same-hash", currentModel)
				if tc == "ws" {
					next = s.WithOpenAIWSAgentRecovery(t.Context(), c, data, "same-hash", currentModel)
				}
				if tc == "target_conflict" {
					target := openAIAgentRecoveryFromContext(next).toolKey("fixture-id")
					records[target] = openAIToolLocalRecord{raw: "conflict", until: time.Now().Add(time.Minute)}
				}
				return s.PrepareOpenAI409ReadableContinuation(next, c, data, "same-hash", currentModel)
			}
			next, clean, changed, err := rebuild(input)
			switch tc {
			case "anchored", "racing_catalog", "receipt_failed", "disabled_before_send", "late_target", "late_link":
				require.NoError(t, err)
				require.True(t, changed)
			default:
				var refusal *OpenAIAgentRecoveryError
				require.ErrorAs(t, err, &refusal)
				require.Equal(t, http.StatusConflict, refusal.HTTPStatus())
				require.False(t, changed)
				require.Equal(t, input, clean)
				return
			}
			target := openAIAgentRecoveryFromContext(next)
			require.Nil(t, target.owner)
			require.Equal(t, int64(2), target.keyID)
			require.Equal(t, int64(2), target.groupID)
			require.NotContains(t, records, target.toolKey("fixture-id"))
			switch tc {
			case "disabled_before_send":
				repo.values[SettingKeyOpenAISameUserContinuationEnabled] = "false"
			case "late_link":
				delete(records, index)
			case "late_target":
				records[target.toolKey("fixture-id")] = openAIToolLocalRecord{raw: "failed", until: time.Now().Add(time.Minute)}
			case "racing_catalog":
				// A second key passes preflight before the first key commits.
				setScope(11, 3, 3)
				other := bytes.Replace(input, []byte(`"name":"demo"`), []byte(`"name":"other"`), 1)
				rival, payload, ok, err := rebuild(other)
				require.NoError(t, err)
				require.True(t, ok)
				done, err := prepare(rival, payload, 3)
				require.NoError(t, err)
				terminal("")
				done(true)
				setScope(11, 2, 2)
			}
			finish, err = prepare(next, clean, 2)
			if tc != "anchored" && tc != "receipt_failed" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			terminal("")
			finish(tc == "anchored")
			_, _, changed, err = rebuild(input)
			if tc == "anchored" {
				require.NoError(t, err)
				require.True(t, changed)
			} else {
				require.Error(t, err)
				require.False(t, changed)
			}
		})
	}
}
