package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const effortChoiceMessage = `{"error":{"message":"Choose reasoning effort low, medium, high, xhigh or max for this model"}}`

func TestClampReasoningEffortToAccepted(t *testing.T) {
	for _, test := range []struct {
		input    string
		accepted []string
		want     string
	}{
		{"medium", []string{"high", "low"}, "low"},
		{"", []string{"minimal", "high"}, "high"},
		{"ultra", []string{"max", "xhigh"}, "max"},
		{"minimal", []string{"medium", "low"}, "low"},
		{"high", []string{"high", "max"}, "high"},
		{"max", nil, ""}, {"", []string{"other"}, ""},
	} {
		got, ok := ClampReasoningEffortToAccepted(test.input, test.accepted)
		require.Equal(t, test.want, got)
		require.Equal(t, test.want != "", ok)
	}
}

func TestClassifyReasoningEffortRejection(t *testing.T) {
	for _, test := range []struct {
		status   int
		body     string
		ok       bool
		accepted []string
	}{
		{400, effortChoiceMessage, true, []string{"low", "medium", "high", "xhigh", "max"}},
		{400, `{"message":"Unsupported value: 'reasoning.effort' does not support 'ultra' with this model. Supported values are: 'low' and 'high'."}`, true, []string{"low", "high"}},
		{400, `{"detail":"reasoning_effort must be one of [low, high]"}`, true, []string{"low", "high"}},
		{400, `{"message":"reasoning effort is required"}`, true, nil},
		{400, `{"message":"Reasoning effort high is not supported"}`, true, nil},
		{400, `{"message":"Invalid model: choose another model"}`, false, nil},
		{400, `{"message":"Missing required input; reasoning effort is high"}`, false, nil},
		{400, `{"message":"Invalid API key. Choose reasoning effort high"}`, false, nil},
		{400, `{"error":{"code":"context_length_exceeded","message":"Choose reasoning effort low"}}`, false, nil},
		{400, `{"message":"Maximum context length exceeded for reasoning_effort"}`, false, nil},
		{400, `{"message":"reasoning effort affects token usage"}`, false, nil},
		{401, effortChoiceMessage, false, nil}, {429, effortChoiceMessage, false, nil}, {500, effortChoiceMessage, false, nil},
	} {
		accepted, ok := ClassifyReasoningEffortRejection(test.status, []byte(test.body))
		require.Equal(t, test.ok, ok, test.body)
		require.Equal(t, test.accepted, accepted, test.body)
	}
}

type fallbackSettingsRepo struct {
	SettingRepository
	values map[string]string
}

func (repo fallbackSettingsRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	return repo.values, nil
}

func (repo fallbackSettingsRepo) GetValue(_ context.Context, key string) (string, error) {
	if value, ok := repo.values[key]; ok {
		return value, nil
	}
	return "", ErrSettingNotFound
}

func TestReasoningEffortFallbackForward(t *testing.T) {
	for _, test := range []struct{ name, input, message, want string }{
		{"omitted", "", effortChoiceMessage, "medium"},
		{"explicit", "ultra", effortChoiceMessage, "max"},
		{"unknown-list", "high", `{"message":"unsupported reasoning_effort"}`, "medium"},
		{"configured", "", effortChoiceMessage, "high"},
		{"unrelated", "", `{"message":"invalid temperature"}`, ""},
		{"written", "", effortChoiceMessage, ""}, {"committed", "", effortChoiceMessage, ""},
		{"protected", "", effortChoiceMessage, ""}, {"disabled", "", effortChoiceMessage, ""},
		{"twice", "", effortChoiceMessage, "medium"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reject := func() *http.Response {
				return &http.Response{StatusCode: 400, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(test.message)), ContentLength: int64(len(test.message))}
			}
			success := func() *http.Response {
				return openAIResetRetryStreamResponse("ok", io.NopCloser(strings.NewReader(openAIResetRetryCompletedStream)))
			}
			upstream := &openAIResetRetryUpstream{responses: []*http.Response{reject(), success(), success()}}
			client, _, body, service := newOpenAIResetRetryForward(t, upstream, nil)
			account := newOpenAIResetRetryAccount()
			ctx := client.Request.Context()
			switch test.name {
			case "written":
				client.Writer.WriteHeaderNow()
			case "committed":
				MarkResponseCommitted(client)
			case "protected":
				recovery := &openAIAgentRecoveryRequest{toolResult: true, model: "gpt-5.5", owner: &openAIAgentRecoveryBinding{accountID: account.ID, config: openAIAgentRecoveryConfig(account, "gpt-5.5")}}
				ctx = context.WithValue(ctx, openAIAgentRecoveryContextKey{}, recovery)
				client.Request = client.Request.WithContext(ctx)
			case "disabled", "configured":
				service.settingService = &SettingService{settingRepo: fallbackSettingsRepo{values: map[string]string{SettingKeyReasoningEffortFallbackEnabled: map[bool]string{true: "false", false: "true"}[test.name == "disabled"], SettingKeyReasoningEffortFallbackDefault: "high"}}}
			case "twice":
				upstream.responses[1] = reject()
			}
			if test.input != "" {
				var err error
				body, err = sjson.SetBytes(body, "reasoning.effort", test.input)
				require.NoError(t, err)
			}
			_, err := service.Forward(ctx, client, account, body)
			if test.want == "" {
				require.Error(t, err)
				require.Len(t, upstream.bodies, 1)
				return
			}
			if test.name == "twice" {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, upstream.bodies, 2)
			require.Equal(t, test.input, gjson.GetBytes(upstream.bodies[0], "reasoning.effort").String())
			require.Equal(t, test.want, gjson.GetBytes(upstream.bodies[1], "reasoning.effort").String())
			if test.name == "omitted" || test.name == "explicit" {
				next, _, _, _ := newOpenAIResetRetryForward(t, upstream, nil)
				_, err = service.Forward(next.Request.Context(), next, account, body)
				require.NoError(t, err)
				require.Len(t, upstream.bodies, 3)
				require.Equal(t, test.want, gjson.GetBytes(upstream.bodies[2], "reasoning.effort").String())
			}
		})
	}
}

func TestReasoningEffortFallbackCache(t *testing.T) {
	var cache effortFallbackCache
	key := effortFallbackKey{1, "model"}
	cache.learn(key, []string{"low"})
	for _, other := range []effortFallbackKey{{2, "model"}, {1, "other"}} {
		_, ok := cache.lookup(other)
		require.False(t, ok)
	}
	cache.entries[key] = effortFallbackEntry{expires: time.Now().Add(-time.Second)}
	_, ok := cache.lookup(key)
	require.False(t, ok)
	for account := range 4100 {
		cache.learn(effortFallbackKey{int64(account), "model"}, nil)
	}
	require.Len(t, cache.entries, 4096)
	require.Equal(t, "medium", normalizeFallbackEffort("bad"))
}
