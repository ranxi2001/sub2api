package handler

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"regexp"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	clientip "github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

var errVideoTaskRead = errors.New("video task read unavailable")
var videoTaskNativeID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,512}$`)

type videoTaskReader interface {
	Receipt(*gin.Context, *service.VideoTask) (*service.VideoTaskReceipt, error)
	Media(*gin.Context, *service.VideoTask, string) ([]byte, string, error)
}

type videoTaskGatewayReader struct {
	keys             *service.APIKeyService
	router           *gin.Engine
	client           *http.Client
	permits          chan struct{}
	trustForwardedIP bool
}

type videoTaskReadOperation struct {
	task     *service.VideoTask
	endpoint service.GrokMediaEndpoint
}
type videoTaskOperationKey struct{}

func newVideoTaskGatewayReader(keys *service.APIKeyService, subscriptions *service.SubscriptionService, cfg *config.Config, gateway *OpenAIGatewayHandler) *videoTaskGatewayReader {
	router := gin.New() // No request logger, redirect forwarding or public listener.
	router.RedirectTrailingSlash, router.RedirectFixedPath = false, false
	_ = router.SetTrustedProxies(nil)
	router.GET("/v1/videos/panel", gin.HandlerFunc(middleware.ProvideVideoAwareKeyAuth(keys, subscriptions, cfg, gateway.videoTasks)), func(c *gin.Context) {
		op, ok := c.Request.Context().Value(videoTaskOperationKey{}).(videoTaskReadOperation)
		key, authenticated := middleware.GetAPIKeyFromContext(c)
		if !ok || !authenticated || key.UserID != op.task.UserID || key.ID != op.task.APIKeyID {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		if op.task.GroupID != nil && (key.GroupID == nil || *key.GroupID != *op.task.GroupID) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Set(ctxKeyInboundEndpoint, op.task.Endpoint)
		if op.endpoint.IsSeedance() {
			setActualUpstreamEndpoint(c, EndpointSeedanceTasks)
		}
		gateway.handleGrokMedia(c, op.endpoint, op.task.TaskID)
	})
	return &videoTaskGatewayReader{keys: keys, router: router, client: service.NewVideoTaskMediaClient(), permits: make(chan struct{}, 4), trustForwardedIP: cfg != nil && cfg.TrustForwardedIPForAPIKeyACL()}
}

// boundedVideoResponse never forwards upstream headers or bodies to the panel.
// A too-large streaming reply causes io.Copy in the existing adapter to stop.
type boundedVideoResponse struct {
	header   http.Header
	body     bytes.Buffer
	limit    int64
	code     int
	exceeded bool
}

func (w *boundedVideoResponse) Header() http.Header { return w.header }
func (w *boundedVideoResponse) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}
func (w *boundedVideoResponse) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	if int64(w.body.Len()+len(b)) > w.limit {
		w.exceeded = true
		return 0, errVideoTaskRead
	}
	return w.body.Write(b)
}
func (w *boundedVideoResponse) Flush() {}

func videoTaskEndpoint(task *service.VideoTask, content bool) (service.GrokMediaEndpoint, error) {
	switch service.GrokMediaEndpoint(task.Protocol) {
	case service.OpenAIVideoEndpointCreate:
		if content {
			return service.OpenAIVideoEndpointContent, nil
		}
		return service.OpenAIVideoEndpointStatus, nil
	case service.SeedanceEndpointCreate:
		if content {
			return "", errVideoTaskRead
		}
		return service.SeedanceEndpointStatus, nil
	case service.MiniMaxH3EndpointCreate:
		if content {
			return service.MiniMaxH3EndpointContent, nil
		}
		return service.MiniMaxH3EndpointStatus, nil
	case service.GrokMediaEndpointVideosGenerations, service.GrokMediaEndpointVideosEdits, service.GrokMediaEndpointVideosExtensions:
		if content {
			return service.GrokMediaEndpointVideoContent, nil
		}
		return service.GrokMediaEndpointVideoStatus, nil
	}
	return "", errVideoTaskRead
}

func (r *videoTaskGatewayReader) read(c *gin.Context, task *service.VideoTask, content bool) (*boundedVideoResponse, service.GrokMediaEndpoint, error) {
	endpoint, err := videoTaskEndpoint(task, content)
	if err != nil || !videoTaskNativeID.MatchString(task.TaskID) {
		return nil, "", errVideoTaskRead
	}
	key, err := r.keys.GetByID(c.Request.Context(), task.APIKeyID)
	if err != nil || key == nil || key.UserID != task.UserID {
		return nil, "", errVideoTaskRead
	}
	ctx := service.WithVideoTaskOwnerRoute(service.WithVideoTaskPanelRead(c.Request.Context()), task)
	ctx = context.WithValue(ctx, videoTaskOperationKey{}, videoTaskReadOperation{task: task, endpoint: endpoint})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://panel.internal/v1/videos/panel", nil)
	if err != nil {
		return nil, "", errVideoTaskRead
	}
	// Preserve the application's security-derived caller address without copying
	// untrusted forwarding headers into the internal router.
	req.RemoteAddr = net.JoinHostPort(clientip.GetSecurityClientIP(c, r.trustForwardedIP), "0")
	// Credentials are server-side only. All original key/IP/group/admission and
	// pinned-owner checks run again, followed by the original deduplicated billing.
	req.Header.Set("Authorization", "Bearer "+key.Key)
	limit := int64(2 << 20)
	if content {
		limit = service.VideoTaskMaxMediaBytes
	}
	w := &boundedVideoResponse{header: make(http.Header), limit: limit}
	r.router.ServeHTTP(w, req)
	if w.exceeded || ctx.Err() != nil || w.code >= 400 || w.code < 200 {
		return nil, "", errVideoTaskRead
	}
	return w, endpoint, nil
}

func (r *videoTaskGatewayReader) acquire(ctx context.Context) (func(), error) {
	select {
	case r.permits <- struct{}{}:
		return func() { <-r.permits }, nil
	case <-ctx.Done():
		return nil, errVideoTaskRead
	}
}

func (r *videoTaskGatewayReader) Receipt(c *gin.Context, task *service.VideoTask) (*service.VideoTaskReceipt, error) {
	release, err := r.acquire(c.Request.Context())
	if err != nil {
		return nil, err
	}
	defer release()
	w, endpoint, err := r.read(c, task, false)
	if err != nil || w.code >= 300 {
		return nil, errVideoTaskRead
	}
	return service.ParseVideoTaskReceipt(task, endpoint, w.body.Bytes())
}

func (r *videoTaskGatewayReader) Media(c *gin.Context, task *service.VideoTask, outputID string) ([]byte, string, error) {
	release, err := r.acquire(c.Request.Context())
	if err != nil {
		return nil, "", err
	}
	defer release()
	// Re-resolve the same opaque output against a fresh owner-authenticated
	// receipt. Signature rotation is permitted; output replacement is not.
	w, endpoint, err := r.read(c, task, false)
	if err != nil || w.code >= 300 {
		return nil, "", errVideoTaskRead
	}
	receipt, err := service.ParseVideoTaskReceipt(task, endpoint, w.body.Bytes())
	if err != nil || receipt.Status != "completed" {
		return nil, "", errVideoTaskRead
	}
	for _, output := range receipt.Outputs {
		if output.ID != outputID {
			continue
		}
		if !output.ContentProxy {
			return service.ReadVideoTaskMedia(c.Request.Context(), r.client, output.SourceURL)
		}
		content, _, err := r.read(c, task, true)
		if err != nil {
			return nil, "", errVideoTaskRead
		}
		if content.code >= 300 && content.code < 400 {
			return service.ReadVideoTaskMedia(c.Request.Context(), r.client, content.header.Get("Location"))
		}
		kind := service.VideoTaskMediaType(content.header.Get("Content-Type"), content.body.Bytes())
		if kind == "" || content.code != 200 || content.body.Len() == 0 {
			return nil, "", errVideoTaskRead
		}
		return content.body.Bytes(), kind, nil
	}
	return nil, "", errVideoTaskRead
}

func ProvideVideoTaskHandler(repo service.VideoTaskRepository, keys *service.APIKeyService, subscriptions *service.SubscriptionService, cfg *config.Config, gateway *OpenAIGatewayHandler) *VideoTaskHandler {
	h := NewVideoTaskHandler(repo)
	h.reader = newVideoTaskGatewayReader(keys, subscriptions, cfg, gateway)
	return h
}

func videoTaskReadContext(c *gin.Context, duration time.Duration) (*gin.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), duration)
	copy := c.Copy()
	copy.Request = c.Request.WithContext(ctx)
	return copy, cancel
}
