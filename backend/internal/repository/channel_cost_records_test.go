package repository

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestChannelCostOptionsGroupByOwnershipAndKeepUnknownAccountsSeparate(t *testing.T) {
	options, err := channelCostOptionsFromAccounts([]byte(`[
  {"id":1,"key":"channel:7","channel_name":"Alpha"},
  {"id":2,"key":"channel:7","channel_name":"Alpha"},
  {"id":3,"key":"https://example.invalid/v1"},
  {"id":4,"key":"https://example.invalid/v1"},
  {"id":5,"key":"unknown:oauth_dynamic_endpoint","name":"OAuth A"},
  {"id":6,"key":"unknown:oauth_dynamic_endpoint","name":"OAuth B"},
  {"id":7,"key":"channel:8","channel_name":"Deleted","deleted":true}
 ]`))
	require.NoError(t, err)
	require.Equal(t, []service.ChannelCostOption{
		{Key: "channel:7", Name: "Alpha", Accounts: 2},
		{Key: "account:5", Name: "OAuth A", Accounts: 1},
		{Key: "account:6", Name: "OAuth B", Accounts: 1},
		{Key: "https://example.invalid/v1", Name: "https://example.invalid/v1", Accounts: 2},
	}, options)
}

func TestChannelCostOptionsIncludesUnboundSupplierAccounts(t *testing.T) {
	accounts := []map[string]any{
		{"id": 1, "name": "安域-Gemini", "key": "channel:54", "channel_name": "安域", "url_key": "https://supplier.example/v1"},
	}
	for id := 2; id <= 52; id++ {
		accounts = append(accounts, map[string]any{"id": id, "name": fmt.Sprintf("安域-model-%d", id), "key": "https://supplier.example", "url_key": "https://supplier.example"})
	}
	accounts[51]["key"] = "unknown:multiple_effective_bases"
	accounts[51]["url_key"] = "unknown:multiple_effective_bases"
	accounts[51]["cost_endpoint"] = "https://supplier.example"
	accounts = append(accounts,
		map[string]any{"id": 53, "name": "安域-deleted", "key": "https://supplier.example", "deleted": true},
		map[string]any{"id": 54, "name": "安域-different-tenant", "key": "https://supplier.example/tenant"},
		map[string]any{"id": 55, "name": "安域-explicit-other", "key": "channel:99", "channel_name": "Other", "url_key": "https://supplier.example"},
		map[string]any{"id": 56, "name": "安域unknown", "key": "https://supplier.example"},
	)
	raw, err := json.Marshal(accounts)
	require.NoError(t, err)
	options, err := channelCostOptionsFromAccounts(raw)
	require.NoError(t, err)
	counts := map[string]int{}
	for _, option := range options {
		counts[option.Key] = option.Accounts
	}
	require.Equal(t, 52, counts["channel:54"], "count supplier accounts including multi-protocol accounts, not just the one manually bound member")
	require.Equal(t, 1, counts["channel:99"], "existing ownership always wins")
	require.Equal(t, 1, counts["https://supplier.example/tenant"], "tenant paths do not inherit the root channel")
	require.Equal(t, 1, counts["https://supplier.example"], "names without a supplier boundary do not match")
}

func TestChannelCostSupplierMatchingRequiresUnambiguousNameAndEndpoint(t *testing.T) {
	key, name := matchChannelCostSupplier("Supplier-model", map[string]string{"channel:1": "Supplier (#1)"})
	require.Equal(t, "channel:1", key)
	require.Equal(t, "Supplier (#1)", name)
	key, _ = matchChannelCostSupplier("Supplier-model", map[string]string{"channel:1": "Supplier", "channel:2": "Supplier (#2)"})
	require.Empty(t, key, "duplicate supplier labels do not choose an arbitrary owner")
	key, _ = matchChannelCostSupplier("Supplier Plus-model", map[string]string{"channel:1": "Supplier", "channel:2": "Supplier Plus"})
	require.Equal(t, "channel:2", key)
	for _, unknown := range []string{"", "unknown:oauth_dynamic_endpoint", "account:5", "https://user:secret@supplier.example", "https://supplier.example?key=secret", "https://supplier.example#secret"} {
		require.Empty(t, channelCostEndpointKey(unknown))
	}
}
