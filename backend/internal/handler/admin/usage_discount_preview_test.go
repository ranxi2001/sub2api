//go:build unit

package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestDiscountPreviewRejectsInvalidAndObserver(t *testing.T) {
	for _, tc := range []struct {
		q        string
		observer bool
		status   int
	}{{"group_id=1", false, 400}, {"group_id=1&min_spend=-1", false, 400}, {"group_id=1&min_spend=0&margin_reduction_bps=10001", false, 400}, {"group_id=1&min_spend=1&margin_reduction_bps=0", false, 400}, {"group_id=1&min_spend=1&top_n=0", false, 400}, {"group_id=1&min_spend=1&algorithm=unknown", false, 400}, {"group_id=1&min_spend=1&margin_bps=10001", false, 400}, {"group_id=1&min_spend=1", true, 403}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/preview?"+tc.q, nil)
		if tc.observer {
			c.Request = c.Request.WithContext(service.WithObserverScope(c.Request.Context(), []int64{1}))
		}
		(&UsageHandler{}).PreviewUsageDiscount(c)
		require.Equal(t, tc.status, w.Code)
	}
}
