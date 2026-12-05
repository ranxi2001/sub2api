//go:build integration

package repository

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Only the provider is synthetic. Every request must consume an expected step;
// neither this transport nor its TLS entry point has a network fallback.
type deepseekFileLifecycleUpstream struct {
	t     *testing.T
	steps []func(*http.Request) *http.Response
	calls int
}

var _ service.HTTPUpstream = (*deepseekFileLifecycleUpstream)(nil)

func (u *deepseekFileLifecycleUpstream) Do(req *http.Request, proxy string, accountID int64, concurrency int) (*http.Response, error) {
	u.t.Helper()
	require.Empty(u.t, proxy)
	require.EqualValues(u.t, 41, accountID)
	require.Equal(u.t, 2, concurrency)
	require.Equal(u.t, "https", req.URL.Scheme)
	require.Equal(u.t, "deepseek-files.invalid", req.URL.Host)
	require.Empty(u.t, req.URL.RawQuery)
	require.Equal(u.t, "Bearer synthetic-not-a-provider-key", req.Header.Get("Authorization"))
	require.True(u.t, service.HTTPUpstreamRedirectsDisabled(req.Context()))
	require.Less(u.t, u.calls, len(u.steps), "unexpected upstream request: %s %s", req.Method, req.URL)
	step := u.steps[u.calls]
	u.calls++
	return step(req), nil
}

func (u *deepseekFileLifecycleUpstream) DoWithTLS(req *http.Request, proxy string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, accountID, concurrency)
}

// Refs #1109. This joins real multipart upload/Redis commit/list/read/delete
// with production ingress ownership checks. It does not register gateway routes
// or forward chat/responses/messages, and does not prove attachment conversion.
func TestDeepseekFilePersistedLifecycle(t *testing.T) {
	ctx := t.Context()
	rdb := testRedis(t)
	const (
		userA int64 = 7
		userB int64 = 8

		fileID     = "file-lifecycle-1109"
		content    = "synthetic report\n"
		uploadJSON = `{"id":"file-lifecycle-1109","object":"file","created_at":1700000000}`
		detailJSON = `{"id":"file-lifecycle-1109","object":"file","created_at":1700000000,"filename":"lifecycle.txt","bytes":17,"purpose":"user_data"}`
		deleteJSON = `{"id":"file-lifecycle-1109","object":"file","deleted":true}`
	)
	account := &service.Account{
		ID: 41, Platform: service.PlatformDeepseek, Type: service.AccountTypeAPIKey, Concurrency: 2,
		Credentials: map[string]any{"api_key": "synthetic-not-a-provider-key", "base_url": "https://deepseek-files.invalid/tenant/v1"},
	}
	upstream := &deepseekFileLifecycleUpstream{t: t}
	newGateway := func() *service.OpenAIGatewayService {
		cfg := &config.Config{}
		cfg.Runtime.Role = config.RuntimeRoleGateway // no background provider work
		gateway := service.NewOpenAIGatewayService(
			nil, nil, nil, nil, nil, nil, nil, NewGatewayCache(rdb),
			cfg, nil, nil, nil, nil, nil, upstream, nil,
			nil, nil, nil, nil, nil, nil, nil,
		)
		t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
		t.Cleanup(gateway.CloseOpenAIWSPool)
		return gateway
	}
	uploader := newGateway()
	// Separate service/cache instances must reload the upload from Redis.
	reader := newGateway()
	store := NewGatewayCache(rdb).(service.DeepseekFileStore)
	newContext := func(method, path string, body []byte, contentType string) (*gin.Context, *httptest.ResponseRecorder) {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(method, path, bytes.NewReader(body)).WithContext(ctx)
		if contentType != "" {
			c.Request.Header.Set("Content-Type", contentType)
		}
		return c, rec
	}
	assertNoHolds := func() {
		t.Helper()
		holds, err := rdb.HGetAll(ctx, deepseekUploadHolds(userA)).Result()
		require.NoError(t, err)
		require.Empty(t, holds, "successful commit must consume the durable upload hold")
	}
	assertStored := func(present bool) {
		t.Helper()
		files, err := store.LookupDeepseekFiles(ctx, userA, []string{fileID})
		require.NoError(t, err)
		if !present {
			require.Empty(t, files)
			return
		}
		require.Equal(t, map[string]service.DeepseekFile{fileID: {
			ID: fileID, AccountID: account.ID, Format: "openai", Origin: "https://deepseek-files.invalid/tenant",
			Filename: "lifecycle.txt", Bytes: 17, CreatedAt: time.Unix(1700000000, 0).UTC(), Purpose: "user_data", MIMEType: "text/plain",
		}}, files)
	}
	assertList := func(userID int64, populated bool) {
		t.Helper()
		page, err := reader.ListDeepseekFiles(ctx, userID, "", false)
		require.NoError(t, err)
		expected := map[string]any{"object": "list", "data": []map[string]any{}, "has_more": false, "first_id": nil, "last_id": nil}
		if populated {
			expected["data"] = []map[string]any{{"id": fileID, "object": "file", "filename": "lifecycle.txt", "bytes": int64(17), "created_at": int64(1700000000), "purpose": "user_data"}}
			expected["first_id"], expected["last_id"] = fileID, fileID
		}
		require.Equal(t, expected, page)
	}

	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	require.NoError(t, form.WriteField("purpose", "user_data"))
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="lifecycle.txt"`},
		"Content-Type":        {"text/plain"},
	})
	require.NoError(t, err)
	_, err = io.WriteString(part, content)
	require.NoError(t, err)
	require.NoError(t, form.Close())
	contentType := form.FormDataContentType()
	step := func(method, path, reply, replyType string) func(*http.Request) *http.Response {
		return func(req *http.Request) *http.Response {
			t.Helper()
			require.Equal(t, method, req.Method)
			require.Equal(t, path, req.URL.Path)
			if method == http.MethodPost {
				require.Equal(t, contentType, req.Header.Get("Content-Type"))
				body, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Equal(t, upload.Bytes(), body, "upload boundary and exact file bytes must survive forwarding")
				assertStored(false)
				holds, err := rdb.HGetAll(ctx, deepseekUploadHolds(userA)).Result()
				require.NoError(t, err)
				require.Len(t, holds, 1, "production upload must reserve capacity before dispatch")
				for _, size := range holds {
					require.Equal(t, "17", size)
				}
			} else {
				require.Nil(t, req.Body)
				assertStored(true)
			}
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", replyType)
			rec.WriteHeader(http.StatusOK)
			_, err := io.WriteString(rec, reply)
			require.NoError(t, err)
			return rec.Result()
		}
	}
	upstream.steps = []func(*http.Request) *http.Response{
		step(http.MethodPost, "/tenant/v1/files", uploadJSON, "application/json"),
		step(http.MethodGet, "/tenant/v1/files/"+fileID, detailJSON, "application/json"),
		step(http.MethodGet, "/tenant/v1/files/"+fileID+"/content", content, "text/plain"),
		step(http.MethodDelete, "/tenant/v1/files/"+fileID, deleteJSON, "application/json"),
	}
	forward := func(gateway *service.OpenAIGatewayService, method, path, endpoint string, body []byte, ct, expected, replyType string) {
		t.Helper()
		c, rec := newContext(method, path, body, ct)
		prepared, err := gateway.PrepareDeepseekToolsRequest(ctx, c, userA, endpoint, body, ct)
		require.NoError(t, err)
		result, err := gateway.ForwardDeepseekTools(prepared.SchedulingContext(ctx, nil), c, account, prepared)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, result.StatusCode)
		require.Zero(t, result.Usage, "file operations have no tool billing units")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, replyType, rec.Header().Get("Content-Type"))
		require.Equal(t, expected, rec.Body.String())
	}
	assertFileRefused := func(userID int64) {
		t.Helper()
		calls := upstream.calls
		for _, op := range []struct{ method, endpoint, suffix string }{
			{http.MethodGet, "files_get", ""}, {http.MethodGet, "files_content", "/content"}, {http.MethodDelete, "files_delete", ""},
		} {
			c, rec := newContext(op.method, "/v1/files/"+fileID+op.suffix, nil, "")
			prepared, err := reader.PrepareDeepseekToolsRequest(ctx, c, userID, op.endpoint+"/"+fileID, nil, "")
			require.Equal(t, http.StatusNotFound, infraerrors.Code(err), op.endpoint)
			require.Nil(t, prepared)
			require.Empty(t, rec.Body.String(), "preparation returns an error for the handler to write")
		}
		require.Equal(t, calls, upstream.calls, "refused file operations must not dispatch")
	}
	assertReferences := func(userID int64, allowed bool) {
		t.Helper()
		calls := upstream.calls
		for _, ref := range []struct{ protocol, body string }{
			{service.APIProtocolChatCompletions, `{"model":"deepseek-chat","messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"file-lifecycle-1109"}}]}]}`},
			{service.APIProtocolResponses, `{"model":"deepseek-chat","input":[{"role":"user","content":[{"type":"input_file","file_id":"file-lifecycle-1109"}]}]}`},
			{service.APIProtocolAnthropic, `{"model":"deepseek-chat","messages":[{"role":"user","content":[{"type":"document","source":{"type":"file","file_id":"file-lifecycle-1109"}}]}]}`},
		} {
			next, body, err := reader.PrepareDeepseekFileIngress(ctx, service.PlatformDeepseek, ref.protocol, userID, []byte(ref.body))
			if allowed {
				require.NoError(t, err, ref.protocol)
				require.Equal(t, ref.body, string(body))
				require.NotEqual(t, ctx, next, "ingress must carry verified file context")
			} else {
				require.Equal(t, http.StatusBadRequest, infraerrors.Code(err), ref.protocol)
				require.Equal(t, "Referenced file not found", infraerrors.FromError(err).Message)
			}
		}
		require.Equal(t, calls, upstream.calls)
	}

	assertStored(false)
	assertList(userA, false)
	forward(uploader, http.MethodPost, "/v1/files", "files_create", upload.Bytes(), contentType, uploadJSON, "application/json")
	require.Equal(t, 1, upstream.calls)
	assertStored(true)
	assertNoHolds()
	assertList(userA, true)
	assertList(userB, false)
	assertFileRefused(userB)
	assertReferences(userB, false)
	assertStored(true) // foreign delete/refusal must leave A's file usable
	forward(reader, http.MethodGet, "/v1/files/"+fileID, "files_get/"+fileID, nil, "", detailJSON, "application/json")
	forward(reader, http.MethodGet, "/v1/files/"+fileID+"/content", "files_content/"+fileID, nil, "", content, "text/plain")
	assertReferences(userA, true)
	forward(reader, http.MethodDelete, "/v1/files/"+fileID, "files_delete/"+fileID, nil, "", deleteJSON, "application/json")
	assertStored(false)
	assertNoHolds()
	assertList(userA, false)
	assertFileRefused(userA)
	assertReferences(userA, false)
	require.Equal(t, len(upstream.steps), upstream.calls, "only upload, detail, content and confirmed delete may dispatch")
}
