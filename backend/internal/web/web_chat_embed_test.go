//go:build embed

package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestWebChatEmbeddedRoutes(t *testing.T) {
	t.Setenv("WEB_CHAT_ENABLED", "true")
	assets := fstest.MapFS{"chat/index.html": {Data: []byte("<script>workbench()</script>")}, "chat/_app/immutable/start.js": {Data: []byte("workbench")}}
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set(middleware.CSPNonceKey, "fixture")
		if !serveWebChat(c, assets, http.FileServer(http.FS(assets))) {
			c.Next()
		}
	})
	engine.GET("/chat/api/*path", func(c *gin.Context) { c.Status(204) })
	engine.POST("/chat/completions", func(c *gin.Context) { c.Status(202) })
	for _, test := range []struct {
		method, path string
		status       int
		contains     string
	}{
		{"GET", "/chat/", 200, `nonce="fixture"`},
		{"GET", "/chat/c/a", 200, "workbench()"},
		{"GET", "/chat/_app/immutable/start.js", 200, "workbench"},
		{"GET", "/chat/_app/immutable/missing.js", 404, ""},
		{"GET", "/chat/api/config", 204, ""},
		{"POST", "/chat/completions", 202, ""},
	} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(test.method, test.path, nil))
		require.Equal(t, test.status, w.Code, test.path)
		require.Contains(t, w.Body.String(), test.contains)
	}
}
