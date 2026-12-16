package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// StartVideoReconciliation runs only on background nodes. A database lease
// expires after a crash; neither polling nor finalization can issue a POST.
func (h *OpenAIGatewayHandler) StartVideoReconciliation() func() {
	repo, ok := h.videoTasks.(service.VideoPrechargeRepository)
	if !ok {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			for range 16 {
				if ctx.Err() != nil || !h.reconcileNextVideo(ctx, repo) {
					break
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (h *OpenAIGatewayHandler) reconcileNextVideo(parent context.Context, repo service.VideoPrechargeRepository) bool {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	defer func() {
		if recover() != nil {
			slog.Error("video reconciliation interrupted; retry scheduled")
		}
	}()
	v, err := repo.ClaimDueVideo(ctx)
	if err != nil {
		if parent.Err() == nil {
			slog.Warn("video reconciliation scan failed")
		}
		return false
	}
	if v == nil {
		return false
	}
	if v.CacheDirty {
		if !h.invalidateVideoFunding(ctx, repo, v) && v.State != "capture" && v.State != "refund" {
			return true
		}
	}
	switch v.State {
	case "review":
		slog.Warn("video submission needs review", "task_uuid", v.Task.ID)
	case "capture", "refund":
		err = repo.FinalizeVideo(ctx, v.Task.ID)
	case "submitted":
		// A private sink keeps the provider body and signed URLs out of logs.
		w := &boundedVideoResponse{header: make(http.Header), limit: 2 << 20}
		c, _ := gin.CreateTestContext(w)
		c.Request, err = http.NewRequestWithContext(ctx, http.MethodGet, "http://video.internal/v1/videos/"+v.Task.TaskID, nil)
		if err == nil {
			var result *service.OpenAIForwardResult
			result, err = h.gatewayService.PollVideoStatus(ctx, c, v)
			if err == nil {
				h.observePrechargedResult(ctx, v, result, service.OpenAIVideoEndpointStatus)
			}
		}
	}
	if err != nil && parent.Err() == nil {
		slog.Warn("video reconciliation deferred", "task_uuid", v.Task.ID, "state", v.State)
	}
	return true
}
