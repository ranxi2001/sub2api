package middleware

import (
	"context"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type webChatGroupKey struct{}
type webChatGroup struct{ uid, key, group int64 }

// WithWebChatGroup is only used by the in-process dispatch. HTTP headers and
// query parameters never establish the selected billing group.
func WithWebChatGroup(ctx context.Context, uid, key, group int64) context.Context {
	return context.WithValue(ctx, webChatGroupKey{}, webChatGroup{uid, key, group})
}

type chatGroupPinner interface {
	PinAPIKeyGroup(context.Context, *service.APIKey, int64) (*service.APIKey, error)
}

func pinWebChatGroup(c *gin.Context, keys chatGroupPinner, key *service.APIKey, target webChatGroup) (*service.APIKey, error) {
	_, penalized := c.Get("security_penalty.original_group_id")
	if !penalized && c.FullPath() == "/v1/chat/completions" && c.Request.Method == http.MethodPost && key.UserID == target.uid && key.ID == target.key && target.group > 0 {
		pinned, err := keys.PinAPIKeyGroup(c.Request.Context(), key, target.group)
		if err == nil && pinned != nil && pinned.Group != nil && pinned.Group.ID == target.group && pinned.GroupID != nil && *pinned.GroupID == target.group {
			// Keep all bindings for queue revalidation, but never fall back to a different group.
			g := *pinned.Group
			g.FallbackGroupID = nil
			g.FallbackGroupIDOnInvalidRequest = nil
			pinned.Group = &g
			return pinned, nil
		}
	}
	AbortWithError(c, http.StatusForbidden, "WEB_CHAT_GROUP_UNAVAILABLE", "Selected web chat group is no longer available")
	return nil, service.ErrGroupNotAllowed
}
