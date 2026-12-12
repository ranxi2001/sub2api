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

func TestParseBalanceMergeSettlementUserIDs(t *testing.T) {
	if got := ParseBalanceMergeSettlementUserIDs(`[7,7,8]`); len(got) != 2 || got[0] != 7 || got[1] != 8 {
		t.Fatalf("got %v", got)
	}
	if got := ParseBalanceMergeSettlementUserIDs(`not-json`); len(got) != 0 {
		t.Fatalf("invalid JSON must fail closed, got %v", got)
	}
	if got := ParseBalanceMergeSettlementUserIDs(`[0]`); len(got) != 0 {
		t.Fatalf("non-positive IDs must fail closed, got %v", got)
	}
	if got := ParseBalanceMergeSettlementUserIDs(""); len(got) != 0 {
		t.Fatalf("empty must parse to empty, got %v", got)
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
	enabled map[int64]bool
	pending []int64
	scanErr error
}

func (s *mergeSettingsStore) EnableBalanceMerge(ids map[int64]bool) { s.enabled = ids }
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
	require.Equal(t, map[int64]bool{41: true, 42: true}, store.enabled)
	require.True(t, worker.tracks(7))

	source.values[SettingKeyBalanceMergeSettlementEnabled] = "false"
	source.values[SettingKeyBalanceMergeSettlementUserIDs] = "[]"
	store.pending = []int64{41}
	active, retry = worker.refresh(ctx, cfg, settings)
	require.True(t, active)
	require.False(t, retry)
	require.Empty(t, store.enabled)
	require.True(t, worker.tracks(42), "an earlier writer may still be committing")
	source.getErr = context.DeadlineExceeded
	_, retry = worker.refresh(ctx, cfg, settings)
	require.True(t, retry)
	require.Empty(t, store.enabled, "an outage must not reactivate the file allowlist")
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
