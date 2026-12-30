//go:build unit

package server_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// The archive is a fixed, unsigned synthetic ZIP; the golden includes its literal digest.
const previewContractArchive = `UEsDBBQAAAAAAKejnl2b+jimOwMAADsDAAANAAAAbWFuaWZlc3QuanNvbnsic2NoZW1hX3ZlcnNpb24iOjEsImlkIjoiY29tLmV4YW1wbGUudHJhbnNwb3J0IiwibmFtZSI6IkV4YW1wbGUgVHJhbnNwb3J0IiwidmVyc2lvbiI6IjEuMi4wIiwiZGVzY3JpcHRpb24iOiJFeGFtcGxlIHBhY2thZ2UiLCJhdXRob3IiOiJFeGFtcGxlIiwicmVxdWlyZXMiOnsic3ViMmFwaSI6Ij49MC4xLjE3MCA8MC4yLjAiLCJyZWNvbW1lbmRlZF9zdWIyYXBpX3ZlcnNpb24iOiIwLjEuMTc5IiwidGVzdGVkX3N1YjJhcGlfdmVyc2lvbnMiOlsiMC4xLjE3OSJdLCJwbHVnaW5fcHJvdG9jb2wiOjEsInRyYW5zcG9ydF9hcGkiOjEsInVpX2JyaWRnZSI6MX0sImNhcGFiaWxpdGllcyI6W3siaWQiOiJvcGVuYWkub2F1dGgub3V0Ym91bmRfdHJhbnNwb3J0LnYxIiwicGxhdGZvcm0iOiJvcGVuYWkiLCJhY2NvdW50X3R5cGUiOiJvYXV0aCJ9XSwicnVudGltZXMiOnsibGludXgtYW1kNjQiOnsicGF0aCI6ImJpbi9wbHVnaW4ifSwibGludXgtYXJtNjQiOnsicGF0aCI6ImJpbi9wbHVnaW4ifSwid2luZG93cy1hbWQ2NCI6eyJwYXRoIjoiYmluL3BsdWdpbiJ9LCJkYXJ3aW4tYXJtNjQiOnsicGF0aCI6ImJpbi9wbHVnaW4ifSwiZGFyd2luLWFtZDY0Ijp7InBhdGgiOiJiaW4vcGx1Z2luIn19LCJ1aSI6eyJlbnRyeXBvaW50IjoidWkvaW5kZXguaHRtbCJ9LCJmaWxlcyI6eyJiaW4vcGx1Z2luIjoiOWEzYTQ1ZDAxNTMxYTIwZTg5YWM2YWUxMGIwYjBiZWIwNDkyYWNkNzIxNmEzNjhhYTA2MmQxYTVmZWNhZjljZCIsInVpL2luZGV4Lmh0bWwiOiJiNjMzYTU4N2M2NTJkMDIzODZjNGYxNmY4YzZmNmFhYjczNTJkOTdmMTYzNjdjM2M0MDU3NjIxNDM3MmRkNjI4In19UEsDBBQAAAAAAKejnl0F6eDGBgAAAAYAAAAKAAAAYmluL3BsdWdpbmJpbmFyeVBLAwQUAAAAAACno55dH4cbYA0AAAANAAAADQAAAHVpL2luZGV4Lmh0bWw8aHRtbD48L2h0bWw+UEsBAhQAFAAAAAAAp6OeXZv6OKY7AwAAOwMAAA0AAAAAAAAAAAAAAIABAAAAAG1hbmlmZXN0Lmpzb25QSwECFAAUAAAAAACno55dBengxgYAAAAGAAAACgAAAAAAAAAAAAAAgAFmAwAAYmluL3BsdWdpblBLAQIUABQAAAAAAKejnl0fhxtgDQAAAA0AAAANAAAAAAAAAAAAAACAAZQDAAB1aS9pbmRleC5odG1sUEsFBgAAAAADAAMArgAAAMwDAAAAAA==`

type previewContractRepo struct{ service.PluginRepository }

func (previewContractRepo) GetByKey(_ context.Context, key string) (*service.PluginInstallation, error) {
	if key != "com.example.transport" {
		return nil, os.ErrNotExist
	}
	return &service.PluginInstallation{Version: "1.0.0", State: service.PluginStateEnabled}, nil
}

func TestPluginPreviewAPIContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	root := t.TempDir()
	cfg := &config.Config{Plugins: config.PluginConfig{DataDir: filepath.Join(root, "plugins"), AllowUnsigned: true, MaxUploadBytes: 1024 * 1024, MaxUncompressedBytes: 1024 * 1024}}
	manager := service.NewPluginManager(previewContractRepo{}, nil, cfg, service.PluginHostInfo{Version: "0.1.179"}, nil)
	router := gin.New()
	router.POST("/api/v1/admin/plugins/upload/preview", adminhandler.NewPluginHandler(manager).Preview)
	archive, err := base64.StdEncoding.DecodeString(previewContractArchive)
	require.NoError(t, err)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("plugin", "example.s2plugin")
	require.NoError(t, err)
	_, err = part.Write(archive)
	require.NoError(t, err)
	require.NoError(t, form.Close())
	request := httptest.NewRequest(http.MethodPost, "/api/v1/admin/plugins/upload/preview", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	golden, err := os.ReadFile("testdata/plugin-preview-response.json")
	require.NoError(t, err)
	require.JSONEq(t, string(golden), recorder.Body.String())
	_, err = os.Stat(cfg.Plugins.DataDir)
	require.True(t, os.IsNotExist(err), "preview must not create the plugin root")
}
