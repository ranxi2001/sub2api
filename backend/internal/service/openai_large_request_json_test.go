//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func TestOpenAIForwardLargeJSONMatchesOriginalCodec(t *testing.T) {
	for _, size := range []int{128, largeOpenAIRequestBytes, 4 << 20} {
		input := []byte(`{"model":"fixture","input":[{"type":"custom_tool_call_output","output":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", size) + `"}]}],"opaque":[9007199254740993,-0,2.3e+100,1e9999,{"n":-1.234567890123456789,"escaped":"<>&\u2028\u2029\ud800"}],"v":3,"v":4,"mixed":[null,true,false,{},[]]}`)
		var want map[string]any
		require.NoError(t, decodeOpenAIJSONUseNumber(input, &want))
		got, err := getOpenAIRequestBodyMap(nil, input)
		require.NoError(t, err)
		require.Equal(t, want, got)
		require.IsType(t, json.Number(""), got["v"])
		wantWire, err := marshalOpenAIUpstreamJSON(want)
		require.NoError(t, err)
		wire, err := marshalOpenAIForwardBody(got, len(input))
		require.NoError(t, err)
		require.True(t, bytes.Equal(wire, wantWire), "wire bytes changed at size %d", size)
	}
}

func TestOpenAIForwardLargeJSONRejectsInvalidInput(t *testing.T) {
	prefix := `{"input":"` + strings.Repeat("x", largeOpenAIRequestBytes) + `"`
	for _, tail := range []string{"", "} null", "}{}", "} !", `,"n":01}`} {
		_, err := getOpenAIRequestBodyMap(nil, []byte(prefix+tail))
		require.Error(t, err)
	}
	_, err := marshalOpenAIForwardBody(map[string]any{"bad": json.Number("invalid")}, largeOpenAIRequestBytes)
	require.Error(t, err)
}

func TestApplyCodexRequestCompressionLargeReplay(t *testing.T) {
	body := make([]byte, (8<<20)+13)
	_, err := rand.NewChaCha8([32]byte{}).Read(body)
	require.NoError(t, err)
	req := newCodexUpstreamTestRequest(t, chatgptCodexURL, body)
	req.Header.Set("Content-Length", "old")
	require.NoError(t, applyCodexRequestCompression(req, codexCompressionEnabledAccount()))
	require.Empty(t, req.Header.Get("Content-Length"))
	require.Equal(t, "zstd", req.Header.Get("Content-Encoding"))
	a, err := req.GetBody()
	require.NoError(t, err)
	defer a.Close()
	_, err = io.CopyN(io.Discard, a, 12345)
	require.NoError(t, err)
	var wire bytes.Buffer
	n, err := io.Copy(&wire, req.Body)
	require.NoError(t, err)
	require.Equal(t, req.ContentLength, n)
	require.True(t, bytes.Equal(body, decodeZstd(t, wire.Bytes())))
	require.True(t, bytes.Equal(wire.Bytes()[12345:], readRequestBody(t, a)))
	replay, err := req.GetBody()
	require.NoError(t, err)
	defer replay.Close()
	require.True(t, bytes.Equal(wire.Bytes(), readRequestBody(t, replay)))
}

func TestApplyCodexRequestCompressionLargeFailureAtomic(t *testing.T) {
	for _, fail := range []bool{true, false} {
		req := newCodexUpstreamTestRequest(t, chatgptCodexURL, []byte("original"))
		req.ContentLength = 8 << 20
		sentinel := errors.New("read failed")
		if fail {
			req.GetBody = func() (io.ReadCloser, error) {
				return io.NopCloser(io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(sentinel))), nil
			}
		}
		err := applyCodexRequestCompression(req, codexCompressionEnabledAccount())
		require.Error(t, err)
		if fail {
			require.ErrorIs(t, err, sentinel)
		}
		require.Empty(t, req.Header.Get("Content-Encoding"))
		require.Equal(t, int64(8<<20), req.ContentLength)
		require.Equal(t, "original", string(readRequestBody(t, req.Body)))
	}
}

type codexReplayProbe struct {
	*bytes.Reader
	cancel context.CancelFunc
	closed bool
}

func (r *codexReplayProbe) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if r.cancel != nil {
		r.cancel()
	}
	return n, err
}

func (r *codexReplayProbe) Close() error {
	r.closed = true
	return nil
}

func TestApplyCodexRequestCompressionLargeBoundedRead(t *testing.T) {
	const size = 8 << 20
	data := make([]byte, size+4096)
	for _, tc := range []string{"before", "during", "oversize"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := newCodexUpstreamTestRequest(t, chatgptCodexURL, data[:size]).WithContext(ctx)
			req.Header.Set("Content-Length", "8388608")
			original := req.Body
			probe := &codexReplayProbe{Reader: bytes.NewReader(data[:size])}
			switch tc {
			case "before":
				cancel()
			case "during":
				probe.cancel = cancel
			case "oversize":
				probe.Reader = bytes.NewReader(data)
			}
			req.GetBody = func() (io.ReadCloser, error) { return probe, nil }
			err := applyCodexRequestCompression(req, codexCompressionEnabledAccount())
			require.Error(t, err)
			require.True(t, original == req.Body)
			require.Equal(t, int64(size), req.ContentLength)
			require.Equal(t, "8388608", req.Header.Get("Content-Length"))
			require.Empty(t, req.Header.Get("Content-Encoding"))
			require.Equal(t, tc != "before", probe.closed)
			if tc == "oversize" {
				require.Equal(t, 4095, probe.Len())
			} else {
				require.ErrorIs(t, err, context.Canceled)
				require.Positive(t, probe.Len())
			}
		})
	}
}
