package middleware

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type gatewayHijackWriter struct {
	*httptest.ResponseRecorder
	conn net.Conn
}

func (w *gatewayHijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}

// Supplement the real-route auth contract with successful transport-interface
// checks. These are isolated handlers, not upstream SSE/WS integration evidence.
func TestGatewayPathAliasTransportInterfaces(t *testing.T) {
	r := gin.New()
	calls := 0
	r.POST("/v1/responses", func(c *gin.Context) {
		calls++
		c.Header("Content-Type", "text/event-stream")
		c.SSEvent("response.completed", gin.H{"ok": true})
		c.Writer.Flush()
	})
	r.GET("/v1/responses", func(c *gin.Context) {
		calls++
		conn, _, err := c.Writer.Hijack()
		require.NoError(t, err)
		require.NoError(t, conn.Close())
	})
	h := GatewayPathAlias(r)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/v1/responses", strings.NewReader(`{"stream":true}`)))
	require.Equal(t, 1, calls)
	require.True(t, w.Flushed)
	require.Contains(t, w.Body.String(), "event:response.completed")
	client, server := net.Pipe()
	defer func() { require.NoError(t, client.Close()) }()
	h.ServeHTTP(&gatewayHijackWriter{httptest.NewRecorder(), server}, httptest.NewRequest("GET", "/v1/v1/responses", nil))
	require.Equal(t, 2, calls)
}

func TestGatewayPathAliasRawPathAndOriginalDiagnostics(t *testing.T) {
	r, seen := newGatewayPathAliasTestRouter()
	h := GatewayPathAlias(r)
	req := httptest.NewRequest("POST", "/v1/v1/messages?key=private", strings.NewReader(`{}`))
	req.URL.RawPath = "/different/path" // inconsistent RawPath is not silently discarded
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Empty(t, *seen)
	req = httptest.NewRequest("POST", "//v1/v1//messages/?key=private", strings.NewReader(`{}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Len(t, *seen, 1)
	require.Equal(t, "//v1/v1//messages/", (*seen)[0].AliasOrig)
	require.NotContains(t, (*seen)[0].AliasOrig, "private")
}
