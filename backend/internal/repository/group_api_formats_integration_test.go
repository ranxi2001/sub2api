//go:build integration

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupAPIFormatsRoundTrip(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	groups := newGroupRepositoryWithSQL(client, tx)
	keys := newAPIKeyRepositoryWithSQL(client, tx)

	group := &service.Group{
		Name: "api-formats", Platform: service.PlatformOpenAI, RateMultiplier: 1,
		Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard,
	}
	require.NoError(t, groups.Create(ctx, group))
	user := mustCreateUser(t, client, &service.User{Email: "api-formats@test.com"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-api-formats", Name: "formats", GroupID: &group.ID})

	stored := func() []string {
		t.Helper()
		got, err := groups.GetByID(ctx, group.ID)
		require.NoError(t, err)
		auth, err := keys.GetByKeyForAuth(ctx, key.Key)
		require.NoError(t, err)
		require.NotNil(t, auth.Group)
		require.Equal(t, got.APIFormats, auth.Group.APIFormats, "the gateway checks the group of the key")
		return got.APIFormats
	}
	require.Empty(t, stored())
	for _, formats := range [][]string{{service.APIProtocolAnthropic, service.APIFormatOpenAIImages}, nil} {
		group.APIFormats = formats
		require.NoError(t, groups.Update(ctx, group))
		require.ElementsMatch(t, formats, stored())
	}

	var column string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT column_default FROM information_schema.columns
		WHERE table_name = 'groups' AND column_name = 'api_formats' AND is_nullable = 'NO'`).Scan(&column))
	require.Contains(t, column, "[]")
}
