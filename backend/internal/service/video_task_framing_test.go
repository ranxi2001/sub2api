//go:build unit

package service

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoTaskBufferedResponseFraming(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, compressed := range []bool{false, true} {
		name := "identity"
		if compressed {
			name = "gzip"
		}
		t.Run(name, func(t *testing.T) {
			body := []byte(`{"id":"fixture","prompt":"海浪","status":"queued"}`)
			if compressed {
				var buffer bytes.Buffer
				writer := gzip.NewWriter(&buffer)
				_, err := writer.Write(body)
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				body = buffer.Bytes()
			}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Header("Content-Length", "777777")
			resp := &http.Response{StatusCode: http.StatusAccepted, Header: http.Header{
				"Content-Type": {"application/json"}, "Content-Length": {"999999"}, "Transfer-Encoding": {"chunked"},
			}}
			if compressed {
				resp.Header.Set("Content-Encoding", "gzip")
			}
			filter := responseheaders.CompileHeaderFilter(config.ResponseHeaderConfig{Enabled: true,
				AdditionalAllowed: []string{"Content-Length", "Transfer-Encoding"}, ForceRemove: []string{"Content-Length"}})
			writeGrokMediaResponse(c, resp, body, filter)
			c.Writer.Flush()
			require.Equal(t, strconv.Itoa(len(body)), recorder.Header().Get("Content-Length"))
			require.Equal(t, body, recorder.Body.Bytes(), "do not recompress or change buffered bytes")
			require.Empty(t, recorder.Header().Get("Transfer-Encoding"))
			require.Equal(t, resp.Header.Get("Content-Encoding"), recorder.Header().Get("Content-Encoding"))
		})
	}
	for _, code := range []int{http.StatusNoContent, http.StatusNotModified} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		writeGrokMediaResponse(c, &http.Response{StatusCode: code, Header: make(http.Header)}, nil, nil)
		require.Empty(t, recorder.Header().Get("Content-Length"), "preserve body-forbidden status semantics")
	}
}
