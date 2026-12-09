package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const testWithdrawIdempotencyKey = "affiliate-withdraw-1-5d0c7a2e"

type withdrawQuotaCall struct {
	userID      int64
	amount      float64
	operationID string
}

type withdrawQuotaRepoStub struct {
	service.AffiliateRepository
	calls  []withdrawQuotaCall
	result *service.AffiliateWithdrawResult
	err    error
}

func (s *withdrawQuotaRepoStub) WithdrawQuota(_ context.Context, userID int64, amount float64, operationID string) (*service.AffiliateWithdrawResult, error) {
	s.calls = append(s.calls, withdrawQuotaCall{userID: userID, amount: amount, operationID: operationID})
	return s.result, s.err
}

type withdrawQuotaResponse struct {
	Code   int             `json:"code"`
	Reason string          `json:"reason"`
	Data   json.RawMessage `json:"data"`
}

func performWithdrawQuota(t *testing.T, repo *withdrawQuotaRepoStub, userID, idempotencyKey, body string) (*httptest.ResponseRecorder, withdrawQuotaResponse) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewAffiliateHandler(service.NewAffiliateService(repo, nil, nil, nil), nil)
	router.POST("/api/v1/admin/affiliates/users/:user_id/withdraw", handler.WithdrawQuota)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/affiliates/users/"+userID+"/withdraw", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	var resp withdrawQuotaResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return rec, resp
}

func TestAffiliateHandlerRechargeRebateOfflineWithdrawalDisabled(t *testing.T) {
	repo := &withdrawQuotaRepoStub{}
	rec, resp := performWithdrawQuota(t, repo, "42", testWithdrawIdempotencyKey, `{"amount":5}`)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, "AFFILIATE_BALANCE_TRANSFER_ONLY", resp.Reason)
	require.Empty(t, repo.calls)
}

// TestAffiliateHandlerWithdrawQuota_RejectsBadRequests 验证非法用户 ID、非法 JSON、
// 缺少或非法的幂等键与非法金额在进入仓储前以 400 拒绝。
func TestAffiliateHandlerWithdrawQuota_RejectsBadRequests(t *testing.T) {
	cases := []struct {
		name       string
		userID     string
		key        string
		body       string
		wantReason string
	}{
		{name: "non-numeric user id", userID: "abc", key: testWithdrawIdempotencyKey, body: `{"amount":1}`},
		{name: "non-positive user id", userID: "0", key: testWithdrawIdempotencyKey, body: `{"amount":1}`},
		{name: "malformed json", userID: "42", key: testWithdrawIdempotencyKey, body: `{"amount":`},
		{name: "missing idempotency key", userID: "42", body: `{"amount":1}`, wantReason: "IDEMPOTENCY_KEY_REQUIRED"},
		{name: "invalid idempotency key", userID: "42", key: "has space", body: `{"amount":1}`, wantReason: "IDEMPOTENCY_KEY_INVALID"},
		{name: "zero amount", userID: "42", key: testWithdrawIdempotencyKey, body: `{"amount":0}`, wantReason: "AFFILIATE_WITHDRAW_AMOUNT_INVALID"},
		{name: "missing amount", userID: "42", key: testWithdrawIdempotencyKey, body: `{}`, wantReason: "AFFILIATE_WITHDRAW_AMOUNT_INVALID"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &withdrawQuotaRepoStub{}
			rec, resp := performWithdrawQuota(t, repo, tc.userID, tc.key, tc.body)

			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Equal(t, tc.wantReason, resp.Reason)
			require.Empty(t, repo.calls)
		})
	}
}
