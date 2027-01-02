//go:build unit

package service

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	audioInputTestModel     = "gpt-6.3-astra"
	audioInputTestResponses = `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]}]}`
	// A stateless client resends the recording together with earlier answers.
	audioInputTestHistory = `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg=="}]},{"role":"assistant","content":[{"type":"output_text","text":"forty seven"}]},{"role":"user","content":"again"}]}`
	audioInputTestText    = `{"model":"gpt-6.3-astra","input":"hello"}`
)

func disableAudioInput(account *Account) {
	if account.Extra == nil {
		account.Extra = map[string]any{}
	}
	account.Extra[OpenAIAudioInputDisabledExtraKey] = true
}

func TestAudioInputSettingIsOpenAIOnlyAndStrictlyBoolean(t *testing.T) {
	require.False(t, (*Account)(nil).IsAudioInputDisabled())
	for _, tc := range []struct {
		platform string
		value    any
		want     bool
	}{
		{PlatformOpenAI, true, true}, {PlatformOpenAI, false, false}, {PlatformOpenAI, nil, false}, {PlatformOpenAI, "true", false},
		{PlatformGrok, true, false}, {PlatformAnthropic, true, false},
	} {
		account := &Account{Platform: tc.platform, Extra: map[string]any{OpenAIAudioInputDisabledExtraKey: tc.value}}
		require.Equal(t, tc.want, account.IsAudioInputDisabled(), "%s %v", tc.platform, tc.value)
	}
	for _, valid := range []map[string]any{nil, {}, {OpenAIAudioInputDisabledExtraKey: nil}, {OpenAIAudioInputDisabledExtraKey: false}, {OpenAIAudioInputDisabledExtraKey: true}} {
		require.NoError(t, validateAccountSettingsExtra(valid))
	}
}

// Every write path must refuse a value that would silently read as "allowed".
func TestAudioInputSettingRejectedByEveryWritePath(t *testing.T) {
	bad := func() map[string]any { return map[string]any{OpenAIAudioInputDisabledExtraKey: "true"} }
	admin := &adminServiceImpl{}
	for name, write := range map[string]func() error{
		"create": func() error {
			_, err := admin.CreateAccount(t.Context(), &CreateAccountInput{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: bad()})
			return err
		},
		"update": func() error {
			_, err := admin.UpdateAccount(t.Context(), 1, &UpdateAccountInput{Extra: bad()})
			return err
		},
		"merge": func() error { return admin.UpdateAccountExtra(t.Context(), 1, bad()) },
		"bulk": func() error {
			_, err := admin.BulkUpdateAccounts(t.Context(), &BulkUpdateAccountsInput{AccountIDs: []int64{1}, Extra: bad()})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, "INVALID_AUDIO_INPUT_DISABLED", infraerrors.Reason(write()))
		})
	}
}

func TestAudioRequirementFollowsTheChatConverterFieldMatching(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"chat", `{"messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"AA==","format":"wav"}}]}]}`, true},
		{"chat upper case keys", `{"MESSAGES":[{"role":"user","CONTENT":[{"TYPE":"input_audio","INPUT_AUDIO":{"data":"AA==","format":"wav"}}]}]}`, true},
		{"chat escaped keys", `{"messages":[{"role":"user","\u0063ontent":[{"\u0074ype":"input\u005faudio"}]}]}`, true},
		{"responses", audioInputTestResponses, true},
		{"prompt text", `{"messages":[{"role":"user","content":"explain {\"type\":\"input_audio\"}"}]}`, false},
		{"text part", `{"messages":[{"role":"user","content":[{"type":"text","text":"input_audio"}]}]}`, false},
		{"tool schema", `{"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"x","parameters":{"enum":["input_audio"]}}}]}`, false},
		{"malformed", `{"messages":{"content":"input_audio"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, openAIMediaRequirements([]byte(tc.body))&mediaAudio != 0)
		})
	}
}

func TestAudioRequestEscapesStickyAccountWithAudioDisabled(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		for name, body := range map[string]string{"first turn": audioInputTestResponses, "with history": audioInputTestHistory} {
			t.Run("advanced="+advanced+"/"+name, func(t *testing.T) {
				resetOpenAIAdvancedSchedulerSettingCacheForTest()
				t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
				f := newStickyEscapeRebindFixture()
				f.recoverOriginalAccount()
				f.service.rateLimitService = newOpenAIAdvancedSchedulerRateLimitService(advanced)
				disableAudioInput(&f.accounts[0])
				selectFor := func(body string) int64 {
					t.Helper()
					ctx := f.service.WithOpenAIMediaRequest(t.Context(), []byte(body))
					selected, _, err := f.service.SelectAccountWithSchedulerForCapability(ctx, f.request.GroupID, "", f.request.SessionHash, audioInputTestModel, nil, OpenAIUpstreamTransportAny, "", false, false, false)
					require.NoError(t, err)
					require.NotNil(t, selected)
					releaseStickyEscapeRebindSelection(selected)
					return selected.Account.ID
				}
				require.Equal(t, int64(947101), selectFor(audioInputTestText), "text keeps the bound account")
				require.Equal(t, int64(947102), selectFor(body))
				// The recording stays in the history, so the session has to stay where it can be served.
				require.Equal(t, int64(947102), f.cache.sessionBindings["openai:rebind-session"])
				require.Equal(t, int64(947102), selectFor(audioInputTestHistory))
			})
		}
	}
}

func TestAudioSelectionErrorSeparatesPolicyFromCapacity(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*stickyEscapeRebindFixture)
		body    string
		final   bool
	}{
		{"every account disabled", func(f *stickyEscapeRebindFixture) {
			disableAudioInput(&f.accounts[0])
			disableAudioInput(&f.accounts[1])
		}, audioInputTestResponses, true},
		{"disabled or explicitly refused upstream", func(f *stickyEscapeRebindFixture) {
			disableAudioInput(&f.accounts[0])
			f.service.mediaCapabilities.remember(&f.accounts[1], audioInputTestModel, mediaAudio)
		}, audioInputTestResponses, true},
		{"the only audio account is rate limited", func(f *stickyEscapeRebindFixture) {
			disableAudioInput(&f.accounts[0])
			reset := time.Now().Add(time.Hour)
			f.accounts[1].RateLimitResetAt = &reset
		}, audioInputTestResponses, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStickyEscapeRebindFixture()
			f.recoverOriginalAccount()
			tc.prepare(f)
			ctx := f.service.WithOpenAIMediaRequest(t.Context(), []byte(tc.body))
			_, _, err := f.service.SelectAccountWithSchedulerForCapability(ctx, f.request.GroupID, "", f.request.SessionHash, audioInputTestModel, nil, OpenAIUpstreamTransportAny, "", false, false, false)
			require.Error(t, err)
			message, rejected := OpenAIAudioInputRejection(err)
			require.Equal(t, tc.final, rejected, "%v", err)
			if tc.final {
				require.NotErrorIs(t, err, ErrNoAvailableAccounts, "a policy refusal is not a capacity incident")
				require.LessOrEqual(t, len(message), 123, "WebSocket close reason limit")
			} else {
				require.ErrorIs(t, err, ErrNoAvailableAccounts)
			}
		})
	}
}

func TestAudioContinuationOwnerWithAudioDisabled(t *testing.T) {
	f := newStickyEscapeRebindFixture()
	f.recoverOriginalAccount()
	disableAudioInput(&f.accounts[0])
	ctx := f.service.WithOpenAIMediaRequest(t.Context(), []byte(audioInputTestResponses))
	store := f.service.getOpenAIWSStateStore()
	for id, owner := range map[string]int64{"resp_disabled": 947101, "resp_allowed": 947102} {
		require.NoError(t, store.BindResponseAccount(ctx, *f.request.GroupID, id, owner, time.Minute))
	}
	check := func(ctx context.Context, id string, transport OpenAIUpstreamTransport) error {
		return f.service.checkOpenAIAudioContinuation(ctx, f.request.GroupID, id, transport)
	}
	err := check(ctx, "resp_disabled", OpenAIUpstreamTransportAny)
	message, rejected := OpenAIAudioInputRejection(err)
	require.True(t, rejected)
	require.Contains(t, message, "previous_response_id")
	require.LessOrEqual(t, len(message), 123)
	require.NoError(t, check(ctx, "resp_allowed", OpenAIUpstreamTransportAny))
	require.NoError(t, check(ctx, "resp_unknown", OpenAIUpstreamTransportAny))
	require.NoError(t, check(ctx, "", OpenAIUpstreamTransportAny))
	require.NoError(t, check(t.Context(), "resp_disabled", OpenAIUpstreamTransportAny), "text continuations are unaffected")
	require.NoError(t, check(ctx, "resp_disabled", OpenAIUpstreamTransportResponsesWebsocketV2Ingress), "WebSocket clients receive previous_response_not_found")
}

func TestAudioIsRejectedAgainBeforeSending(t *testing.T) {
	s := &OpenAIGatewayService{}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	newContext := func(transport OpenAIClientTransport) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		SetOpenAIClientTransport(c, transport)
		return c
	}
	require.NoError(t, s.rejectDisabledAudioInput(t.Context(), nil, account, []byte(audioInputTestResponses)))
	disableAudioInput(account)
	require.NoError(t, s.rejectDisabledAudioInput(t.Context(), nil, account, []byte(audioInputTestText)))

	for _, tc := range []struct {
		name, body string
		retry      bool
	}{
		{"self-contained", audioInputTestResponses, true},
		{"replayed history", audioInputTestHistory, true},
		{"continuation", `{"previous_response_id":"resp_1",` + audioInputTestResponses[1:], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var failover *UpstreamFailoverError
			require.ErrorAs(t, s.rejectDisabledAudioInput(t.Context(), newContext(OpenAIClientTransportHTTP), account, []byte(tc.body)), &failover)
			require.Equal(t, tc.retry, failover.ShouldRetryNextAccount())
			require.Equal(t, 400, failover.ClientStatusCode)
			require.False(t, failover.RetryableOnSameAccount)
			require.False(t, failover.ShouldReportAccountScheduleFailure())
			_, _, healthFailure := classifyOpenAIAPIKeyHealthFailure(failover)
			require.False(t, healthFailure)
		})
	}

	// The existing WebSocket path rebuilds the unsent turn or asks the client to reconnect.
	err := s.rejectDisabledAudioInput(t.Context(), newContext(OpenAIClientTransportWS), account, []byte(audioInputTestResponses))
	require.True(t, IsOpenAITurnAdmissionError(err))
	_, _, _, canRebuild := OpenAIWSUnsentTurnPayload(openAIWSUnsentTurn(err, []byte(audioInputTestResponses), audioInputTestModel, 2))
	require.True(t, canRebuild)
}

func TestCodexManifestAudioFollowsTheWholeGroup(t *testing.T) {
	allowed := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true}
	disabled := allowed
	disabled.ID = 2
	disableAudioInput(&disabled)
	group := &Group{ID: 11, Platform: PlatformOpenAI}
	routed := &Group{ID: 11, Platform: PlatformOpenAI, ModelRoutingEnabled: true, ModelRouting: map[string][]int64{audioInputTestModel: {2}}}
	fetched := []byte(`{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text","image","audio"],"unknown":{"kept":true}}]}`)
	for _, tc := range []struct {
		name     string
		accounts []Account
		group    *Group
		want     bool
	}{
		{"all allowed", []Account{allowed}, group, true},
		{"mixed", []Account{disabled, allowed}, group, true},
		{"all disabled", []Account{disabled}, group, false},
		{"routed to the disabled account", []Account{allowed, disabled}, routed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built, err := buildCodexModelsManifestForAccounts(PlatformOpenAI, []string{audioInputTestModel}, tc.accounts, tc.group, nil, true)
			require.NoError(t, err)
			merged, changed, err := restrictCodexModelsManifest(fetched, tc.accounts, tc.group)
			require.NoError(t, err)
			require.Equal(t, !tc.want, changed)
			if tc.want {
				require.Equal(t, fetched, merged, "an unchanged catalog keeps its ETag")
			}
			for source, body := range map[string][]byte{"configured": built, "fetched": merged} {
				modalities := decodeCodexManifestModels(t, body)[0]["input_modalities"]
				if tc.want {
					require.Contains(t, modalities, "audio", source)
				} else {
					require.NotContains(t, modalities, "audio", source)
					require.Contains(t, modalities, "image", source)
				}
			}
			require.Equal(t, map[string]any{"kept": true}, decodeCodexManifestModels(t, merged)[0]["unknown"])
		})
	}
}
