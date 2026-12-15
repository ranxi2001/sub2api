//go:build unit

package service

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIMediaFileProbe(t *testing.T) {
	body := []byte(`{"input":[{"type":"input_file","file_id":"doc","text":"a\nb"}]}`)
	require.False(t, deepseekMayHaveFileID(body, openAIMediaFileTypes...))
	require.Equal(t, []string{"doc"}, deepseekFileIDs(body, APIProtocolResponses))
}

func TestOpenAIMediaFileIDsEscapes(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want []string
	}{
		{"ordinary tool output", `{"input":[{"type":"function_call_output","output":"line\n\"quoted\" \\u005f \u003cfoo\u003e"}]}`, nil},
		{"file in text", `{"input":[{"type":"input_text","text":"file_id\ninput_audio"}]}`, nil},
		{"audio", `{"input":[{"content":[{"type":"input_audio","FILE_ID":"a","file_id":"b"}]}]}`, []string{"a", "b"}},
		{"video", `{"input":[{"content":{"type":"input_video_reference","fi\u006ce_id":"c"}}]}`, []string{"c"}},
		{"replay", `{"input":[{"type":"video_read_call","file\u005fid":"d"}]}`, []string{"d"}},
		{"tool output", `{"input":[{"output":[{"type":"video_metadata_call","file_id":"e"}]}]}`, []string{"e"}},
		{"escaped type", `{"input":[],"InPut":[{"output":{"type":"text","t\u0079pe":"input\u005faudio","file_id":"f"}}]}`, []string{"f"}},
		{"escaped key after literal backslash", `{"input":[{"type":"input_audio","note":"\\u005f","f\u0069le_id":"g"}]}`, []string{"g"}},
		{"null", `{"input":[{"type":"input_audio","file_id":null}]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			require.Equal(t, tc.want, openAIMediaFileIDs(body))
			require.Equal(t, tc.body, string(body))
		})
	}
}

func TestOpenAIMediaFileCheckAfterRewrite(t *testing.T) {
	svc := &OpenAIGatewayService{}
	body := []byte(`{"input":[{"type":"input_audio","xxle_id":"sample","note":"a\nb"}]}`)
	ctx, err := svc.BindOpenAIMediaFiles(t.Context(), 1, body)
	require.NoError(t, err)
	require.NoError(t, svc.CheckOpenAIMediaFiles(ctx, nil, nil, body))

	copy(body[bytes.Index(body, []byte("xxle_id")):], "file_id")
	require.Error(t, svc.CheckOpenAIMediaFiles(ctx, nil, nil, body))
}

func BenchmarkResponsesFileProbes(b *testing.B) {
	// Synthetic history, with the same escape patterns as quoted tool output.
	item := `{"role":"user","content":[{"type":"input_text","text":"` + strings.Repeat("x", 2048) + `\n\"ok\" \u003ctool\u003e"}]},`
	history := `{"input":[` + strings.Repeat(item, (8<<20)/len(item))
	for _, tc := range []struct {
		name string
		tail string
	}{
		{"text", `{"type":"input_text","text":"end"}`},
		{"mention", `{"type":"function_call_output","output":"file_id in text"}`},
		{"audio", `{"type":"input_audio","file_id":"sample"}`},
		{"escaped", `{"type":"input\u005faudio","fi\u006ce_id":"sample"}`},
	} {
		body := []byte(history + tc.tail + `]}`)
		b.Run(tc.name+"/media", func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(body)))
			for b.Loop() {
				openAIMediaFileIDs(body)
			}
		})
		b.Run(tc.name+"/ingress", func(b *testing.B) {
			svc := &OpenAIGatewayService{}
			b.ReportAllocs()
			b.SetBytes(int64(len(body)))
			for b.Loop() {
				if _, _, err := svc.PrepareDeepseekFileIngress(b.Context(), PlatformOpenAI, APIProtocolResponses, 1, body); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
