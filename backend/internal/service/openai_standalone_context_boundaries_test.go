//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func TestOpenAICompactStandaloneInputBeforeNamespaceRemoval(t *testing.T) {
	for _, namespace := range []string{`"namespace"`, `"\u006eamespace"`} {
		for _, name := range []string{"ide_context", "editor_selection"} {
			for _, itemID := range []string{"", `,"id":"fco_context"`} {
				body := []byte(`{"input":[{"type":"function_call_output",` + namespace + `:"agent","name":"` + name + `","output":"fixture context"` + itemID + `}]}`)
				// A service caller without the original HTTP admission cannot
				// convert even a legacy name, nor erase its external identity.
				got, err := stripOpenAIResponsesInputNamespacesForEndpoint(body, false, true)
				require.Error(t, err)
				require.Equal(t, body, got)
				require.False(t, gjson.GetBytes(got, "input.0.call_id").Exists())
			}
		}
	}
}

func TestOpenAIReadableShadowStandaloneContextIsExternalInput(t *testing.T) {
	for _, itemID := range []string{"", `,"id":"fco_context"`} {
		external := `{"type":"function_call_output","namespace":"agent","name":"editor_selection","output":"fixture context"` + itemID + `}`
		body := []byte(`{"input":[{"role":"user","content":"fixture current task"},` + external + `]}`)
		snapshot := openAIReadableShadowCandidate(body)
		require.NotNil(t, snapshot)
		require.JSONEq(t, gjson.GetBytes(body, "input").Raw, string(snapshot.Input))
		counts, reason := inspectOpenAIWSCompletedTools(body)
		require.Empty(t, reason)
		require.Zero(t, counts.calls)
		require.Zero(t, counts.results)
		require.Zero(t, counts.pairs)
		require.False(t, ValidateFunctionCallOutputContextBytes(body).HasFunctionCallOutput)
		var decoded map[string]any
		require.NoError(t, decodeOpenAIJSONUseNumber(body, &decoded))
		require.False(t, NeedsToolContinuation(decoded))
		require.False(t, ValidateFunctionCallOutputContext(decoded).HasFunctionCallOutput)
		require.False(t, AnalyzeToolContinuationSignals(decoded).HasFunctionCallOutput)
		_, callable := openAIToolFingerprint(gjson.Parse(external))
		require.False(t, callable)
		svc := &OpenAIGatewayService{cfg: &config.Config{}}
		r := &openAIAgentRecoveryRequest{userID: 1, keyID: 2, groupID: 3, model: "fixture-model", session: "fixture-session"}
		require.NoError(t, svc.verifyOpenAIToolInputs(context.Background(), r, body))
		require.Empty(t, r.toolProofs)
		require.Empty(t, svc.agentMessageRecovery.toolProofs)
		require.Nil(t, openAIReadableShadowCandidate([]byte(`{"input":[`+external+`]}`)), "external context alone cannot establish a recoverable task")
	}
}

func TestOpenAIReadableShadowStandaloneContextCannotCompleteTool(t *testing.T) {
	const external = `{"type":"function_call_output","id":"fco_context","namespace":"agent","name":"editor_selection","output":"fixture context"}`
	for name, extra := range map[string]string{
		"orphan_result": `,{"type":"function_call_output","call_id":"fco_context","output":"fixture result"}`,
		"unpaired_call": `,{"type":"function_call","call_id":"call_fixture","name":"inspect","arguments":"{}"}`,
	} {
		t.Run(name, func(t *testing.T) {
			body := []byte(`{"input":[{"role":"user","content":"fixture current task"},` + external + extra + `]}`)
			require.Nil(t, openAIReadableShadowCandidate(body))
			_, reason := inspectOpenAIWSCompletedTools(body)
			require.Equal(t, "tool_unpaired", reason)
		})
	}
	for name, patch := range map[string]any{
		"call_id": "call_fixture", "tool_call_id": "call_fixture", "role": "developer", "content": "fixture content",
		"output": []any{}, "status": "in_progress", "encrypted_content": "fixture opaque", "call_id_null": nil,
	} {
		t.Run(name, func(t *testing.T) {
			field := name
			if name == "call_id_null" {
				field = "call_id"
			}
			mutated, err := sjson.Set(external, field, patch)
			require.NoError(t, err)
			body := []byte(`{"input":[{"role":"user","content":"fixture current task"},` + mutated + `]}`)
			require.Nil(t, openAIReadableShadowCandidate(body), "unsupported or invocation-bearing input must stay on the existing refusal path")
		})
	}
}

func TestOpenAIOAuthStandaloneMetadataProjectionFrozen(t *testing.T) {
	const external = `{"type":"function_call_output","id":"fco_context","namespace":"agent","name":"ide_context","output":"fixture active file","sequence":9007199254740993,"internal_chat_message_metadata_passthrough":{"fixture":true}}`
	for _, mutation := range []string{"intact", "source_output", "final_output", "final_identity", "final_order", "final_precision", "reintroduced_metadata"} {
		t.Run(mutation, func(t *testing.T) {
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
			c, _ := newTurnStateTestContext(t, 715, "fixture-session")
			c.Set("api_key", &APIKey{ID: 715, GroupID: int64Ptr(715)})
			body := []byte(`{"model":"gpt-6-astra","input":[` + gjson.Get(issue715OpaqueBody, "input.0").Raw + `,` + external + `,{"role":"user","content":"fixture current task"}]}`)
			original := append([]byte(nil), body...)
			ctx := svc.WithOpenAIAgentMessageRecovery(context.Background(), c, body, "fixture-session", "gpt-6-astra")
			frozen := openAIAgentRecoveryFromContext(ctx).inputDigest
			if mutation == "source_output" {
				var err error
				body, err = sjson.SetBytes(body, "input.1.output", "changed fixture context")
				require.NoError(t, err)
			}
			account := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
			next, prepared, err := svc.prepareOpenAIAgentOAuthReplayForTransport(ctx, account, body, true)
			if mutation == "source_output" {
				require.Error(t, err, "projection cannot authorize changed source input")
				return
			}
			require.NoError(t, err)
			require.Equal(t, original, body, "account projection must not mutate the original source")
			var decoded map[string]any
			require.NoError(t, decodeOpenAIJSONUseNumber(prepared, &decoded))
			var options codexOAuthTransformOptions
			openAIAgentRecoveryFromContext(next).configureCodexHistory(&options, true)
			transformed := applyCodexOAuthTransformWithOptions(decoded, options)
			require.NoError(t, transformed.Error)
			wire, err := json.Marshal(decoded)
			require.NoError(t, err)
			want, err := sjson.DeleteBytes(original, "input.1.internal_chat_message_metadata_passthrough")
			require.NoError(t, err)
			require.JSONEq(t, gjson.GetBytes(want, "input").Raw, gjson.GetBytes(wire, "input").Raw)
			require.Equal(t, "9007199254740993", gjson.GetBytes(wire, "input.1.sequence").Raw)
			require.Equal(t, frozen, openAIAgentRecoveryFromContext(next).inputDigest, "the immutable source digest must not be rebased")
			expectedWire := openAIAgentRecoveryFromContext(next).nativeInputDigest
			require.NotEqual(t, frozen, expectedWire, "only the declared metadata projection changes the native expectation")
			switch mutation {
			case "final_output":
				wire, err = sjson.SetBytes(wire, "input.1.output", "changed fixture context")
			case "final_identity":
				wire, err = sjson.SetBytes(wire, "input.1.call_id", "call_fixture")
			case "final_order":
				items := gjson.GetBytes(wire, "input").Array()
				wire, err = sjson.SetRawBytes(wire, "input", []byte("["+items[0].Raw+","+items[2].Raw+","+items[1].Raw+"]"))
			case "final_precision":
				wire, err = sjson.SetRawBytes(wire, "input.1.sequence", []byte("9007199254740992"))
			case "reintroduced_metadata":
				wire, err = sjson.SetBytes(wire, "input.1.internal_chat_message_metadata_passthrough", map[string]any{"fixture": true})
			}
			require.NoError(t, err)
			req, err := http.NewRequest(http.MethodPost, "https://native.example/v1/responses", bytes.NewReader(wire))
			require.NoError(t, err)
			finish, err := svc.prepareOpenAIAgentRecoveryAttempt(next, account, req)
			defer finish(false)
			if mutation == "intact" {
				require.NoError(t, err)
			} else {
				var refusal *OpenAIAgentRecoveryError
				require.ErrorAs(t, err, &refusal)
				require.Equal(t, "wire_changed", refusal.Reason)
			}
			require.Equal(t, expectedWire, openAIAgentRecoveryFromContext(next).nativeInputDigest)
		})
	}
}
