//go:build integration

package repository

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Refs #1109. One upload and its real Redis binding feed all three production
// forwarding entry points. The provider owns the bytes: the gateway converts
// file_id into a structured attachment, without downloading or inlining it.
// This is a service chain, not HTTP routing/authentication/scheduling/billing.
func TestDeepseekFilePersistedForwarding(t *testing.T) {
	ctx := t.Context()
	rdb := testRedis(t)
	const (
		userA int64 = 7
		userB int64 = 8

		fileID  = "file-forwarding-1109"
		content = "synthetic attachment\n"
		beta    = "files-api-2025-04-14"
	)
	account := &service.Account{
		ID: 41, Platform: service.PlatformDeepseek, Type: service.AccountTypeAPIKey, Concurrency: 2,
		Credentials: map[string]any{
			"api_key": "synthetic-not-a-provider-key", "base_url": "https://deepseek-files.invalid/tenant",
			"api_protocol": service.APIProtocolAnthropic,
		},
		// Exercise the supported Bearer mode with the existing strict transport.
		Extra: map[string]any{"anthropic_apikey_auth_scheme": service.AnthropicAPIKeyAuthSchemeAuthorizationBearer},
	}
	upstream := &deepseekFileLifecycleUpstream{t: t}
	newGateway := func() *service.OpenAIGatewayService {
		cfg := &config.Config{}
		cfg.Runtime.Role = config.RuntimeRoleGateway
		gateway := service.NewOpenAIGatewayService(
			nil, nil, nil, nil, nil, nil, nil, NewGatewayCache(rdb),
			cfg, nil, nil, nil, nil, nil, upstream, nil,
			nil, nil, nil, nil, nil, nil, nil,
		)
		t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
		t.Cleanup(gateway.CloseOpenAIWSPool)
		return gateway
	}
	uploader, reader := newGateway(), newGateway()
	store := NewGatewayCache(rdb).(service.DeepseekFileStore)
	newContext := func(callCtx context.Context, path string, body []byte) (*gin.Context, *httptest.ResponseRecorder) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body)).WithContext(callCtx)
		c.Request.Header.Set("Content-Type", "application/json")
		return c, rec
	}
	reply := func(contentType, body string) *http.Response {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", contentType)
		_, err := io.WriteString(rec, body)
		require.NoError(t, err)
		return rec.Result()
	}
	providerFiles := make(map[string]string)
	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	require.NoError(t, form.WriteField("purpose", "user_data"))
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="attachment.txt"`},
		"Content-Type":        {"text/plain"},
	})
	require.NoError(t, err)
	_, err = io.WriteString(part, content)
	require.NoError(t, err)
	require.NoError(t, form.Close())
	upstream.steps = append(upstream.steps, func(req *http.Request) *http.Response {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "/tenant/v1/files", req.URL.Path)
		require.Equal(t, form.FormDataContentType(), req.Header.Get("Content-Type"))
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.Equal(t, upload.Bytes(), body)
		providerForm := multipart.NewReader(bytes.NewReader(body), form.Boundary())
		purpose, err := providerForm.NextPart()
		require.NoError(t, err)
		require.Equal(t, "purpose", purpose.FormName())
		file, err := providerForm.NextPart()
		require.NoError(t, err)
		require.Equal(t, "file", file.FormName())
		require.Equal(t, "attachment.txt", file.FileName())
		data, err := io.ReadAll(file)
		require.NoError(t, err)
		require.Equal(t, content, string(data))
		providerFiles[fileID] = string(data)
		return reply("application/json", `{"id":"file-forwarding-1109","object":"file","created_at":1700000000}`)
	})
	c, rec := newContext(ctx, "/v1/files", upload.Bytes())
	c.Request.Header.Set("Content-Type", form.FormDataContentType())
	prepared, err := uploader.PrepareDeepseekToolsRequest(ctx, c, userA, "files_create", upload.Bytes(), form.FormDataContentType())
	require.NoError(t, err)
	uploadResult, err := uploader.ForwardDeepseekTools(prepared.SchedulingContext(ctx, nil), c, account, prepared)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Zero(t, uploadResult.Usage)
	files, err := store.LookupDeepseekFiles(ctx, userA, []string{fileID})
	require.NoError(t, err)
	require.Equal(t, fileID, files[fileID].ID)
	require.EqualValues(t, len(content), files[fileID].Bytes)
	require.Equal(t, "https://deepseek-files.invalid/tenant", files[fileID].Origin)
	holds, err := rdb.HGetAll(ctx, deepseekUploadHolds(userA)).Result()
	require.NoError(t, err)
	require.Empty(t, holds)

	refs := []struct{ name, protocol, path, body string }{
		{"chat_completions", service.APIProtocolChatCompletions, "/v1/chat/completions", `{"model":"deepseek-chat","stream":false,"messages":[{"role":"user","content":[{"type":"text","text":"inspect"},{"type":"file","file":{"file_id":"file-forwarding-1109"}}]}]}`},
		{"responses", service.APIProtocolResponses, "/v1/responses", `{"model":"deepseek-chat","stream":false,"input":[{"role":"user","content":[{"type":"input_text","text":"inspect"},{"type":"input_file","file_id":"file-forwarding-1109"}]}]}`},
		{"messages", service.APIProtocolAnthropic, "/v1/messages", `{"model":"deepseek-chat","max_tokens":32,"stream":false,"messages":[{"role":"user","content":[{"type":"text","text":"inspect"},{"type":"document","source":{"type":"file","file_id":"file-forwarding-1109"}}]}]}`},
	}
	forward := func(callCtx context.Context, protocol, path string, body []byte) (*service.OpenAIForwardResult, *httptest.ResponseRecorder, error) {
		c, rec := newContext(callCtx, path, body)
		// No files beta at ingress: final construction must add it and preserve
		// both existing header lines, including for cross-protocol requests.
		c.Request.Header.Add("anthropic-beta", "beta-one")
		c.Request.Header.Add("anthropic-beta", "beta-two")
		var result *service.OpenAIForwardResult
		var err error
		switch protocol {
		case service.APIProtocolChatCompletions:
			result, err = reader.ForwardAsChatCompletions(callCtx, c, account, body, "", "")
		case service.APIProtocolResponses:
			result, err = reader.Forward(callCtx, c, account, body)
		case service.APIProtocolAnthropic:
			result, err = reader.ForwardAsAnthropic(callCtx, c, account, body, "", "")
		}
		return result, rec, err
	}
	allowedCtx := make(map[string]context.Context)
	allowedBody := make(map[string][]byte)
	for _, ref := range refs {
		require.True(t, t.Run("allowed/"+ref.name, func(t *testing.T) {
			parentT := upstream.t
			upstream.t = t
			t.Cleanup(func() { upstream.t = parentT })
			callCtx, body, err := reader.PrepareDeepseekFileIngress(ctx, service.PlatformDeepseek, ref.protocol, userA, []byte(ref.body))
			require.NoError(t, err)
			allowedCtx[ref.protocol], allowedBody[ref.protocol] = callCtx, body
			upstream.steps = append(upstream.steps, func(req *http.Request) *http.Response {
				require.Equal(t, http.MethodPost, req.Method)
				require.Equal(t, "/tenant/v1/messages", req.URL.Path)
				var betas []string
				for key, values := range req.Header {
					if strings.EqualFold(key, "anthropic-beta") {
						for _, value := range values {
							betas = append(betas, strings.Split(value, ",")...)
						}
					}
				}
				require.ElementsMatch(t, []string{beta, "beta-one", "beta-two"}, betas)
				wire, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Equal(t, "deepseek-chat", gjson.GetBytes(wire, "model").String())
				parts := gjson.GetBytes(wire, "messages.0.content").Array()
				require.Len(t, parts, 2, "%s", wire)
				require.Equal(t, "inspect", parts[0].Get("text").String())
				require.JSONEq(t, `{"type":"document","source":{"type":"file","file_id":"file-forwarding-1109"}}`, parts[1].Raw)
				// The final attachment must resolve to the exact bytes accepted
				// by this same provider fixture's upload, not an invented ID.
				require.Equal(t, content, providerFiles[parts[1].Get("source.file_id").String()])
				if !gjson.GetBytes(wire, "stream").Bool() {
					return reply("application/json", `{"id":"msg_file","type":"message","role":"assistant","model":"deepseek-chat","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
				}
				return reply("text/event-stream", `event: message_start
data: {"type":"message_start","message":{"id":"msg_file","type":"message","role":"assistant","model":"deepseek-chat","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}

event: message_stop
data: {"type":"message_stop"}

`)
			})
			calls := upstream.calls
			result, rec, err := forward(callCtx, ref.protocol, ref.path, body)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, calls+1, upstream.calls)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			responseTextPath := "content.0.text"
			switch ref.protocol {
			case service.APIProtocolChatCompletions:
				responseTextPath = "choices.0.message.content"
			case service.APIProtocolResponses:
				responseTextPath = "output.0.content.0.text"
			}
			require.Equal(t, "ok", gjson.GetBytes(rec.Body.Bytes(), responseTextPath).String(), "converted reply must complete")
			require.Equal(t, "/v1/messages", result.UpstreamEndpoint)
			require.Equal(t, 10, result.Usage.InputTokens)
			require.Equal(t, 5, result.Usage.OutputTokens)
		}))
	}
	assertRefused := func(t *testing.T, callCtx context.Context, protocol, path string, body []byte) {
		t.Helper()
		parentT := upstream.t
		upstream.t = t
		defer func() { upstream.t = parentT }()
		calls := upstream.calls
		result, rec, err := forward(callCtx, protocol, path, body)
		require.Error(t, err)
		var failover *service.UpstreamFailoverError
		require.False(t, errors.As(err, &failover), "local file refusal must not trigger account failover")
		require.Nil(t, result)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.True(t, gjson.ValidBytes(rec.Body.Bytes()), "pre-dispatch refusal must be a JSON response: %s", rec.Body.String())
		errorKindPath := "error.type"
		if protocol == service.APIProtocolResponses {
			// writeResponsesError carries the reason in error.code before any
			// downstream stream starts; upstream streaming does not change it.
			errorKindPath = "error.code"
		}
		require.Equal(t, "invalid_request_error", gjson.GetBytes(rec.Body.Bytes(), errorKindPath).String())
		require.Equal(t, "Referenced file not found", gjson.GetBytes(rec.Body.Bytes(), "error.message").String())
		require.Equal(t, calls, upstream.calls, "final destination refusal must precede provider dispatch")
	}
	for _, ref := range refs {
		t.Run("cross_user/"+ref.name, func(t *testing.T) {
			_, _, err := reader.PrepareDeepseekFileIngress(ctx, service.PlatformDeepseek, ref.protocol, userB, []byte(ref.body))
			require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
			// OpenAI-platform ingress defers ownership to the final destination.
			// Exercise that production path rather than stopping at the helper.
			callCtx, body, err := reader.PrepareDeepseekFileIngress(ctx, service.PlatformOpenAI, ref.protocol, userB, []byte(ref.body))
			require.NoError(t, err)
			assertRefused(t, callCtx, ref.protocol, ref.path, body)
		})
	}
	remaining, err := store.LookupDeepseekFiles(ctx, userA, []string{fileID})
	require.NoError(t, err)
	require.Equal(t, files, remaining, "foreign references must leave the owner's binding unchanged")
	upstream.steps = append(upstream.steps, func(req *http.Request) *http.Response {
		require.Equal(t, http.MethodDelete, req.Method)
		require.Equal(t, "/tenant/v1/files/"+fileID, req.URL.Path)
		require.Equal(t, content, providerFiles[fileID])
		delete(providerFiles, fileID)
		return reply("application/json", `{"id":"file-forwarding-1109","deleted":true}`)
	})
	c, rec = newContext(ctx, "/v1/files/"+fileID, nil)
	c.Request.Method = http.MethodDelete
	prepared, err = reader.PrepareDeepseekToolsRequest(ctx, c, userA, "files_delete/"+fileID, nil, "")
	require.NoError(t, err)
	deleteResult, err := reader.ForwardDeepseekTools(prepared.SchedulingContext(ctx, nil), c, account, prepared)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Zero(t, deleteResult.Usage)
	files, err = store.LookupDeepseekFiles(ctx, userA, []string{fileID})
	require.NoError(t, err)
	require.Empty(t, files)
	for _, ref := range refs {
		t.Run("deleted/"+ref.name, func(t *testing.T) {
			_, _, err := reader.PrepareDeepseekFileIngress(ctx, service.PlatformDeepseek, ref.protocol, userA, []byte(ref.body))
			require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
			// Reuse a context verified BEFORE deletion. Only the real final
			// Redis recheck can reject this stale authorization.
			assertRefused(t, allowedCtx[ref.protocol], ref.protocol, ref.path, allowedBody[ref.protocol])
		})
	}
	require.Equal(t, 5, upstream.calls, "one upload, three forwards and one confirmed delete")
	require.Equal(t, len(upstream.steps), upstream.calls)
	require.Empty(t, providerFiles)
}
