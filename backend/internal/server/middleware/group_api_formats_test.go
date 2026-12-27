//go:build unit

package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func serveAPIFormat(group *service.Group, method, route, path string) (*httptest.ResponseRecorder, bool, IngressRejectReason) {
	handled := false
	var reason IngressRejectReason
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if group != nil {
			c.Set(string(ContextKeyAPIKey), &service.APIKey{ID: 1, Group: group})
		}
		c.Next()
		reason, _ = GetIngressRejectReason(c)
	})
	r.Handle(method, route, GroupAPIFormats(), func(c *gin.Context) {
		handled = true
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w, handled, reason
}

func TestGroupAPIFormats(t *testing.T) {
	entries := []struct{ format, method, route, path string }{
		{service.APIProtocolChatCompletions, "POST", "/v1/chat/completions", ""},
		{service.APIProtocolChatCompletions, "POST", "/chat/completions", ""},
		{service.APIProtocolResponses, "POST", "/v1/responses", ""},
		{service.APIProtocolResponses, "GET", "/responses", ""},
		{service.APIProtocolResponses, "POST", "/backend-api/codex/responses/*subpath", "/backend-api/codex/responses/compact"},
		{service.APIProtocolAnthropic, "POST", "/v1/messages", ""},
		{service.APIProtocolAnthropic, "POST", "/antigravity/v1/messages/count_tokens", ""},
		{service.APIProtocolGemini, "POST", "/v1beta/models/*modelAction", "/v1beta/models/messages:generateContent"},
		{service.APIFormatOpenAIImages, "POST", "/v1/images/generations", ""},
		{service.APIFormatOpenAIImages, "POST", "/images/edits/async", ""},
		{"", "GET", "/v1/models", ""},
		{"", "GET", "/v1beta/models", ""},
		{"", "POST", "/v1/embeddings", ""},
		{"", "GET", "/v1/images/tasks/:task_id", "/v1/images/tasks/1"},
		{"", "POST", "/v1/images/batches", ""},
	}
	for _, entry := range entries {
		if entry.path == "" {
			entry.path = entry.route
		}
		for _, offered := range service.APIFormats {
			w, handled, reason := serveAPIFormat(&service.Group{APIFormats: []string{offered}}, entry.method, entry.route, entry.path)
			allowed := entry.format == "" || entry.format == offered
			require.Equal(t, allowed, handled, "%s with %s", entry.route, offered)
			if !allowed {
				require.Equal(t, http.StatusForbidden, w.Code)
				require.Equal(t, IngressRejectAPIFormatNotOffered, reason)
				require.Contains(t, gjson.Get(w.Body.String(), "error.message").String(), clientAPIFormatPaths[offered])
			}
		}
		for _, group := range []*service.Group{nil, {}} {
			_, handled, _ := serveAPIFormat(group, entry.method, entry.route, entry.path)
			require.True(t, handled, entry.route)
		}
	}

	only := &service.Group{APIFormats: []string{service.APIFormatOpenAIImages}}
	w, _, _ := serveAPIFormat(only, "POST", "/v1/messages", "/v1/messages")
	require.Equal(t, "error", gjson.Get(w.Body.String(), "type").String())
	w, _, _ = serveAPIFormat(only, "POST", "/v1beta/models/*modelAction", "/v1beta/models/m:generateContent")
	require.Equal(t, "PERMISSION_DENIED", gjson.Get(w.Body.String(), "error.status").String(), w.Body.String())
	w, _, _ = serveAPIFormat(only, "POST", "/v1/responses", "/v1/responses")
	require.Equal(t, "api_format_not_offered", gjson.Get(w.Body.String(), "error.code").String())
}
