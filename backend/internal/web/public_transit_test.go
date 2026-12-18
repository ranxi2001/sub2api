//go:build embed

package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type transitPageProvider struct{ enabled bool }

func (p *transitPageProvider) GetPublicTransitRuntime(context.Context) service.PublicTransitRuntime {
	return service.PublicTransitRuntime{APIEnabled: true, PageEnabled: p.enabled}
}
func (p *transitPageProvider) GetPublicSettingsForInjection(context.Context) (any, error) {
	return map[string]string{"contact_info": "private-sentinel"}, nil
}

func TestPublicTransitPageAndDiscovery(t *testing.T) {
	p := &transitPageProvider{}
	ui, err := NewFrontendServer(p)
	require.NoError(t, err)
	r := gin.New()
	r.Use(ui.Middleware())
	r.GET(service.PublicTransitWellKnownPath, func(c *gin.Context) { c.String(http.StatusOK, "discovery") })
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	require.Contains(t, get("/home").Body.String(), "private-sentinel")
	require.Equal(t, http.StatusNotFound, get("/public/transit").Code)
	require.Equal(t, "discovery", get(service.PublicTransitWellKnownPath).Body.String())
	p.enabled = true
	w := get("/public/transit")
	require.Equal(t, http.StatusOK, w.Code)
	require.NotContains(t, w.Body.String(), "private-sentinel")
	require.Contains(t, w.Body.String(), "public_transit_page_enabled")
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	p.enabled = false
	require.Equal(t, http.StatusNotFound, get("/public/transit/").Code)
}
