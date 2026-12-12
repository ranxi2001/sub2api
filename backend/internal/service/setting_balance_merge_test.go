package service

import (
	"context"
	"testing"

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
	enabled, ids := s.GetBalanceMergeSettlement(context.Background())
	if !enabled || len(ids) != 1 || ids[0] != 42 {
		t.Fatalf("got enabled=%v ids=%v", enabled, ids)
	}
}
