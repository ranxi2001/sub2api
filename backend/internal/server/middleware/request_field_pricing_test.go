package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRequestFieldCheckHandsFieldsToPricing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type key struct{}
	for name, tt := range map[string]struct {
		method, body string
		seen         string
	}{
		"json":     {http.MethodPost, `{"model":"a","thinking":{"type":"enabled"}}`, `{"model":"a","thinking":{"type":"enabled"}}`},
		"not json": {http.MethodPost, "--boundary\r\n", ""},
		"get":      {http.MethodGet, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var seen, read, plan string
			router := gin.New()
			router.Use(RejectConflictingRequestFields(func(ctx context.Context, header http.Header, body []byte) context.Context {
				seen, plan = string(body), header.Get("X-Plan")
				return context.WithValue(ctx, key{}, true)
			}))
			router.Any("/", func(c *gin.Context) {
				raw, err := io.ReadAll(c.Request.Body)
				require.NoError(t, err)
				read = string(raw)
				require.Equal(t, true, c.Request.Context().Value(key{}))
			})
			req := httptest.NewRequest(tt.method, "/", strings.NewReader(tt.body))
			req.Header.Set("X-Plan", "gold")
			router.ServeHTTP(httptest.NewRecorder(), req)
			require.Equal(t, tt.seen, seen)
			require.Equal(t, tt.body, read)
			require.Equal(t, "gold", plan)
		})
	}
	captured := false
	router := gin.New()
	router.Use(RejectConflictingRequestFields(func(ctx context.Context, _ http.Header, _ []byte) context.Context {
		captured = true
		return ctx
	}))
	router.POST("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"model":"a","model":"b"}`)))
	require.Equal(t, http.StatusBadRequest, res.Code)
	require.False(t, captured, "a rejected request has no price")
}
