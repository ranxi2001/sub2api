package admin

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLoadBalancerDisabledDoesNotAcceptMutations(t *testing.T) {
	t.Setenv("SUB2API_LB_SOCKET", "")
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &SystemHandler{}
	r.GET("/cluster", h.LoadBalancerState)
	r.POST("/cluster", h.LoadBalancerAction)
	get := httptest.NewRecorder()
	r.ServeHTTP(get, httptest.NewRequest("GET", "/cluster", nil))
	require.Equal(t, 200, get.Code)
	require.Contains(t, get.Body.String(), `"configured":false`)
	post := httptest.NewRecorder()
	r.ServeHTTP(post, httptest.NewRequest("POST", "/cluster", strings.NewReader(`{}`)))
	require.Equal(t, 503, post.Code)
}

func TestLoadBalancerForwardsOnlyFixedPathsOverUnixSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "control.sock")
	l, err := net.Listen("unix", socket)
	require.NoError(t, err)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/tasks", r.URL.Path)
		require.Empty(t, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"code":0,"data":{"id":"fixture"}}`))
	})}
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { _ = server.Close() })
	t.Setenv("SUB2API_LB_SOCKET", socket)
	r := gin.New()
	r.POST("/cluster", (&SystemHandler{}).LoadBalancerAction)
	out := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/cluster", strings.NewReader(`{"kind":"drain"}`))
	req.Header.Set("Authorization", "private-fixture-token")
	r.ServeHTTP(out, req)
	require.Equal(t, 202, out.Code)
	require.Contains(t, out.Body.String(), "fixture")
}

func TestManagedSiteRejectsRacingSingleNodeUpdater(t *testing.T) {
	t.Setenv("SUB2API_LB_SOCKET", "/run/sub2api-lb/controller.sock")
	r := gin.New()
	h := &SystemHandler{}
	r.POST("/update", h.PerformUpdate)
	r.POST("/rollback", h.Rollback)
	r.POST("/restart", h.RestartService)
	for _, path := range []string{"/update", "/rollback", "/restart"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(`{}`)))
		require.Equal(t, 409, w.Code)
		require.Contains(t, w.Body.String(), "load balancer panel")
	}
}

func TestStandaloneUpdaterAllowedWithoutTrafficSplitting(t *testing.T) {
	cases := []struct {
		name  string
		state string
		want  int
	}{
		{"single node", `{"configured":true,"routing_enabled":true,"nodes":[{"id":"a"}]}`, 200},
		{"routing disabled", `{"configured":true,"routing_enabled":false,"nodes":[{"id":"a"},{"id":"b"}]}`, 200},
		{"multi node routing", `{"configured":true,"routing_enabled":true,"nodes":[{"id":"a"},{"id":"b"}]}`, 409},
		{"multi node no routing field", `{"configured":true,"nodes":[{"id":"a"},{"id":"b"}]}`, 409},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "control.sock")
			l, err := net.Listen("unix", socket)
			require.NoError(t, err)
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "/state", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.state))
			})}
			go func() { _ = server.Serve(l) }()
			t.Cleanup(func() { _ = server.Close() })
			t.Setenv("SUB2API_LB_SOCKET", socket)
			r := gin.New()
			r.POST("/update", func(c *gin.Context) {
				if requireStandaloneUpdater(c) {
					c.Status(http.StatusOK)
				}
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("POST", "/update", strings.NewReader(`{}`)))
			require.Equal(t, tc.want, w.Code)
		})
	}
}
