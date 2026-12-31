package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Track only pending sign-ins. Do not hold the bridge lock across the HTTP call
// or retain an unbounded account -> epoch map after the request completes.
type chatHandoff struct {
	family  string
	uid     int64
	revoked bool
}

func (b *chatBridge) beginHandoff(uid int64, family string) *chatHandoff {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil {
		b.pending = make(map[*chatHandoff]struct{})
	}
	h := &chatHandoff{uid: uid, family: family}
	b.pending[h] = struct{}{}
	return h
}

func (b *chatBridge) finishHandoff(h *chatHandoff) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.pending, h)
}

func (b *chatBridge) revokeAccount(uid int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, s := range b.grants {
		if s.uid == uid {
			delete(b.grants, id)
		}
	}
	for h := range b.pending {
		if h.uid == uid {
			h.revoked = true
		}
	}
}

func (b *chatBridge) revokeOnLogout(c *gin.Context) {
	if c.Request.Method != http.MethodPost || c.FullPath() != "/api/v1/auth/logout" {
		return
	}
	b.clearGrant(c)
}

func (b *chatBridge) logout(c *gin.Context) {
	b.clearGrant(c)
	c.Status(http.StatusNoContent)
}

func (b *chatBridge) clearGrant(c *gin.Context) {
	if id, err := c.Cookie(chatCookie); err == nil {
		if b.ext != nil && b.ext.extended && b.ext.Redis != nil {
			b.ext.Redis.Del(c.Request.Context(), deviceKey(id))
		}
		b.mu.Lock()
		delete(b.grants, id)
		b.mu.Unlock()
		http.SetCookie(c.Writer, &http.Cookie{Name: chatAssetCookie, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/chat/api/v1/", MaxAge: -1})
		http.SetCookie(c.Writer, &http.Cookie{Name: chatCookie, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/", MaxAge: -1})
	}
}
