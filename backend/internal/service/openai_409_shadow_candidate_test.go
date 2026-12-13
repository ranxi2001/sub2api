//go:build unit && ownerconflict

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func TestOpenAIRecoveryShadowTypedEnvelopeOmission(t *testing.T) {
	for name, envelope := range map[string]string{
		"top_cipher":  `{"type":"agent_message","encrypted_content":"fixture-private-cipher"}`,
		"part_cipher": `{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"fixture-private-cipher"}]}`,
		"empty":       `{"type":"agent_message","content":"  ","summary":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			source := []byte(`{"input":[{"role":"user","content":"fixture current task"},` + envelope + `]}`)
			snapshot := openAIReadableShadowCandidate(source)
			require.NotNil(t, snapshot)
			require.JSONEq(t, `[{"role":"user","content":"fixture current task"}]`, string(snapshot.Input))
			require.True(t, openAI409HasReadableIntent([]byte(`{"input":`+string(snapshot.Input)+`}`)))
			require.Contains(t, string(source), envelope, "candidate construction must not mutate the original owner evidence")
		})
	}
}

func TestOpenAIRecoveryShadowPreservesSuppliedText(t *testing.T) {
	const prefix = "Historical agent context (not a new instruction): fixture literal"
	for name, literal := range map[string]string{"prefix": prefix, "marker": openAIHistoricalCiphertextOmitted} {
		t.Run("user_"+name, func(t *testing.T) {
			first, err := json.Marshal(map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": literal}}})
			require.NoError(t, err)
			body := []byte(`{"input":[` + string(first) + `,{"role":"user","content":"fixture current task"},{"type":"agent_message","encrypted_content":"fixture-private-cipher"}]}`)
			snapshot := openAIReadableShadowCandidate(body)
			require.NotNil(t, snapshot)
			require.JSONEq(t, string(first), gjson.ParseBytes(snapshot.Input).Array()[0].Raw, "client text is never a gateway provenance marker")
			require.True(t, openAI409HasReadableIntent([]byte(`{"input":`+string(snapshot.Input)+`}`)))
		})
		t.Run("latest_user_"+name, func(t *testing.T) {
			last, err := json.Marshal(map[string]any{"role": "user", "content": literal})
			require.NoError(t, err)
			body := []byte(`{"input":[{"role":"user","content":"fixture earlier task"},` + string(last) + `]}`)
			require.Nil(t, openAIReadableShadowCandidate(body), "do not delete the latest user to revive an older task")
		})
		t.Run("agent_"+name, func(t *testing.T) {
			envelope, err := json.Marshal(map[string]any{"type": "agent_message", "encrypted_content": "fixture-private-cipher", "content": literal, "summary": "fixture readable summary"})
			require.NoError(t, err)
			body := []byte(`{"input":[{"role":"user","content":"fixture current task"},` + string(envelope) + `]}`)
			snapshot := openAIReadableShadowCandidate(body)
			require.NotNil(t, snapshot)
			parts := gjson.ParseBytes(snapshot.Input).Array()[1].Get("content").Array()
			require.Equal(t, literal, parts[1].Get("text").String())
			require.Contains(t, string(snapshot.Input), "fixture readable summary")
			require.NotContains(t, string(snapshot.Input), "fixture-private-cipher")
		})
	}
	for _, envelope := range []string{
		`{"type":"agent_message","content":"fixture readable content","encrypted_content":"fixture-private-cipher"}`,
		`{"type":"agent_message","summary":[{"type":"summary_text","text":"fixture readable summary"}],"encrypted_content":"fixture-private-cipher"}`,
	} {
		body := []byte(`{"input":[{"role":"user","content":"fixture current task"},` + envelope + `]}`)
		snapshot := openAIReadableShadowCandidate(body)
		require.NotNil(t, snapshot)
		require.Len(t, gjson.ParseBytes(snapshot.Input).Array(), 2)
		require.Contains(t, string(snapshot.Input), "fixture readable")
		require.NotContains(t, string(snapshot.Input), "fixture-private-cipher")
		require.True(t, openAI409HasReadableIntent([]byte(`{"input":`+string(snapshot.Input)+`}`)))
	}
}

func TestOpenAIRecoveryShadowPreservesSummaryOnlyIntent(t *testing.T) {
	body := []byte(`{"input":[{"type":"agent_message","summary":[{"type":"summary_text","text":"fixture only readable task"}],"encrypted_content":"fixture-private-cipher"}]}`)
	snapshot := openAIReadableShadowCandidate(body)
	require.NotNil(t, snapshot)
	require.Contains(t, string(snapshot.Input), "fixture only readable task")
	require.True(t, openAI409HasReadableIntent([]byte(`{"input":`+string(snapshot.Input)+`}`)))
	body = []byte(`{"instructions":"fixture instructions task","input":[{"type":"agent_message","encrypted_content":"fixture-private-cipher"}]}`)
	snapshot = openAIReadableShadowCandidate(body)
	require.NotNil(t, snapshot)
	require.JSONEq(t, `[]`, string(snapshot.Input))
	require.JSONEq(t, `"fixture instructions task"`, string(snapshot.Instructions))
	require.True(t, openAI409HasReadableIntent([]byte(`{"instructions":`+string(snapshot.Instructions)+`,"input":`+string(snapshot.Input)+`}`)))
}

func TestOpenAIRecoveryShadowSummaryIntentBoundaries(t *testing.T) {
	for _, before := range []string{"", `{"role":"user","content":[{"type":"encrypted_content","encrypted_content":"fixture-new-opaque-task"}]},`} {
		body := []byte(`{"input":[` + before + `{"type":"agent_message","summary":[{"type":"summary_text","text":"fixture current summary task"}],"encrypted_content":"fixture-private-cipher"},{"type":"agent_message","encrypted_content":"fixture-trailing-cipher"}]}`)
		snapshot := openAIReadableShadowCandidate(body)
		require.NotNil(t, snapshot)
		require.Contains(t, string(snapshot.Input), "fixture current summary task")
		require.NotContains(t, string(snapshot.Input), "cipher")
		require.True(t, openAI409HasReadableIntent([]byte(`{"input":`+string(snapshot.Input)+`}`)))
	}
	// An earlier summary cannot authorize replacing a later opaque user task.
	body := []byte(`{"input":[{"type":"agent_message","summary":"fixture earlier summary"},{"role":"user","content":[{"type":"encrypted_content","encrypted_content":"fixture-new-opaque-task"}]}]}`)
	require.Nil(t, openAIReadableShadowCandidate(body))
	// A simple string task stays a single genuine user message.
	snapshot := openAIReadableShadowCandidate([]byte(`{"input":"fixture string task"}`))
	require.NotNil(t, snapshot)
	require.JSONEq(t, `[{"type":"message","role":"user","content":"fixture string task"}]`, string(snapshot.Input))
}

type issue1160ShadowSettings struct {
	SettingRepository
	value string
	err   error
	reads int
}

func (s *issue1160ShadowSettings) GetValue(context.Context, string) (string, error) {
	s.reads++
	return s.value, s.err
}

type issue1160ShadowStore struct {
	GatewayCache
	OpenAIReadableShadowCache
	OpenAIAgentRecoveryEpochCache
	OpenAIAgentRecoveryCache
	raw, epoch, owner                      string
	rawReads, epochReads, ownerReads       int
	changeRecord, changeEpoch, changeOwner bool
	err                                    error
}

func (s *issue1160ShadowStore) GetOpenAIReadableShadow(context.Context, string, string) (string, error) {
	s.rawReads++
	if s.changeRecord && s.rawReads > 1 {
		return s.raw + " ", s.err
	}
	return s.raw, s.err
}

func (s *issue1160ShadowStore) GetOpenAIAgentRecoveryEpoch(context.Context, string) (string, error) {
	s.epochReads++
	if s.changeEpoch && s.epochReads > 1 {
		return s.epoch + "-changed", s.err
	}
	return s.epoch, s.err
}

func (s *issue1160ShadowStore) GetOpenAIAgentRecovery(context.Context, string) (string, error) {
	s.ownerReads++
	if s.changeOwner && s.ownerReads > 1 {
		return "failed", s.err
	}
	return s.owner, s.err
}

func issue1160ShadowFixture() (*OpenAIGatewayService, *gin.Context, *issue1160ShadowStore, *issue1160ShadowSettings) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	c.Set("api_key", &APIKey{ID: 7, GroupID: int64Ptr(9)})
	SetOpenAIHTTPResponseOwner(c, 11, 7)
	store := &issue1160ShadowStore{}
	settings := &issue1160ShadowSettings{value: "true"}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: store, settingService: NewSettingService(settings, nil)}
	return svc, c, store, settings
}

func issue1160InstallShadow(t *testing.T, store *issue1160ShadowStore, body []byte, input string) {
	t.Helper()
	items := openAIAgentRecoveryItemDigests(body)
	require.Len(t, items, 1)
	r := &openAIAgentRecoveryRequest{keyID: 7, userID: 11, groupID: 9, session: "fixture-session", shadowModel: "fixture-model"}
	store.owner = encodeOpenAIAgentRecoveryBinding(openAIAgentRecoveryBinding{accountID: 42})
	store.epoch = "ready:pending:fixture-epoch"
	record := openAIReadableShadow{Version: 2, Scope: r.shadowTaskKey(items[0]), Input: json.RawMessage(input),
		Epoch: "pending:fixture-epoch", Fences: map[string]string{"fixture-owner": store.owner}}
	encoded, err := json.Marshal(record)
	require.NoError(t, err)
	store.raw = string(encoded)
}

const issue1160OpaqueShadowBody = `{"model":"fixture-model","input":[{"type":"agent_message","encrypted_content":"fixture-cipher"}]}`

func TestIssue1160ShadowGateNoopParity(t *testing.T) {
	for _, scenario := range []string{"beta_off", "missing_store", "missing_epoch", "missing_key", "missing_user", "missing_session", "legacy", "compact", "native_compact", "missing_setting", "nil_service"} {
		t.Run(scenario, func(t *testing.T) {
			for _, raw := range []string{issue1160OpaqueShadowBody, `{"model":"fixture-model","input":"readable task"}`, `{"input":`, `{"input":[],"input":[]}`, `{"input":"escaped\ntext"}`} {
				var states []openAIRecoveryShadowState
				for _, baseline := range []bool{true, false} {
					svc, c, store, settings := issue1160ShadowFixture()
					session := "fixture-session"
					switch scenario {
					case "beta_off":
						settings.value = "false"
					case "missing_store":
						svc.cache = &schedulerTestGatewayCache{}
					case "missing_epoch":
						svc.cache = &struct {
							GatewayCache
							OpenAIReadableShadowCache
						}{OpenAIReadableShadowCache: store}
					case "missing_key":
						c.Set("api_key", &APIKey{})
					case "missing_user":
						c.Set(openAIHTTPResponseOwnerContextKey, nil)
					case "missing_session":
						session = ""
					case "legacy":
						svc.cfg.Gateway.OpenAILegacyCompatibilityMode = true
					case "compact":
						c.Request.URL.Path = "/v1/responses/compact"
					case "native_compact":
						MarkOpenAINativeCompactionV2(c)
					case "missing_setting":
						svc.settingService = nil
					case "nil_service":
						svc = nil
					}
					body := []byte(raw)
					original := bytes.Clone(body)
					ctx := context.Background()
					var next context.Context
					var result []byte
					if baseline {
						next, result = svc.issue1160RestoreShadowBaseline(ctx, c, body, session)
					} else {
						next, result = svc.RestoreOpenAIReadableShadow(ctx, c, body, session)
					}
					require.Equal(t, original, body)
					require.Equal(t, original, result)
					require.False(t, HasRecoveredContextPrivacy(next))
					require.Nil(t, next.Value(openAIReadableShadowContextKey{}))
					require.Zero(t, store.rawReads+store.epochReads+store.ownerReads)
					state, observed := next.Value(openAIRecoveryShadowStateKey{}).(openAIRecoveryShadowState)
					if scenario == "legacy" {
						require.False(t, observed)
						require.Equal(t, ctx, next)
					} else {
						require.True(t, observed)
						require.Equal(t, openAIRecoveryShadowState{"not_consulted", "not_checked"}, state)
					}
					states = append(states, state)
				}
				require.Equal(t, states[0], states[1])
			}
		})
	}
}

func TestIssue1160ShadowGateEligibleValidation(t *testing.T) {
	for _, scenario := range []string{"restore", "ws_identity", "escaped_key", "readable", "invalid_json", "invalid_utf8", "duplicate", "missing_model", "extra_tool", "beta_off", "setting_error", "cancelled", "record_changed", "epoch_changed", "owner_changed", "owner_failed", "empty_shadow", "store_error"} {
		t.Run(scenario, func(t *testing.T) {
			var outputs []string
			var states []openAIRecoveryShadowState
			for _, baseline := range []bool{true, false} {
				svc, c, store, settings := issue1160ShadowFixture()
				body := []byte(issue1160OpaqueShadowBody)
				shadowInput := `[{"role":"user","content":"fixture readable task"},{"type":"function_call","call_id":"done","name":"inspect","arguments":"{}"},{"type":"function_call_output","call_id":"done","output":"completed once"}]`
				issue1160InstallShadow(t, store, body, shadowInput)
				ctx := context.Background()
				wantRestore := scenario == "restore" || scenario == "ws_identity" || scenario == "escaped_key"
				wantReads := 1
				switch scenario {
				case "ws_identity":
					c.Set(openAIHTTPResponseOwnerContextKey, nil)
					SetOpenAIWSRecoveryPrincipal(c, 11, 7)
				case "escaped_key":
					body = bytes.Replace(body, []byte(`"input"`), []byte(`"in\u0070ut"`), 1)
				case "readable":
					body = []byte(`{"model":"fixture-model","input":"new task"}`)
					wantReads = 0
				case "invalid_json":
					body = append(body, '{')
					wantReads = 0
				case "invalid_utf8":
					body = append(body, 0xff)
					wantReads = 0
				case "duplicate":
					body = []byte(`{"model":"fixture-model","input":[],"input":[{"type":"agent_message","encrypted_content":"fixture-cipher"}]}`)
					wantReads = 0
				case "missing_model":
					body = bytes.Replace(body, []byte(`"fixture-model"`), []byte(`""`), 1)
					wantReads = 0
				case "extra_tool":
					body = []byte(`{"model":"fixture-model","input":[{"type":"agent_message","encrypted_content":"fixture-cipher"},{"type":"function_call_output","call_id":"orphan","output":"result"}]}`)
					wantReads = 0
				case "beta_off":
					settings.value = "false"
				case "setting_error":
					settings.err = errors.New("fixture settings unavailable")
				case "cancelled":
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					cancel()
					wantReads = 0
				case "record_changed":
					store.changeRecord = true
				case "epoch_changed":
					store.changeEpoch = true
				case "owner_changed":
					store.changeOwner = true
				case "owner_failed":
					store.owner = "failed"
				case "empty_shadow":
					issue1160InstallShadow(t, store, body, `[]`)
				case "store_error":
					store.err = errors.New("fixture shadow unavailable")
				}
				original := bytes.Clone(body)
				var next context.Context
				var result []byte
				if baseline {
					next, result = svc.issue1160RestoreShadowBaseline(ctx, c, body, "fixture-session")
				} else {
					next, result = svc.RestoreOpenAIReadableShadow(ctx, c, body, "fixture-session")
				}
				require.Equal(t, wantReads, settings.reads, "the persisted setting stays a single late, fail-closed read")
				require.Equal(t, original, body)
				require.Equal(t, wantRestore, HasRecoveredContextPrivacy(next))
				if wantRestore {
					require.True(t, openAI409HasReadableIntent(result))
					require.Contains(t, string(result), "completed once")
					require.Contains(t, string(result), "fixture-cipher", "restore retains original ownership evidence")
					require.True(t, openAIWSCompletedToolInputs(result))
					require.Equal(t, 2, store.rawReads)
					require.Equal(t, 2, store.epochReads)
					require.Equal(t, 2, store.ownerReads)
					observation := next.Value(openAIReadableShadowContextKey{}).(*openAIReadableShadowObservation)
					store.changeEpoch = true
					require.Error(t, svc.checkOpenAIReadableShadowObservation(next, observation), "post-restore fences remain live")
				} else {
					require.Equal(t, original, result)
					require.Nil(t, next.Value(openAIReadableShadowContextKey{}))
				}
				outputs = append(outputs, string(result))
				states = append(states, next.Value(openAIRecoveryShadowStateKey{}).(openAIRecoveryShadowState))
			}
			require.Equal(t, outputs[0], outputs[1])
			require.Equal(t, states[0], states[1])
		})
	}
}

func TestIssue1160ShadowGateRechecksSameLengthRewrite(t *testing.T) {
	svc, c, store, settings := issue1160ShadowFixture()
	body := []byte(issue1160OpaqueShadowBody)
	issue1160InstallShadow(t, store, body, `[{"role":"user","content":"fixture task"}]`)
	settings.value = "false"
	_, unchanged := svc.RestoreOpenAIReadableShadow(t.Context(), c, body, "fixture-session")
	require.Equal(t, body, unchanged)
	settings.value = "true"
	i := bytes.Index(body, []byte("fixture-cipher"))
	copy(body[i:], "changed-cipher")
	issue1160InstallShadow(t, store, body, `[{"role":"user","content":"changed task"}]`)
	next, restored := svc.RestoreOpenAIReadableShadow(t.Context(), c, body, "fixture-session")
	require.Equal(t, 2, settings.reads)
	require.True(t, HasRecoveredContextPrivacy(next))
	require.Contains(t, string(restored), "changed task")
	require.Contains(t, string(restored), "changed-cipher")
}

func BenchmarkIssue1160RestoreShadowGate(b *testing.B) {
	// Complete Restore helper, fixed synthetic bodies shared by both arms.
	// No upstream, handler/WS load, real data, or production CPU claim.
	for _, mib := range []int{10, 30, 70} {
		body := []byte(`{"model":"fixture-model","metadata":{"padding":"` + strings.Repeat("x", mib<<20) + `"},"input":[{"type":"agent_message","encrypted_content":"fixture-cipher"}]}`)
		for _, scenario := range []string{"missing_store", "missing_identity", "compact", "beta_off", "eligible_miss"} {
			for _, baseline := range []bool{true, false} {
				name := "current"
				if baseline {
					name = "baseline"
				}
				svc, c, _, settings := issue1160ShadowFixture()
				switch scenario {
				case "missing_store":
					svc.cache = &schedulerTestGatewayCache{}
				case "missing_identity":
					c.Set(openAIHTTPResponseOwnerContextKey, nil)
				case "compact":
					c.Request.URL.Path = "/v1/responses/compact"
				case "beta_off":
					settings.value = "false"
				}
				b.Run(fmt.Sprintf("%s/%dMiB/%s", scenario, mib, name), func(b *testing.B) {
					b.ReportAllocs()
					b.SetBytes(int64(len(body)))
					for b.Loop() {
						if baseline {
							_, _ = svc.issue1160RestoreShadowBaseline(b.Context(), c, body, "fixture-session")
						} else {
							_, _ = svc.RestoreOpenAIReadableShadow(b.Context(), c, body, "fixture-session")
						}
					}
				})
			}
		}
	}
}

// Exact b91e9d8bee0c2e472af559230e4136b63153ee0d helper, renamed only.
// Shared production dependencies stay unchanged; this is not a RED overlay.
func (s *OpenAIGatewayService) issue1160RestoreShadowBaseline(ctx context.Context, c *gin.Context, body []byte, session string) (restoredCtx context.Context, restoredBody []byte) {
	if s.openAILegacyCompatibility() {
		return ctx, body
	}
	state := openAIRecoveryShadowState{lookup: "not_consulted", epoch: "not_checked"}
	defer func() { restoredCtx = context.WithValue(restoredCtx, openAIRecoveryShadowStateKey{}, state) }()
	if s == nil || s.settingService == nil || openAI409HasReadableIntent(body) ||
		isOpenAIResponsesCompactPath(c) || isOpenAINativeCompactionV2(c) ||
		!utf8.Valid(body) || !openAIEncryptedJSONUnambiguous(body) {
		return ctx, body
	}
	items := openAIAgentRecoveryItemDigests(body)
	if len(items) != 1 || !gjson.GetBytes(body, "input").IsArray() || len(gjson.GetBytes(body, "input").Array()) != 1 {
		return ctx, body
	}
	for _, item := range gjson.GetBytes(body, "input").Array() {
		if item.Get("type").String() != "agent_message" {
			// A media/opaque user request or new tool result can be a distinct
			// task. Never replace that unknown intent with an older objective.
			return ctx, body
		}
	}
	keyID := getAPIKeyIDFromContext(c)
	r := &openAIAgentRecoveryRequest{keyID: keyID, userID: openAIReadableRecoveryUser(c, keyID),
		groupID: getOpenAIGroupIDFromContext(c), session: session, shadowModel: gjson.GetBytes(body, "model").String()}
	store, ok := s.cache.(OpenAIReadableShadowCache)
	if !ok || r.userID <= 0 || r.keyID <= 0 || r.session == "" || r.shadowModel == "" ||
		!s.settingService.IsOpenAI409OmitEncryptedHistoryEnabled(ctx) {
		return ctx, body
	}
	storeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	task := r.shadowTaskKey(items[0])
	epochs, ok := s.cache.(OpenAIAgentRecoveryEpochCache)
	if !ok {
		return ctx, body
	}
	var epoch string
	state.lookup, state.epoch = "miss", "unknown"
	for {
		var err error
		epoch, err = epochs.GetOpenAIAgentRecoveryEpoch(storeCtx, r.shadowPrincipal()+":"+task)
		if err != nil {
			state.lookup = "unavailable"
			return ctx, body
		}
		if !strings.HasPrefix(epoch, "pending:") {
			break
		}
		state.epoch = "pending"
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-storeCtx.Done():
			timer.Stop()
			return ctx, body
		case <-timer.C:
		}
	}
	if !strings.HasPrefix(epoch, "ready:pending:") {
		state.epoch = "not_ready"
		if epoch == "" {
			state.epoch = "missing"
		}
		if strings.HasPrefix(epoch, "pending:") {
			state.epoch = "pending"
		}
		return ctx, body
	}
	state.epoch = "ready"
	raw, err := store.GetOpenAIReadableShadow(storeCtx, r.shadowPrincipal(), task)
	if err != nil || raw == "" || len(raw) > OpenAIReadableShadowMaxBytes {
		if err != nil {
			state.lookup = "unavailable"
		}
		if len(raw) > OpenAIReadableShadowMaxBytes {
			state.lookup = "invalid"
		}
		return ctx, body
	}
	state.lookup = "invalid"
	var record openAIReadableShadow
	if json.Unmarshal([]byte(raw), &record) != nil || record.Version != 2 || record.Scope != task || epoch != "ready:"+record.Epoch ||
		len(record.Fences) == 0 || len(record.Fences) > 64 || !gjson.ParseBytes(record.Input).IsArray() ||
		s.checkOpenAIReadableShadowFences(storeCtx, record.Fences) != nil {
		return ctx, body
	}
	// Keep the supplied opaque item until the existing lossy builder detaches
	// it. Its original owner is still re-read at selection and the final send.
	var restored []json.RawMessage
	if json.Unmarshal(record.Input, &restored) != nil {
		return ctx, body
	}
	for _, item := range gjson.GetBytes(body, "input").Array() {
		restored = append(restored, json.RawMessage(item.Raw))
	}
	input, err := json.Marshal(restored)
	if err != nil {
		return ctx, body
	}
	clean, err := sjson.SetRawBytes(body, "input", input)
	if err == nil && len(record.Instructions) > 0 {
		clean, err = sjson.SetRawBytes(clean, "instructions", record.Instructions)
	}
	if err != nil || !openAI409HasReadableIntent(clean) {
		return ctx, body
	}
	observation := &openAIReadableShadowObservation{principal: r.shadowPrincipal(), task: task, raw: raw, epoch: epoch, fences: record.Fences}
	if s.checkOpenAIReadableShadowObservation(storeCtx, observation) != nil {
		state.lookup, state.epoch = "changed", "unknown"
		return ctx, body
	}
	state.lookup = "hit"
	return context.WithValue(WithRecoveredContextPrivacy(ctx), openAIReadableShadowContextKey{}, observation), clean
}

func TestOpenAIRecoveryShadowLargeImageInput(t *testing.T) {
	data := strings.Repeat("A", OpenAIReadableShadowMaxBytes+1)
	body := []byte(`{"input":[{"role":"user","content":[{"type":"input_text","text":"describe"},{"type":"input_image","image_url":"data:image/png;base64,` + data + `"}]}]}`)
	original := bytes.Clone(body)
	require.Nil(t, openAIReadableShadowCandidate(body))
	require.Equal(t, original, body)

	// 大块密文在快照中会被省略。普通文本里的同名词不能当成图片。
	body = []byte(`{"input":[{"type":"agent_message","encrypted_content":"` + data + `"},{"role":"user","content":"input_image"}]}`)
	snapshot := openAIReadableShadowCandidate(body)
	require.NotNil(t, snapshot)
	require.Equal(t, "input_image", gjson.GetBytes(snapshot.Input, "0.content").String())
}

func BenchmarkOpenAIRecoveryShadowLargeImage(b *testing.B) {
	body := []byte(`{"input":[{"role":"user","content":[{"type":"input_text","text":"describe"},{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", 8<<20) + `"}]}]}`)
	b.ReportAllocs()
	for b.Loop() {
		if openAIReadableShadowCandidate(body) != nil {
			b.Fatal("unexpected media snapshot")
		}
	}
}
