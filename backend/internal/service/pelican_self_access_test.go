//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func (s multiGroupRateStub) GetDeniedModelsByUserID(context.Context, int64) (map[int64][]string, error) {
	return s.denied, nil
}

func TestPelicanSelfOptionsFilterDeniedModelsPerGroup(t *testing.T) {
	settings := &SettingService{settingRepo: &showcaseRuntimeSettingRepo{values: map[string]string{
		SettingKeyPelicanShowcaseEnabled: "true",
		SettingKeyPelicanSelfTests:       `{"enabled":true,"group_ids":[1,2,3,4]}`,
	}}}
	keys := &APIKeyService{
		userRepo:    &visibilityUserRepo{user: &User{ID: 7, Status: StatusActive, Balance: 1}},
		userSubRepo: &visibilitySubRepo{},
		groupRepo: &visibilityGroupRepo{groups: []Group{
			{ID: 1, Platform: PlatformAnthropic, AccountCount: 1},
			{ID: 2, Platform: PlatformAnthropic, AccountCount: 1},
			{ID: 3, Platform: PlatformAnthropic, AccountCount: 1},
			{ID: 4, Platform: PlatformAnthropic},
		}},
		userGroupRateRepo: multiGroupRateStub{denied: map[int64][]string{1: {"claude-opus-*"}, 2: {"*"}}},
	}
	gateway := &GatewayService{accountRepo: &modelsListAccountRepoStub{}}
	s := ProvidePelicanShowcaseService(nil, settings, nil, keys, gateway, nil).SelfTests
	options, err := s.Options(context.Background(), 7)
	require.NoError(t, err)
	require.Len(t, options.Groups, 2)
	require.EqualValues(t, 1, options.Groups[0].ID)
	require.NotContains(t, options.Groups[0].Models, "claude-opus-4-6")
	require.Contains(t, options.Groups[0].Models, "claude-sonnet-4-6")
	require.EqualValues(t, 3, options.Groups[1].ID)
	require.Contains(t, options.Groups[1].Models, "claude-opus-4-6")

	_, err = s.Quote(context.Background(), 7, PelicanSelfInput{GroupID: 1, ModelID: "claude-opus-4-6", Effort: "high", Count: 1})
	require.ErrorIs(t, err, errPelicanAccess)

	prompt := "draw a bicycle"
	input := PelicanSelfInput{GroupID: 3, ModelID: "claude-opus-4-6", Effort: "high", Count: 1, Prompt: &prompt}
	for _, public := range []bool{false, true} {
		input.Public = public
		_, batch, err := s.prepare(t.Context(), 7, input)
		require.NoError(t, err)
		require.Equal(t, !public, batch.Personal)
	}
	input.Prompt, input.Confirmed, input.BatchID = nil, true, uuid.NewString()
	_, err = s.Start(t.Context(), 7, input, http.NotFoundHandler(), "")
	require.ErrorIs(t, err, errPelicanParameters)
}

func TestPelicanSelfManagedKeyDeletion(t *testing.T) {
	ctx := context.Background()
	repo := &apiKeyRepoStub{apiKey: &APIKey{ID: 42, UserID: 7, Key: pelicanLocator(7, 3)}}
	keys := &APIKeyService{apiKeyRepo: repo, cache: &apiKeyCacheStub{}}
	require.ErrorIs(t, keys.Delete(ctx, 42, 8), ErrInsufficientPerms)
	_, err := keys.Update(ctx, 42, 7, UpdateAPIKeyRequest{})
	require.ErrorIs(t, err, ErrInsufficientPerms)
	for _, key := range []string{"app:oauth", "sk-app.example", "app:pelican:7:3:extra", pelicanLocator(8, 3)} {
		repo.apiKey.Key = key
		require.ErrorIs(t, keys.Delete(ctx, 42, 7), ErrInsufficientPerms)
	}
	require.Empty(t, repo.deletedIDs)
	repo.apiKey.Key = pelicanLocator(7, 3)
	require.NoError(t, keys.Delete(ctx, 42, 7))
	require.Equal(t, []int64{42}, repo.deletedIDs)
}
