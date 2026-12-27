//go:build embed

package web

import (
	"bytes"
	"io/fs"
	"net/http"
	"os"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// Preserve the gateway's /chat/completions alias. Only the workbench owns
// /chat/ history navigation, never the console SPA's fallback or overrides.
func serveWebChat(c *gin.Context, dist fs.FS, files http.Handler) bool {
	p := c.Request.URL.Path
	if p == "/chat/completions" || (p != "/chat" && !strings.HasPrefix(p, "/chat/")) {
		return false
	}
	if os.Getenv("WEB_CHAT_ENABLED") != "true" {
		c.AbortWithStatus(404)
		return true
	}
	if strings.HasPrefix(p, "/chat/api/") || strings.HasPrefix(p, "/chat/ws/") {
		c.Next()
		return true
	}
	if c.Request.Method != "GET" && c.Request.Method != "HEAD" {
		c.AbortWithStatus(405)
		return true
	}
	if p == "/chat" {
		c.Redirect(http.StatusTemporaryRedirect, "/chat/")
		c.Abort()
		return true
	}
	name := strings.TrimPrefix(p, "/")
	if !fs.ValidPath(strings.TrimSuffix(name, "/")) {
		c.AbortWithStatus(400)
		return true
	}
	if p != "/chat/index.html" {
		if file, err := fs.Stat(dist, name); err == nil && !file.IsDir() {
			if strings.HasPrefix(p, "/chat/_app/immutable/") {
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(c.Writer, c.Request)
			c.Abort()
			return true
		}
	}
	if strings.HasPrefix(p, "/chat/_app/") || strings.HasPrefix(p, "/chat/static/") || strings.HasPrefix(p, "/chat/assets/") {
		c.AbortWithStatus(404)
		return true
	}
	html, err := fs.ReadFile(dist, "chat/index.html")
	if err != nil {
		c.AbortWithStatus(503)
		return true
	}
	if nonce := middleware.GetNonceFromContext(c); nonce != "" {
		html = bytes.ReplaceAll(html, []byte("<script>"), []byte(`<script nonce="`+nonce+`">`))
	}
	c.Header("Cache-Control", "no-store")
	c.Data(200, "text/html; charset=utf-8", html)
	c.Abort()
	return true
}
