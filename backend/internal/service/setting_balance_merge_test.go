package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func TestNormalizeBalanceMergeSettlementUserIDs(t *testing.T) {
	got, err := NormalizeBalanceMergeSettlementUserIDs([]int64{3, 1, 3, 2, 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []int64{3, 1, 2}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	if _, err := NormalizeBalanceMergeSettlementUserIDs([]int64{1, 0}); err == nil {
		t.Fatal("expected error for non-positive ID")
	}
	if _, err := NormalizeBalanceMergeSettlementUserIDs([]int64{-5}); err == nil {
		t.Fatal("expected error for negative ID")
	}
}

func TestBalanceMergeStoredScope(t *testing.T) {
	s := &SettingService{}
	values := map[string]string{SettingKeyBalanceMergeSettlementEnabled: "true"}
	values[SettingKeyBalanceMergeSettlementUserIDs] = `[7,7,8]`
	enabled, ids := s.balanceMergeFromValues(values)
	require.True(t, enabled)
	require.Equal(t, []int64{7, 8}, ids)
	values[SettingKeyBalanceMergeSettlementUserIDs] = `[]`
	enabled, ids = s.balanceMergeFromValues(values)
	require.True(t, enabled)
	require.Empty(t, ids)
	for _, raw := range []string{"", `null`, `not-json`, `[0]`, `[3,null]`} {
		values[SettingKeyBalanceMergeSettlementUserIDs] = raw
		enabled, _ := s.balanceMergeFromValues(values)
		require.False(t, enabled, "invalid list %q must not enable writes", raw)
	}
}

func TestGetBalanceMergeSettlementFallsBackToConfig(t *testing.T) {
	cfg := &config.Config{}
	cfg.Billing.BalanceMergeSettlementEnabled = true
	cfg.Billing.BalanceMergeSettlementUserIDs = []int64{42}
	s := &SettingService{cfg: cfg}
	enabled, ids, err := s.GetBalanceMergeSettlement(context.Background())
	if err != nil || !enabled || len(ids) != 1 || ids[0] != 42 {
		t.Fatalf("got enabled=%v ids=%v", enabled, ids)
	}
}

type mergeSettingsStore struct {
	balanceSettlementStore
	writes  BalanceMergeScope
	pending []int64
	scanErr error
}

func (s *mergeSettingsStore) EnableBalanceMerge(scope BalanceMergeScope) { s.writes = scope }
func (s *mergeSettingsStore) PendingBalanceUsers(context.Context) ([]int64, error) {
	return s.pending, s.scanErr
}

func TestBalanceMergeRefreshKeepsPendingWalletsAcrossSettingsChanges(t *testing.T) {
	ctx := context.Background()
	cfg := &config.Config{}
	cfg.Billing.BalanceMergeSettlementEnabled = true
	cfg.Billing.BalanceMergeSettlementUserIDs = []int64{9}
	source := &siteThemeRepoStub{values: map[string]string{
		SettingKeyBalanceMergeSettlementEnabled: "true",
		SettingKeyBalanceMergeSettlementUserIDs: "[41,42]",
	}}
	settings := &SettingService{cfg: cfg, settingRepo: source}
	store := &mergeSettingsStore{pending: []int64{7}}
	worker := &balanceSettlements{store: store}
	active, retry := worker.refresh(ctx, cfg, settings)
	require.True(t, active)
	require.False(t, retry)
	require.Equal(t, BalanceMergeScope{Users: map[int64]bool{41: true, 42: true}}, store.writes)
	require.True(t, worker.tracks(7))

	source.values[SettingKeyBalanceMergeSettlementEnabled] = "false"
	source.values[SettingKeyBalanceMergeSettlementUserIDs] = "[]"
	store.pending = []int64{41}
	active, retry = worker.refresh(ctx, cfg, settings)
	require.True(t, active)
	require.False(t, retry)
	require.Equal(t, BalanceMergeScope{}, store.writes)
	require.True(t, worker.tracks(42), "an earlier writer may still be committing")
	source.getErr = context.DeadlineExceeded
	_, retry = worker.refresh(ctx, cfg, settings)
	require.True(t, retry)
	require.Equal(t, BalanceMergeScope{}, store.writes, "an outage must not reactivate the file allowlist")
	source.getErr = nil
	store.scanErr = context.DeadlineExceeded
	_, retry = worker.refresh(ctx, cfg, settings)
	require.True(t, retry)
	require.True(t, worker.tracks(99), "failed discovery must use pending-aware admission")
	store.scanErr = nil
	store.pending = nil
	active, retry = worker.refresh(ctx, cfg, settings)
	require.False(t, active)
	require.False(t, retry)
}

func TestBalanceMergeRefreshAllThenNarrowOrDisable(t *testing.T) {
	cfg := &config.Config{}
	cfg.Billing.BalanceMergeSettlementEnabled = true
	cfg.Billing.BalanceMergeSettlementUserIDs = []int64{26}
	source := &siteThemeRepoStub{values: map[string]string{SettingKeyBalanceMergeSettlementUserIDs: "[]"}}
	settings := &SettingService{cfg: cfg, settingRepo: source}
	store := &mergeSettingsStore{}
	worker := &balanceSettlements{store: store}
	refresh := func() bool {
		active, retry := worker.refresh(context.Background(), cfg, settings)
		require.False(t, retry)
		return active
	}
	require.True(t, refresh(), "all-user consumer must poll even before the first pending debit")
	require.True(t, store.writes.Includes(99))
	require.True(t, worker.tracks(99))
	require.False(t, store.writes.Includes(0))
	require.False(t, worker.tracks(-1))
	source.values[SettingKeyBalanceMergeSettlementUserIDs] = "[26]"
	require.True(t, refresh())
	require.True(t, store.writes.Includes(26))
	require.False(t, store.writes.Includes(99))
	require.True(t, worker.tracks(99), "a previous all-user writer may still commit")
	source.values[SettingKeyBalanceMergeSettlementEnabled] = "false"
	source.values[SettingKeyBalanceMergeSettlementUserIDs] = "[]"
	store.pending = []int64{99}
	require.True(t, refresh(), "disabled consumer still drains pending debits")
	require.False(t, store.writes.Includes(26))
	store.pending = nil
	require.False(t, refresh())
}
