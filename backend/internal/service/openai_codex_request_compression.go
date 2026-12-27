package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// codexRequestContentEncoding is the encoding the official Codex client uses
// for Responses request bodies sent to the ChatGPT Codex backend.
const codexRequestContentEncoding = "zstd"

const largeCodexCompressionBytes = 8 << 20

// codexRequestZstdEncoder is shared by all requests. EncodeAll is safe for
// concurrent use; SpeedDefault corresponds to zstd level 3, the level used by
// the official Codex client.
var codexRequestZstdEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
})

// codexResponsesEndpoint is the parsed form of chatgptCodexURL.
var codexResponsesEndpoint = sync.OnceValue(func() *url.URL {
	parsed, err := url.Parse(chatgptCodexURL)
	if err != nil {
		panic(fmt.Sprintf("invalid chatgptCodexURL %q: %v", chatgptCodexURL, err))
	}
	return parsed
})

// isCodexResponsesUpstreamRequest reports whether req targets the ChatGPT Codex
// Responses endpoint itself. Sub-paths such as /compact are left unchanged.
func isCodexResponsesUpstreamRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodPost {
		return false
	}
	endpoint := codexResponsesEndpoint()
	return strings.EqualFold(req.URL.Scheme, endpoint.Scheme) &&
		strings.EqualFold(req.URL.Host, endpoint.Host) &&
		strings.TrimSuffix(req.URL.Path, "/") == endpoint.Path
}

// applyCodexRequestCompression compresses the final body of an upstream request
// to the ChatGPT Codex Responses endpoint with zstd when the account enables it,
// as the official Codex client does when signed in with ChatGPT. It must run
// after every step that reads or rewrites the request body. Requests that
// already carry a Content-Encoding, have no body, or target other endpoints are
// left unchanged.
func applyCodexRequestCompression(req *http.Request, account *Account) error {
	if !account.IsCodexRequestCompressionEnabled() || !isCodexResponsesUpstreamRequest(req) {
		return nil
	}
	if req.GetBody == nil || strings.TrimSpace(req.Header.Get("Content-Encoding")) != "" {
		return nil
	}
	if req.ContentLength >= largeCodexCompressionBytes {
		if err := req.Context().Err(); err != nil {
			return err
		}
	}

	bodyReader, err := req.GetBody()
	if err != nil {
		return fmt.Errorf("read codex request body for compression: %w", err)
	}
	if req.ContentLength >= largeCodexCompressionBytes {
		defer func() { _ = bodyReader.Close() }()
		return compressLargeCodexRequest(req, bodyReader)
	}
	body, err := io.ReadAll(bodyReader)
	_ = bodyReader.Close()
	if err != nil {
		return fmt.Errorf("read codex request body for compression: %w", err)
	}
	if len(body) == 0 {
		return nil
	}

	encoder, err := codexRequestZstdEncoder()
	if err != nil {
		return fmt.Errorf("create zstd encoder: %w", err)
	}
	compressed := encoder.EncodeAll(body, make([]byte, 0, len(body)/4))

	if req.Body != nil {
		_ = req.Body.Close()
	}
	req.Body = io.NopCloser(bytes.NewReader(compressed))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(compressed)), nil
	}
	req.ContentLength = int64(len(compressed))
	req.Header.Del("Content-Length")
	req.Header.Set("Content-Encoding", codexRequestContentEncoding)
	return nil
}

// Keep one copy of each compressed block. Growing a contiguous slice can
// temporarily retain both the old and new buffers for poorly compressible
// image histories. Each replay consumes its own slice headers, never the data.
type codexZstdBlocks struct {
	blocks net.Buffers
	size   int64
}

func (b *codexZstdBlocks) Write(p []byte) (int, error) {
	if len(p) > 0 {
		b.blocks = append(b.blocks, bytes.Clone(p))
		b.size += int64(len(p))
	}
	return len(p), nil
}

func (b *codexZstdBlocks) open() (io.ReadCloser, error) {
	blocks := slices.Clone(b.blocks)
	return io.NopCloser(&blocks), nil
}

type codexCompressionReader struct {
	ctx context.Context
	src io.Reader
}

func (r codexCompressionReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

// Stream from GetBody, leaving the original request intact on failure.
// One worker bounds codec scratch space independent of host CPU count.
func compressLargeCodexRequest(req *http.Request, src io.Reader) error {
	var out codexZstdBlocks
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(1<<20))
	if err != nil {
		return fmt.Errorf("create zstd encoder: %w", err)
	}
	enc.ResetContentSize(&out, req.ContentLength)
	// Probe one byte past the expected end to distinguish an exact replay
	// from an oversized source without buffering its entire tail.
	limit := min(req.ContentLength, math.MaxInt64-1) + 1
	n, readErr := enc.ReadFrom(io.LimitReader(codexCompressionReader{req.Context(), src}, limit))
	closeErr := enc.Close()
	if err := req.Context().Err(); err != nil {
		return err
	}
	if readErr != nil {
		return fmt.Errorf("read codex request body for compression: %w", readErr)
	}
	if closeErr != nil {
		return fmt.Errorf("compress codex request body: %w", closeErr)
	}
	if n != req.ContentLength {
		return fmt.Errorf("compress codex request body: read %d bytes, expected %d", n, req.ContentLength)
	}
	if req.Body != nil {
		_ = req.Body.Close()
	}
	req.Body, _ = out.open()
	req.GetBody = out.open
	req.ContentLength = out.size
	req.Header.Del("Content-Length")
	req.Header.Set("Content-Encoding", codexRequestContentEncoding)
	return nil
}
