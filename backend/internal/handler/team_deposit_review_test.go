//go:build unit

package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type depositReviewStub struct {
	service.TeamRuntimeRepository
	actor, target int64
	writes        int
}

func (r *depositReviewStub) PersonalTransferReview(_ context.Context, actor, user int64) (*service.PersonalTransferReview, error) {
	r.actor, r.target = actor, user
	return &service.PersonalTransferReview{UserID: user, Legacy: 26}, nil
}
func (r *depositReviewStub) ChangePersonalTransferReview(_ context.Context, actor, user int64, c service.PersonalTransferReviewChange) (*service.PersonalTransferDecision, error) {
	r.actor, r.target = actor, user
	r.writes++
	return &service.PersonalTransferDecision{ReviewedBy: actor, Reason: c.Reason, Count: int64(len(c.IDs))}, nil
}

func TestTeamDepositReviewInteractiveAdmin(t *testing.T) {
	actor := &service.User{ID: 11, Role: service.RoleAdmin}
	require.NoError(t, actor.SetPassword("test-operator"))
	repo := &depositReviewStub{}
	h := NewTeamHandler(service.NewTeamService(repo, nil, nil, nil), nil, service.NewUserService(&workspaceUserRepo{actor: actor}, nil, nil, nil), nil)
	call := func(verb, role, method, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(verb, "/api/v1/admin/users/7/team-deposit-review?user_id=99", strings.NewReader(body))
		c.Params = gin.Params{{Key: "id", Value: "7"}}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: actor.ID})
		c.Set(string(middleware.ContextKeyUserRole), role)
		c.Set("auth_method", method)
		if verb == http.MethodGet {
			h.PersonalTransferReview(c)
		} else {
			h.ChangePersonalTransferReview(c)
		}
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		require.NotContains(t, w.Body.String(), "test-operator")
		return w
	}
	body := fmt.Sprintf(`{"action":"approve","snapshot":"%s","lease_ids":["one"],"confirmed":true,"reason":" reviewed ","verification":{"method":"password","password":"test-operator"}}`, strings.Repeat("f", 64))
	for _, cred := range [][2]string{{"user", "jwt"}, {"observer", "jwt"}, {"admin", "user_api_key"}, {"admin", "admin_api_key"}, {"admin", ""}} {
		require.Equal(t, http.StatusForbidden, call(http.MethodGet, cred[0], cred[1], "").Code)
		require.Equal(t, http.StatusForbidden, call(http.MethodPost, cred[0], cred[1], body).Code)
	}
	require.Zero(t, repo.actor)
	require.Equal(t, http.StatusOK, call(http.MethodGet, "admin", "jwt", "").Code)
	require.EqualValues(t, 11, repo.actor)
	require.EqualValues(t, 7, repo.target)
	post := func(raw string) *httptest.ResponseRecorder { return call(http.MethodPost, "admin", "jwt", raw) }
	for _, bad := range []string{
		body + "{}", strings.Replace(body, "true", "false", 1), strings.Replace(body, "reviewed", " ", 1),
		strings.Replace(body, "\"one\"", "\"one\",\"one\"", 1), strings.Replace(body, "approve", "revoke", 1),
		strings.Replace(body, "{", "{\"user_id\":99,", 1), strings.Replace(body, "test-operator", "", 1),
		strings.Repeat(" ", teamSensitiveBodyMaxBytes) + body,
	} {
		require.Equal(t, http.StatusBadRequest, post(bad).Code)
	}
	require.Equal(t, http.StatusForbidden, post(strings.Replace(body, "test-operator", "wrong", 1)).Code)
	actor.TotpEnabled = true
	require.Equal(t, http.StatusServiceUnavailable, post(body).Code)
	actor.TotpEnabled = false
	require.Zero(t, repo.writes)
	w := post(body)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, 1, repo.writes)
	require.EqualValues(t, 11, repo.actor)
	require.EqualValues(t, 7, repo.target)
	require.Contains(t, w.Body.String(), `"reason":"reviewed"`)
}
