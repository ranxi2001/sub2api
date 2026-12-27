//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type customAPISettings struct {
	service.SettingRepository
	raw string
}

func (s customAPISettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{"custom_upstream_apis": s.raw}, nil
}

type customAPITaskStore struct {
	service.CustomAPITaskRepository
	mu       sync.Mutex
	task     *service.CustomAPITask
	failures int
	states   []string
}

func (r *customAPITaskStore) Create(_ context.Context, task *service.CustomAPITask, _ time.Time) error {
	if r.failures > 0 {
		r.failures--
		return io.ErrUnexpectedEOF
	}
	task.ID = 1
	saved := *task
	r.task = &saved
	return nil
}

func (r *customAPITaskStore) Find(_ context.Context, api, taskID string, keyID int64) (*service.CustomAPITask, error) {
	if r.task == nil || r.task.API != api || r.task.TaskID != taskID || r.task.APIKeyID != keyID {
		return nil, nil
	}
	found := *r.task
	return &found, nil
}

func (r *customAPITaskStore) Finish(_ context.Context, id int64, state, _ string, data service.CustomAPITaskData, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.task == nil || r.task.ID != id || r.task.State != service.CustomTaskRunning {
		return false, nil
	}
	r.task.State, r.task.Data = state, data
	r.states = append(r.states, state)
	return true, nil
}

func (r *customAPITaskStore) Key(context.Context, int64) (*service.APIKey, bool, error) {
	return nil, false, service.ErrAPIKeyNotFound
}

const customAPITestDefinition = `[{"id":"video","name":"Video","auth":{"in":"bearer"},"async":true,"model_param":"input.model",
	"submit":{"method":"POST","path":"/v1/videos/{kind}"},
	"query":{"method":"GET","path":"/v1/videos/{kind}/{task_id}"},
	"others":[{"method":"POST","path":"/v1/videos/{kind}/{task_id}/cancel"}],
	"response":{"task_id":"data.id","status":"data.status","succeeded":["done"],"failed":["error"]},
	"usage":{"kind":"units","unit":"second","request_path":"seconds","default":5}},
	{"id":"image","name":"Image","auth":{"in":"none"},"async":false,"model":"vendor-image",
	"submit":{"method":"POST","path":"/draw"},"response":{},"usage":{"kind":"request"}}]`

type customAPITestAccounts struct{ service.AccountRepository }

func (customAPITestAccounts) GetByID(_ context.Context, id int64) (*service.Account, error) {
	return &service.Account{ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://ark.cn-beijing.volces.com/api/v3"}}, nil
}

func newCustomAPIHandler(t *testing.T, tasks *customAPITaskStore) (*OpenAIGatewayHandler, *grokMediaSlotsCache, *grokMediaSlotUpstream) {
	h, slots, _, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, "custom:video", "custom:image")
	h.customUpstream = service.NewCustomUpstreamService(customAPISettings{raw: customAPITestDefinition}, tasks, nil, nil, customAPITestAccounts{})
	return h, slots, upstream
}

func callCustomAPI(h *OpenAIGatewayHandler, method, path, body string, change ...func(*service.APIKey)) *httptest.ResponseRecorder {
	c, w := grokMediaSlotContext(context.Background(), true)
	key, _ := middleware.GetAPIKeyFromContext(c)
	key.Key = "sk-customer"
	key.Group.Platform = service.PlatformOpenAI
	for _, apply := range change {
		apply(key)
	}
	c.Request = httptest.NewRequest(method, "/apis/"+path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("Authorization", "Bearer sk-customer")
	c.Request.Header.Set("Cookie", "session=1")
	api, rest, _ := strings.Cut(path, "/")
	rest, _, _ = strings.Cut(rest, "?")
	c.Params = gin.Params{{Key: "api", Value: api}, {Key: "path", Value: "/" + rest}}
	h.CustomAPI(c)
	return w
}

func customAPIUpstreamAnswer(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCustomAPITaskLifecycle(t *testing.T) {
	tasks := &customAPITaskStore{}
	h, slots, upstream := newCustomAPIHandler(t, tasks)
	var owner int64
	var seen []string
	answer := `{"data":{"id":"task-1","status":"queued"}}`
	upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
		if owner == 0 {
			owner = id
		}
		require.Equal(t, owner, id, "calls about a task go to its account")
		require.Equal(t, "Bearer test-key", req.Header.Get("Authorization"))
		require.Empty(t, req.Header.Get("Cookie"))
		seen = append(seen, req.Method+" "+req.URL.RequestURI())
		return customAPIUpstreamAnswer(200, answer), nil
	}
	w := callCustomAPI(h, "POST", "video/v1/videos/text2video?region=cn&key=sk-customer", `{"input":{"model":"vendor-video"},"seconds":"8"}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.JSONEq(t, answer, w.Body.String())
	slots.assertReleased(t)
	require.Equal(t, "task-1", tasks.task.TaskID)
	require.Equal(t, "vendor-video", tasks.task.Model)
	require.Equal(t, 8.0, tasks.task.Data.Meter.Units)
	require.Equal(t, map[string]string{"kind": "text2video"}, tasks.task.Data.Parts)

	require.Equal(t, 404, callCustomAPI(h, "GET", "video/v1/videos/text2video/task-1", "", func(key *service.APIKey) { key.ID = 21 }).Code, "another key cannot see the task")
	require.Equal(t, 404, callCustomAPI(h, "GET", "video/v1/videos/text2video/other", "").Code)
	require.Len(t, seen, 1)

	w = callCustomAPI(h, "GET", "video/v1/videos/other-kind/task-1", "")
	require.Equal(t, 200, w.Code)
	require.Empty(t, tasks.states)
	answer = `{"data":{"id":"task-1","status":"done"}}`
	require.Equal(t, 200, callCustomAPI(h, "POST", "video/v1/videos/text2video/task-1/cancel", "").Code)
	require.Empty(t, tasks.states, "only the query address says how a task went")
	for range 3 {
		require.Equal(t, 200, callCustomAPI(h, "GET", "video/v1/videos/text2video/task-1", "").Code)
	}
	require.Equal(t, []string{service.CustomTaskSucceeded}, tasks.states)
	require.Equal(t, []string{
		"POST /api/v3/v1/videos/text2video?region=cn", "GET /api/v3/v1/videos/text2video/task-1", "POST /api/v3/v1/videos/text2video/task-1/cancel",
		"GET /api/v3/v1/videos/text2video/task-1", "GET /api/v3/v1/videos/text2video/task-1", "GET /api/v3/v1/videos/text2video/task-1"}, seen,
		"the stored parts count, and the customer's key stays here")
}

func TestCustomAPISubmitFailures(t *testing.T) {
	submit := `{"input":{"model":"vendor-video"}}`
	for name, tt := range map[string]struct {
		statuses []int
		code     int
		calls    int
		failures int
	}{
		"another account after 429": {statuses: []int{429, 200}, code: 200, calls: 2},
		"all accounts refuse":       {statuses: []int{403, 403, 403}, code: 403, calls: 3},
		"never twice after 500":     {statuses: []int{500, 200}, code: 500, calls: 1},
		"wrong request":             {statuses: []int{400, 200}, code: 400, calls: 1},
		"saved at the second try":   {statuses: []int{200}, code: 200, calls: 1, failures: 1},
		"not saved":                 {statuses: []int{200}, code: 502, calls: 1, failures: 2},
	} {
		t.Run(name, func(t *testing.T) {
			tasks := &customAPITaskStore{failures: tt.failures}
			h, slots, upstream := newCustomAPIHandler(t, tasks)
			used := map[int64]bool{}
			upstream.call = func(_ *http.Request, id int64) (*http.Response, error) {
				require.False(t, used[id])
				used[id] = true
				return customAPIUpstreamAnswer(tt.statuses[upstream.calls-1], `{"data":{"id":"task-1"}}`), nil
			}
			w := callCustomAPI(h, "POST", "video/v1/videos/text2video", submit)
			require.Equal(t, tt.code, w.Code, w.Body.String())
			require.Equal(t, tt.calls, upstream.calls)
			require.Equal(t, tt.code == 200, tasks.task != nil)
			slots.assertReleased(t)
		})
	}
	h, slots, upstream := newCustomAPIHandler(t, &customAPITaskStore{})
	upstream.call = func(*http.Request, int64) (*http.Response, error) { return nil, io.ErrUnexpectedEOF }
	require.Equal(t, 502, callCustomAPI(h, "POST", "video/v1/videos/text2video", submit).Code)
	require.Equal(t, 1, upstream.calls, "a lost answer can hide a started task")
	slots.assertReleased(t)

	tasks := &customAPITaskStore{}
	h, _, upstream = newCustomAPIHandler(t, tasks)
	upstream.call = func(*http.Request, int64) (*http.Response, error) {
		return customAPIUpstreamAnswer(200, `{"code":1001,"message":"bad prompt"}`), nil
	}
	w := callCustomAPI(h, "POST", "video/v1/videos/text2video", submit)
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "bad prompt")
	require.Nil(t, tasks.task, "no task, no charge")
}

func TestCustomAPITriesRefusedAccountsLast(t *testing.T) {
	h, slots, upstream := newCustomAPIHandler(t, &customAPITaskStore{})
	status := map[int64]int{}
	var order []int64
	upstream.call = func(_ *http.Request, id int64) (*http.Response, error) {
		order = append(order, id)
		if status[id] == 0 {
			status[id] = 401 // Every account refuses once.
		}
		return customAPIUpstreamAnswer(status[id], `{"data":{"id":"task-1"}}`), nil
	}
	submit := func() int {
		order = nil
		return callCustomAPI(h, "POST", "video/v1/videos/text2video", `{"input":{"model":"vendor-video"}}`).Code
	}
	require.Equal(t, 401, submit())
	require.Len(t, order, 3)
	last := order[2]
	status[last] = 200
	require.Equal(t, 200, submit(), "paused accounts are still better than none")
	require.Equal(t, 200, submit())
	require.Equal(t, []int64{last}, order, "the others wait")
	slots.assertReleased(t)
}

func TestCustomAPIRefusesModelsWithoutPrice(t *testing.T) {
	h, slots, upstream := newCustomAPIHandler(t, &customAPITaskStore{})
	// Only the balance check stays off. The gateway has no prices at all.
	h.billingCacheService = service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, &config.Config{RunMode: config.RunModeSimple}, nil)
	t.Cleanup(h.billingCacheService.Stop)
	h.cfg.RunMode = config.RunModeStandard
	w := callCustomAPI(h, "POST", "video/v1/videos/text2video", `{"input":{"model":"vendor-video"}}`)
	require.Equal(t, 400, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "model_price_missing")
	require.Zero(t, upstream.calls, "the upstream would charge for it")
	slots.assertReleased(t)
}

func TestCustomAPIAccess(t *testing.T) {
	h, _, upstream := newCustomAPIHandler(t, &customAPITaskStore{})
	submit := `{"input":{"model":"vendor-video"}}`
	for name, tt := range map[string]struct {
		path, body string
		change     func(*service.APIKey)
		code       int
	}{
		"unknown interface": {"nothing/v1/videos/a", submit, nil, 404},
		"unknown path":      {"video/v1/other", submit, nil, 404},
		"no model":          {"video/v1/videos/a", `{}`, nil, 400},
		"two models":        {"video/v1/videos/a", `{"input":{"model":"cheap","model":"vendor-video"}}`, nil, 400},
		"two spellings":     {"video/v1/videos/a", `{"input":{"model":"cheap","Model":"vendor-video"}}`, nil, 400},
		"another spelling":  {"video/v1/videos/a", `{"Input":{"model":"vendor-video"}}`, nil, 400},
		"not JSON":          {"video/v1/videos/a", `model=vendor-video`, nil, 400},
		"wrong platform":    {"video/v1/videos/a", submit, func(key *service.APIKey) { key.Group.Platform = service.PlatformAnthropic }, 403},
		"group's models": {"video/v1/videos/a", submit, func(key *service.APIKey) {
			key.Group.ModelAllowlist = service.GroupModelAllowlist{Enabled: true, Models: []string{"other"}}
		}, 404},
		"user's models": {"video/v1/videos/a", submit, func(key *service.APIKey) {
			key.User.UserGroupDeniedModels = []string{"vendor-video"}
		}, 404},
		"mapped to a model that is not allowed": {"video/v1/videos/a", submit, func(key *service.APIKey) {
			key.ModelMapping = map[string]string{"vendor-video": "secret"}
			key.User.UserGroupDeniedModels = []string{"secret"}
		}, 404},
	} {
		w := callCustomAPI(h, "POST", tt.path, tt.body, func(key *service.APIKey) {
			if tt.change != nil {
				tt.change(key)
			}
		})
		require.Equal(t, tt.code, w.Code, name+": "+w.Body.String())
		require.True(t, json.Valid(w.Body.Bytes()), name)
	}
	require.Zero(t, upstream.calls)
}

func TestCustomAPISynchronousAnswer(t *testing.T) {
	h, slots, upstream := newCustomAPIHandler(t, &customAPITaskStore{})
	upstream.call = func(req *http.Request, _ int64) (*http.Response, error) {
		require.Empty(t, req.Header.Get("Authorization"))
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"image/png"}}, Body: io.NopCloser(strings.NewReader("\x89PNG"))}, nil
	}
	w := callCustomAPI(h, "POST", "image/draw", `{"prompt":"x"}`)
	require.Equal(t, 200, w.Code)
	require.Equal(t, "image/png", w.Header().Get("Content-Type"))
	require.Equal(t, "\x89PNG", w.Body.String())
	slots.assertReleased(t)
}
