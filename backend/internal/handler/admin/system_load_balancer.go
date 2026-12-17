package admin

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// The privileged executor is independent of the application it upgrades. Its
// root-owned inventory is the site boundary; browsers cannot supply hosts,
// shell commands, download URLs, service names or installation paths.
func (h *SystemHandler) LoadBalancerState(c *gin.Context)     { proxyLoadBalancer(c, "/state") }
func (h *SystemHandler) LoadBalancerReleases(c *gin.Context)  { proxyLoadBalancer(c, "/releases") }
func (h *SystemHandler) LoadBalancerAction(c *gin.Context)    { proxyLoadBalancer(c, "/tasks") }
func (h *SystemHandler) LoadBalancerRefresh(c *gin.Context)   { proxyLoadBalancer(c, "/refresh") }
func (h *SystemHandler) LoadBalancerReconcile(c *gin.Context) { loadBalancerTaskAction(c, "reconcile") }
func (h *SystemHandler) LoadBalancerCancel(c *gin.Context)    { loadBalancerTaskAction(c, "cancel") }
func (h *SystemHandler) LoadBalancerDrainDecision(c *gin.Context) {
	loadBalancerTaskAction(c, "drain-decision")
}
func loadBalancerTaskAction(c *gin.Context, action string) {
	id := c.Param("id")
	if len(id) != 36 || strings.IndexFunc(id, func(r rune) bool { return !strings.ContainsRune("0123456789abcdef-", r) }) >= 0 {
		response.Error(c, http.StatusBadRequest, "invalid task ID")
		return
	}
	proxyLoadBalancer(c, "/tasks/"+id+"/"+action)
}

func proxyLoadBalancer(c *gin.Context, path string) {
	socket := os.Getenv("SUB2API_LB_SOCKET")
	if socket == "" || !filepath.IsAbs(socket) {
		if c.Request.Method == http.MethodGet {
			response.Success(c, gin.H{"configured": false, "nodes": []any{}, "tasks": []any{}})
		} else {
			response.Error(c, http.StatusServiceUnavailable, "load balancer controller not configured")
		}
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	var body io.Reader
	if c.Request.Method == http.MethodPost {
		limited := http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024)
		data, err := io.ReadAll(limited)
		if err != nil {
			response.Error(c, http.StatusBadRequest, "request body too large")
			return
		}
		body = strings.NewReader(string(data))
	}
	req, err := http.NewRequestWithContext(ctx, c.Request.Method, "http://controller"+path, body)
	if err != nil {
		response.Error(c, http.StatusBadRequest, "invalid controller request")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "load balancer controller unavailable")
		return
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 2*1024*1024+1))
	if err != nil || len(data) > 2*1024*1024 {
		response.Error(c, http.StatusBadGateway, "invalid controller response")
		return
	}
	c.Data(res.StatusCode, "application/json", data)
}

// Prevent the legacy single-process installer from racing the site controller
// only when traffic is actually split across nodes. A single enrolled node, or
// routing disabled (no traffic splitting), has nothing to race, so the direct
// updater stays available. If the controller state cannot be read, fail closed.
func requireStandaloneUpdater(c *gin.Context) bool {
	socket := os.Getenv("SUB2API_LB_SOCKET")
	if socket == "" {
		return true
	}
	if loadBalancerSplitsTraffic(c.Request.Context(), socket) {
		response.Error(c, http.StatusConflict, "Use the load balancer panel for this managed site")
		return false
	}
	return true
}

func loadBalancerSplitsTraffic(ctx context.Context, socket string) bool {
	if !filepath.IsAbs(socket) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://controller/state", nil)
	if err != nil {
		return true
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return true
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return true
	}
	var state struct {
		RoutingEnabled *bool             `json:"routing_enabled"`
		Nodes          []json.RawMessage `json:"nodes"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2*1024*1024)).Decode(&state); err != nil {
		return true
	}
	if len(state.Nodes) <= 1 {
		return false
	}
	return state.RoutingEnabled == nil || *state.RoutingEnabled
}
