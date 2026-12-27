package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const customVideoAPI = `{"id":"seedance","name":"Seedance","auth":{"in":"bearer"},"async":true,
	"submit":{"method":"POST","path":"/api/v3/contents/generations/tasks"},"model_param":"model",
	"query":{"method":"GET","path":"/api/v3/contents/generations/tasks/{task_id}"},
	"others":[{"method":"DELETE","path":"/api/v3/contents/generations/tasks/{task_id}"}],
	"response":{"task_id":"id","status":"status","succeeded":["succeeded"],"failed":["failed","expired","cancelled"],"result":"content.video_url","error":"error.message"},
	"usage":{"kind":"units","unit":"second","response_path":"duration","request_path":"duration","default":5}}`

func testCustomAPI(t *testing.T, raw string, change ...func(*CustomAPI)) *CustomAPIRoute {
	t.Helper()
	var api CustomAPI
	require.NoError(t, json.Unmarshal([]byte(raw), &api))
	for _, apply := range change {
		apply(&api)
	}
	route, err := compileCustomAPI(&api)
	require.NoError(t, err)
	return route
}

func TestCustomAPIMatch(t *testing.T) {
	api := testCustomAPI(t, customVideoAPI)
	submit := api.Match("POST", "/api/v3/contents/generations/tasks", nil, nil)
	require.True(t, submit.Submit)
	query := api.Match("GET", "/api/v3/contents/generations/tasks/cgt-1", nil, nil)
	require.True(t, query.Query)
	require.Equal(t, "cgt-1", query.TaskID)
	other := api.Match("DELETE", "/api/v3/contents/generations/tasks/cgt-1", nil, nil)
	require.False(t, other.Query || other.Submit)
	for _, path := range []string{"/api/v3/contents/generations/tasks/a/b", "/api/v3/contents", "/api/v3/contents/generations/tasks/..", "/api/v3/contents/generations/tasks/a?b", "/api/v3/contents/generations/tasks/" + strings.Repeat("x", 300)} {
		require.Nil(t, api.Match("GET", path, nil, nil), path)
	}

	models := testCustomAPI(t, customVideoAPI, func(api *CustomAPI) {
		api.ModelParam = ""
		api.Submit.Path, api.Query.Path = "/{model}", "/{model}/requests/{task_id}"
		api.Others = nil
	})
	submit = models.Match("POST", "/fal-ai/flux/dev", nil, nil)
	require.Equal(t, "fal-ai/flux/dev", models.ModelOf(submit, nil))
	require.Nil(t, models.Match("POST", "/fal-ai/../secret", nil, nil))
	parts, _, err := models.WithModel(submit, nil, "other/model")
	require.NoError(t, err)
	target, err := models.query.address("https://queue.example.com", parts, "id 1")
	require.NoError(t, err)
	require.Equal(t, "https://queue.example.com/other/model/requests/id%201", target.String())
	_, _, err = models.WithModel(submit, nil, "../admin")
	require.Error(t, err)

	inQuery := testCustomAPI(t, customVideoAPI, func(api *CustomAPI) {
		api.Query.Path, api.Others = "https://vendor.example.com/v1/query?task_id={task_id}&version=2", nil
	})
	require.Equal(t, "/v1/query?task_id={task_id}&version=2", inQuery.Query.Path, "the host belongs to the account")
	require.Equal(t, "77", inQuery.Match("GET", "/v1/query", url.Values{"task_id": {"77"}, "version": {"2"}}, nil).TaskID)
	require.Nil(t, inQuery.Match("GET", "/v1/query", url.Values{"task_id": {"77"}}, nil))

	inBody := testCustomAPI(t, customVideoAPI, func(api *CustomAPI) {
		api.Query, api.Others = &CustomAPICall{Method: "POST", Path: "/v1/query", Body: json.RawMessage(`{"req":{"id":"{task_id}"},"v":1}`)}, nil
	})
	require.Equal(t, "9", inBody.Match("POST", "/v1/query", nil, []byte(`{"req":{"id":"9"}}`)).TaskID)
	call, err := inBody.AboutTask("a\"b", nil)
	require.NoError(t, err)
	require.JSONEq(t, `{"req":{"id":"a\"b"},"v":1}`, string(call.Body))
}

func TestCustomAPIAmbiguousBodies(t *testing.T) {
	api := testCustomAPI(t, customVideoAPI, func(api *CustomAPI) {
		api.Model = "house-model"
		api.Query, api.Others = &CustomAPICall{Method: "POST", Path: "/v1/query", Body: json.RawMessage(`{"id":"{task_id}"}`)}, nil
	})
	submit := api.Match("POST", "/api/v3/contents/generations/tasks", nil, nil)
	for body, fine := range map[string]bool{
		`{"model":"a","content":[{"type":"text"},{"type":"text"}]}`: true,
		`{"model":"a","content":[{"type":"text","type":"image"}]}`:  false,
		`{"model":"a","mode\u006c":"b"}`:                            false,
		`{"Model":"a"}`:                                             false,
		`["model"]`:                                                 false,
		`{"model":"a"`:                                              false,
		``:                                                          true,
	} {
		require.Equal(t, fine, api.CheckBody(submit, []byte(body)) == "", body)
	}
	query := api.Match("POST", "/v1/query", nil, []byte(`{"id":"mine","id":"theirs"}`))
	require.Equal(t, "mine", query.TaskID)
	require.NotEmpty(t, api.CheckBody(query, []byte(`{"id":"mine","id":"theirs"}`)))
	require.Empty(t, api.CheckBody(query, []byte(`{"id":"mine"}`)))
	_, body, err := api.WithModel(submit, []byte(`{"content":[]}`), "house-model")
	require.NoError(t, err)
	require.JSONEq(t, `{"content":[],"model":"house-model"}`, string(body), "what is charged is what is sent")
}

func TestCustomAPIAddressKeepsTheBasePath(t *testing.T) {
	call, message := compileCustomCall(&CustomAPICall{Method: "POST", Path: "/v1/videos"})
	require.Empty(t, message)
	for base, want := range map[string]string{
		"https://a.example.com":         "https://a.example.com/v1/videos",
		"https://a.example.com/v1/":     "https://a.example.com/v1/videos",
		"https://a.example.com/relay":   "https://a.example.com/relay/v1/videos",
		"https://a.example.com/v1/vids": "https://a.example.com/v1/vids/v1/videos",
	} {
		target, err := call.address(base, nil, "")
		require.NoError(t, err)
		require.Equal(t, want, target.String())
	}
}

func TestCustomAPIReadsAnswers(t *testing.T) {
	api := testCustomAPI(t, customVideoAPI)
	running := api.Read([]byte(`{"id":"cgt-1","status":"running"}`))
	require.Equal(t, CustomAPIReading{TaskID: "cgt-1", Status: "running", State: CustomTaskRunning}, running)
	done := api.Read([]byte(`{"id":"cgt-1","status":"Succeeded","content":{"video_url":"https://v/1.mp4"}}`))
	require.Equal(t, CustomTaskSucceeded, done.State)
	require.Equal(t, "https://v/1.mp4", done.Result)
	failed := api.Read([]byte(`{"status":"failed","error":{"message":"blocked"}}`))
	require.Equal(t, CustomTaskFailed, failed.State)
	require.Equal(t, "blocked", failed.Error)
	require.Equal(t, CustomTaskRunning, api.Read([]byte(`<html>bad gateway</html>`)).State)

	number := testCustomAPI(t, customVideoAPI, func(api *CustomAPI) {
		api.Response = CustomAPIResponse{TaskID: "data.task_id", Status: "data.state", Succeeded: []string{"2"}, Failed: []string{"3"}}
	})
	require.Equal(t, CustomTaskSucceeded, number.Read([]byte(`{"data":{"state":2,"task_id":12345678901234567}}`)).State)
	require.Equal(t, "12345678901234567", number.Read([]byte(`{"data":{"state":2,"task_id":12345678901234567}}`)).TaskID)

	byResult := testCustomAPI(t, customVideoAPI, func(api *CustomAPI) {
		api.Response = CustomAPIResponse{TaskID: "id", Result: "images.#.url"}
	})
	require.Equal(t, CustomTaskRunning, byResult.Read([]byte(`{"id":"1","images":[]}`)).State)
	require.Equal(t, "u1", byResult.Read([]byte(`{"id":"1","images":[{"url":"u1"},{"url":"u2"}]}`)).Result)
}

func TestCustomAPIMeasures(t *testing.T) {
	seconds := testCustomAPI(t, customVideoAPI)
	require.Equal(t, 10.0, seconds.Expect([]byte(`{"duration":"10s"}`)).Units)
	require.Equal(t, 5.0, seconds.Expect([]byte(`{}`)).Units)
	require.Equal(t, 8.0, seconds.Measure(seconds.Expect([]byte(`{"duration":10}`)), []byte(`{"duration":8}`)).Units)
	require.Equal(t, 10.0, seconds.Measure(seconds.Expect([]byte(`{"duration":10}`)), []byte(`{"duration":-1}`)).Units)

	usage := func(usage CustomAPIUsage) *CustomAPIRoute {
		return testCustomAPI(t, customVideoAPI, func(api *CustomAPI) { api.Usage = usage })
	}
	mixed := usage(CustomAPIUsage{Kind: "units", ResponsePath: "ms", RequestPath: "seconds", Divide: 1000})
	require.Equal(t, 5.0, mixed.Expect([]byte(`{"seconds":5}`)).Units)
	require.Equal(t, 5.5, mixed.Measure(mixed.Expect([]byte(`{"seconds":5}`)), []byte(`{"ms":5500}`)).Units)
	require.Equal(t, 5.0, mixed.Measure(mixed.Expect([]byte(`{"seconds":5}`)), []byte(`{}`)).Units)
	request := usage(CustomAPIUsage{Kind: "units", RequestPath: "ms", RequestDivide: 1000})
	require.Equal(t, 3.0, request.Measure(request.Expect([]byte(`{"ms":3000}`)), []byte(`{}`)).Units)
	millis := usage(CustomAPIUsage{Kind: "units", ResponsePath: "ms", Divide: 1000, Default: 4})
	require.Equal(t, 6.5, millis.Measure(millis.Expect(nil), []byte(`{"ms":6500}`)).Units)
	require.Equal(t, 4.0, millis.Measure(millis.Expect(nil), []byte(`{}`)).Units, "the default is in the final unit")
	count := usage(CustomAPIUsage{Kind: "units", ResponsePath: "data.#"})
	require.Equal(t, 3.0, count.Measure(count.Expect(nil), []byte(`{"data":[{},{},{}]}`)).Units)
	sum := usage(CustomAPIUsage{Kind: "units", ResponsePath: "data.#.seconds"})
	require.Equal(t, 9.0, sum.Measure(sum.Expect(nil), []byte(`{"data":[{"seconds":4},{"seconds":"5"}]}`)).Units)
	require.False(t, sum.Measure(sum.Expect(nil), []byte(`{}`)).Measured())

	tokens := usage(CustomAPIUsage{Kind: "tokens", InputPath: "usage.in", CachedPath: "usage.cached", OutputPath: "usage.out"})
	meter := tokens.Measure(tokens.Expect(nil), []byte(`{"usage":{"in":100,"cached":40,"out":7}}`))
	require.Equal(t, CustomAPIMeter{Kind: "tokens", Input: 100, Cached: 40, Output: 7}, meter)
	result := CustomAPIResult("m", "m", meter)
	require.Equal(t, 100, result.Usage.InputTokens)
	require.Equal(t, 40, result.Usage.CacheReadInputTokens)
}

func TestCustomAPIValidation(t *testing.T) {
	for name, change := range map[string]func(*CustomAPI){
		"id":                 func(api *CustomAPI) { api.ID = "Seed Dance" },
		"no name":            func(api *CustomAPI) { api.Name = " " },
		"auth":               func(api *CustomAPI) { api.Auth.In = "cookie" },
		"auth header":        func(api *CustomAPI) { api.Auth = CustomAPIAuth{In: "header", Name: "a b"} },
		"key header":         func(api *CustomAPI) { api.Headers = []CustomAPIHeader{{"Authorization", "x"}} },
		"submit GET":         func(api *CustomAPI) { api.Submit.Method = "GET" },
		"submit task":        func(api *CustomAPI) { api.Submit.Path = "/v1/{task_id}" },
		"dots":               func(api *CustomAPI) { api.Submit.Path = "/v1/../admin" },
		"host only":          func(api *CustomAPI) { api.Submit.Path = "https://a.example.com" },
		"part twice":         func(api *CustomAPI) { api.Submit.Path = "/{kind}/{kind}" },
		"no model":           func(api *CustomAPI) { api.ModelParam = "" },
		"no query":           func(api *CustomAPI) { api.Query = nil },
		"query without task": func(api *CustomAPI) { api.Query.Path = "/v1/status" },
		"unknown part":       func(api *CustomAPI) { api.Query.Path = "/{kind}/{task_id}" },
		"no task field":      func(api *CustomAPI) { api.Response.TaskID = "" },
		"no success":         func(api *CustomAPI) { api.Response.Succeeded = nil },
		"both":               func(api *CustomAPI) { api.Response.Failed = []string{"SUCCEEDED"} },
		"modifier":           func(api *CustomAPI) { api.Response.Result = "@this" },
		"usage":              func(api *CustomAPI) { api.Usage.Kind = "" },
		"no quantity":        func(api *CustomAPI) { api.Usage = CustomAPIUsage{Kind: "units"} },
		"negative":           func(api *CustomAPI) { api.Usage.Default = -1 },
	} {
		var api CustomAPI
		require.NoError(t, json.Unmarshal([]byte(customVideoAPI), &api))
		change(&api)
		_, err := compileCustomAPI(&api)
		require.Error(t, err, name)
	}
	var api CustomAPI
	require.NoError(t, json.Unmarshal([]byte(customVideoAPI), &api))
	_, err := compileCustomAPIs([]CustomAPI{api, api})
	require.Error(t, err, "two with one ID")
}

type customAPIUpstream struct {
	HTTPUpstream
	requests []*http.Request
	bodies   []string
	answer   *http.Response
}

func (u *customAPIUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	req = ApplyRequestRewrites(req, id)
	body := ""
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		body = string(raw)
	}
	u.requests, u.bodies = append(u.requests, req), append(u.bodies, body)
	return u.answer, nil
}

func customAPIAnswer(contentType, body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}
}

func customAPIAccount() *Account {
	return &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"api_key": "vendor-key", "base_url": "https://vendor.example.com", "openai_capabilities": []any{"custom:seedance"},
	}}
}

func TestSendCustomAPI(t *testing.T) {
	upstream := &customAPIUpstream{answer: customAPIAnswer("application/json", `{}`)}
	cfg := &config.Config{}
	gateway := &OpenAIGatewayService{httpUpstream: upstream, cfg: cfg}
	body := []byte(`{"input":{"model":"public"},"duration":5}`)
	send := func(change func(*CustomAPI), query url.Values) *http.Request {
		api := testCustomAPI(t, customVideoAPI, func(api *CustomAPI) {
			api.ModelParam = "input.model"
			api.Headers = []CustomAPIHeader{{"X-Async", "enable"}}
			change(api)
		})
		match := api.Match("POST", "/api/v3/contents/generations/tasks", query, body)
		require.Equal(t, "public", api.ModelOf(match, body))
		parts, sent, err := api.WithModel(match, body, "vendor-model")
		require.NoError(t, err)
		rules := `[{"name":"Watermark","models":["public"],"changes":[{"target":"param","action":"set","key":"watermark","value":false}]}]`
		ctx := withRequestRewrite(context.Background(), testRewrites(t, rules), http.Header{}, body)
		resp, err := gateway.SendCustomAPI(ctx, api, customAPIAccount(), CustomAPIRequest{Match: match, Parts: parts, Query: query, Body: sent, ContentType: "application/json", Model: "public", UpstreamModel: "vendor-model"})
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		return upstream.requests[len(upstream.requests)-1]
	}
	req := send(func(*CustomAPI) {}, url.Values{"region": {"cn"}})
	require.Equal(t, "https://vendor.example.com/api/v3/contents/generations/tasks?region=cn", req.URL.String())
	require.Equal(t, "Bearer vendor-key", req.Header.Get("Authorization"))
	require.Equal(t, "enable", req.Header.Get("X-Async"))
	require.JSONEq(t, `{"input":{"model":"vendor-model"},"duration":5,"watermark":false}`, upstream.bodies[0])

	req = send(func(api *CustomAPI) { api.Auth = CustomAPIAuth{In: "header", Name: "Authorization", Prefix: "Key"} }, nil)
	require.Equal(t, "Key vendor-key", req.Header.Get("Authorization"))
	req = send(func(api *CustomAPI) { api.Auth = CustomAPIAuth{In: "query", Name: "key"} }, url.Values{"key": {"customer"}, "KEY": {"customer"}})
	require.Equal(t, "key=vendor-key", req.URL.RawQuery)
	require.Empty(t, req.Header.Get("Authorization"))

	require.True(t, customAPIAccount().SupportsOpenAIEndpointCapability(CustomAPICapability("seedance")))
	require.False(t, customAPIAccount().SupportsOpenAIEndpointCapability(CustomAPICapability("other")))
}

func TestStreamCustomAPIResponse(t *testing.T) {
	api := testCustomAPI(t, customVideoAPI, func(api *CustomAPI) {
		api.Async = false
		api.Response = CustomAPIResponse{}
		api.Usage = CustomAPIUsage{Kind: "tokens", InputPath: "usage.in", OutputPath: "usage.out"}
	})
	events := "data: {\"text\":\"a\"}\n\ndata: {\"usage\":{\"in\":12,\"out\":3}}\n\ndata: [DONE]\n\n"
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	meter, err := (&OpenAIGatewayService{}).StreamCustomAPIResponse(c, api, api.Expect(nil), customAPIAnswer("text/event-stream", events))
	require.NoError(t, err)
	require.Equal(t, events, w.Body.String())
	require.Equal(t, 12, meter.Input)
	require.Equal(t, 3, meter.Output)
}

func TestCustomAPICost(t *testing.T) {
	price := func(tariff *CatalogTariff) *OpenAIGatewayService {
		edit := testCatalogEdit(tariff)
		edit.Model = "vendor-video"
		_, billing := catalogBilling(t, edit)
		return &OpenAIGatewayService{billingService: billing, resolver: NewModelPricingResolver(nil, billing), settingService: &SettingService{}}
	}
	group := &Group{ID: 3, RateMultiplier: 2}
	key := &APIKey{GroupID: &group.ID, Group: group}
	for _, meter := range []CustomAPIMeter{{Kind: "units", Unit: "second"}, {Kind: "request", Units: 1}, {Kind: "tokens"}} {
		s := price(&CatalogTariff{Mode: "per_request", PerRequest: catalogUSD(0.1)})
		require.True(t, s.CustomAPIPriced(context.Background(), key, "vendor-video", "vendor-video", "vendor-video", meter), meter.Kind)
		require.True(t, s.CustomAPIPriced(context.Background(), key, "alias", "alias", "vendor-video", meter), "the settlement also tries the upstream's name")
		require.False(t, s.CustomAPIPriced(context.Background(), key, "nope", "nope", "nope", meter), meter.Kind)
	}
	perToken := price(nil)
	require.True(t, perToken.CustomAPIPriced(context.Background(), key, "vendor-video", "vendor-video", "vendor-video", CustomAPIMeter{Kind: "tokens"}))
	require.False(t, perToken.CustomAPIPriced(context.Background(), key, "vendor-video", "vendor-video", "vendor-video", CustomAPIMeter{Kind: "units"}), "seconds would cost nothing")
	_, err := perToken.QuoteCustomAPI(context.Background(), "vendor-video", CustomAPIMeter{Kind: "units", Units: 5})
	require.ErrorIs(t, err, ErrModelPricingUnavailable)
	perSecond := price(&CatalogTariff{Mode: "per_request", PerRequest: catalogUSD(0.1)})
	cost, err := perSecond.customAPICost(context.Background(), key, []string{"unknown-model", "vendor-video"}, CustomAPIMeter{Kind: "units", Unit: "second", Units: 7.5}, UsageTokens{}, 2, time.Now())
	require.NoError(t, err)
	require.InDelta(t, 0.75, cost.TotalCost, 1e-12)
	require.InDelta(t, 1.5, cost.ActualCost, 1e-12)
	require.Contains(t, *cost.billingTierLabel(), "7.5 second")
	cost, err = perSecond.customAPICost(context.Background(), key, []string{"vendor-video"}, CustomAPIMeter{Kind: "request", Units: 1}, UsageTokens{}, 1, time.Now())
	require.NoError(t, err)
	require.InDelta(t, 0.1, cost.TotalCost, 1e-12)

	tokens := CustomAPIMeter{Kind: "tokens", Input: 1_000_000, Output: 500_000}
	cost, err = price(nil).customAPICost(context.Background(), key, []string{"vendor-video"}, tokens, CustomAPIResult("m", "m", tokens).Usage.billingUsageTokens(), 1, time.Now())
	require.NoError(t, err)
	require.InDelta(t, 2, cost.TotalCost, 1e-9)

	broken := price(&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: "choose(units > 5, -1, units)"})
	for _, models := range [][]string{{"vendor-video"}, {"vendor-video", "unknown-model"}} {
		_, err = broken.customAPICost(context.Background(), key, models, CustomAPIMeter{Kind: "units", Units: 6}, UsageTokens{}, 1, time.Now())
		require.ErrorIs(t, err, errUnbillableCatalogTariff, "the task stays open instead of being free")
	}

	byResolution := price(&CatalogTariff{Mode: "rules", Timezone: "UTC", Rules: &CatalogRules{Adjustments: []CatalogAdjustment{
		{Name: "1080p", When: []CatalogCondition{{Field: "param", Key: "resolution", Op: "is", Values: []string{"1080p"}}}, Multiplier: catalogUSD(3)}}}, PerRequest: catalogUSD(0.1)})
	ctx := WithPricingTask(context.Background(), &PricingTask{Request: &PricingRequest{Params: map[string][]string{"resolution": {"1080p"}}}, CreatedAt: time.Now()})
	cost, err = byResolution.customAPICost(ctx, key, []string{"vendor-video"}, CustomAPIMeter{Kind: "units", Units: 10}, UsageTokens{}, 1, time.Now())
	require.NoError(t, err)
	require.InDelta(t, 3, cost.TotalCost, 1e-12, "ten seconds at 0.1, times 3 for 1080p")

	estimate := inflightEstimateDeps{billing: perSecond.billingService, resolver: perSecond.resolver}
	require.InDelta(t, 1.0, estimate.estimateOne(context.Background(), key, "vendor-video", InflightEstimateRequest{Custom: &CustomAPIMeter{Kind: "units", Units: 5}}, 2, 1), 1e-12)
}

type customAPITasks struct {
	CustomAPITaskRepository
	key        *APIKey
	deleted    bool
	finished   []string
	postponed  time.Time
	unfinished string
}

func (r *customAPITasks) Key(context.Context, int64) (*APIKey, bool, error) {
	return r.key, r.deleted, nil
}

func (r *customAPITasks) Finish(_ context.Context, _ int64, state, message string, _ CustomAPITaskData, _ time.Time) (bool, error) {
	r.finished = append(r.finished, state+":"+message)
	return len(r.finished) == 1, nil
}

func (r *customAPITasks) Postpone(_ context.Context, _ int64, at time.Time, _ string) error {
	r.postponed = at
	return nil
}

func (r *customAPITasks) Unfinished(_ context.Context, except []string) (string, error) {
	for _, id := range except {
		if id == r.unfinished {
			return "", nil
		}
	}
	return r.unfinished, nil
}

type customAPIGroups struct{ GroupRepository }

func (customAPIGroups) GetByID(_ context.Context, id int64) (*Group, error) {
	return &Group{ID: id, Name: "at creation"}, nil
}

type customAPIAccounts struct{ AccountRepository }

func (customAPIAccounts) GetByID(context.Context, int64) (*Account, error) {
	return nil, ErrAccountNotFound
}

func TestObserveCustomAPITask(t *testing.T) {
	ctx := context.Background()
	api := testCustomAPI(t, customVideoAPI)
	observe := func(answer string, change ...func(*CustomAPI)) (*customAPITasks, *CustomAPITask, bool) {
		repo := &customAPITasks{}
		service := NewCustomUpstreamService(nil, repo, nil, nil, nil)
		task := &CustomAPITask{ID: 1, State: CustomTaskRunning, Data: CustomAPITaskData{Meter: CustomAPIMeter{Kind: "units", Units: 5}}}
		route := api
		if len(change) > 0 {
			route = testCustomAPI(t, customVideoAPI, change...)
			task.Data.Meter = route.Expect(nil)
		}
		done, err := service.ObserveTask(ctx, route, task, []byte(answer))
		require.NoError(t, err)
		again, err := service.ObserveTask(ctx, route, &CustomAPITask{ID: 1, State: CustomTaskRunning}, []byte(answer))
		require.NoError(t, err)
		require.False(t, again, "only the first answer charges")
		return repo, task, done
	}
	repo, task, done := observe(`{"status":"succeeded","duration":9}`)
	require.True(t, done)
	require.Equal(t, 9.0, task.Data.Meter.Units)
	require.Equal(t, "succeeded:", repo.finished[0])
	repo, _, done = observe(`{"status":"running"}`)
	require.False(t, done)
	require.Empty(t, repo.finished)
	repo, _, done = observe(`{"status":"failed","error":{"message":"no"}}`)
	require.False(t, done)
	require.Equal(t, "failed:no", repo.finished[0])
	repo, _, done = observe(`{"status":"succeeded"}`, func(api *CustomAPI) { api.Usage = CustomAPIUsage{Kind: "tokens", OutputPath: "usage.out"} })
	require.False(t, done)
	require.Contains(t, repo.finished[0], CustomTaskUnpriced)
}

func TestCustomAPITaskChecksEnd(t *testing.T) {
	repo := &customAPITasks{}
	service := NewCustomUpstreamService(nil, repo, nil, nil, nil)
	for age, wait := range map[time.Duration]time.Duration{time.Minute: 30 * time.Second, time.Hour: 2 * time.Minute, 24 * time.Hour: 10 * time.Minute} {
		require.NoError(t, service.KeepWaiting(context.Background(), &CustomAPITask{State: CustomTaskRunning, CreatedAt: time.Now().Add(-age)}, ""))
		require.WithinDuration(t, time.Now().Add(wait), repo.postponed, 5*time.Second)
	}
	require.NoError(t, service.KeepWaiting(context.Background(), &CustomAPITask{State: CustomTaskRunning, CreatedAt: time.Now().Add(-73 * time.Hour)}, "gone"))
	require.Equal(t, []string{"expired:gone"}, repo.finished)
	require.NoError(t, service.KeepWaiting(context.Background(), &CustomAPITask{State: CustomTaskSucceeded, CreatedAt: time.Now().Add(-73 * time.Hour)}, ""))
	require.Len(t, repo.finished, 1, "a charge is repeated until it works")
}

func TestCustomAPISettlementUsesTheTimeOfCreation(t *testing.T) {
	group, created := int64(9), time.Now().Add(-time.Hour)
	repo := &customAPITasks{deleted: true, key: &APIKey{ID: 20, Quota: 5, RateLimit5h: 1, User: &User{ID: 10}, Group: &Group{ID: 1, Name: "now"}}}
	service := NewCustomUpstreamService(nil, repo, customAPIGroups{}, nil, customAPIAccounts{})
	request := &PricingRequest{Params: map[string][]string{"resolution": {"1080p"}}}
	task := &CustomAPITask{ID: 42, API: "seedance", APIKeyID: 20, GroupID: &group, AccountID: 7, Model: "m", UpstreamModel: "um", CreatedAt: created,
		Data: CustomAPITaskData{Meter: CustomAPIMeter{Kind: "units", Units: 5}, OriginalModel: "alias", Request: request, FundingLeaseID: "lease"}}
	input, err := service.Settlement(context.Background(), task)
	require.NoError(t, err)
	require.Equal(t, "custom-api:seedance:42", input.Result.RequestID)
	require.True(t, isForcedUsageBillingRequestID(input.Result.RequestID))
	require.Equal(t, created, input.PricingAt)
	require.Same(t, request, input.Result.PricingTask.Request)
	require.Equal(t, "at creation", input.APIKey.Group.Name)
	require.Equal(t, "lease", input.APIKey.FundingLeaseID)
	require.Zero(t, input.APIKey.Quota, "a deleted key has no limits to update, but its owner still pays")
	require.False(t, input.APIKey.HasRateLimits())
	require.Equal(t, 5.0, repo.key.Quota)
	require.Equal(t, int64(7), input.Account.ID, "the account can be gone")
	require.Equal(t, "alias", input.OriginalModel)
}

type customUpstreamSettings struct {
	SettingRepository
	values map[string]string
	err    error
}

func (s *customUpstreamSettings) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := map[string]string{}
	for _, key := range keys {
		if value, ok := s.values[key]; ok {
			out[key] = value
		}
	}
	return out, s.err
}

func (s *customUpstreamSettings) GetValue(_ context.Context, key string) (string, error) {
	if value, ok := s.values[key]; ok {
		return value, s.err
	}
	return "", ErrSettingNotFound
}

func (s *customUpstreamSettings) Set(_ context.Context, key, value string) error {
	s.values[key] = value
	return s.err
}

func TestCustomUpstreamSettings(t *testing.T) {
	ctx := context.Background()
	settings, tasks := &customUpstreamSettings{values: map[string]string{}}, &customAPITasks{}
	service := NewCustomUpstreamService(settings, tasks, nil, nil, nil)
	require.Nil(t, service.CustomAPI(ctx, "seedance"))
	config, err := service.CustomAPIs(ctx)
	require.NoError(t, err)
	require.NotNil(t, config.Items)
	var api CustomAPI
	require.NoError(t, json.Unmarshal([]byte(customVideoAPI), &api))
	saved, err := service.SaveCustomAPIs(ctx, CustomUpstreamConfig[CustomAPI]{Revision: config.Revision, Items: []CustomAPI{api}})
	require.NoError(t, err)
	require.NotNil(t, service.CustomAPI(ctx, "seedance"), "a saved interface works at once")
	_, err = service.SaveCustomAPIs(ctx, *config)
	require.ErrorIs(t, err, errCustomUpstreamChanged)

	tasks.unfinished = "seedance"
	_, err = service.SaveCustomAPIs(ctx, CustomUpstreamConfig[CustomAPI]{Revision: saved.Revision, Items: []CustomAPI{}})
	require.ErrorContains(t, err, "unfinished tasks")
	api.Disabled = true
	_, err = service.SaveCustomAPIs(ctx, CustomUpstreamConfig[CustomAPI]{Revision: saved.Revision, Items: []CustomAPI{api}})
	require.NoError(t, err)
	require.Nil(t, service.CustomAPI(ctx, "seedance"))
	require.NotNil(t, service.TaskCustomAPI(ctx, "seedance"), "its tasks still have to be charged")

	var rules []RequestRewriteRule
	require.NoError(t, json.Unmarshal([]byte(priorityRewrite), &rules))
	rewrites, err := service.RequestRewrites(ctx)
	require.NoError(t, err)
	_, err = service.SaveRequestRewrites(ctx, CustomUpstreamConfig[RequestRewriteRule]{Revision: rewrites.Revision, Items: rules})
	require.NoError(t, err)
	require.NotNil(t, requestRewriteFrom(service.WithRequestRewrites(ctx, http.Header{}, nil)))
	require.Nil(t, requestRewriteFrom((*CustomUpstreamService)(nil).WithRequestRewrites(ctx, http.Header{}, nil)))

	settings.err = errors.New("database down")
	require.NotNil(t, service.TaskCustomAPI(ctx, "seedance"), "the last known settings stay")
	settings.values[settingCustomAPIs] = `{"broken":true}`
	settings.err = nil
	broken := NewCustomUpstreamService(settings, tasks, nil, nil, nil)
	require.Nil(t, broken.CustomAPI(ctx, "seedance"))
	require.NotNil(t, requestRewriteFrom(broken.WithRequestRewrites(ctx, http.Header{}, nil)), "one broken list does not switch off the other")
}

func TestCheckCustomAPI(t *testing.T) {
	ctx := context.Background()
	edit := testCatalogEdit(&CatalogTariff{Mode: "per_request", PerRequest: catalogUSD(0.1)})
	edit.Model = "vendor-video"
	_, billing := catalogBilling(t, edit)
	upstream := &customAPIUpstream{answer: customAPIAnswer("application/json", `{"id":"cgt-1","status":"queued"}`)}
	gateway := &OpenAIGatewayService{httpUpstream: upstream, cfg: &config.Config{}, billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
	service := NewCustomUpstreamService(&customUpstreamSettings{values: map[string]string{}}, nil, nil, nil, customAPICheckAccounts{})
	var api CustomAPI
	require.NoError(t, json.Unmarshal([]byte(customVideoAPI), &api))
	request := json.RawMessage(`{"model":"vendor-video","duration":6}`)

	result, err := gateway.CheckCustomAPI(ctx, service, CustomAPICheck{API: api, Request: request, Response: json.RawMessage(`{"id":"cgt-1","status":"succeeded","duration":8}`)})
	require.NoError(t, err)
	require.Equal(t, CustomTaskSucceeded, result.State)
	require.InDelta(t, 0.8, *result.Price, 1e-12)
	require.Empty(t, upstream.requests, "reading a pasted answer calls nobody")

	result, err = gateway.CheckCustomAPI(ctx, service, CustomAPICheck{API: api, Request: request, AccountID: 7})
	require.NoError(t, err)
	require.Equal(t, "cgt-1", result.TaskID)
	require.Equal(t, CustomTaskRunning, result.State)
	require.Contains(t, result.Answer, "queued")
	upstream.answer = customAPIAnswer("application/json", `{"status":"succeeded"}`)
	result, err = gateway.CheckCustomAPI(ctx, service, CustomAPICheck{API: api, Request: request, AccountID: 7, TaskID: "cgt-1"})
	require.NoError(t, err)
	require.Equal(t, "GET", upstream.requests[1].Method)
	require.InDelta(t, 0.6, *result.Price, 1e-12)

	draft := CustomAPI{Auth: api.Auth, Async: true, Submit: api.Submit, Query: api.Query, ModelParam: "model"}
	upstream.answer = customAPIAnswer("application/json", `{"id":"cgt-2","status":"queued"}`)
	result, err = gateway.CheckCustomAPI(ctx, service, CustomAPICheck{API: draft, Request: request, AccountID: 7})
	require.NoError(t, err, "the first call comes before anyone knows the fields")
	require.Contains(t, result.Answer, "cgt-2")
	require.Empty(t, result.TaskID)
	require.Equal(t, CustomTaskRunning, result.State)
	require.Nil(t, result.Price)
}

type customAPICheckAccounts struct{ AccountRepository }

func (customAPICheckAccounts) GetByID(context.Context, int64) (*Account, error) {
	return customAPIAccount(), nil
}

type customAPICapabilityAccounts struct {
	AccountRepository
	account *Account
	saved   int
}

func (r *customAPICapabilityAccounts) GetByID(context.Context, int64) (*Account, error) {
	account := *r.account
	return &account, nil
}

func (r *customAPICapabilityAccounts) UpdateCredentials(_ context.Context, _ int64, credentials map[string]any) error {
	r.account.Credentials, r.saved = credentials, r.saved+1
	return nil
}

func TestCustomAPIAccounts(t *testing.T) {
	ctx := context.Background()
	accounts := &customAPICapabilityAccounts{account: &Account{ID: 7, Name: "ark", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"base_url": "https://ark.example.com", "api_key": "secret"}}}
	settings := &customUpstreamSettings{values: map[string]string{settingCustomAPIs: "[" + customVideoAPI + "]"}}
	service := NewCustomUpstreamService(settings, &customAPITasks{}, nil, nil, accounts)
	change := func(enabled, only bool) (*CustomAPIAccount, error) {
		return service.ChangeAccount(ctx, CustomAPIAccountChange{API: "seedance", AccountID: 7, Enabled: enabled, Only: only})
	}
	serves := func(capability OpenAIEndpointCapability) bool {
		return accounts.account.SupportsOpenAIEndpointCapability(capability)
	}

	result, err := change(true, false)
	require.NoError(t, err)
	require.Equal(t, []string{"seedance"}, result.APIs)
	require.False(t, result.Only)
	require.True(t, serves(OpenAIEndpointCapabilityChatCompletions), "an account keeps what it did before")
	require.True(t, serves(CustomAPICapability("seedance")))
	require.Equal(t, "secret", accounts.account.Credentials["api_key"])

	result, err = change(false, false)
	require.NoError(t, err)
	require.Empty(t, result.APIs)
	require.NotContains(t, accounts.account.Credentials, openAIEndpointCapabilitiesCredentialKey, "back to how it was")

	result, err = change(true, true)
	require.NoError(t, err)
	require.True(t, result.Only)
	require.False(t, serves(OpenAIEndpointCapabilityChatCompletions))
	saved := accounts.saved
	_, err = change(false, false)
	require.ErrorContains(t, err, "only this interface", "an empty list would open the account for everything")
	require.Equal(t, saved, accounts.saved)
	require.False(t, serves(OpenAIEndpointCapabilityChatCompletions))
	_, err = change(true, false)
	require.NoError(t, err)
	require.True(t, serves(OpenAIEndpointCapabilityChatCompletions))

	accounts.account.Credentials[openAIEndpointCapabilitiesCredentialKey] = []any{"seedance", "custom:other"}
	result, err = change(true, false)
	require.NoError(t, err)
	require.Equal(t, []string{"other", "seedance"}, result.APIs)
	require.True(t, serves("seedance"))
	require.False(t, serves(OpenAIEndpointCapabilityChatCompletions), "it did not have this before")

	_, err = service.ChangeAccount(ctx, CustomAPIAccountChange{API: "unknown", AccountID: 7, Enabled: true})
	require.ErrorContains(t, err, "Save this custom interface")
	accounts.account.Credentials["base_url"] = ""
	_, err = change(true, false)
	require.ErrorContains(t, err, "base URL")
	accounts.account.Platform = PlatformGrok
	_, err = change(true, false)
	require.ErrorContains(t, err, "OpenAI API key account")
}

func TestPricePerUnitOnThePlaza(t *testing.T) {
	compile := func(raw string) *catalogRule {
		var tariff CatalogTariff
		require.NoError(t, json.Unmarshal([]byte(raw), &tariff))
		return tariff.compile()
	}
	require.NoError(t, compile(`{"mode":"per_request","per_request":0.3,"unit":"second"}`).err)
	require.Error(t, compile(`{"mode":"per_request","per_request":0.3,"unit":"parsec"}`).err)
	require.Error(t, compile(`{"mode":"token","unit":"second"}`).err)

	rule := compile(`{"mode":"rules","per_request":0.3,"unit":"second","timezone":"UTC","rules":{
		"tiers":[{"name":"1080p","when":[{"field":"param","key":"resolution","op":"is","values":["1080p"]}],"prices":{"per_request":0.6}}],
		"adjustments":[{"name":"sale","multiplier":0.5}]}}`)
	require.NoError(t, rule.err)
	card, _ := rule.displayPrices(&ModelPricing{})
	require.Equal(t, BillingModePerRequest, card.BillingMode)
	require.InDelta(t, 0.15, *card.PerRequestPrice, 1e-12)
	public := rule.publicRules(&ModelPricing{}, time.Now())
	require.InDelta(t, 0.3, public.Base["per_request"], 1e-12)
	require.InDelta(t, 0.6, public.Tiers[0].Prices["per_request"], 1e-12)
	card, _ = rule.displayPrices(&ModelPricing{InputPricePerToken: 1e-6})
	require.Equal(t, BillingModeToken, card.BillingMode)
}
