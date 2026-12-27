//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestProbeDirectWire(t *testing.T) {
	const delta = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"大狗叫\"}\n\n"
	const complete = "data: {\"type\":\"response.completed\"}\n\n"
	for _, test := range []struct {
		kind, body, verdict string
		chat                bool
		status              int
	}{
		{"dog", delta + complete, "correct", false, 200},
		{"dog", delta, "unknown", false, 200},
		{"dog", "data: {\"choices\":[{\"delta\":{\"content\":\"我在呢\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", "incorrect", true, 200},
		{"ciallo", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Ciallo！(^_^)\"}\n\n" + complete, "correct", false, 200},
		{"ciallo", "", "unknown", true, 429},
	} {
		account := &Account{ID: 77, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "mock-only", "base_url": "https://example.com"}, Extra: map[string]any{"openai_responses_supported": !test.chat}}
		repo := &modelTraceRepo{account: account}
		upstream := &queuedHTTPUpstream{responses: []*http.Response{newJSONResponse(test.status, test.body)}}
		tests := &AccountTestService{accountRepo: repo, httpUpstream: upstream, cfg: &config.Config{}}
		runner := &ScheduledTestRunnerService{runPelican: tests.RunPelicanBackground}
		result := runner.runPelicanSample(context.Background(), &ScheduledTestPlan{AccountID: 77, ModelID: "sample-model", PelicanConfig: &PelicanTestConfig{ProbeMonitor: true, Caliber: ProbeDirectSerial, QuestionKind: test.kind, ReasoningEffort: "high"}})
		require.Len(t, upstream.requests, 1)
		require.Zero(t, repo.mutations)
		require.NotNil(t, result.QualityJudgment, result.ErrorMessage)
		require.Equal(t, test.verdict, result.QualityJudgment.Verdict, result.ErrorMessage)
		body, err := io.ReadAll(upstream.requests[0].Body)
		require.NoError(t, err)
		field, limit := "input.0.content.0.text", "max_output_tokens"
		if test.chat {
			field, limit = "messages.0.content", "max_completion_tokens"
		}
		require.Equal(t, int64(128), gjson.GetBytes(body, limit).Int())
		require.NotContains(t, string(body), "reasoning")
		require.Equal(t, intelligenceTestPrompt(result.PelicanConfig), gjson.GetBytes(body, field).String())
	}
}
