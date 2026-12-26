package service

import (
	"encoding/json"
	"slices"
)

const SettingKeySmartOpsHiddenMenuItems = "smart_ops_hidden_menu_items"
const SettingKeySidebarHiddenMenuItems = "sidebar_hidden_menu_items"

// Only optional entries can be hidden. Keep admin preferences out of public settings.
func sidebarHiddenMenuItems(items []string, publicOnly bool) []string {
	result := []string{}
	for _, path := range items {
		switch path {
		case "/connect", "/video-tasks", "/settings/app-grants", "/security-records", "/billing":
		case "/admin/media-generation", "/admin/proxies", "/admin/ip-audit", "/admin/redeem", "/admin/promo-codes":
			if publicOnly {
				continue
			}
		default:
			continue
		}
		if !slices.Contains(result, path) {
			result = append(result, path)
		}
	}
	return result
}

func parseSidebarHiddenMenuItems(raw string, publicOnly bool) []string {
	var items []string
	if json.Unmarshal([]byte(raw), &items) != nil {
		return []string{}
	}
	return sidebarHiddenMenuItems(items, publicOnly)
}

// New installations show auto config, priority scheduling, channel configuration,
// quality operations, credential operations v2 and pelican tests. Keep this list
// aligned with frontend/src/constants/smartOpsMenu.ts.
func defaultSmartOpsHiddenMenuItems() []string {
	return []string{
		"/admin/lottery",
		"/admin/qqbot/overview",
		"/admin/controlled-experiments",
		"/admin/group-cache-tests",
		"/admin/request-captures",
		"/admin/oauth-apps",
	}
}

// Unknown paths are retained for forward compatibility; navigation only consults
// this list for the smart operations group. No runtime feature consumes it.
func normalizeSmartOpsHiddenMenuItems(items []string) []string {
	result := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		switch item {
		case "", "/admin/channel-operations", "/admin/account-ops":
			continue
		}
		if !seen[item] {
			result = append(result, item)
			seen[item] = true
		}
	}
	return result
}

func parseSmartOpsHiddenMenuItems(raw string) []string {
	var items []string
	if json.Unmarshal([]byte(raw), &items) != nil || items == nil {
		return defaultSmartOpsHiddenMenuItems()
	}
	return normalizeSmartOpsHiddenMenuItems(items)
}
