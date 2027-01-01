//go:build unit

package handler

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

var supportTicketHandlerTestPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}

func supportTicketUpload(t *testing.T, router *gin.Engine, path, user, filename string, data []byte) (int, supportTicketEnvelope, []byte) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if user != "" {
		req.Header.Set("X-User", user)
	}
	if path == "/api/v1/admin/support-tickets/attachments" {
		req.Header.Set("X-Role", service.RoleAdmin)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var env supportTicketEnvelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), rec.Body.String())
	return rec.Code, env, rec.Body.Bytes()
}

func supportTicketRawGet(t *testing.T, router *gin.Engine, path, user string, admin bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if user != "" {
		req.Header.Set("X-User", user)
	}
	if admin {
		req.Header.Set("X-Role", service.RoleAdmin)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestSupportTicketAttachmentUploadAndServe(t *testing.T) {
	router, repo := newSupportTicketTestRouter(t, true)

	status, env, _ := supportTicketUpload(t, router, "/api/v1/support-tickets/attachments", "me", "error.png", supportTicketHandlerTestPNG)
	require.Equal(t, http.StatusOK, status, env.Message)
	var uploaded service.SupportTicketAttachment
	require.NoError(t, json.Unmarshal(env.Data, &uploaded))
	require.EqualValues(t, 1, uploaded.ID)
	require.Equal(t, "image/png", uploaded.ContentType)
	require.Equal(t, "/api/v1/support-tickets/attachments/1", uploaded.URL)
	require.NotNil(t, repo.attachments[1])

	// The uploader can read the image back through the controlled URL.
	rec := supportTicketRawGet(t, router, "/api/v1/support-tickets/attachments/1", "me", false)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	require.Equal(t, supportTicketHandlerTestPNG, rec.Body.Bytes())

	require.Equal(t, "inline; filename*=UTF-8''error.png", rec.Header().Get("Content-Disposition"))

	// Another user gets a 404: attachment existence must not leak.
	rec = supportTicketRawGet(t, router, "/api/v1/support-tickets/attachments/1", "other", false)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// Anonymous callers are rejected by the auth middleware contract (401 here).
	rec = supportTicketRawGet(t, router, "/api/v1/support-tickets/attachments/1", "", false)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// Admins can read any attachment through the admin route.
	rec = supportTicketRawGet(t, router, "/api/v1/admin/support-tickets/attachments/1", "me", true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, supportTicketHandlerTestPNG, rec.Body.Bytes())
}

func TestSupportTicketPDFDownload(t *testing.T) {
	router, _ := newSupportTicketTestRouter(t, true)
	data := []byte("%PDF-2.0\n")
	status, env, _ := supportTicketUpload(t, router, "/api/v1/support-tickets/attachments", "me", "my report.pdf", data)
	require.Equal(t, http.StatusOK, status, env.Message)
	for _, prefix := range []string{"/api/v1", "/api/v1/admin"} {
		rec := supportTicketRawGet(t, router, prefix+"/support-tickets/attachments/1", "me", prefix == "/api/v1/admin")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "application/pdf", rec.Header().Get("Content-Type"))
		require.Equal(t, "attachment; filename*=UTF-8''my%20report.pdf", rec.Header().Get("Content-Disposition"))
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		require.Equal(t, data, rec.Body.Bytes())
	}
}

func TestSupportTicketAttachmentUploadRejections(t *testing.T) {
	router, _ := newSupportTicketTestRouter(t, true)

	// Content sniffing: a text payload with an image name is refused.
	status, env, _ := supportTicketUpload(t, router, "/api/v1/support-tickets/attachments", "me", "evil.png", []byte("not an image"))
	require.Equal(t, http.StatusBadRequest, status)
	require.Equal(t, "SUPPORT_TICKET_ATTACHMENT_TYPE_INVALID", env.Reason)

	// No file part at all.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/support-tickets/attachments", bytes.NewReader(nil))
	req.Header.Set("X-User", "me")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestSupportTicketAttachmentDeleteAndBind(t *testing.T) {
	router, repo := newSupportTicketTestRouter(t, true)

	// Create a ticket to reply to.
	status, env := supportTicketCall(t, router, http.MethodPost, "/api/v1/support-tickets",
		`{"category":"其他","title":"screenshot inside","body":"see the image"}`, "me")
	require.Equal(t, http.StatusOK, status, env.Message)
	var detail service.SupportTicketDetail
	require.NoError(t, json.Unmarshal(env.Data, &detail))

	// Upload two images; delete one before sending; bind the other to a reply.
	_, env, _ = supportTicketUpload(t, router, "/api/v1/support-tickets/attachments", "me", "a.png", supportTicketHandlerTestPNG)
	var first service.SupportTicketAttachment
	require.NoError(t, json.Unmarshal(env.Data, &first))
	_, env, _ = supportTicketUpload(t, router, "/api/v1/support-tickets/attachments", "me", "b.png", supportTicketHandlerTestPNG)
	var second service.SupportTicketAttachment
	require.NoError(t, json.Unmarshal(env.Data, &second))

	status, _ = supportTicketCall(t, router, http.MethodDelete, "/api/v1/support-tickets/attachments/1", "", "me")
	require.Equal(t, http.StatusOK, status)
	require.Nil(t, repo.attachments[first.ID])
	rec := supportTicketRawGet(t, router, "/api/v1/support-tickets/attachments/1", "me", false)
	require.Equal(t, http.StatusNotFound, rec.Code)

	status, env = supportTicketCall(t, router, http.MethodPost, "/api/v1/support-tickets/1/messages",
		`{"body":"with image","attachment_ids":[2]}`, "me")
	require.Equal(t, http.StatusOK, status, env.Message)
	require.Equal(t, []int64{second.ID}, repo.lastAdd.AttachmentIDs)

	// Admin upload returns the admin URL space.
	_, env, _ = supportTicketUpload(t, router, "/api/v1/admin/support-tickets/attachments", "me", "admin.png", supportTicketHandlerTestPNG)
	var adminUpload service.SupportTicketAttachment
	require.NoError(t, json.Unmarshal(env.Data, &adminUpload))
	require.Equal(t, "/api/v1/admin/support-tickets/attachments/3", adminUpload.URL)
}
