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
