//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCatalogRowAddsDetectedSpecificationsWithoutTouchingTheCard(t *testing.T) {
	card := catalogCard{Profile: &CatalogProfile{ContextTokens: 7, Capabilities: []string{"tools"}}}
	body, err := json.Marshal(catalogRow{"demo", ModelFacts{Vendor: "Acme", ContextTokens: 9}, card})
	require.NoError(t, err)
	row := gjson.ParseBytes(body)
	require.Equal(t, "demo", row.Get("model").String())
	require.Equal(t, int64(9), row.Get("facts.context_tokens").Int())
	require.Equal(t, int64(7), row.Get("profile.context_tokens").Int())
	stored, err := json.Marshal(card)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(stored, "facts").Exists(), "detected values are never saved")
}
