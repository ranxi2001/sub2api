//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type recordingSchedulableRepo struct {
	AccountRepository
	calls []struct {
		id          int64
		schedulable bool
	}
}

func (r *recordingSchedulableRepo) SetSchedulable(_ context.Context, id int64, schedulable bool) error {
	r.calls = append(r.calls, struct {
		id          int64
		schedulable bool
	}{id: id, schedulable: schedulable})
	return nil
}

func streamErrorTestAccount() *Account {
	return &Account{
		ID:          4138,
		Platform:    PlatformAnthropic,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
	}
}

func callStreamErrorFailover(t *testing.T, repo AccountRepository, account *Account, raw string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request, _ = http.NewRequest(http.MethodPost, "/v1/messages", nil)
	svc := &GatewayService{accountRepo: repo}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}}
	// 流已经开始（outputStarted=true）是最坏场景：无法为本单换号。
	policyErr := svc.sseStreamErrorEventFailover(context.Background(), c, account, resp, raw, "claude-opus-5-5", true)
	require.NotNil(t, policyErr, "stream error must still surface as failover error")
}

// 兼容型上游把额度不足塞进 200 流的 event:error，账号必须立刻退出调度，
// 否则后续每一单都会先撞上这个必然失败的账号。
func TestSSEStreamError_QuotaExhaustedDisablesAccount(t *testing.T) {
	cases := map[string]string{
		"new-api english": `{"type":"error","error":{"type":"new_api_error","message":"Insufficient user quota, remaining quota: ＄-0.076930 (request id: 1)"}}`,
		"relay chinese":   `{"type":"error","error":{"type":"invalid_request_error","message":"用户额度不足, 剩余额度: ＄-0.076930"}}`,
		"account balance": `{"type":"error","error":{"type":"api_error","message":"Insufficient account balance"}}`,
	}

	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &recordingSchedulableRepo{}
			account := streamErrorTestAccount()
			callStreamErrorFailover(t, repo, account, raw)
			require.Len(t, repo.calls, 1, "account should be removed from scheduling")
			require.Equal(t, int64(4138), repo.calls[0].id)
			require.False(t, repo.calls[0].schedulable)
			require.False(t, account.Schedulable, "in-memory copy must not stay schedulable")
		})
	}
}

func TestSSEStreamError_OrdinaryErrorKeepsAccountSchedulable(t *testing.T) {
	cases := map[string]string{
		"context length": `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 300000 tokens"}}`,
		"tool schema":    `{"type":"error","error":{"type":"invalid_request_error","message":"tools: unexpected schema"}}`,
		"empty":          `{}`,
	}

	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &recordingSchedulableRepo{}
			account := streamErrorTestAccount()
			callStreamErrorFailover(t, repo, account, raw)
			require.Empty(t, repo.calls, "ordinary errors must not disable the account")
			require.True(t, account.Schedulable)
		})
	}
}

// 已经不可调度的账号不应重复写库。
func TestSSEStreamError_AlreadyUnschedulableSkipsWrite(t *testing.T) {
	repo := &recordingSchedulableRepo{}
	account := streamErrorTestAccount()
	account.Schedulable = false

	callStreamErrorFailover(t, repo, account, `{"type":"error","error":{"message":"Insufficient user quota"}}`)

	require.Empty(t, repo.calls)
}
