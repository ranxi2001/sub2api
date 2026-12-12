//go:build unit

package handler

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type openAIVideoBindings struct {
	grokMediaSlotBindings
	tasks       map[string]int64
	failPending bool
}

func (b *openAIVideoBindings) GetSessionAccountID(_ context.Context, groupID int64, key string) (int64, error) {
	return b.tasks[fmt.Sprintf("%d:%s", groupID, key)], nil
}

func (b *openAIVideoBindings) SetSessionAccountID(_ context.Context, groupID int64, key string, owner int64, _ time.Duration) error {
	b.tasks[fmt.Sprintf("%d:%s", groupID, key)] = owner
	return nil
}

func (b *openAIVideoBindings) SetGrokVideoPendingBilling(ctx context.Context, key string, body []byte, ttl time.Duration) error {
	if b.failPending {
		return fmt.Errorf("test task store unavailable")
	}
	return b.grokMediaSlotBindings.SetGrokVideoPendingBilling(ctx, key, body, ttl)
}

func TestOpenAIVideoLifecycle(t *testing.T) {
	for _, createPath := range []string{"/v1/videos", "/v1/videos/generations", "/videos", "/videos/generations"} {
		for _, upstreamPath := range []string{"", "/v1/videos/generations"} {
			t.Run(createPath+"/upstream="+upstreamPath, func(t *testing.T) {
				testOpenAIVideoLifecycle(t, createPath, upstreamPath)
			})
		}
	}
}

func testOpenAIVideoLifecycle(t *testing.T, createPath, upstreamPath string) {
	gin.SetMode(gin.TestMode)
	groupID := int64(24)
	unitPrice := 0.25
	group := &service.Group{ID: groupID, Platform: service.PlatformOpenAI, AllowImageGeneration: true,
		RateMultiplier: 1, VideoPrice720P: &unitPrice}
	accounts := []service.Account{}
	for i, model := range []string{"video-a", "video-b", "text-only"} {
		capabilities := []string{"chat_completions"}
		if i < 2 {
			capabilities = []string{"videos"}
		}
		accounts = append(accounts, service.Account{
			ID: int64(i + 1), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{groupID}, Concurrency: 5,
			Credentials: map[string]any{
				"base_url": "https://relay-" + model + ".example/v1", "api_key": "key-" + model,
				"openai_capabilities": capabilities,
				"model_mapping":       map[string]any{model: model + "-upstream"},
			},
		})
	}
	if upstreamPath != "" {
		for i := range accounts {
			accounts[i].Credentials["openai_video_create_path"] = upstreamPath
		}
	}
	expectedCreatePath := upstreamPath
	if expectedCreatePath == "" {
		expectedCreatePath = "/v1/videos"
	}
	var createErr error
	createStatus := 0
	bindings := &openAIVideoBindings{tasks: map[string]int64{}}
	upstream := &grokMediaSlotUpstream{call: func(req *http.Request, accountID int64) (*http.Response, error) {
		require.LessOrEqual(t, accountID, int64(2))
		model := []string{"video-a", "video-b"}[int(accountID)-1]
		require.Equal(t, "relay-"+model+".example", req.URL.Host)
		require.Equal(t, "Bearer key-"+model, req.Header.Get("Authorization"))
		require.True(t, service.HTTPUpstreamRedirectsDisabled(req.Context()))
		response := func(code int, contentType, body string) *http.Response {
			return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {contentType}},
				Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
		}
		switch {
		case req.Method == http.MethodPost:
			require.Equal(t, expectedCreatePath, req.URL.Path)
			if createErr != nil {
				return nil, createErr
			}
			if createStatus != 0 {
				return response(createStatus, "application/json", `{"error":{"message":"create rejected"}}`), nil
			}
			if accountID == 1 {
				body, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Equal(t, model+"-upstream", gjson.GetBytes(body, "model").String())
				require.Equal(t, "keep", gjson.GetBytes(body, "metadata.passthrough").String())
				return response(http.StatusAccepted, "application/json", `{
					"id":"same-task","task_id":"same-task","request_id":"same-task","status":"queued",
					"data":{"id":"same-task","task_id":"same-task","request_id":"same-task","status_url":"https://relay.example/v1/videos/same-task?private=fixture"},
					"metadata":{"id":"same-task"}}`), nil
			}
			require.NoError(t, req.ParseMultipartForm(1<<16))
			require.Equal(t, model+"-upstream", req.FormValue("model"))
			file, header, err := req.FormFile("input_reference")
			require.NoError(t, err)
			defer file.Close()
			require.Equal(t, "ref.png", header.Filename)
			contents, err := io.ReadAll(file)
			require.NoError(t, err)
			require.Equal(t, "reference", string(contents))
			return response(http.StatusOK, "application/json", `{"id":"same-task","status":"queued"}`), nil
		case req.URL.Path == "/v1/videos/same-task/content":
			require.Equal(t, "bytes=0-", req.Header.Get("Range"))
			return response(http.StatusPartialContent, "video/mp4", "video-from-"+model), nil
		default:
			require.Equal(t, "/v1/videos/same-task", req.URL.Path)
			return response(http.StatusOK, "application/json", `{
				"id":"same-task","task_id":"same-task","request_id":"trace-only","status":"completed",
				"video_url":"/v1/videos/same-task/content","data":{"id":"same-task","task_id":"same-task","request_id":"same-task",
				"status_url":"/v1/videos/other-task","content_url":"/v1/videos/same-task/content"}}`), nil
		}
	}}

	slots := &grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}}
	concurrency := service.NewConcurrencyService(slots)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	usage := &cachedBillingUsageRepo{}
	gateway := service.NewOpenAIGatewayService(openAIImagesFailoverAccountRepo{accounts: accounts}, nil, usage, nil,
		nil, nil, nil, bindings, cfg, nil, concurrency, service.NewBillingService(cfg, nil), nil, billingCache, upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	h := NewOpenAIGatewayHandler(gateway, concurrency, billingCache,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	history := &videoTaskRepoStub{}
	h.videoTasks = history
	router := gin.New()
	var actualUpstreamEndpoint string
	router.Use(func(c *gin.Context) {
		id, err := strconv.ParseInt(c.GetHeader("X-Test-Key"), 10, 64)
		require.NoError(t, err)
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: id, UserID: 10, GroupID: &groupID, Group: group, User: &service.User{ID: 10}})
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 10, Concurrency: 5})
		c.Next()
		actualUpstreamEndpoint = GetUpstreamEndpoint(c, service.PlatformOpenAI)
	})
	router.POST(createPath, func(c *gin.Context) { require.True(t, h.TryOpenAIVideoGeneration(c)) })
	router.GET("/v1/videos/:request_id", h.OpenAIVideoLookup)
	router.GET("/v1/videos/:request_id/content", h.OpenAIVideoLookup)
	request := func(method, path, contentType string, body io.Reader, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, body)
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("X-Test-Key", key)
		req.Header.Set("Range", "bytes=0-")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	for _, body := range []string{
		`{"model":"video-a","seconds":5,"prompt":"waves","prompt":"other"}`,
		`{"model":"video-a","seconds":5,"Prompt":"other"}`,
		`{"model":"video-a","seconds":5,"input_reference":{"image_url":"a","image_url":"b"}}`,
		`{"model":"video-a","seconds":5,"metadata":{"content":[],"content":[{"image_url":"b"}]}}`,
	} {
		rejected := request(http.MethodPost, createPath, "application/json", strings.NewReader(body), "20")
		require.Equal(t, http.StatusBadRequest, rejected.Code, rejected.Body.String())
		require.Equal(t, "invalid_request_error", gjson.GetBytes(rejected.Body.Bytes(), "error.type").String())
		require.Zero(t, upstream.calls, "ambiguous moderation input must not reach the upstream")
	}
	var ambiguousForm bytes.Buffer
	ambiguousMP := multipart.NewWriter(&ambiguousForm)
	require.NoError(t, ambiguousMP.WriteField("model", "video-a"))
	require.NoError(t, ambiguousMP.WriteField("seconds", "5"))
	require.NoError(t, ambiguousMP.WriteField("prompt", "waves"))
	require.NoError(t, ambiguousMP.WriteField("prompt", "other"))
	require.NoError(t, ambiguousMP.Close())
	rejected := request(http.MethodPost, createPath, ambiguousMP.FormDataContentType(), &ambiguousForm, "20")
	require.Equal(t, http.StatusBadRequest, rejected.Code, rejected.Body.String())
	require.Zero(t, upstream.calls, "ambiguous multipart input must not reach the upstream")

	createdA := request(http.MethodPost, createPath, "application/json", strings.NewReader(`{"model":"video-a","prompt":"test","seconds":30,"size":"1280x720","metadata":{"passthrough":"keep"}}`), "20")
	require.Equal(t, http.StatusAccepted, createdA.Code, createdA.Body.String())
	require.Equal(t, expectedCreatePath, actualUpstreamEndpoint)
	idA := gjson.GetBytes(createdA.Body.Bytes(), "id").String()
	require.True(t, service.IsOpenAIVideoTaskID(idA))
	for _, alias := range []string{"task_id", "request_id", "data.id", "data.task_id", "data.request_id"} {
		require.Equal(t, idA, gjson.GetBytes(createdA.Body.Bytes(), alias).String(), alias)
	}
	require.Equal(t, "same-task", gjson.GetBytes(createdA.Body.Bytes(), "metadata.id").String())
	statusPath := strings.TrimSuffix(createPath, "/generations") + "/" + idA
	require.Equal(t, statusPath, gjson.GetBytes(createdA.Body.Bytes(), "data.status_url").String())

	var form bytes.Buffer
	mp := multipart.NewWriter(&form)
	require.NoError(t, mp.WriteField("model", "video-b"))
	require.NoError(t, mp.WriteField("prompt", "test"))
	require.NoError(t, mp.WriteField("seconds", "6"))
	require.NoError(t, mp.WriteField("size", "720x1280"))
	file, err := mp.CreateFormFile("input_reference", "ref.png")
	require.NoError(t, err)
	_, err = io.WriteString(file, "reference")
	require.NoError(t, err)
	require.NoError(t, mp.Close())
	createdB := request(http.MethodPost, createPath, mp.FormDataContentType(), &form, "20")
	require.Equal(t, http.StatusOK, createdB.Code, createdB.Body.String())
	idB := gjson.GetBytes(createdB.Body.Bytes(), "id").String()
	require.False(t, gjson.GetBytes(createdB.Body.Bytes(), "data").Exists())
	require.True(t, service.IsOpenAIVideoTaskID(idB))
	require.NotEqual(t, idA, idB)
	require.Len(t, history.created, 2, "each accepted task must enter the panel history")
	require.Equal(t, idA, history.created[0].TaskID)
	require.Equal(t, idB, history.created[1].TaskID)
	require.Equal(t, int64(10), history.created[0].UserID)
	require.Equal(t, int64(20), history.created[0].APIKeyID)
	require.Equal(t, groupID, *history.created[0].GroupID)
	require.Equal(t, service.PlatformOpenAI, history.created[0].Platform)
	require.Equal(t, "video-a", history.created[0].Model)
	require.Equal(t, 30, *history.created[0].RequestedDurationSeconds)
	require.Nil(t, history.created[0].VideoDurationSeconds, "requested duration is not an observed output duration")
	require.Nil(t, history.created[0].ActualCost, "acceptance is not proof of debit")
	require.Empty(t, usage.logs, "accepting a task must not bill")
	require.Equal(t, http.StatusNotFound, request(http.MethodGet, "/v1/videos/"+idA, "", nil, "21").Code)
	require.Equal(t, 2, upstream.calls, "a different API key must not reach the upstream")

	// A changed creation setting must not affect previously accepted tasks.
	accounts[0].Credentials["openai_video_create_path"] = "invalid-after-create"
	accounts[1].Credentials["openai_video_create_path"] = "invalid-after-create"

	// Downloads and completed status are both evidence of completion. Either may arrive first.
	downloadB := request(http.MethodGet, "/v1/videos/"+idB+"/content", "", nil, "20")
	require.Equal(t, http.StatusPartialContent, downloadB.Code)
	require.Equal(t, "video-from-video-b", downloadB.Body.String())
	pollA := request(http.MethodGet, "/v1/videos/"+gjson.GetBytes(createdA.Body.Bytes(), "data.request_id").String(), "", nil, "20")
	require.Equal(t, http.StatusOK, pollA.Code)
	require.Equal(t, idA, gjson.GetBytes(pollA.Body.Bytes(), "id").String())
	for _, alias := range []string{"task_id", "data.id", "data.task_id", "data.request_id"} {
		require.Equal(t, idA, gjson.GetBytes(pollA.Body.Bytes(), alias).String(), alias)
	}
	require.Equal(t, "trace-only", gjson.GetBytes(pollA.Body.Bytes(), "request_id").String())
	require.Equal(t, "/v1/videos/other-task", gjson.GetBytes(pollA.Body.Bytes(), "data.status_url").String())
	require.Equal(t, "/v1/videos/"+idA+"/content", gjson.GetBytes(pollA.Body.Bytes(), "video_url").String())
	downloadA := request(http.MethodGet, gjson.GetBytes(pollA.Body.Bytes(), "data.content_url").String(), "", nil, "20")
	require.Equal(t, http.StatusPartialContent, downloadA.Code)
	require.Equal(t, "video-from-video-a", downloadA.Body.String())
	require.Equal(t, http.StatusOK, request(http.MethodGet, "/v1/videos/"+idB, "", nil, "20").Code)
	require.Len(t, usage.logs, 2, "polling and downloading must not charge twice")
	require.Equal(t, []float64{1.5, 7.5}, usage.totals())
	require.Equal(t, 30, *usage.logs[1].VideoDurationSeconds)
	require.Len(t, history.created, 2, "status and content reads cannot create history entries")

	for i := range accounts {
		accounts[i].Credentials["openai_video_create_path"] = upstreamPath
	}
	for _, failure := range []struct {
		name       string
		status     int
		err        error
		wantStatus int
	}{
		{"transport", 0, context.DeadlineExceeded, http.StatusBadGateway},
		{"not-found", http.StatusNotFound, nil, http.StatusNotFound},
		{"server-error", http.StatusInternalServerError, nil, http.StatusInternalServerError},
	} {
		t.Run(failure.name, func(t *testing.T) {
			createErr, createStatus = failure.err, failure.status
			before := upstream.calls
			failed := request(http.MethodPost, createPath, "application/json", strings.NewReader(`{"model":"video-a","seconds":5}`), "20")
			require.Equal(t, failure.wantStatus, failed.Code, failed.Body.String())
			require.Equal(t, before+1, upstream.calls, "failed creation must not retry or switch paths/accounts")
			require.Equal(t, expectedCreatePath, actualUpstreamEndpoint)
			require.Len(t, usage.logs, 2)
		})
	}
	createErr, createStatus = nil, 0
	require.Len(t, history.created, 2, "rejected or ambiguous creates cannot fabricate accepted tasks")
	history.err = fmt.Errorf("fixture history store unavailable")
	beforeHistoryFailure := upstream.calls
	acceptedWithoutHistory := request(http.MethodPost, createPath, "application/json", strings.NewReader(`{"model":"video-a","prompt":"test","seconds":30,"metadata":{"passthrough":"keep"}}`), "20")
	require.Equal(t, http.StatusAccepted, acceptedWithoutHistory.Code, acceptedWithoutHistory.Body.String())
	require.Equal(t, beforeHistoryFailure+1, upstream.calls, "a history outage must not replay a paid POST")
	require.Len(t, usage.logs, 2)
	history.err = nil
	bindings.failPending = true
	failed := request(http.MethodPost, createPath, "application/json", strings.NewReader(`{"model":"video-a","prompt":"test","seconds":30,"metadata":{"passthrough":"keep"}}`), "20")
	require.Equal(t, http.StatusBadGateway, failed.Code)
	require.Empty(t, gjson.GetBytes(failed.Body.Bytes(), "id").String(), "a task ID must not be returned without its saved context")
	require.Len(t, usage.logs, 2)
	slots.assertReleased(t)
}
