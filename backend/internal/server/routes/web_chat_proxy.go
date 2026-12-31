package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

// The browser never supplies a trusted identity to Open WebUI. Authenticate
// both the grant and its Sub2 login before forwarding to the private service.
func (b *chatBridge) proxyAuth(c *gin.Context) {
	r := c.Request
	p := strings.TrimPrefix(r.URL.Path, "/chat")
	if strings.ContainsRune(p, 0) || strings.ContainsRune(p, 92) || path.Clean(p) != strings.TrimSuffix(p, "/") || r.URL.RawPath != "" {
		c.AbortWithStatus(400)
		return
	}
	// This surface serves regular workspace accounts only. Never expose the
	// administrative collection endpoints even if the private service drifts.
	if strings.HasPrefix(p, "/api/v1/videos/") || p == "/api/v1/videos" ||
		(strings.HasPrefix(p, "/api/v1/images/") && (b.ext == nil || !b.ext.media || !workspaceImagePath(p))) {
		c.AbortWithStatus(404)
		return
	}
	if restrictedWorkspacePath(p) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	socket := strings.HasPrefix(p, "/ws/socket.io")
	if socket || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		origin, err := url.Parse(r.Header.Get("Origin"))
		if err != nil || !strings.EqualFold(origin.Host, r.Host) || (origin.Scheme != "https" && origin.Scheme != "http") {
			c.AbortWithStatus(403)
			return
		}
	}
	if strings.HasPrefix(p, "/api/v1/auths/") && p != "/api/v1/auths/" && p != "/api/v1/auths/update/timezone" ||
		strings.HasPrefix(p, "/api/v1/users/update") || strings.HasPrefix(p, "/api/v1/users/user/update") ||
		strings.HasPrefix(p, "/api/v1/configs/") && p != "/api/v1/configs/banners" ||
		strings.HasPrefix(p, "/ws/") && !socket {
		c.AbortWithStatus(403)
		return
	}
	if r.Method == http.MethodGet && r.Header.Get("Authorization") == "" && workspaceAsset(p) {
		if token, err := c.Cookie(chatAssetCookie); err == nil && token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
	}
	bootstrap := r.Method == http.MethodGet && (p == "/api/config" || p == "/api/version")
	b.authorize(c, !socket && !bootstrap)
}

func (b *chatBridge) serveWorkspace(c *gin.Context) {
	session, found := currentChatSession(c)
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !found || !ok || subject.UserID != session.uid || !strings.EqualFold(c.Request.Host, session.host) {
		c.AbortWithStatus(403)
		return
	}
	// Open WebUI may fall back to a process-wide model cache when the
	// user's upstream list is empty. Intersect again before returning it.
	listing := c.Request.URL.Path == "/chat/api/models"
	var allowed map[string]bool
	if listing {
		choices, err := b.choices(c.Request.Context(), session)
		if err != nil {
			c.AbortWithStatus(503)
			return
		}
		allowed = map[string]bool{}
		for _, choice := range choices {
			for _, model := range choice.Models {
				allowed[model] = true
			}
		}
	}
	// Reconstruct the outbound headers from a short allowlist. Never forward
	// browser cookies, Sub2 JWTs, custom connection credentials or proxy headers.
	proxy := httputil.ReverseProxy{
		Transport: b.transport,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(b.webui)
			p.Out.URL.Path = strings.TrimPrefix(p.In.URL.Path, "/chat")
			p.Out.URL.RawPath = ""
			p.Out.Host = b.webui.Host
			headers := make(http.Header)
			for _, k := range []string{"Accept", "Content-Type", "Range", "If-None-Match", "User-Agent", "Connection", "Upgrade", "Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Extensions", "Sec-WebSocket-Protocol"} {
				if v := p.Out.Header.Values(k); len(v) > 0 {
					headers[http.CanonicalHeaderKey(k)] = v
				}
			}
			if listing {
				headers.Del("If-None-Match")
				headers.Del("Range")
			}
			if auth := c.GetString("workspace-auth"); auth != "" {
				headers.Set("Authorization", auth)
			}
			headers.Set("X-Sub2-Email", session.email)
			if b.ext != nil && b.ext.media {
				headers.Set("X-Sub2-Media", "true")
			}
			p.Out.Header = headers
		},
		ModifyResponse: func(r *http.Response) error {
			r.Header.Del("Set-Cookie")
			r.Header.Del("Access-Control-Allow-Origin")
			if r.StatusCode == http.StatusFound && c.Request.URL.Path == "/chat/api/v1/models/model/profile/image" && r.Header.Get("Location") == "/static/favicon.png" {
				r.Header.Set("Location", "/chat/static/favicon.png")
				r.Header.Set("Cache-Control", "no-store")
				return nil
			}
			if r.StatusCode >= 300 && r.StatusCode < 400 && r.StatusCode != 304 {
				return fmt.Errorf("unexpected web chat redirect")
			}
			r.Header.Set("Cache-Control", "no-store")
			if listing && r.StatusCode == http.StatusOK {
				return filterWorkspaceModels(r, allowed)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(502) },
	}
	req := c.Request
	if strings.HasPrefix(req.URL.Path, "/chat/ws/socket.io") && strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
		// An upgraded connection no longer traverses the HTTP authentication middleware.
		ctx, cancel := context.WithDeadline(req.Context(), session.expiry)
		defer cancel()
		go b.watchWorkspaceSocket(ctx, cancel, session, 5*time.Second)
		req = req.WithContext(ctx)
	}
	proxy.ServeHTTP(c.Writer, req)
}

func (b *chatBridge) watchWorkspaceSocket(ctx context.Context, cancel context.CancelFunc, session chatSession, interval time.Duration) {
	defer cancel()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.mu.Lock()
			current, ok := b.grants[session.cookie]
			b.mu.Unlock()
			if !ok || current.revision != session.revision || current.uid != session.uid {
				return
			}
			if b.ext != nil && b.ext.extended {
				check, stop := context.WithTimeout(ctx, 2*time.Second)
				active, err := b.ext.Families.WebChatSessionActive(check, session.uid, session.family)
				stop()
				if err != nil || !active {
					return
				}
			}
		}
	}
}

// Dynamic model IDs belong to Sub2. Open WebUI must not accept a second
// model registry or custom model mutations through the workspace proxy.
func restrictedWorkspacePath(p string) bool {
	p = strings.TrimSuffix(p, "/")
	for _, prefix := range []string{
		"/api/v1/analytics", "/api/v1/chats/list/user", "/api/models/base", "/api/models/unload",
		"/api/v1/chats/all/db", "/api/v1/utils/db/download",
	} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return (p == "/api/v1/models" || strings.HasPrefix(p, "/api/v1/models/")) &&
		p != "/api/v1/models/model/profile/image"
}

func filterWorkspaceModels(r *http.Response, allowed map[string]bool) error {
	defer func() { _ = r.Body.Close() }()
	var result struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&result); err != nil {
		return err
	}
	visible := make([]json.RawMessage, 0, len(result.Data))
	for _, item := range result.Data {
		var model struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(item, &model) == nil && allowed[model.ID] {
			visible = append(visible, item)
		}
	}
	result.Data = visible
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	r.ContentLength = int64(len(data))
	r.Header.Set("Content-Length", strconv.Itoa(len(data)))
	r.Header.Del("ETag")
	return nil
}

func workspaceAsset(p string) bool {
	return p == "/api/v1/models/model/profile/image" ||
		(strings.HasPrefix(p, "/api/v1/users/") && strings.HasSuffix(p, "/profile/image")) ||
		(strings.HasPrefix(p, "/api/v1/files/") && strings.HasSuffix(p, "/content"))
}
