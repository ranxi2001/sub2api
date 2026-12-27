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
	copyKey.Group = &service.Group{ID: id, FallbackGroupID: &id}
	return &copyKey, nil
}

func TestWebChatPinsOnlyInternalTarget(t *testing.T) {
	r := gin.New()
	k := &service.APIKey{UserID: 7, ID: 22, GroupIDs: []int64{8, 9}}
	r.POST("/v1/chat/completions", func(c *gin.Context) {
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
		require.Equal(t, target.group, *pinned.GroupID)
		require.Equal(t, target.group, pinned.Group.ID)
		c.Status(204)
	})
	for _, id := range []int64{0, 8, 9, 8, 99} {
		req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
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
