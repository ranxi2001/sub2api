package repository

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestHTTPUpstreamPayloadPreservesEncodingOnlyWhenOptedIn(t *testing.T) {
	plain := []byte("data: synthetic\r\n\r\n")
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, err := zw.Write(plain)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	for _, preserve := range []bool{false, true} {
		peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(compressed.Bytes())
		}))
		t.Cleanup(peer.Close)
		req, err := http.NewRequest(http.MethodPost, peer.URL, bytes.NewReader([]byte("fixture")))
		require.NoError(t, err)
		req.Header.Set("Accept-Encoding", "identity")
		if preserve {
			req = req.WithContext(service.WithHTTPUpstreamPayloadPreserved(req.Context()))
		}
		resp, err := doUpstreamRequest(peer.Client(), req)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		if preserve {
			require.Equal(t, compressed.Bytes(), body)
			require.Equal(t, "gzip", resp.Header.Get("Content-Encoding"))
		} else {
			require.Equal(t, plain, body, "normal repository decompression stays active")
			require.Empty(t, resp.Header.Get("Content-Encoding"))
		}
	}
}
