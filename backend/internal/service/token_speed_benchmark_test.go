package service

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requesttiming"
)

var (
	benchOpenAIDeltaPayload = []byte(`{"type":"response.output_text.delta","sequence_number":42,"item_id":"msg_01abc","output_index":0,"content_index":0,"delta":"Hello, world! This is a streamed token chunk."}`)
	benchAnthropicDeltaLine = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello, world! This is a streamed token chunk."}}`
)

func BenchmarkOpenAISSETokenHelpers(b *testing.B) {
	imageCounter := newOpenAIImageOutputCounter()
	searchSeen := make(map[string]struct{})
	seenImages := make(map[string]struct{})
	doneItems := newResponsesStreamOutputItems()
	acc := apicompat.NewBufferedResponseAccumulator()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = normalizeCompletedImageGenerationStatus(benchOpenAIDeltaPayload)
		imageCounter.AddSSEData(benchOpenAIDeltaPayload)
		_ = countGrokNativeSearchCallsInSSEDataDedup(benchOpenAIDeltaPayload, searchSeen)
		_ = grokSearchCountWithTerminalUsage(0, benchOpenAIDeltaPayload)
		_, _ = extractImageGenerationOutputFromSSEData(benchOpenAIDeltaPayload, seenImages)
		doneItems.Observe(benchOpenAIDeltaPayload)
		_, _ = normalizeResponsesStreamingTerminalOutput(benchOpenAIDeltaPayload, acc, doneItems, nil)
	}
}

func BenchmarkAnthropicSSEParseUsagePassthrough(b *testing.B) {
	usage := &ClaudeUsage{}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parseSSEUsagePassthrough(benchAnthropicDeltaLine, usage)
	}
}

func BenchmarkAnthropicSSEFrameAssembler(b *testing.B) {
	var a anthropicSSEFrameAssembler
	dataLine := "data: " + benchAnthropicDeltaLine
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, _ = a.line("event: content_block_delta", defaultMaxLineSize)
		_, _, _, _ = a.line(dataLine, defaultMaxLineSize)
		_, _, _, _ = a.line("", defaultMaxLineSize)
	}
}

func BenchmarkParsedRequestNoOpBodyTransforms(b *testing.B) {
	// Realistic ~256 KB Anthropic /v1/messages body.
	msgContent := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 5600)
	body := []byte(`{"model":"claude-sonnet-4-5-20250929","max_tokens":4096,"stream":true,"system":"You are a helpful coding assistant.","messages":[{"role":"user","content":"` + msgContent + `"}]}`)
	parsed, err := ParseGatewayRequest(NewRequestBodyRef(body), "")
	if err != nil {
		b.Fatalf("ParseGatewayRequest failed: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cloned, err := parsed.CloneForBody(body)
		if err != nil {
			b.Fatalf("CloneForBody failed: %v", err)
		}
		for j := 0; j < 6; j++ {
			if err := cloned.ReplaceBody(body); err != nil {
				b.Fatalf("ReplaceBody failed: %v", err)
			}
		}
	}
}

func BenchmarkClaudeCodeValidatorBestSimilarity(b *testing.B) {
	v := NewClaudeCodeValidator()
	prompt := "You are Claude Code, Anthropic's official CLI for Claude. " + strings.Repeat("Follow best engineering practices and write clean, well-tested code. ", 50)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = v.bestSimilarityScore(prompt)
	}
}

func BenchmarkOpenAISSEReadPump1000Tokens(b *testing.B) {
	var streamBuf bytes.Buffer
	for i := 0; i < 1000; i++ {
		_, _ = streamBuf.WriteString("event: response.output_text.delta\n")
		_, _ = streamBuf.WriteString("data: ")
		_, _ = streamBuf.Write(benchOpenAIDeltaPayload)
		_, _ = streamBuf.WriteString("\n\n")
	}
	raw := streamBuf.Bytes()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pump := newOpenAISSEReadPump(io.NopCloser(bytes.NewReader(raw)), defaultMaxLineSize)
		for pump.Next(ctx, 30*time.Second, nil, nil) {
		}
		pump.Close()
	}
}

func BenchmarkRequestTimingContentAfterFirstToken(b *testing.B) {
	col := requesttiming.New(time.Now(), 0)
	ctx := requesttiming.With(context.Background(), col)
	// Warm up both reasoning & visible text stages (steady-state streaming).
	requesttiming.Content(ctx, []byte(`{"type":"response.reasoning_text.delta","delta":"thinking"}`), "response.reasoning_text.delta")
	requesttiming.Content(ctx, benchOpenAIDeltaPayload, "response.output_text.delta")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		requesttiming.Content(ctx, benchOpenAIDeltaPayload, "response.output_text.delta")
	}
}
