package routes

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// Keep only the family binding beyond grant expiry. The reference cannot
// authorize requests and is useless without the device's HttpOnly cookie.
type chatDevice struct {
	UID, Key    int64
	Family, Ref string
}

func deviceKey(cookie string) string {
	return fmt.Sprintf("webchat:device:%x", sha256.Sum256([]byte(cookie)))
}

func (e *chatExtensions) device(c *gin.Context, ref string) (chatDevice, bool) {
	var d chatDevice
	cookie, _ := c.Cookie(chatCookie)
	if cookie == "" || ref == "" || e.Redis == nil {
		c.AbortWithStatus(409)
		return d, false
	}
	raw, err := e.Redis.Get(c.Request.Context(), deviceKey(cookie)).Result()
	if err != nil && err != redis.Nil {
		c.AbortWithStatus(503)
		return d, false
	}
	if json.Unmarshal([]byte(raw), &d) != nil || d.Ref != ref || d.Family == "" || d.UID <= 0 {
		c.AbortWithStatus(409)
		return d, false
	}
	return d, true
}

func (e *chatExtensions) issue(c *gin.Context, s chatSession) (string, bool) {
	family := c.GetString(middleware.ContextKeySessionID)
	if e.Redis == nil || e.Families == nil || family == "" {
		c.AbortWithStatus(403)
		return "", false
	}
	if ref := c.GetHeader("X-Chat-Renew"); ref != "" {
		d, ok := e.device(c, ref)
		if !ok {
			return "", false
		}
		if d.UID != s.uid || d.Key != s.key || d.Family != family {
			c.AbortWithStatus(409)
			return "", false
		}
	}
	ctx := c.Request.Context()
	live, err := e.Families.WebChatSessionActive(ctx, s.uid, family)
	if err != nil {
		c.AbortWithStatus(503)
		return "", false
	}
	if !live {
		c.AbortWithStatus(401)
		return "", false
	}
	ref := rand.Text()
	raw, _ := json.Marshal(chatDevice{s.uid, s.key, family, ref})
	if e.Redis.Set(ctx, deviceKey(s.cookie), raw, 28*24*time.Hour).Err() != nil {
		c.AbortWithStatus(503)
		return "", false
	}
	return ref, true
}

func (b *chatBridge) conditionalLogout(c *gin.Context) {
	d, ok := b.ext.device(c, c.GetHeader("X-Chat-Logout-Ref"))
	if !ok {
		return
	}
	cookie, _ := c.Cookie(chatCookie)
	ctx := c.Request.Context()
	if err := b.ext.Families.RevokeSessionFamily(ctx, d.Family); err != nil {
		c.AbortWithStatus(503)
		return
	}
	b.mu.Lock()
	delete(b.grants, cookie)
	for h := range b.pending {
		if h.family == d.Family {
			h.revoked = true
		}
	}
	b.mu.Unlock()
	b.ext.Redis.Del(ctx, deviceKey(cookie))
	c.Status(204)
}
