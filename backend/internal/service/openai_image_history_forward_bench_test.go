//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Unlike httpUpstreamRecorder.Do, discard the wire rather than retaining
// additional copies in the benchmark.
type discardCodexImageUpstream struct{ httpUpstreamRecorder }

func (u *discardCodexImageUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	defer req.Body.Close()
	if req.Header.Get("Content-Encoding") != "zstd" {
		return nil, fmt.Errorf("expected zstd")
	}
	if _, err := io.Copy(io.Discard, req.Body); err != nil {
		return nil, err
	}
	const completed = `{"id":"resp_mock","object":"response","status":"completed","model":"gpt-6.3-astra","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(codexCompletedSSE(completed)))}, nil
}

func BenchmarkCodexImageHistoryForward(b *testing.B) {
	const images = 66
	var buf bytes.Buffer
	buf.Grow(images*(1<<20) + 65536)
	buf.WriteString(`{"model":"gpt-6.3-astra","instructions":"test","store":false,"stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}`)
	rng := rand.NewChaCha8([32]byte{})
	raw := make([]byte, 768<<10)
	for i := range images {
		fmt.Fprintf(&buf, `,{"type":"custom_tool_call","name":"exec","call_id":"call_%d","input":"run()"},{"type":"custom_tool_call_output","call_id":"call_%d","output":[{"type":"input_image","image_url":"data:image/png;base64,`, i, i)
		_, _ = rng.Read(raw)
		buf.Write(base64.StdEncoding.AppendEncode(buf.AvailableBuffer(), raw))
		buf.WriteString(`"}]}`)
	}
	buf.WriteString(`],"tools":[{"type":"custom","name":"exec","description":"local"}]}`)
	body := buf.Bytes()
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		s := newAstraOAuthSetup(b, false)
		s.account.Extra["codex_request_compression"] = true
		s.svc.httpUpstream = &discardCodexImageUpstream{}
		if _, err := s.svc.Forward(context.Background(), s.c, s.account, body); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCodexImageReplayVetoStillForwards(t *testing.T) {
	const content = `[{"type":"input_image","image_url":"data:image/png;base64,AAAA"},{"type":"input_text","text":"compare"},{"type":"input_image","image_url":"data:image/png;base64,AQID"}]`
	body := []byte(`{"model":"gpt-6.3-astra","instructions":"test","store":false,"stream":true,"input":[{"type":"message","role":"user","content":` + content + `}]}`)
	for _, legacy := range []bool{false, true} {
		s := newAstraOAuthSetup(t, false)
		s.svc.cfg.Gateway.OpenAILegacyCompatibilityMode = legacy
		s.upstream.resp = wsSSEGuardHTTPUpstream().resp
		PreserveOpenAIWSHandshakeClientSource(s.c, body)
		result, err := s.svc.Forward(s.c.Request.Context(), s.c, s.account, body)
		require.NoError(t, err)
		require.NotNil(t, result)
		require.Len(t, s.upstream.requests, 1)
		require.JSONEq(t, content, gjson.GetBytes(s.upstream.lastBody, "input.0.content").Raw)
		require.Contains(t, s.rec.Body.String(), "response.completed")
	}
}

// Measure Forward with an already frozen client decision, as in the HTTP
// handler. Keep the original admission scan out of the timed region.
func BenchmarkCodexImageForwardWithSource(b *testing.B) {
	const prefix = `{"model":"gpt-6.3-astra","instructions":"test","store":false,"stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"},{"type":"input_image","image_url":"data:image/png;base64,`
	const suffix = `"}]}]}`
	body := []byte(prefix + strings.Repeat("AAAA", 2<<20) + suffix)
	setup := newAstraOAuthSetup(b, false)
	PreserveOpenAIWSHandshakeClientSource(setup.c, body)
	ctx := setup.c.Request.Context()
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		s := newAstraOAuthSetup(b, false)
		s.c.Request = s.c.Request.WithContext(ctx)
		s.account.Extra["codex_request_compression"] = true
		s.svc.httpUpstream = &discardCodexImageUpstream{}
		if _, err := s.svc.Forward(ctx, s.c, s.account, body); err != nil {
			b.Fatal(err)
		}
	}
}
