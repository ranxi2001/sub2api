package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type customerCreditRepo struct {
	service.AutoCreditRepository
	state          *service.AutoCreditState
	err            error
	userID, before int64
}

func (r *customerCreditRepo) GetPage(_ context.Context, userID int64, status string, before int64) (*service.AutoCreditState, error) {
	r.userID, r.before = userID, before
	if status != "all" {
		panic("customer history must include paid entries")
	}
	return r.state, r.err
}

func TestUserAutoCreditPrivacyAndOwnership(t *testing.T) {
	actor := int64(999)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, enabled := range []bool{true, false} {
		repo := &customerCreditRepo{state: &service.AutoCreditState{
			Config:      service.AutoCreditConfig{Enabled: enabled, Version: 22},
			Outstanding: "100.00000001", HasMore: true, NextBeforeID: 7,
			Entries: []service.AutoCreditEntry{{ID: 7, UserID: 8, Epoch: 123, Trigger: "private-request-id", Note: "internal-note",
				Amount: "100.00000001", Status: "pending", CreatedAt: now, SettledBy: &actor}},
		}}
		h := &UserHandler{autoCredit: repo}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/user/auto-credit?user_id=99&before_id=10", nil)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleUser)
		h.GetMyAutoCredit(c)
		require.Equal(t, 200, w.Code)
		require.EqualValues(t, 8, repo.userID)
		require.EqualValues(t, 10, repo.before)
		var body struct {
			Data userAutoCreditResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.Equal(t, enabled, body.Data.Enabled)
		require.Equal(t, "100.00000001", body.Data.Outstanding)
		require.Len(t, body.Data.Entries, 1)
		require.Equal(t, "pending", body.Data.Entries[0].Status)
		require.True(t, body.Data.HasMore)
		require.EqualValues(t, 7, body.Data.NextBeforeID)
		for _, forbidden := range []string{"private-request-id", "internal-note", "settled_by", "threshold", "cap", "version", "epoch", "user_id"} {
			require.NotContains(t, w.Body.String(), forbidden)
		}
	}
}

func TestUserAutoCreditEmptyAndPaid(t *testing.T) {
	for _, state := range []*service.AutoCreditState{
		{Outstanding: "0.00000000"},
		{Outstanding: "0.00000000", Entries: []service.AutoCreditEntry{{ID: 1, Amount: "10.00000000", Status: "settled"}}},
	} {
		h := &UserHandler{autoCredit: &customerCreditRepo{state: state}}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/user/auto-credit", nil)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8})
		h.GetMyAutoCredit(c)
		require.Equal(t, 200, w.Code)
		var body struct {
			Data userAutoCreditResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.NotNil(t, body.Data.Entries)
		require.Len(t, body.Data.Entries, len(state.Entries))
		require.Equal(t, "0.00000000", body.Data.Outstanding)
		if len(state.Entries) > 0 {
			require.Equal(t, "settled", body.Data.Entries[0].Status)
		}
	}
}

func TestUserAutoCreditRejectsInvalidRequestsAndReportsReadFailure(t *testing.T) {
	for _, tc := range []struct {
		query         string
		authenticated bool
		status        int
	}{
		{"", false, 401}, {"?before_id=-1", true, 400}, {"?before_id=no", true, 400},
		{"?before_id=9223372036854775808", true, 400}, {"", true, 500},
	} {
		repo := &customerCreditRepo{err: errors.New("read unavailable")}
		h := &UserHandler{autoCredit: repo}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/user/auto-credit"+tc.query, nil)
		if tc.authenticated {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8})
		}
		h.GetMyAutoCredit(c)
		require.Equal(t, tc.status, w.Code)
		if tc.status != 500 {
			require.Zero(t, repo.userID)
		}
		require.NotContains(t, w.Body.String(), `"outstanding":"0`)
	}
}
