package repository

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

func BenchmarkCompressUpstreamRequestBodyZstd(b *testing.B) {
	payload := []byte(`{"model":"gpt-5.4","input":"` + strings.Repeat("The quick brown fox jumps over the lazy dog. ", 2048) + `"}`)
	req, err := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", bytes.NewReader(payload))
	if err != nil {
		b.Fatalf("NewRequest: %v", err)
	}
	req.ContentLength = int64(len(payload))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(payload)), nil
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !compressUpstreamRequestBody(req, "zstd", io.Discard) {
			b.Fatal("compressUpstreamRequestBody failed")
		}
	}
}
