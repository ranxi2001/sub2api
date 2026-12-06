//go:build unit

package admin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUserDisplayListDoesNotSample(t *testing.T) {
	admin := newStubAdminService()
	admin.users = []service.User{{ID: 42}}
	h := NewUserHandler(admin, nil, nil, nil, nil, nil, nil)
	h.displayCache = service.NewUserDisplayCache(func(context.Context, []int64) (map[int64]int, error) { panic("list must never sample") }, nil)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/v1/admin/users", nil)
	h.List(c)
	require.Equal(t, 200, c.Writer.Status())
}
func TestUserDisplayEndpointInputAndScope(t *testing.T) {
	for _, tc := range []struct {
		ids        string
		restricted bool
		status     int
	}{
		{"42", false, 200}, {"42,42", false, 200}, {"", false, 400}, {"-1", false, 400}, {"1,no", false, 400}, {strings.Repeat("1,", 1000) + "2", false, 400}, {"42", true, 403},
	} {
		t.Run(tc.ids[:min(15, len(tc.ids))], func(t *testing.T) {
			h := NewUserHandler(newStubAdminService(), nil, nil, nil, nil, nil, nil)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("GET", "/api/v1/admin/users/live-usage?user_ids="+tc.ids, nil)
			if tc.restricted {
				c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"users.read"}}}))
			}
			h.GetLiveUsage(c)
			require.Equal(t, tc.status, w.Code)
			if tc.status == 200 {
				require.Contains(t, w.Body.String(), `"value":null`)
			}
		})
	}
}
