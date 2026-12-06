//go:build unit

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const issue1126FullInput = `[{"role":"assistant","content":"prior answer"},{"type":"reasoning","encrypted_content":"opaque-fixture","summary":[]},{"type":"function_call","call_id":"fc_done","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"fc_done","output":"already done"},{"role":"user","content":"continue"}]`

func TestIssue1126HistoryFlagMatrix(t *testing.T) {
	body := []byte(`{"model":"gpt-5.1","input":` + issue1126FullInput + `}`)
	original := string(body)
	for _, legacy := range []bool{false, true} {
		for _, optout := range []bool{false, true} {
			s := &OpenAIGatewayService{cfg: &config.Config{}}
			s.cfg.Gateway.OpenAILegacyCompatibilityMode = legacy
			s.cfg.Gateway.DisableEncryptedAgentOwnerBinding = optout
			require.Equal(t, legacy, s.openAIWSAccountReplayPayloadPortable(body))
			require.Equal(t, original, string(body), "admission never strips history")
		}
	}
}

func TestIssue1126CurrentTurnHistoryReconstruction(t *testing.T) {
	s := &OpenAIGatewayService{cfg: &config.Config{}}
	s.cfg.Gateway.OpenAILegacyCompatibilityMode = true
	h := &openAIWSAccountReplayHistory{service: s}
	h.begin([]byte(`{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"first turn"}]}`))
	h.observe("response.completed", []byte(`{"type":"response.completed","response":{"id":"resp_first","output":[{"type":"message","role":"assistant","content":"completed first turn"},{"type":"reasoning","encrypted_content":"opaque-first","summary":[]},{"type":"function_call","call_id":"fc_old","name":"lookup","arguments":"{}"}]}}`))
	h.begin([]byte(`{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_first","input":[{"type":"function_call_output","call_id":"fc_old","output":"completed-once"},{"role":"user","content":"second turn"}]}`))
	rebuilt := h.retryPayload()
	require.NotEmpty(t, rebuilt)
	require.False(t, gjson.GetBytes(rebuilt, "previous_response_id").Exists())
	require.Len(t, gjson.GetBytes(rebuilt, "input").Array(), 6)
	require.Equal(t, "opaque-first", gjson.GetBytes(rebuilt, "input.2.encrypted_content").String())
	require.Equal(t, "completed-once", gjson.GetBytes(rebuilt, "input.4.output").String())
	require.Equal(t, "second turn", gjson.GetBytes(rebuilt, "input.5.content").String())
	// No retained first-turn context: the pointer cannot establish completeness.
	pointer := &openAIWSAccountReplayHistory{service: s}
	pointer.begin([]byte(`{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_missing","input":[{"role":"user","content":"second turn"}]}`))
	require.Empty(t, pointer.retryPayload())
	h.invalidate()
	require.Empty(t, h.retryPayload(), "client cancel/session mutation closes replay")
}

func TestIssue1126FullHistoryResourceAndToolBoundaries(t *testing.T) {
	for _, input := range []string{
		`[{"type":"function_call_output","call_id":"orphan","output":"result"}]`,
		`[{"type":"function_call","call_id":"pending","name":"lookup","arguments":"{}"}]`,
		`[{"type":"item_reference","id":"item_owned"}]`,
		`[{"role":"user","content":[{"type":"input_file","file_id":"file_owned"}]}]`,
	} {
		require.False(t, openAIWSFullHistoryPayloadPortable([]byte(`{"input":`+input+`}`)))
	}
	for _, extra := range []string{`,"previous_response_id":"resp_owned"`, `,"conversation":"conv_owned"`, `,"tools":[{"type":"code_interpreter","container":"container_owned"}]`, `,"unknown_state":{"id":"owned"}`} {
		require.False(t, openAIWSFullHistoryPayloadPortable([]byte(`{"input":`+issue1126FullInput+extra+`}`)))
	}
}

func TestIssue1126HistorySourceDependencySurvivesPreviousPointer(t *testing.T) {
	for _, origin := range []string{`"conversation":"conv_owned"`, `"conversation_id":"conv_owned"`, `"tools":[{"type":"file_search","vector_store_ids":["vs_owned"]}]`} {
		t.Run(origin, func(t *testing.T) {
			s := &OpenAIGatewayService{cfg: &config.Config{}}
			s.cfg.Gateway.OpenAILegacyCompatibilityMode = true
			h := &openAIWSAccountReplayHistory{service: s}
			h.begin([]byte(`{"type":"response.create","model":"gpt-5.1",` + origin + `,"input":[{"role":"user","content":"only this turn, not the server's older history"}]}`))
			h.observe("response.completed", []byte(`{"type":"response.completed","response":{"id":"resp_first","output":[{"type":"message","role":"assistant","content":"local output does not reveal older server history"}]}}`))
			h.begin([]byte(`{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_first","input":[{"role":"user","content":"second turn"}]}`))
			require.Empty(t, h.retryPayload(), "terminal output cannot promote a server-dependent origin to complete history")
		})
	}
}
