package handler

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

var videoTaskPromptURL = regexp.MustCompile(`(?i)(?:https?://|data:)[^\s<>"']+`)

// Capture only the accepted request's metadata, never the body or upstream
// receipt. A history outage must not turn an accepted paid POST into a retry.
func (h *OpenAIGatewayHandler) rememberVideoTask(c *gin.Context, endpoint service.GrokMediaEndpoint,
	key *service.APIKey, account *service.Account, taskID, model, startedAt string, info service.GrokMediaRequestInfo,
) {
	if h.videoTasks == nil {
		return
	}
	task := buildVideoTask(c, endpoint, key, account, taskID, model, startedAt, info)
	// Critical binding and the success reply have already completed. Persist
	// history synchronously with its own deadline, even if the caller disconnects;
	// this cannot delay or cancel those earlier critical writes. No goroutine.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 2*time.Second)
	defer cancel()
	if err := h.videoTasks.Create(ctx, &task); err != nil {
		// Database errors can echo values. Do not log them or raw task metadata.
		logger.L().Warn("video_task.history_write_failed", zap.Int64("user_id", key.UserID), zap.Int64("api_key_id", key.ID))
	}
}

func buildVideoTask(c *gin.Context, endpoint service.GrokMediaEndpoint, key *service.APIKey, account *service.Account, taskID, model, startedAt string, info service.GrokMediaRequestInfo) service.VideoTask {
	created, err := time.Parse(time.RFC3339Nano, startedAt)
	if err != nil {
		created = time.Now()
	}
	for _, secret := range []string{key.Key, account.GetCredential("api_key"), account.GetCredential("access_token")} {
		if secret != "" {
			model = strings.ReplaceAll(model, secret, "[redacted]")
		}
	}
	model = service.VideoTaskPublicText(model)
	task := service.VideoTask{ID: uuid.NewString(), TaskID: taskID, UserID: key.UserID, APIKeyID: key.ID,
		AccountID: account.ID, GroupID: key.GroupID, Platform: account.Platform, Model: model, Protocol: string(endpoint), Endpoint: GetInboundEndpoint(c),
		Status: "submitted", CreatedAt: created.UTC()}
	prompt := info.Prompt
	for _, secret := range []string{key.Key, account.GetCredential("api_key"), account.GetCredential("access_token")} {
		if secret != "" {
			prompt = strings.ReplaceAll(prompt, secret, "[redacted]")
		}
	}
	prompt = videoTaskPromptURL.ReplaceAllString(prompt, "[link removed]")
	if preview := securityaudit.BuildPromptPreview(strings.ReplaceAll(prompt, "\x00", ""), securityaudit.DefaultPromptPreviewMaxRunes); preview != "" {
		task.PromptSummary = &preview
	}
	if resolution := firstNonEmptyString(info.Size, info.Resolution); resolution != "" {
		task.RequestedResolution = &resolution
	}
	if info.DurationSeconds > 0 {
		seconds := info.DurationSeconds
		task.RequestedDurationSeconds = &seconds
	}
	return task
}
