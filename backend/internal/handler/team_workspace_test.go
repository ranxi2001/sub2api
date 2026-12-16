//go:build unit

package handler

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type workspaceUsageRepo struct {
	service.TeamRepository
	service.TeamUsageReader
	got service.TeamUsageFilter
}

func (*workspaceUsageRepo) GetTeamByID(context.Context, int64) (*service.Team, error) {
	return &service.Team{ID: 7, Status: service.TeamStatusActive}, nil
}
func (*workspaceUsageRepo) GetMember(_ context.Context, team, id int64) (*service.TeamMember, error) {
	return &service.TeamMember{TeamID: team, UserID: id, Role: service.TeamRoleMember, Status: service.TeamMemberStatusActive}, nil
}
func (r *workspaceUsageRepo) WalkTeamUsage(_ context.Context, team, _ int64, f service.TeamUsageFilter, visit func(service.TeamUsageLog) error) error {
	r.got = f
	return visit(service.TeamUsageLog{TeamID: team, UserID: f.UserID, Username: "=123", GroupID: f.GroupID, KeyName: "a,name", APIKeyID: f.KeyID, Model: f.Model, CreatedAt: f.Start})
}
func TestTeamUsageExportHTTP(t *testing.T) {
	repo := &workspaceUsageRepo{}
	h := NewTeamHandler(service.NewTeamService(repo, nil, nil, nil), nil, nil, nil)
	get := func(params string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11})
		c.Params = gin.Params{{Key: "id", Value: "7"}}
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/teams/7/usage?format=csv&"+params, nil)
		h.GetTeamUsage(c)
		return w
	}
	w := get("api_key_id=8&group_id=9&model=test&start_date=2026-12-01&end_date=2026-12-02")
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Header().Get("Content-Type"), "text/csv")
	require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	records, err := csv.NewReader(w.Body).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 2)
	require.Equal(t, []string{"2026-12-01T00:00:00Z", "7", "11", "'=123", "8", "a,name", "9", "test"}, records[1][:8])
	require.EqualValues(t, 11, repo.got.UserID)
	require.Equal(t, "2026-12-02", repo.got.End.Format("2006-01-02"))
	for query, code := range map[string]int{"user_id=10": 403, "api_key_id=0": 400, "group_id=-9": 400, "start_date=2026-02-31": 400, "start_date=2025-09-01&end_date=2026-12-31": 400} {
		w = get(query)
		require.Equal(t, code, w.Code, query)
		require.Empty(t, w.Header().Get("Content-Disposition"))
		require.Contains(t, w.Header().Get("Content-Type"), "application/json")
	}
}

func TestTeamKeyResponseRedactsPersonalData(t *testing.T) {
	teamID := int64(7)
	ip := "192.0.2.1"
	key := &service.APIKey{ID: 8, UserID: 11, TeamID: &teamID, Key: "tk_example", LastUsedIP: &ip, User: &service.User{ID: 11, Username: "peer", Email: "test@example.invalid", Balance: 456.78}}
	for _, issued := range []bool{true, false} {
		raw, err := json.Marshal(teamKeyResponse(key, "en", issued))
		require.NoError(t, err)
		var got map[string]any
		require.NoError(t, json.Unmarshal(raw, &got))
		require.Equal(t, map[string]any{"id": float64(11), "username": "peer"}, got["user"])
		require.Equal(t, float64(7), got["team_id"])
		require.Nil(t, got["last_used_ip"])
		require.NotContains(t, string(raw), "test@example.invalid")
		require.NotContains(t, string(raw), "456.78")
		require.Equal(t, issued, got["key"] == "tk_example")
	}
	key.Key = "tkh_stored"
	require.Empty(t, teamKeyResponse(key, "en", true).Key)
}

type workspaceUserRepo struct {
	service.UserRepository
	actor *service.User
}

func (r *workspaceUserRepo) GetByID(context.Context, int64) (*service.User, error) {
	return r.actor, nil
}
func (*workspaceUserRepo) GetUserAvatar(context.Context, int64) (*service.UserAvatar, error) {
	return nil, nil
}

func TestTeamWrongPasswordKeepsSession(t *testing.T) {
	actor := &service.User{ID: 11}
	require.NoError(t, actor.SetPassword("local-password"))
	h := NewTeamHandler(nil, nil, service.NewUserService(&workspaceUserRepo{actor: actor}, nil, nil, nil), nil)
	for _, correct := range []bool{false, true} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/teams/7/requests/1/claim", nil)
		password := "incorrect"
		if correct {
			password = "local-password"
		}
		require.Equal(t, correct, h.requireSensitiveVerification(c, actor.ID, &teamVerificationRequest{Password: password}, ""))
		if !correct {
			require.Equal(t, http.StatusForbidden, w.Code)
			require.Contains(t, w.Body.String(), "TEAM_VERIFICATION_FAILED")
			require.NotContains(t, w.Body.String(), password)
		}
	}
}
