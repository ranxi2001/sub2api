//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// api_keys 的 quota_used / usage_5h|1d|7d 由计费热路径原子递增。
// 编辑 Key（改名、换分组……）若整行回写，并发累计的用量就会被旧快照覆盖。
// 这些用例锁死"只声明请求真正要改的列"。

type updateFieldsAPIKeyRepoStub struct {
	quotaBaseAPIKeyRepoStub
	key          *APIKey
	updateFields []APIKeyUpdateFields
}

// IncrementQuotaUsed 模拟计费热路径上的原子递增：只动 quota_used。
func (s *updateFieldsAPIKeyRepoStub) IncrementQuotaUsed(_ context.Context, _ int64, amount float64) (float64, error) {
	s.key.QuotaUsed += amount
	return s.key.QuotaUsed, nil
}

func (s *updateFieldsAPIKeyRepoStub) GetByID(context.Context, int64) (*APIKey, error) {
	clone := *s.key
	return &clone, nil
}

func (s *updateFieldsAPIKeyRepoStub) Update(_ context.Context, _ *APIKey, fields APIKeyUpdateFields) error {
	s.updateFields = append(s.updateFields, fields)
	return nil
}

func newUpdateFieldsAPIKeyService(key *APIKey) (*APIKeyService, *updateFieldsAPIKeyRepoStub) {
	repo := &updateFieldsAPIKeyRepoStub{key: key}
	return &APIKeyService{apiKeyRepo: repo}, repo
}

func TestAPIKeyUpdate_OnlyDeclaresRequestedColumns(t *testing.T) {
	name := "renamed"
	quota := 500.0
	rateLimit := 42.0
	concurrencyLimit := 0
	whitelist := []string{"10.0.0.1"}
	blacklist := []string{"10.0.0.2"}
	empty := []string{}

	tests := []struct {
		name string
		req  UpdateAPIKeyRequest
		want APIKeyUpdateFields
	}{
		{
			name: "concurrency limit only",
			req:  UpdateAPIKeyRequest{ConcurrencyLimit: &concurrencyLimit},
			want: APIKeyUpdateFields{ConcurrencyLimit: true},
		},
		{
			name: "name only",
			req:  UpdateAPIKeyRequest{Name: &name},
			want: APIKeyUpdateFields{Name: true},
		},
		{
			name: "quota only",
			req:  UpdateAPIKeyRequest{Quota: &quota},
			want: APIKeyUpdateFields{Quota: true},
		},
		{
			name: "rate limit threshold only",
			req:  UpdateAPIKeyRequest{RateLimit5h: &rateLimit},
			want: APIKeyUpdateFields{RateLimit5h: true},
		},
		{
			name: "ip whitelist only",
			req:  UpdateAPIKeyRequest{IPWhitelist: &whitelist},
			want: APIKeyUpdateFields{IPWhitelist: true},
		},
		{
			name: "ip blacklist only",
			req:  UpdateAPIKeyRequest{IPBlacklist: &blacklist},
			want: APIKeyUpdateFields{IPBlacklist: true},
		},
		{
			name: "both ip lists",
			req:  UpdateAPIKeyRequest{IPWhitelist: &whitelist, IPBlacklist: &blacklist},
			want: APIKeyUpdateFields{IPWhitelist: true, IPBlacklist: true},
		},
		{
			name: "clear whitelist only",
			req:  UpdateAPIKeyRequest{IPWhitelist: &empty},
			want: APIKeyUpdateFields{IPWhitelist: true},
		},
		{
			name: "clear blacklist only",
			req:  UpdateAPIKeyRequest{IPBlacklist: &empty},
			want: APIKeyUpdateFields{IPBlacklist: true},
		},
		{
			name: "neither ip list",
			req:  UpdateAPIKeyRequest{},
			want: APIKeyUpdateFields{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newUpdateFieldsAPIKeyService(&APIKey{
				ID:        1,
				UserID:    7,
				Key:       "sk-test",
				Name:      "before",
				Status:    StatusActive,
				Quota:     100,
				QuotaUsed: 30,
				Usage5h:   12,
			})

			_, err := svc.Update(context.Background(), 1, 7, tt.req)
			require.NoError(t, err)
			require.Equal(t, []APIKeyUpdateFields{tt.want}, repo.updateFields)
		})
	}
}

// 显式重置仍需声明对应的列，避免收窄写入列时把功能改坏。
func TestAPIKeyUpdate_DeclaresUsageColumnsOnExplicitReset(t *testing.T) {
	reset := true
	svc, repo := newUpdateFieldsAPIKeyService(&APIKey{
		ID: 1, UserID: 7, Key: "sk-test", Status: StatusActive, Quota: 100, QuotaUsed: 30, Usage5h: 12,
	})

	_, err := svc.Update(context.Background(), 1, 7, UpdateAPIKeyRequest{
		ResetQuota:          &reset,
		ResetRateLimitUsage: &reset,
	})
	require.NoError(t, err)
	require.Equal(t, []APIKeyUpdateFields{{QuotaUsed: true, RateLimitUsage: true}}, repo.updateFields)
}

// 配额扩容会顺带把 quota_exhausted 复活为 active，此时必须声明 status。
func TestAPIKeyUpdate_DeclaresStatusWhenReactivated(t *testing.T) {
	quota := 500.0
	svc, repo := newUpdateFieldsAPIKeyService(&APIKey{
		ID: 1, UserID: 7, Key: "sk-test", Status: StatusAPIKeyQuotaExhausted, Quota: 100, QuotaUsed: 100,
	})

	_, err := svc.Update(context.Background(), 1, 7, UpdateAPIKeyRequest{Quota: &quota})
	require.NoError(t, err)
	require.Equal(t, []APIKeyUpdateFields{{Quota: true, Status: true}}, repo.updateFields)
}

// 计费热路径把 Key 标记为配额耗尽时只写 status，
// 否则会把刚原子递增的 quota_used 按快照覆盖掉。
func TestUpdateQuotaUsed_ExhaustedMarkOnlyDeclaresStatus(t *testing.T) {
	repo := &updateFieldsAPIKeyRepoStub{key: &APIKey{
		ID: 1, UserID: 7, Key: "sk-test", Status: StatusActive, Quota: 10, QuotaUsed: 10,
	}}
	svc := &APIKeyService{apiKeyRepo: repo}

	require.NoError(t, svc.UpdateQuotaUsed(context.Background(), 1, 5))
	require.Equal(t, []APIKeyUpdateFields{{Status: true}}, repo.updateFields)
}

type resetCacheRecorder struct{ ids []int64 }

func (c *resetCacheRecorder) InvalidateAPIKeyRateLimit(_ context.Context, id int64) error {
	c.ids = append(c.ids, id)
	return nil
}

func TestAPIKeyUpdate_IndependentUsageResets(t *testing.T) {
	yes, no, limit := true, false, 15.0
	now := time.Now()
	for _, tc := range []struct {
		name   string
		req    UpdateAPIKeyRequest
		fields APIKeyUpdateFields
	}{
		{"daily", UpdateAPIKeyRequest{ResetDailyQuota: &yes}, APIKeyUpdateFields{DailyQuotaUsage: true}},
		{"rate", UpdateAPIKeyRequest{ResetRateLimitUsage: &yes}, APIKeyUpdateFields{RateLimitUsage: true}},
		{"both", UpdateAPIKeyRequest{ResetDailyQuota: &yes, ResetRateLimitUsage: &yes}, APIKeyUpdateFields{RateLimitUsage: true, DailyQuotaUsage: true}},
		{"threshold", UpdateAPIKeyRequest{RateLimit1d: &limit, ResetDailyQuota: &no}, APIKeyUpdateFields{RateLimit1d: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo := newUpdateFieldsAPIKeyService(&APIKey{ID: 11, UserID: 7, Status: StatusAPIKeyQuotaExhausted, Quota: 30, QuotaUsed: 30, Usage5h: 2, Usage1d: 4, Usage7d: 8, Window5hStart: &now, Window1dStart: &now, Window7dStart: &now})
			cache := &resetCacheRecorder{}
			svc.SetRateLimitCacheInvalidator(cache)
			got, err := svc.Update(context.Background(), 11, 7, tc.req)
			require.NoError(t, err)
			require.Equal(t, []APIKeyUpdateFields{tc.fields}, repo.updateFields)
			want := *repo.key
			svc.compileAPIKeyIPRules(&want)
			if tc.fields.DailyQuotaUsage {
				want.Usage1d, want.Window1dStart = 0, nil
			}
			if tc.fields.RateLimitUsage {
				want.Usage5h, want.Usage7d = 0, 0
				want.Window5hStart, want.Window7dStart = nil, nil
			}
			if tc.fields.RateLimit1d {
				want.RateLimit1d = limit
			}
			require.Equal(t, want, *got)
			if tc.fields.RateLimitUsage || tc.fields.DailyQuotaUsage {
				require.Equal(t, []int64{11}, cache.ids)
			} else {
				require.Empty(t, cache.ids)
			}
		})
	}
}
