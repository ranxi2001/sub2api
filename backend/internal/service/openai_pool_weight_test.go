package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIPoolWeightPromotesHealthyPeersInProportionToTheirShares(t *testing.T) {
	candidate := func(id int64, priority, load, shares int) accountWithLoad {
		return accountWithLoad{
			account:  &Account{ID: id, Platform: PlatformOpenAI, Priority: priority, Extra: map[string]any{OpenAIPoolWeightExtraKey: shares}},
			loadInfo: &AccountLoadInfo{LoadRate: load},
		}
	}
	pool := []accountWithLoad{
		candidate(1, 1, 0, 1), candidate(2, 1, 30, 3), candidate(3, 1, 80, 10),
		candidate(4, 1, 10, 10), candidate(5, 2, 0, 10),
	}
	for slot, want := range []int64{1, 2, 2, 2} {
		order := append([]accountWithLoad(nil), pool...)
		preferWeightedOpenAIAccount(context.Background(), order, map[int64]float64{4: 1}, func(total int) int {
			require.Equal(t, 4, total)
			return slot
		})
		require.Equal(t, want, order[0].account.ID)
		require.Equal(t, pool[2:], order[2:])
	}
}

func TestOpenAIPoolWeightKeepsExistingOrderWhenNoHealthyPeerHasExtraShares(t *testing.T) {
	account := &Account{ID: 1, Platform: PlatformOpenAI, Priority: 1}
	busy := &Account{ID: 2, Platform: PlatformOpenAI, Priority: 1, Extra: map[string]any{OpenAIPoolWeightExtraKey: 3}}
	peer := &Account{ID: 3, Platform: PlatformOpenAI, Priority: 1}
	order := []accountWithLoad{
		{account: account, loadInfo: &AccountLoadInfo{}},
		{account: peer, loadInfo: &AccountLoadInfo{}},
		{account: busy, loadInfo: &AccountLoadInfo{LoadRate: 90}},
	}
	preferWeightedOpenAIAccount(context.Background(), order, nil, func(int) int {
		t.Fatal("ordinary load ordering must decide the first account")
		return 0
	})
	require.Equal(t, account, order[0].account)
}

func TestOpenAIPoolWeightNormalizesAdministratorValues(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  int
	}{
		{nil, 1}, {0, 1}, {-3, 1}, {2.5, 1}, {"NaN", 1}, {"Inf", 1}, {3.0, 3}, {"4", 4}, {1e30, 10},
	} {
		account := Account{Extra: map[string]any{OpenAIPoolWeightExtraKey: tc.value}}
		require.Equal(t, tc.want, account.OpenAIPoolWeight(), "value %v", tc.value)
	}
}
