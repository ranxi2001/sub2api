package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestRequestFailoverSettingsAdmin(t *testing.T) {
	repo := &pr612AdminSettingRepo{settingHandlerRepoStub{values: map[string]string{}}}
	h := NewSettingHandler(service.NewSettingService(repo, nil), nil, nil, nil, nil, nil, nil)
	call := func(method, body string, handle gin.HandlerFunc) (int, gjson.Result) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(method, "/api/v1/admin/settings/request-failover", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		handle(c)
		return rec.Code, gjson.Get(rec.Body.String(), "data")
	}

	status, data := call(http.MethodGet, "", h.GetRequestFailoverSettings)
	require.Equal(t, http.StatusOK, status)
	require.JSONEq(t, `{"enabled":false,"first_output_seconds":30,"high_effort_first_output_seconds":120,"max_timeout_switches":2}`, data.Raw)

	for _, body := range []string{
		`[`, `{"first_output_seconds":4}`, `{"first_output_seconds":1801}`, `{"first_output_seconds":1.5}`,
		`{"first_output_seconds":121}`, `{"high_effort_first_output_seconds":29}`,
		`{"max_timeout_switches":-1}`, `{"max_timeout_switches":6}`, `{"enabled":"yes"}`,
	} {
		status, _ = call(http.MethodPut, body, h.UpdateRequestFailoverSettings)
		require.Equal(t, http.StatusBadRequest, status, body)
	}
	require.Empty(t, repo.values, "a rejected value must not be saved")

	status, data = call(http.MethodPut, `{"first_output_seconds":45}`, h.UpdateRequestFailoverSettings)
	require.Equal(t, http.StatusOK, status)
	require.JSONEq(t, `{"enabled":false,"first_output_seconds":45,"high_effort_first_output_seconds":120,"max_timeout_switches":2}`, data.Raw)

	status, data = call(http.MethodPut, `{"enabled":true}`, h.UpdateRequestFailoverSettings)
	require.Equal(t, http.StatusOK, status)
	require.JSONEq(t, `{"enabled":true,"first_output_seconds":45,"high_effort_first_output_seconds":120,"max_timeout_switches":2}`, data.Raw)

	status, _ = call(http.MethodPut, `{"enabled":false,"max_timeout_switches":0}`, h.UpdateRequestFailoverSettings)
	require.Equal(t, http.StatusOK, status)
	_, data = call(http.MethodGet, "", h.GetRequestFailoverSettings)
	require.JSONEq(t, `{"enabled":false,"first_output_seconds":45,"high_effort_first_output_seconds":120,"max_timeout_switches":0}`, data.Raw)
}
