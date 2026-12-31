package middleware

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fixtureChatPin struct{}

func (fixtureChatPin) PinAPIKeyGroup(_ context.Context, k *service.APIKey, id int64) (*service.APIKey, error) {
	if id != 8 && id != 9 {
		return nil, service.ErrGroupNotAllowed
	}
	copyKey := *k
	copyKey.GroupID = &id
	copyKey.Group = &service.Group{ID: id, FallbackGroupID: &id, FallbackGroupIDOnInvalidRequest: &id}
	return &copyKey, nil
}

func TestWebChatPinsOnlyInternalTarget(t *testing.T) {
	k := &service.APIKey{UserID: 7, ID: 22, GroupIDs: []int64{8, 9}}
	handler := func(c *gin.Context) {
		target, ok := c.Request.Context().Value(webChatGroupKey{}).(webChatGroup)
		if !ok {
			c.Status(400)
			return
		}
		pinned, err := pinWebChatGroup(c, fixtureChatPin{}, k, target)
		if err != nil {
			return
		}
		require.Nil(t, pinned.Group.FallbackGroupID)
		require.Nil(t, pinned.Group.FallbackGroupIDOnInvalidRequest)
		require.Equal(t, target.group, *pinned.GroupID)
		require.Equal(t, target.group, pinned.Group.ID)
		c.Status(204)
	}
	for _, path := range []string{"/v1/chat/completions", "/v1/images/generations", "/v1/images/edits", "/v1beta/models/*modelAction"} {
		r := gin.New()
		r.POST(path, handler)
		if path == "/v1beta/models/*modelAction" {
			path = "/v1beta/models/nano-banana-pro:generateContent"
		}
		for _, id := range []int64{0, 8, 9, 8, 99} {
			req := httptest.NewRequest("POST", path, nil)
			req.Header.Set("X-Group-ID", "9")
			expected := 204
			if id != 0 {
				req = req.WithContext(WithWebChatGroup(req.Context(), 7, 22, id))
			} else {
				expected = 400
			}
			if id == 99 {
				expected = 403
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, expected, w.Code)
		}
	}
}
