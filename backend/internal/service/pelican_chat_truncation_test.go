//go:build unit

package service

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPelicanClaudeChatMaxTokensMatrix(t *testing.T) {
	t.Parallel()

	cases := []struct {
		model         string
		configuredMax int64
		want          int
	}{
		// Modern Claude 4.5+ and Claude 5.x families default to 64000 on Chat Completions.
		{model: "claude-opus-5-6", want: 64000},
		{model: "claude-sonnet-5-6", want: 64000},
		{model: "claude-opus-5-5", want: 64000},
		{model: "claude-sonnet-5-5", want: 64000},
		{model: "claude-haiku-5-5", want: 64000},
		{model: "claude-fable-5-2", want: 64000},
		{model: "claude-mythos-5-2", want: 64000},
		{model: "claude-mythos-preview", want: 64000},
		{model: "claude-opus-4-8", want: 64000},
		{model: "claude-opus-4-6", want: 64000},
		{model: "claude-sonnet-4-6", want: 64000},
		{model: "claude-opus-4-5-20251101", want: 64000},
		{model: "claude-sonnet-4-5-20250929", want: 64000},
		{model: "claude-haiku-4-5-20251001", want: 64000},

		// Provider-prefixed, dotted, and variant-tagged Claude identifiers.
		{model: "anthropic/claude-opus-5.6", want: 64000},
		{model: "openrouter/anthropic/claude-sonnet-5.6:thinking", want: 64000},
		{model: "us.anthropic.claude-opus-4-6-v1:0", want: 64000},
		{model: "models/claude-opus-5-5-thinking", want: 64000},

		// Claude 4.0 / 4.1 and unversioned Claude aliases stay within the 32000 cap.
		{model: "claude-opus-4", want: 32000},
		{model: "claude-opus-4-0", want: 32000},
		{model: "claude-opus-4.0", want: 32000},
		{model: "claude-opus-4-20250514", want: 32000},
		{model: "claude-opus-4@20250514", want: 32000},
		{model: "claude-opus-4-1-20250805", want: 32000},
		{model: "claude-sonnet-4", want: 32000},
		{model: "claude-sonnet-4-20250514", want: 32000},
		{model: "claude-custom-alias", want: 32000},

		// Claude 3.5 / 3.7 families (8192 cap, 4096 for initial 20240620 release).
		{model: "claude-3-5-sonnet-20241022", want: 8192},
		{model: "claude-3-5-haiku-20241022", want: 8192},
		{model: "claude-3.5-sonnet", want: 8192},
		{model: "claude-3-7-sonnet-20250219", want: 8192},
		{model: "anthropic/claude-3.7-sonnet:thinking", want: 8192},
		{model: "claude-3-5-sonnet-20240620", want: 4096},

		// Claude 3.0 and legacy Claude 2 / Instant families (4096 cap).
		{model: "claude-3-opus-20240229", want: 4096},
		{model: "claude-3-sonnet-20240229", want: 4096},
		{model: "claude-3-haiku-20240307", want: 4096},
		{model: "claude-3", want: 4096},
		{model: "claude-2.1", want: 4096},
		{model: "claude-instant-1.2", want: 4096},

		// Non-Claude models must never receive a Claude token budget.
		{model: "gpt-6.3-astra", want: 0},
		{model: "gpt-4o", want: 0},
		{model: "o3", want: 0},
		{model: "deepseek-chat", want: 0},
		{model: "deepseek-reasoner", want: 0},
		{model: "deepseek-v4-1-flash-1017", want: 0},
		{model: "mistral-large-latest", want: 0},
		{model: "qwen3.8-max", want: 0},
		{model: "zai-glm-5-3", want: 0},
		{model: "gemini-2.5-pro", want: 0},

		// Upstream metadata clamping and large int64 safety.
		{model: "claude-opus-5-6", configuredMax: 16384, want: 16384},
		{model: "claude-3-7-sonnet-20250219", configuredMax: 4096, want: 4096},
		{model: "claude-opus-5-6", configuredMax: 128000, want: 64000},
		{model: "claude-opus-4-1-20250805", configuredMax: 64000, want: 32000},
		{model: "claude-opus-5-6", configuredMax: int64(math.MaxInt32) + 1024, want: 64000},
		{model: "claude-opus-5-6", configuredMax: math.MaxInt64, want: 64000},
		{model: "claude-opus-5-6", configuredMax: -1, want: 64000},
	}

	for _, tc := range cases {
		require.Equal(t, tc.want, pelicanClaudeChatMaxTokens(tc.model, tc.configuredMax),
			"model=%s configuredMax=%d", tc.model, tc.configuredMax)
	}

	// Native Anthropic payload also clamps down for legacy Claude 3 / 3.5 / 3.7 caps.
	p37, err := createPelicanClaudePayload("claude-3-7-sonnet-20250219", "draw", "")
	require.NoError(t, err)
	require.Equal(t, 8192, p37["max_tokens"])

	p30, err := createPelicanClaudePayload("claude-3-haiku-20240307", "draw", "")
	require.NoError(t, err)
	require.Equal(t, 4096, p30["max_tokens"])
}

func newClaudeChatCompletionsAccount(modelMetadata map[string]UpstreamModelMetadata) *Account {
	extra := map[string]any{
		openai_compat.ExtraKeyResponsesMode: string(openai_compat.ResponsesSupportModeForceChatCompletions),
	}
	if len(modelMetadata) > 0 {
		extra[UpstreamModelMetadataExtraKey] = UpstreamModelMetadataSnapshot{
			Source: "test",
			Models: modelMetadata,
		}
	}
	return &Account{
		ID:          701,
		Name:        "claude-chat-fixture",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "fixture-api-key",
			"base_url": "https://chat-upstream.example/v1",
		},
		Extra: extra,
	}
}

func chatSSEOKResponse(content, finishReason string) *http.Response {
	var body strings.Builder
	if content != "" {
		_, _ = body.WriteString(`data: {"choices":[{"delta":{"content":` + string(mustJSONString(content)) + `}}]}` + "\n\n")
	}
	if finishReason != "" {
		_, _ = body.WriteString(`data: {"choices":[{"delta":{},"finish_reason":` + string(mustJSONString(finishReason)) + `}]}` + "\n\n")
	}
	_, _ = body.WriteString(`data: {"choices":[],"usage":{"prompt_tokens":114,"completion_tokens":8192}}` + "\n\n")
	_, _ = body.WriteString("data: [DONE]\n\n")
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body.String())),
	}
}

func TestPelicanChatCompletionsClaudeBudgetAndProbeIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("pelican UI and background runs inject max_completion_tokens for Claude Chat Completions", func(t *testing.T) {
		account := newClaudeChatCompletionsAccount(nil)
		svc, upstream := adaptiveCNAccountTestService(account, chatSSEOKResponse(pelicanClaudeTestHTML, "stop"))

		c, rec := newTestContext()
		err := svc.TestPelicanAccountConnection(c, account.ID, "claude-opus-5-6", "draw a pelican riding a bicycle", "high")
		require.NoError(t, err)
		require.Equal(t, int64(64000), gjson.GetBytes(upstream.lastBody, "max_completion_tokens").Int())
		require.Equal(t, "high", gjson.GetBytes(upstream.lastBody, "reasoning_effort").String())
		output, msg := parsePelicanOutput(rec.Body.String())
		require.Empty(t, msg)
		require.Equal(t, pelicanClaudeTestHTML, output)
	})

	t.Run("pelican respects smaller synced upstream metadata max_output_tokens", func(t *testing.T) {
		account := newClaudeChatCompletionsAccount(map[string]UpstreamModelMetadata{
			"claude-opus-5-6": {ID: "claude-opus-5-6", MaxOutputTokens: 24000},
		})
		svc, upstream := adaptiveCNAccountTestService(account, chatSSEOKResponse(pelicanClaudeTestHTML, "stop"))

		res, err := svc.RunPelicanBackground(context.Background(), account.ID, "claude-opus-5-6", &PelicanTestConfig{
			QuestionKind:    "pelican",
			Prompt:          "draw a pelican",
			ReasoningEffort: "high",
		})
		require.NoError(t, err)
		require.Equal(t, "success", res.Status, res.ErrorMessage)
		require.Equal(t, int64(24000), gjson.GetBytes(upstream.lastBody, "max_completion_tokens").Int())
		require.True(t, gjson.GetBytes(upstream.lastBody, "stream_options.include_usage").Bool())
	})

	t.Run("non-Claude models on Chat Completions omit max_completion_tokens during Pelican runs", func(t *testing.T) {
		for _, model := range []string{"deepseek-reasoner", "gpt-4o", "qwen3.8-max"} {
			account := newClaudeChatCompletionsAccount(nil)
			svc, upstream := adaptiveCNAccountTestService(account, chatSSEOKResponse(pelicanClaudeTestHTML, "stop"))

			res, err := svc.RunPelicanBackground(context.Background(), account.ID, model, &PelicanTestConfig{
				QuestionKind:    "pelican",
				Prompt:          "draw a pelican",
				ReasoningEffort: "high",
			})
			require.NoError(t, err)
			require.Equal(t, "success", res.Status)
			require.False(t, gjson.GetBytes(upstream.lastBody, "max_completion_tokens").Exists(), "model=%s", model)
			require.False(t, gjson.GetBytes(upstream.lastBody, "max_tokens").Exists(), "model=%s", model)
		}
	})

	t.Run("non-Pelican probes on Claude Chat Completions never inject Pelican token budget", func(t *testing.T) {
		// 1. Standard connectivity test (also tolerates finish_reason=length once visible text arrives).
		account := newClaudeChatCompletionsAccount(nil)
		svc, upstream := adaptiveCNAccountTestService(account, chatSSEOKResponse("pong", "length"))
		c, rec := newTestContext()
		require.NoError(t, svc.TestAccountConnection(c, account.ID, "claude-opus-5-6", "", AccountTestModeDefault))
		require.False(t, gjson.GetBytes(upstream.lastBody, "max_completion_tokens").Exists())
		require.Contains(t, rec.Body.String(), `"type":"test_complete","success":true`)

		// 2. Active quality enforcement rule (Quality != nil, Action != ObserveOnly -> observeOnly is false).
		svc, upstream = adaptiveCNAccountTestService(account, chatSSEOKResponse("42", "stop"))
		res, err := svc.RunPelicanBackground(context.Background(), account.ID, "claude-opus-5-6", &PelicanTestConfig{
			Prompt:          "6 * 7",
			ReasoningEffort: "medium",
			Quality:         &QualityPolicy{Action: QualityActionRemoveModel},
		})
		require.NoError(t, err)
		require.Equal(t, "success", res.Status)
		require.False(t, gjson.GetBytes(upstream.lastBody, "max_completion_tokens").Exists())

		// 3. Quality judge request.
		svc, upstream = adaptiveCNAccountTestService(account, chatSSEOKResponse(`{"verdict":"correct","reason":"exact"}`, "stop"))
		judgeOut, err := svc.runQualityJudgeRequest(context.Background(), account.ID, "claude-opus-5-6", "grade answer")
		require.NoError(t, err)
		require.Contains(t, judgeOut, `"verdict":"correct"`)
		require.False(t, gjson.GetBytes(upstream.lastBody, "max_completion_tokens").Exists())

		// 4. Candy scheduled question.
		svc, upstream = adaptiveCNAccountTestService(account, chatSSEOKResponse("21", "stop"))
		res, err = svc.RunPelicanBackground(context.Background(), account.ID, "claude-opus-5-6", &PelicanTestConfig{
			QuestionKind:    "candy",
			Prompt:          CandyPrompt,
			ReasoningEffort: "medium",
		})
		require.NoError(t, err)
		require.Equal(t, "success", res.Status)
		require.False(t, gjson.GetBytes(upstream.lastBody, "max_completion_tokens").Exists())

		// 5. observeOnly / modelTrace / ciallo / lowCostProbe contexts.
		for _, tc := range []struct {
			name    string
			wrapCtx func(context.Context) context.Context
			wantMax int64
		}{
			{
				name: "observeOnly",
				wrapCtx: func(ctx context.Context) context.Context {
					return withPelicanTestOptions(ctx, pelicanTestOptions{observeOnly: true, reasoningEffort: "high"})
				},
			},
			{
				name: "modelTrace",
				wrapCtx: func(ctx context.Context) context.Context {
					ctx = context.WithValue(ctx, modelTraceContextKey{}, modelTraceEnvironment{Protocol: "chat_completions"})
					return withPelicanTestOptions(ctx, pelicanTestOptions{reasoningEffort: "high"})
				},
			},
			{
				name: "ciallo",
				wrapCtx: func(ctx context.Context) context.Context {
					ctx = context.WithValue(ctx, cialloContextKey{}, true)
					return withPelicanTestOptions(ctx, pelicanTestOptions{reasoningEffort: "high"})
				},
			},
			{
				name: "lowCostProbe",
				wrapCtx: func(ctx context.Context) context.Context {
					ctx = context.WithValue(ctx, accountProbeKey{}, true)
					return withPelicanTestOptions(ctx, pelicanTestOptions{reasoningEffort: "high"})
				},
				wantMax: 128,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				svc, upstream := adaptiveCNAccountTestService(account, chatSSEOKResponse("ok", "stop"))
				c, _ := newTestContext()
				c.Request = c.Request.WithContext(tc.wrapCtx(c.Request.Context()))
				require.NoError(t, svc.testOpenAIChatCompletionsConnection(c, account, "claude-opus-5-6", "probe", "https://chat-upstream.example/v1", "fixture-api-key"))
				if tc.wantMax == 0 {
					require.False(t, gjson.GetBytes(upstream.lastBody, "max_completion_tokens").Exists())
				} else {
					require.Equal(t, tc.wantMax, gjson.GetBytes(upstream.lastBody, "max_completion_tokens").Int())
				}
			})
		}
	})
}

func TestPelicanStreamTruncationAndRefusalParity(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("chat completions rejects finish_reason length and content_filter while preserving trailing usage", func(t *testing.T) {
		for _, tc := range []struct {
			name         string
			content      string
			finishReason string
			wantErr      string
			wantOutput   bool
		}{
			{
				name:         "partial HTML cut off by length",
				content:      `<!DOCTYPE html><html><body><svg viewBox="0 0 1200 675"><path d="M689 `,
				finishReason: "length",
				wantErr:      pelicanErrMaxTokens,
				wantOutput:   true,
			},
			{
				name:         "thinking consumed full budget before any visible text",
				content:      "",
				finishReason: "length",
				wantErr:      pelicanErrMaxTokens,
				wantOutput:   false,
			},
			{
				name:         "content filter refusal",
				content:      "",
				finishReason: "content_filter",
				wantErr:      pelicanErrRefused,
				wantOutput:   false,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				account := newClaudeChatCompletionsAccount(nil)
				account.Extra[AccountCostMultiplierExtraKey] = 0.1
				svc, _ := adaptiveCNAccountTestService(account, chatSSEOKResponse(tc.content, tc.finishReason))

				collector := &pelicanTestUsageCollector{model: "claude-sonnet-4"}
				ctx := context.WithValue(context.Background(), pelicanTestUsageKey{}, collector)
				res, err := svc.RunPelicanBackground(ctx, account.ID, "claude-opus-5-6", &PelicanTestConfig{
					QuestionKind:    "pelican",
					Prompt:          "draw a pelican",
					ReasoningEffort: "high",
				})
				require.NoError(t, err)
				require.Equal(t, "failed", res.Status)
				require.Equal(t, tc.wantErr, res.ErrorMessage)
				require.Equal(t, tc.wantOutput, res.ResponseText != "")
				require.False(t, pelicanGroupTestRetryable(res))

				// Trailing usage chunk after finish_reason must still be metered completely.
				cost, incomplete := collector.cost(newTestBillingService(), account)
				require.NotNil(t, cost)
				require.Positive(t, *cost)
				require.False(t, incomplete)
			})
		}
	})

	t.Run("responses stream rejects response.incomplete and incomplete status on Pelican runs", func(t *testing.T) {
		svc := &AccountTestService{cfg: &config.Config{}}
		for _, tc := range []struct {
			name string
			sse  string
			want string
		}{
			{
				name: "response.incomplete max_output_tokens",
				sse: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"<svg>\"}\n\n" +
					"data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"}}}\n\n",
				want: pelicanErrMaxTokens,
			},
			{
				name: "response.incomplete content_filter",
				sse:  "data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"content_filter\"}}}\n\n",
				want: pelicanErrRefused,
			},
			{
				name: "response.completed with incomplete status",
				sse:  "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"}}}\n\n",
				want: pelicanErrMaxTokens,
			},
			{
				name: "response.refusal.done followed by response.completed",
				sse: "data: {\"type\":\"response.refusal.done\",\"refusal\":\"policy\"}\n\n" +
					"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[]}}\n\n",
				want: pelicanErrRefused,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				ctx := withPelicanTestOptions(context.Background(), pelicanTestOptions{prompt: "draw", reasoningEffort: "high"})
				c.Request = httptest.NewRequest(http.MethodPost, "/test", nil).WithContext(ctx)

				err := svc.processOpenAIStream(c, strings.NewReader(tc.sse))
				require.Error(t, err)
				_, msg := parsePelicanOutput(w.Body.String())
				require.Equal(t, tc.want, msg)
			})
		}
	})

	t.Run("gemini stream rejects MAX_TOKENS and SAFETY on Pelican runs without affecting connectivity probes", func(t *testing.T) {
		svc := &AccountTestService{cfg: &config.Config{}}
		maxTokensSSE := `data: {"candidates":[{"content":{"parts":[{"text":"<svg>"}]},"finishReason":"MAX_TOKENS"}]}` + "\n\n"

		// Pelican run fails with pelicanErrMaxTokens.
		wPelican := httptest.NewRecorder()
		cPelican, _ := gin.CreateTestContext(wPelican)
		cPelican.Request = httptest.NewRequest(http.MethodPost, "/test", nil).WithContext(
			withPelicanTestOptions(context.Background(), pelicanTestOptions{prompt: "draw", reasoningEffort: "high"}),
		)
		require.Error(t, svc.processGeminiStream(cPelican, strings.NewReader(maxTokensSSE)))
		_, msg := parsePelicanOutput(wPelican.Body.String())
		require.Equal(t, pelicanErrMaxTokens, msg)

		// Safety block fails with pelicanErrRefused.
		wSafety := httptest.NewRecorder()
		cSafety, _ := gin.CreateTestContext(wSafety)
		cSafety.Request = httptest.NewRequest(http.MethodPost, "/test", nil).WithContext(
			withPelicanTestOptions(context.Background(), pelicanTestOptions{prompt: "draw", reasoningEffort: "high"}),
		)
		safetySSE := `data: {"promptFeedback":{"blockReason":"SAFETY"}}` + "\n\n"
		require.Error(t, svc.processGeminiStream(cSafety, strings.NewReader(safetySSE)))
		_, safetyMsg := parsePelicanOutput(wSafety.Body.String())
		require.Equal(t, pelicanErrRefused, safetyMsg)

		// Ordinary connectivity probe (no Pelican options) still succeeds once Gemini answers.
		wProbe := httptest.NewRecorder()
		cProbe, _ := gin.CreateTestContext(wProbe)
		cProbe.Request = httptest.NewRequest(http.MethodPost, "/test", nil)
		require.NoError(t, svc.processGeminiStream(cProbe, strings.NewReader(maxTokensSSE)))
		require.Contains(t, wProbe.Body.String(), `"type":"test_complete","success":true`)
	})
}

func TestPelicanCompleteArtworkValidationAndShowcaseGate(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name   string
		output string
		substr string
	}{
		{
			name:   "plain text without HTML or SVG",
			output: "Here is a description of a pelican riding a bicycle.",
			substr: "did not return HTML or SVG",
		},
		{
			name:   "mid-tag SVG path truncation inside HTML document",
			output: "<!DOCTYPE html>\n<html lang=\"zh-CN\">\n<body>\n<svg viewBox=\"0 0 1200 675\">\n  <g><path d=\"M689 ",
			substr: "truncated HTML",
		},
		{
			name:   "HTML document missing closing html tag",
			output: "<!DOCTYPE html><html><head><title>Pelican</title></head><body><svg><circle cx=\"10\" cy=\"10\" r=\"5\"/></svg></body>",
			substr: "truncated HTML",
		},
		{
			name:   "HTML closing tag truncated before angle bracket",
			output: "<!DOCTYPE html><html><body><svg><circle r=\"5\"/></svg></body></html",
			substr: "truncated HTML",
		},
		{
			name:   "SVG closing tag truncated before angle bracket",
			output: "<svg viewBox=\"0 0 100 100\"><circle r=\"5\"/></svg",
			substr: "truncated SVG",
		},
		{
			name:   "closed HTML document with unclosed inner svg",
			output: "<!DOCTYPE html><html><body><svg viewBox=\"0 0 100 100\"><rect width=\"10\" height=\"10\"/></body></html>",
			substr: "incomplete drawing",
		},
		{
			name:   "closed HTML document with unclosed inner canvas",
			output: "<!DOCTYPE html><html><body><canvas id=\"scene\"></body></html>",
			substr: "incomplete drawing",
		},
		{
			name:   "unclosed script containing literal closing html string",
			output: "<!DOCTYPE html><html><body><svg><circle r=\"5\"/></svg><script>const fakeEnd = \"</html>\"; function tick() {",
			substr: "truncated HTML",
		},
		{
			name:   "nested bare multi-svg truncated after inner svg closes",
			output: "<svg viewBox=\"0 0 800 600\"><svg x=\"10\" y=\"10\" width=\"100\" height=\"100\"><circle r=\"5\"/></svg><path d=\"M10 20 ",
			substr: "truncated SVG",
		},
	}

	cfg := &PelicanTestConfig{QuestionKind: "pelican", Prompt: "draw a pelican"}
	for _, tc := range rejected {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			errMsg := pelicanCompleteArtworkError(tc.output)
			require.Contains(t, errMsg, tc.substr)
			require.Contains(t, intelligenceTestOutputError(cfg, tc.output), tc.substr)

			repo := &showcaseRepoStub{}
			showcase := &PelicanShowcaseService{repo: repo, settings: enabledShowcase()}
			showcase.PublishGroupResult(context.Background(), 4, groupTestSuccess(99, tc.output))
			require.Empty(t, repo.published, "truncated or non-artwork response must never publish to showcase")
		})
	}

	accepted := []struct {
		name   string
		output string
	}{
		{
			name: "complete HTML with CSS, SVG, comments, and JS comparison operators",
			output: `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <style>html, body { margin: 0; } svg { width: 100vw; height: 100vh; }</style>
</head>
<body>
  <!-- <svg> inside comment is ignored -->
  <svg viewBox="0 0 1200 675" xmlns="http://www.w3.org/2000/svg">
    <g id="wheel"><circle cx="400" cy="480" r="80"/></g>
  </svg>
  <script>
    const tagHint = "<svg>";
    for (let i = 0; i < 16 && i > -1; i++) {}
  </script>
</body>
</html>`,
		},
		{
			name: "HTML with nested and sibling multi-svg elements",
			output: `<!DOCTYPE html><html><body>` +
				`<svg viewBox="0 0 800 600"><svg x="20" y="20" width="100" height="100"><circle cx="50" cy="50" r="30"/></svg><path d="M0 0L50 50"/></svg>` +
				`<svg viewBox="0 0 100 40"><rect width="100" height="40"/></svg>` +
				`</body></html>`,
		},
		{
			name: "bare nested multi-svg with self-closing SVG title",
			output: `<svg viewBox="0 0 800 600" xmlns="http://www.w3.org/2000/svg"><title/>` +
				`<svg x="10" y="10" width="120" height="120"><circle cx="60" cy="60" r="40"/></svg>` +
				`<rect x="0" y="500" width="800" height="100"/></svg>`,
		},
		{
			name:   "self-closing bare svg",
			output: `<svg viewBox="0 0 100 100" />`,
		},
		{
			name: "markdown-fenced HTML with leading and trailing tag mentions in prose",
			output: "Here is a single-file `<html>` and `<svg>` animation:\n```html\n" +
				"<!DOCTYPE html><html><body><svg viewBox=\"0 0 400 300\"><circle cx=\"200\" cy=\"150\" r=\"40\"/></svg></body></html>\n" +
				"```\nNote: the `<svg>` uses `viewBox` for scaling.",
		},
		{
			name:   "unfenced HTML preceded by prose mentioning html and followed by trailing explanation",
			output: "Below is the <html> document:\n<!DOCTYPE html>\n<html><body><svg><rect width=\"10\" height=\"10\"/></svg></body></html>\nEnjoy the <svg>!",
		},
	}

	for _, tc := range accepted {
		t.Run("accept/"+tc.name, func(t *testing.T) {
			require.Empty(t, pelicanCompleteArtworkError(tc.output))
			require.Empty(t, intelligenceTestOutputError(cfg, tc.output))

			repo := &showcaseRepoStub{}
			showcase := &PelicanShowcaseService{repo: repo, settings: enabledShowcase()}
			showcase.PublishGroupResult(context.Background(), 4, groupTestSuccess(101, tc.output))
			require.Len(t, repo.published, 1)
		})
	}

	// Self-test SSE collector also rejects truncated SVG after message_stop.
	w := &pelicanSelfStream{ResponseRecorder: httptest.NewRecorder(), cancel: func() {}}
	_, err := w.WriteString("data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"<svg><path d=\\\"M10 \"}}\n" +
		"data: {\"type\":\"message_stop\"}\n")
	require.NoError(t, err)
	body, code := w.result()
	require.Empty(t, body)
	require.Equal(t, "incomplete", code)
}
