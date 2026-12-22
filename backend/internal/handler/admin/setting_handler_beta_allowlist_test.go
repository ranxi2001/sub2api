package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type betaAllowlistRepo struct{ settingHandlerRepoStub }

func (r *betaAllowlistRepo) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}

func TestBetaAllowlistAdminRoundTrip(t *testing.T) {
	repo := &betaAllowlistRepo{settingHandlerRepoStub{values: map[string]string{}}}
	h := NewSettingHandler(service.NewSettingService(repo, nil), nil, nil, nil, nil, nil, nil)
	request := func(method, body string, status int) gjson.Result {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, "/api/v1/admin/settings/beta-policy", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		if method == http.MethodGet {
			h.GetBetaPolicySettings(c)
		} else {
			h.UpdateBetaPolicySettings(c)
		}
		require.Equal(t, status, w.Code, w.Body.String())
		return gjson.GetBytes(w.Body.Bytes(), "data.rules.0")
	}
	put := func(fields string, status int) gjson.Result {
		t.Helper()
		return request(http.MethodPut, `{"rules":[{"beta_token":"example","action":"filter","scope":"all"`+fields+`}]}`, status)
	}
	require.False(t, request(http.MethodGet, "", 200).Get("allow_account_ids").Exists())
	saved := put(`,"allow_account_ids":[9,3,9],"allow_group_ids":[8,8]`, 200)
	require.JSONEq(t, `[3,9]`, saved.Get("allow_account_ids").Raw)
	require.JSONEq(t, `[8]`, saved.Get("allow_group_ids").Raw)
	require.JSONEq(t, saved.Raw, request(http.MethodGet, "", 200).Raw)
	require.JSONEq(t, saved.Raw, put("", 200).Raw)
	for _, bad := range []string{`,"allow_account_ids":[0]`, `,"allow_group_ids":[-1]`, `,"allow_group_ids":[1.5]`, `,"allow_account_ids":[9007199254740992]`} {
		put(bad, 400)
	}
	require.JSONEq(t, saved.Raw, request(http.MethodGet, "", 200).Raw)
	cleared := put(`,"allow_account_ids":[]`, 200)
	require.False(t, cleared.Get("allow_account_ids").Exists())
	require.JSONEq(t, `[8]`, cleared.Get("allow_group_ids").Raw)
	put(`,"allow_group_ids":[]`, 200)
	require.False(t, request(http.MethodGet, "", 200).Get("allow_group_ids").Exists())
}
