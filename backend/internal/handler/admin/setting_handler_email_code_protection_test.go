package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func (s *settingHandlerRepoStub) CompareAndSetEmailCodeProtection(ctx context.Context, previous string, updates map[string]string) error {
	if s.values[service.SettingKeyEmailCodeProtection] != previous {
		return service.ErrEmailCodeProtectionChanged
	}
	return s.SetMultiple(ctx, updates)
}

func TestSettingsEmailCodeProtection(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	const key = service.SettingKeyEmailCodeProtection
	get := func() gjson.Result {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		require.Equal(t, http.StatusOK, w.Code)
		return gjson.GetBytes(w.Body.Bytes(), "data")
	}
	defaults := get().Get(key)
	require.Equal(t, "false", defaults.Get("enabled").Raw)
	require.EqualValues(t, 60, defaults.Get("cooldown_seconds").Int())
	update := func(fields map[string]any, status int) {
		t.Helper()
		rec := doUpdateSettings(t, h, fields, nil)
		require.Equal(t, status, rec.Code, rec.Body.String())
	}
	update(map[string]any{key: map[string]any{"enabled": true, "ip_max": 12}}, 200)
	require.True(t, get().Get(key+".enabled").Bool())
	require.EqualValues(t, 12, get().Get(key+".ip_max").Int())
	saved := repo.values[key]
	update(map[string]any{"registration_enabled": true}, 200)
	require.Equal(t, saved, repo.values[key])
	for _, invalid := range []any{nil, 42, map[string]any{"ip_max": 0}, map[string]any{"cooldown_seconds": -1}, map[string]any{"cooldown_seconds": 901}, map[string]any{"window_minutes": 90}, map[string]any{"user_distinct_max": 1}, map[string]any{"reserve_per_minute": 0}} {
		update(map[string]any{key: invalid}, 400)
		require.Equal(t, saved, repo.values[key])
	}
	const revision = "email_code_protection_revision"
	update(map[string]any{key: map[string]any{"enabled": false}, revision: "0"}, 409)
	update(map[string]any{key: map[string]any{"ip_max": 40}}, 409)
	require.Equal(t, saved, repo.values[key])
	update(map[string]any{key: map[string]any{"enabled": false}, revision: get().Get(revision).String()}, 200)
	require.False(t, get().Get(key+".enabled").Bool())
	require.EqualValues(t, 12, get().Get(key+".ip_max").Int())
	require.Contains(t, diffSettings(&service.SystemSettings{}, &service.SystemSettings{EmailCodeProtection: service.EmailCodeProtection{Enabled: true}}, nil, nil, UpdateSettingsRequest{}), key)
}
