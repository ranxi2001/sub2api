package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type cnBalanceResponseUpstream struct {
	statusCode int
	body       string
	err        error
}

func (u *cnBalanceResponseUpstream) Do(
	_ *http.Request,
	_ string,
	_ int64,
	_ int,
) (*http.Response, error) {
	if u.err != nil {
		return nil, u.err
	}
	return &http.Response{
		StatusCode: u.statusCode,
		Body:       io.NopCloser(strings.NewReader(u.body)),
		Header:     make(http.Header),
	}, nil
}

func (u *cnBalanceResponseUpstream) DoWithTLS(
	req *http.Request,
	proxyURL string,
	accountID int64,
	accountConcurrency int,
	_ *tlsfingerprint.Profile,
) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, accountConcurrency)
}

type cnBalanceProbeRepo struct {
	AccountRepository
	account     *Account
	extraWrites []map[string]any
}

func (r *cnBalanceProbeRepo) GetByID(_ context.Context, _ int64) (*Account, error) {
	return r.account, nil
}

func (r *cnBalanceProbeRepo) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	r.extraWrites = append(r.extraWrites, updates)
	return nil
}

func (r *cnBalanceProbeRepo) CNBalanceObservationTime(context.Context) (time.Time, error) {
	return time.Now().UTC(), nil
}

func (r *cnBalanceProbeRepo) UpdateCNBalanceSnapshot(ctx context.Context, a *Account, _ time.Time, updates map[string]any) (bool, error) {
	err := r.UpdateExtra(ctx, a.ID, updates)
	return err == nil, err
}

type cnBalanceUnguardedRepo struct {
	AccountRepository
	account *Account
	writes  int
}

func (r *cnBalanceUnguardedRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}
func (r *cnBalanceUnguardedRepo) UpdateExtra(context.Context, int64, map[string]any) error {
	r.writes++
	return nil
}

func TestCNProviderBalanceService_RequiresGuardedObservationRepository(t *testing.T) {
	a := newDeepSeekBalanceProbeAccount()
	a.Credentials["base_url"] = DefaultDeepseekBaseURL
	repo := &cnBalanceUnguardedRepo{account: a}
	svc := NewCNProviderBalanceService(repo, nil, &cnBalanceResponseUpstream{statusCode: 200, body: `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"1"}]}`}, nil)
	result, err := svc.QueryBalance(context.Background(), a.ID)
	require.NoError(t, err)
	require.True(t, result.Success)
	require.False(t, result.Persisted)
	require.Zero(t, repo.writes, "never fall back to an unguarded snapshot merge")
}

func newDeepSeekBalanceProbeAccount() *Account {
	return &Account{
		ID:       42,
		Platform: PlatformDeepseek,
		Type:     AccountTypeAPIKey,
		Status:   StatusActive,
		Credentials: map[string]any{
			"account_mode": AccountModePayG,
			"api_key":      "sk-test",
			"base_url":     "https://relay.example.com",
		},
	}
}

func TestCNProviderBalanceService_DeepSeekInvalidBalancePayloadDoesNotBecomeZero(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantError string
	}{
		{
			name:      "missing balance infos",
			body:      `{"data":{"models":["deepseek-v4-flash"]}}`,
			wantError: "missing balance_infos",
		},
		{
			name:      "empty balance infos",
			body:      `{"is_available":true,"balance_infos":[]}`,
			wantError: "no valid balance entries",
		},
		{
			name:      "invalid balance value",
			body:      `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"not-a-number"}]}`,
			wantError: "no valid balance entries",
		},
		{
			name:      "missing currency cannot invent CNY",
			body:      `{"is_available":true,"balance_infos":[{"total_balance":"0"}]}`,
			wantError: "no valid balance entries",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &cnBalanceProbeRepo{account: newDeepSeekBalanceProbeAccount()}
			upstream := &cnBalanceResponseUpstream{statusCode: http.StatusOK, body: tt.body}
			svc := NewCNProviderBalanceService(repo, nil, upstream, nil)

			result, err := svc.QueryBalance(context.Background(), repo.account.ID)

			require.NoError(t, err)
			require.NotNil(t, result)
			require.False(t, result.Success)
			require.Contains(t, result.Error, tt.wantError)
			require.Empty(t, result.Balances)
			require.Empty(t, repo.extraWrites, "invalid relay balance payload must not persist a synthetic zero balance")
		})
	}
}

func TestCNProviderBalanceService_DeepSeekValidZeroBalanceRemainsSuccessful(t *testing.T) {
	repo := &cnBalanceProbeRepo{account: newDeepSeekBalanceProbeAccount()}
	upstream := &cnBalanceResponseUpstream{
		statusCode: http.StatusOK,
		body:       `{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"0"}]}`,
	}
	svc := NewCNProviderBalanceService(repo, nil, upstream, nil)

	result, err := svc.QueryBalance(context.Background(), repo.account.ID)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.True(t, result.Success)
	require.False(t, result.Available)
	require.Equal(t, "CNY", result.Currency)
	require.Zero(t, result.Balance)
	require.Len(t, result.Balances, 1)
	require.Len(t, repo.extraWrites, 1, "a valid upstream zero balance must still be persisted")
}

func TestCNProviderBalanceService_OfficialObservationInvalidatesFailure(t *testing.T) {
	for _, platform := range []string{PlatformDeepseek, PlatformKimi} {
		t.Run(platform, func(t *testing.T) {
			a := newDeepSeekBalanceProbeAccount()
			a.Platform = platform
			a.Credentials["base_url"] = DefaultDeepseekBaseURL
			body := `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"0"},{"currency":"USD","total_balance":"99"}]}`
			if platform == PlatformKimi {
				a.Credentials["base_url"] = DefaultKimiPayGBaseURL
				body = `{"code":0,"data":{"available_balance":0}}`
			}
			repo := &cnBalanceProbeRepo{account: a}
			upstream := &cnBalanceResponseUpstream{statusCode: 200, body: body}
			svc := NewCNProviderBalanceService(repo, nil, upstream, nil)
			result, err := svc.QueryBalance(context.Background(), a.ID)
			require.NoError(t, err)
			require.True(t, result.Success)
			require.True(t, result.Persisted)
			require.Len(t, repo.extraWrites, 1)
			a.Extra = repo.extraWrites[0]
			item := opsBalanceAccount(a, time.Now())
			require.Equal(t, "ok", item.BalanceStatus)
			require.Equal(t, "CNY", item.Unit)
			require.Zero(t, *item.Balance, "never sum or substitute another currency")
			upstream.statusCode = 503
			_, err = svc.QueryBalance(context.Background(), a.ID)
			require.NoError(t, err)
			require.Len(t, repo.extraWrites, 2)
			for k, v := range repo.extraWrites[1] {
				a.Extra[k] = v
			}
			require.Equal(t, 0.0, a.Extra[cnExtraKey(platform, cnBalanceExtraSuffixBalance)], "failed queries preserve display history")
			item = opsBalanceAccount(a, time.Now())
			require.Equal(t, "failed", item.BalanceStatus)
			require.Nil(t, item.Balance, "failed query cannot recover from the old success")
			upstream.err = errors.New("fixture transport failed")
			_, err = svc.QueryBalance(context.Background(), a.ID)
			require.Error(t, err)
			require.Len(t, repo.extraWrites, 3, "transport failures must also invalidate the observation")
		})
	}
}

func TestCNProviderBalanceService_KimiMalformedPayloadNeverBecomesZero(t *testing.T) {
	for _, body := range []string{`{}`, `{"code":0,"data":{}}`, `{"data":{"available_balance":0}}`, `{"code":0,"data":{"available_balance":"NaN"}}`, `{"code":1,"data":{"available_balance":0}}`} {
		a := newDeepSeekBalanceProbeAccount()
		a.Platform = PlatformKimi
		a.Credentials["base_url"] = DefaultKimiPayGBaseURL
		repo := &cnBalanceProbeRepo{account: a}
		svc := NewCNProviderBalanceService(repo, nil, &cnBalanceResponseUpstream{statusCode: 200, body: body}, nil)
		result, err := svc.QueryBalance(context.Background(), a.ID)
		require.NoError(t, err)
		require.False(t, result.Success)
		require.Len(t, repo.extraWrites, 1)
		require.NotContains(t, repo.extraWrites[0], "kimi_balance")
		a.Extra = repo.extraWrites[0]
		require.Nil(t, opsBalanceAccount(a, time.Now()).Balance)
	}
}
