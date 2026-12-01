package iprisk

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestManagedWhitelistNormalizationAndLegacyCompatibility(t *testing.T) {
	c := DefaultConfig()
	c.Whitelist = []string{"198.51.100.1"}
	c.WhitelistRules = []Rule{{Network: "2001:db8::1/64", Note: "office\naccess", Enabled: true, ExpiresAt: 2000000037}}
	normalized, err := NormalizeConfig(c)
	require.NoError(t, err)
	require.Equal(t, []string{"198.51.100.1/32"}, normalized.Whitelist)
	require.Equal(t, Rule{Network: "2001:db8::/64", Note: "officeaccess", Enabled: true, ExpiresAt: 2000000037}, normalized.WhitelistRules[0])
	require.Equal(t, "2001:db8::1/64", c.WhitelistRules[0].Network, "normalization must not mutate the caller's slice")

	raw, err := json.Marshal(normalized)
	require.NoError(t, err)
	var restored Config
	require.NoError(t, json.Unmarshal(raw, &restored))
	restored, err = NormalizeConfig(restored)
	require.NoError(t, err)
	require.Equal(t, normalized, restored)
	p := compile(restored)
	require.True(t, p.allowedAt(netip.MustParseAddr("198.51.100.1"), time.Unix(2000000037, 0)), "legacy entries stay permanent")
	require.True(t, p.allowedAt(netip.MustParseAddr("2001:db8::2"), time.Unix(2000000036, 0)))
	require.False(t, p.allowedAt(netip.MustParseAddr("2001:db8::2"), time.Unix(2000000037, 0)), "expiration is checked per request without a config reload")

	for _, rule := range []Rule{
		{Network: "invalid"}, {Network: "198.51.100.1", ExpiresAt: -1},
		{Network: "198.51.100.1", Note: strings.Repeat("界", 257)},
	} {
		c.WhitelistRules = []Rule{rule}
		_, err := NormalizeConfig(c)
		require.Error(t, err)
	}
	c.WhitelistRules = make([]Rule, 2048)
	_, err = NormalizeConfig(c)
	require.ErrorContains(t, err, "too many", "legacy and managed rules share the size limit")
}

func TestManagedWhitelistEnforcementPreviewAndAdministrator(t *testing.T) {
	for _, test := range []struct {
		name    string
		enabled bool
		expires int64
		allowed bool
	}{
		{"permanent", true, 0, true},
		{"temporary", true, time.Now().Add(time.Hour).Unix(), true},
		{"disabled", false, 0, false},
		{"expired", true, time.Now().Add(-time.Hour).Unix(), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := DefaultConfig()
			c.Enabled, c.ObserveOnly = true, false
			c.WhitelistRules = []Rule{{Network: "198.51.100.0/24", Note: "support", Enabled: test.enabled, ExpiresAt: test.expires}}
			c.Blacklist = []Rule{{Network: "198.51.100.0/24", Enabled: true}}
			m := New(&memoryStore{c: c}, nil, nil, false)
			t.Cleanup(m.Stop)
			ctx := context.Background()
			cfg, err := m.Config(ctx)
			require.NoError(t, err)
			wantStatus, wantDecision := 403, "blocked"
			if test.allowed {
				wantStatus, wantDecision = 200, "whitelisted"
			}
			require.Equal(t, wantStatus, riskRequest(riskRouter(t, m), "POST", "/api/v1/auth/login", "::ffff:198.51.100.7", "curl/8", "").Code)
			event, err := m.Check(ctx, "198.51.100.7", "curl/8", true)
			require.NoError(t, err)
			require.Equal(t, wantDecision, event.Decision)
			err = m.CheckAdministrator(ctx, cfg, "198.51.100.7", "Mozilla/5.0")
			if test.allowed {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestManagedWhitelistAnonymousAndAuditStates(t *testing.T) {
	now := time.Now().Unix()
	c := DefaultConfig()
	c.Enabled = true
	c.AnonymousAPI.Enabled = true
	c.WhitelistRules = []Rule{
		{Network: "8.8.8.8", Enabled: true, ExpiresAt: now + 3600},
		{Network: "8.8.4.4", Enabled: true, ExpiresAt: now - 3600},
		{Network: "9.9.9.9", Enabled: false},
	}
	m := New(&memoryStore{c: c}, nil, nil, false)
	t.Cleanup(m.Stop)
	ctx := context.Background()
	p, network := m.anonymousPolicy(ctx, "8.8.8.8")
	require.Nil(t, p)
	require.Empty(t, network)
	for _, ip := range []string{"8.8.4.4", "9.9.9.9"} {
		p, network := m.anonymousPolicy(ctx, ip)
		require.NotNil(t, p, "expired and disabled rules must not exempt anonymous failures")
		require.Equal(t, ip+"/32", network)
	}
	page, err := m.AuditPage(ctx, AuditQuery{Source: "allowlist", Limit: 20})
	require.NoError(t, err)
	require.Len(t, page.Items, 3)
	states := map[string]AuditEntry{}
	for _, row := range page.Items {
		states[row.Network] = row
	}
	require.Equal(t, "allowlisted", states["8.8.8.8/32"].State)
	require.Equal(t, "temporary", states["8.8.8.8/32"].Duration)
	require.Equal(t, "expired", states["8.8.4.4/32"].State)
	require.Equal(t, "disabled", states["9.9.9.9/32"].State)
}

func TestManagedWhitelistAuditRespectsIndependentAnonymousSwitch(t *testing.T) {
	for _, test := range []struct {
		name                       string
		site, anonymous, emergency bool
		want                       string
	}{
		{"site enabled", true, false, false, "allowlisted"},
		{"anonymous enabled independently", false, true, false, "allowlisted"},
		{"both disabled", false, false, false, "disabled"},
		{"emergency", true, true, true, "disabled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := DefaultConfig()
			c.Enabled, c.AnonymousAPI.Enabled = test.site, test.anonymous
			c.WhitelistRules = []Rule{{Network: "8.8.8.8", Enabled: true}}
			m := New(&memoryStore{c: c}, nil, nil, test.emergency)
			t.Cleanup(m.Stop)
			page, err := m.AuditPage(context.Background(), AuditQuery{Source: "allowlist", Limit: 20})
			require.NoError(t, err)
			require.Len(t, page.Items, 1)
			require.Equal(t, test.want, page.Items[0].State)
		})
	}
}
