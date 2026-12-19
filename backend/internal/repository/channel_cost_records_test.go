package repository

import (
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
