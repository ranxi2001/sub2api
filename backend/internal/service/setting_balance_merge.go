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

// ParseBalanceMergeSettlementUserIDs parses the persisted JSON array.
// Invalid persisted values fail closed to an empty allowlist.
func ParseBalanceMergeSettlementUserIDs(raw string) []int64 {
	if raw == "" {
		return []int64{}
	}
	var ids []int64
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return []int64{}
	}
	normalized, err := NormalizeBalanceMergeSettlementUserIDs(ids)
	if err != nil {
		return []int64{}
	}
	return normalized
}

// GetBalanceMergeSettlement returns the effective merge-settlement switch and
// allowlist. DB settings (admin UI) override config.yaml when present;
// otherwise the config.yaml values apply.
func (s *SettingService) GetBalanceMergeSettlement(ctx context.Context) (bool, []int64) {
	enabled := false
	ids := []int64{}
	if s != nil && s.cfg != nil {
		enabled = s.cfg.Billing.BalanceMergeSettlementEnabled
		ids = append(ids, s.cfg.Billing.BalanceMergeSettlementUserIDs...)
	}
	if s == nil || s.settingRepo == nil {
		return enabled, ids
	}
	values, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyBalanceMergeSettlementEnabled,
		SettingKeyBalanceMergeSettlementUserIDs,
	})
	if err != nil {
		return enabled, ids
	}
	if value, ok := values[SettingKeyBalanceMergeSettlementEnabled]; ok {
		enabled = value == "true"
	}
	if value, ok := values[SettingKeyBalanceMergeSettlementUserIDs]; ok {
		ids = ParseBalanceMergeSettlementUserIDs(value)
	}
	if enabled && len(ids) == 0 {
		enabled = false
	}
	return enabled, ids
}
