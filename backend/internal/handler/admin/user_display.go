package admin

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *UserHandler) newDisplayCache() *service.UserDisplayCache {
	return service.NewUserDisplayCache(func(ctx context.Context, ids []int64) (map[int64]int, error) {
		if h.concurrencyService == nil {
			return nil, errors.New("concurrency display unavailable")
		}
		users := make([]service.UserWithConcurrency, len(ids))
		for i, id := range ids {
			users[i].ID = id
		}
		loads, err := h.concurrencyService.GetUsersLoadBatch(ctx, users)
		if err != nil {
			return nil, err
		}
		values := make(map[int64]int, len(loads))
		for id, load := range loads {
			if load != nil {
				values[id] = load.CurrentConcurrency
			}
		}
		return values, nil
	}, func(ctx context.Context, ids []int64) (map[int64]int, error) {
		reader, ok := h.adminService.(interface {
			GetUserRPMBatchForDisplay(context.Context, []int64) (map[int64]int, error)
		})
		if !ok {
			return nil, errors.New("RPM display unavailable")
		}
		return reader.GetUserRPMBatchForDisplay(ctx, ids)
	})
}

// GetLiveUsage returns cached observations immediately, even on a cold cache.
// Full administrators only: restricted keys must not enumerate user statistics.
func (h *UserHandler) GetLiveUsage(c *gin.Context) {
	if adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		response.Forbidden(c, "User display statistics require full administrator access")
		return
	}
	raw := strings.Split(c.Query("user_ids"), ",")
	if len(raw) > 1000 {
		response.BadRequest(c, "At most 1000 user IDs are allowed")
		return
	}
	ids := make([]int64, 0, len(raw))
	for _, value := range raw {
		id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "Invalid user ID")
			return
		}
		ids = append(ids, id)
	}
	response.Success(c, gin.H{"snapshots": h.displayCache.Read(ids, true)})
}
