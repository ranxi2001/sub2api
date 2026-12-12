package service

import (
	"context"
	"encoding/json"
	"fmt"
)

// NormalizeBalanceMergeSettlementUserIDs validates and deduplicates the
// merge-settlement allowlist, preserving first-seen order.
func NormalizeBalanceMergeSettlementUserIDs(raw []int64) ([]int64, error) {
	seen := make(map[int64]bool, len(raw))
	out := make([]int64, 0, len(raw))
	for _, id := range raw {
		if id <= 0 {
			return nil, fmt.Errorf("balance_merge_settlement_user_ids must be positive")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

// Only an actual empty JSON array selects every user. Never widen the
// write policy because the stored list is null, malformed or invalid.
func parseBalanceMergeSettlementUserIDs(raw string) ([]int64, error) {
	var ids []int64
	if err := json.Unmarshal([]byte(raw), &ids); err != nil || ids == nil {
		return nil, fmt.Errorf("balance_merge_settlement_user_ids must be a JSON array")
	}
	return NormalizeBalanceMergeSettlementUserIDs(ids)
}

// GetBalanceMergeSettlement returns the effective merge-settlement switch and
// allowlist. DB settings (admin UI) override config.yaml when present;
// otherwise the config.yaml values apply.
func (s *SettingService) GetBalanceMergeSettlement(ctx context.Context) (bool, []int64, error) {
	var values map[string]string
	if s.settingRepo != nil {
		var err error
		values, err = s.settingRepo.GetMultiple(ctx, []string{SettingKeyBalanceMergeSettlementEnabled, SettingKeyBalanceMergeSettlementUserIDs})
		if err != nil {
			return false, nil, err
		}
	}
	enabled, ids := s.balanceMergeFromValues(values)
	return enabled, ids, nil
}

func (s *SettingService) balanceMergeFromValues(values map[string]string) (bool, []int64) {
	enabled := false
	ids := []int64{}
	if s.cfg != nil {
		enabled = s.cfg.Billing.BalanceMergeSettlementEnabled
		ids = append(ids, s.cfg.Billing.BalanceMergeSettlementUserIDs...)
	}
	if raw, ok := values[SettingKeyBalanceMergeSettlementEnabled]; ok {
		enabled = raw == "true"
	}
	if raw, ok := values[SettingKeyBalanceMergeSettlementUserIDs]; ok {
		var err error
		ids, err = parseBalanceMergeSettlementUserIDs(raw)
		if err != nil {
			return false, []int64{}
		}
	}
	return enabled, ids
}
