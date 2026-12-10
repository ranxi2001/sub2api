package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Uses only pre-existing constructors so this contract also compiles against
// the pre-feature baseline. A missing route is an HTTP assertion failure.
func TestVideoTaskRoutesRequireSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterUserRoutes(router.Group("/api/v1"), &handler.Handlers{},
		func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) },
		func(c *gin.Context) { c.Next() }, nil, nil)
	for _, path := range []string{"/api/v1/video-tasks", "/api/v1/video-tasks/1489f9a5-08cb-408e-9549-5ca9a0842ee0"} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			require.Equal(t, http.StatusUnauthorized, w.Code, "video task metadata must be behind the session boundary")
		})
	}
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/video-tasks", nil))
		require.Equal(t, http.StatusNotFound, w.Code, "the panel must not submit or delete generation jobs")
	}
}
