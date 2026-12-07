package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInitialStaticProxyEligibility(t *testing.T) {
	now := time.Now()
	valid := Proxy{ID: 1, Protocol: "http", Host: "203.0.113.10", Port: 8080, Status: StatusActive, FallbackMode: FallbackModeNone}
	require.True(t, IsInitialStaticProxy(&valid, now))
	for name, change := range map[string]func(*Proxy){
		"inactive": func(p *Proxy) { p.Status = "inactive" },
		"expired":  func(p *Proxy) { p.ExpiresAt = &now },
		"direct":   func(p *Proxy) { p.FallbackMode = FallbackModeDirect },
		"backup":   func(p *Proxy) { p.FallbackMode = FallbackModeProxy },
		"managed":  func(p *Proxy) { p.MihomoNodeID = "managed" },
		"internal": func(p *Proxy) { p.Host = "10.0.0.2" },
		"loopback": func(p *Proxy) { p.Host = "127.0.0.1" },
		"dns":      func(p *Proxy) { p.Host = "relay.example.test" },
		"protocol": func(p *Proxy) { p.Protocol = "direct" },
		"port":     func(p *Proxy) { p.Port = 0 },
	} {
		t.Run(name, func(t *testing.T) { p := valid; change(&p); require.False(t, IsInitialStaticProxy(&p, now)) })
	}
}

func TestInitialProxyScopeAndTemplatePriority(t *testing.T) {
	for _, tt := range []struct {
		name, platform, kind string
		enabled, apply       bool
	}{
		{"enabled", PlatformOpenAI, AccountTypeOAuth, true, true},
		{"disabled", PlatformOpenAI, AccountTypeOAuth, false, false},
		{"other platform", PlatformAnthropic, AccountTypeOAuth, true, false},
		{"API key", PlatformOpenAI, AccountTypeAPIKey, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := DefaultOAuthAutoConfig()
			c.Enabled = true
			c.GroupIDs = []int64{2}
			c.AutoProxyEnabled = tt.enabled
			c.StaticProxyIDs = []int64{11, 12}
			raw, err := json.Marshal(c)
			require.NoError(t, err)
			svc := &adminServiceImpl{settingService: NewSettingService(&accountOpsSettingsStub{raw: string(raw)}, nil), groupRepo: autoConfigGroups{group: &Group{ID: 2, Platform: PlatformOpenAI, Status: StatusActive}}}
			imported := int64(99)
			in := &CreateAccountInput{Platform: tt.platform, Type: tt.kind, ProxyID: &imported, Extra: map[string]any{"keep": true, OAuthInitialProxyRequiredExtraKey: true}}
			require.NoError(t, svc.ApplyOAuthAutoConfig(t.Context(), in))
			require.Equal(t, true, in.Extra["keep"])
			require.NotContains(t, in.Extra, OAuthInitialProxyRequiredExtraKey, "only a successful transaction installs the required-proxy marker")
			if tt.apply {
				require.Equal(t, []int64{11, 12}, in.InitialProxyIDs)
				require.Nil(t, in.ProxyID)
			} else {
				require.Empty(t, in.InitialProxyIDs)
				require.Equal(t, &imported, in.ProxyID)
			}
		})
	}
}

func TestInitialProxyConfigCompatibility(t *testing.T) {
	c := DefaultOAuthAutoConfig()
	require.NoError(t, json.Unmarshal([]byte(`{"revision":"legacy","priority":7}`), &c))
	require.False(t, c.AutoProxyEnabled)
	c.AutoProxyEnabled = true
	require.Error(t, ValidateOAuthAutoConfig(c))
	c.StaticProxyIDs = []int64{1, 1}
	require.Error(t, ValidateOAuthAutoConfig(c))
	c.StaticProxyIDs = []int64{1, 2}
	require.NoError(t, ValidateOAuthAutoConfig(c))
	raw, err := json.Marshal(c)
	require.NoError(t, err)
	var roundtrip OAuthAutoConfig
	require.NoError(t, json.Unmarshal(raw, &roundtrip))
	require.Equal(t, c.Revision, roundtrip.Revision)
	require.Equal(t, 7, roundtrip.Priority)
	require.Equal(t, c.StaticProxyIDs, roundtrip.StaticProxyIDs)
}

type initialPoolConfigAccounts struct {
	AccountRepository
	err  error
	seen []int64
}

func (a *initialPoolConfigAccounts) ValidateInitialStaticProxyPool(_ context.Context, ids []int64) error {
	a.seen = append([]int64(nil), ids...)
	return a.err
}

func TestInitialProxyConfigSavePreservesTemplatesAndRevision(t *testing.T) {
	repo := &accountOpsSettingsStub{raw: `{"enabled":false,"platform":"openai","revision":"before","priority":17,"json_import_auto_schedule":{"openai":false}}`}
	svc := NewAccountOpsService(repo, nil, nil)
	svc.autoGroups = autoConfigGroups{}
	accounts := &initialPoolConfigAccounts{}
	svc.accounts = accounts
	cfg, err := GetOAuthAutoConfig(t.Context(), repo)
	require.NoError(t, err)
	cfg.AutoProxyEnabled = true
	cfg.StaticProxyIDs = []int64{31, 32}
	saved, err := svc.SaveOAuthAutoConfig(t.Context(), cfg)
	require.NoError(t, err)
	require.Equal(t, cfg.StaticProxyIDs, accounts.seen)
	require.Equal(t, 17, saved.Priority)
	require.False(t, saved.JSONImportAutoSchedule[PlatformOpenAI])
	require.NotEqual(t, "before", saved.Revision)
	// Older client partial updates are decoded over the saved configuration.
	require.NoError(t, json.Unmarshal([]byte(`{"priority":18}`), &saved))
	saved, err = svc.SaveOAuthAutoConfig(t.Context(), saved)
	require.NoError(t, err)
	require.True(t, saved.AutoProxyEnabled)
	require.Equal(t, []int64{31, 32}, saved.StaticProxyIDs)
	before := repo.raw
	_, err = svc.SaveOAuthAutoConfig(t.Context(), cfg)
	require.Error(t, err)
	require.Equal(t, before, repo.raw, "stale revision cannot clobber the proxy or unrelated templates")
	accounts.err = errors.New("disabled proxy")
	_, err = svc.SaveOAuthAutoConfig(t.Context(), saved)
	require.Error(t, err)
	require.Equal(t, before, repo.raw)
}

func TestInitialProxyPoolBeyondFormerLimitPreservesAllMembers(t *testing.T) {
	repo := &accountOpsSettingsStub{raw: `{"enabled":false,"platform":"openai","revision":"large-pool","priority":17}`}
	svc := NewAccountOpsService(repo, nil, nil)
	svc.autoGroups = autoConfigGroups{}
	accounts := &initialPoolConfigAccounts{}
	svc.accounts = accounts
	cfg, err := GetOAuthAutoConfig(t.Context(), repo)
	require.NoError(t, err)
	cfg.AutoProxyEnabled = true
	cfg.StaticProxyIDs = make([]int64, 1024)
	for i := range cfg.StaticProxyIDs {
		cfg.StaticProxyIDs[i] = int64(i + 1)
	}
	saved, err := svc.SaveOAuthAutoConfig(t.Context(), cfg)
	require.NoError(t, err)
	require.Equal(t, cfg.StaticProxyIDs, accounts.seen)
	require.Equal(t, cfg.StaticProxyIDs, saved.StaticProxyIDs)
	readback, err := GetOAuthAutoConfig(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, cfg.StaticProxyIDs, readback.StaticProxyIDs)
	require.Equal(t, 17, readback.Priority)
	cfg.StaticProxyIDs[1023] = cfg.StaticProxyIDs[0]
	require.Error(t, ValidateOAuthAutoConfig(cfg), "large pools still reject duplicate IDs")
	cfg.StaticProxyIDs[1023] = -1
	require.Error(t, ValidateOAuthAutoConfig(cfg), "large pools still reject invalid IDs")
}
