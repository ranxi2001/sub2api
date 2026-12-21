package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUpstreamPoolInputAndResponse(t *testing.T) {
	var req upstreamPoolInput
	require.NoError(t, json.Unmarshal([]byte(`{"name":"batch","kind":"new_api","base_url":"https://test.invalid/","concurrency":400,"use_group_rate":true,"lines":[{"name":"Luna","platform":"openai","concurrency":300,"api_key":"sk-private-dummy","group_ids":[4],"initial_models":["m"],"model_costs":{"m":0.2}},{"account_id":42}]}`), &req))
	p, meta, err := (&AccountHandler{}).poolInput(context.Background(), req)
	require.NoError(t, err)
	require.Nil(t, meta)
	require.Equal(t, 400, p.Concurrency)
	require.True(t, p.UseGroupRate)
	require.Len(t, p.Lines, 2)
	require.Equal(t, "sk-private-dummy", p.Lines[0].Secret)
	require.Equal(t, []int64{4}, p.Lines[0].GroupIDs)
	require.Equal(t, .2, p.Lines[0].ModelCosts["m"])
	require.Equal(t, []string{"m"}, p.Lines[0].InitialModels)
	require.Equal(t, int64(42), p.Lines[1].AccountID)
	out, err := json.Marshal(p)
	require.NoError(t, err)
	require.NotContains(t, string(out), "sk-private")
	require.NotContains(t, string(out), "api_key")
	require.Equal(t, "new_api", poolSiteKind("newapi"))
}

func TestUpstreamPoolObserverAndRestrictedKeyDenied(t *testing.T) {
	h := &AccountHandler{}
	for _, ctx := range []context.Context{
		service.WithObserverScope(context.Background(), []int64{4}),
		adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{KeyID: "test"}),
	} {
		for _, handler := range []gin.HandlerFunc{h.ListUpstreamPools, h.SaveUpstreamPool, h.InspectUpstreamPool, h.SyncUpstreamPool, h.CheckUpstreamPool, h.PreviewUpstreamPool} {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
			handler(c)
			require.Equal(t, http.StatusForbidden, w.Code)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		}
	}
}

func TestUpstreamPoolNewAPIPricing(t *testing.T) {
	token := newAPIKeyView(map[string]any{"id": 12, "status": 1, "group": "vip", "cross_group_retry": true})
	token.GroupName = "vip"
	pricing := map[string]any{"vip": .8}
	mixed := poolKeyGroup("new_api", token, pricing)
	require.True(t, mixed.Mixed)
	require.Nil(t, mixed.Rate)
	token = newAPIKeyView(map[string]any{"route_groups": []any{"vip", "standard"}})
	require.True(t, token.mixedGroup)
	token = providerKeyView{GroupName: "vip", groupDescription: "named group"}
	fallback := poolKeyGroup("new_api", token, pricing)
	require.True(t, fallback.DefaultGroup)
	require.Equal(t, "vip", fallback.ID)
	require.Equal(t, "named group", fallback.Description)
	require.Equal(t, "new_api_pricing", fallback.Source)
	require.Equal(t, .8, *fallback.Rate)
	discounted := .3
	token.GroupMultiplier = &discounted
	user := poolKeyGroup("new_api", token, pricing)
	require.Equal(t, "new_api_user_groups", user.Source)
	require.Equal(t, .3, *user.Rate)
}
