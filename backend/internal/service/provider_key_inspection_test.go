package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestProviderSiteRoot(t *testing.T) {
	root, err := ProviderSiteRoot(" HTTPS://Relay.Example/Tenant/v1/// ")
	require.NoError(t, err)
	require.Equal(t, "https://relay.example/Tenant", root)
	root, err = ProviderSiteRoot("http://127.0.0.1:8089/v1")
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:8089", root)
	for _, raw := range []string{"https://user:secret@relay.example", "https://relay.example/?secret=1", "https://relay.example/#test", "ftp://relay.example"} {
		_, err := ProviderSiteRoot(raw)
		require.Error(t, err)
	}
}

func TestProviderAccountSiteRootUsesSavedAdaptiveAddress(t *testing.T) {
	account := &Account{Platform: PlatformDeepseek, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"api_protocol": APIProtocolAdaptive, "api_key": "fixture-identity",
	}}
	_, err := ProviderAccountSiteRoot(account)
	require.Error(t, err)
	account.Credentials["base_url"] = "https://original.example"
	account.Credentials["api_base_urls"] = map[string]any{APIProtocolChatCompletions: "https://chat.example/v1/"}
	root, err := ProviderAccountSiteRoot(account)
	require.NoError(t, err)
	require.Equal(t, "https://chat.example", root)
	require.Equal(t, ProviderObservationDigest("fixture-identity", root), ProviderAccountKeyDigest(account))
	require.False(t, ProviderAccountUsesOfficialSite(account))

	// Official endpoints can also be used by a compatibility account whose
	// platform picker was set to OpenAI instead of the upstream's own brand.
	account.Platform = PlatformOpenAI
	account.Credentials["base_url"] = DefaultQwenBaseURL
	require.True(t, ProviderAccountUsesOfficialSite(account))
}

func TestProviderKeyInspectionSub2API(t *testing.T) {
	const fixture = "fixture-upstream-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.EscapedPath(), "/tenant%2Fworkspace/") {
			t.Error("probe changed the saved tenant path")
		}
		switch r.URL.Path {
		case "/tenant/workspace/api/status", "/tenant/workspace/api/v1/settings/public":
			if r.Header.Get("Authorization") != "" {
				t.Error("public endpoint received credentials")
			}
			if r.URL.Path == "/tenant/workspace/api/status" {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"site_name":"Test relay","registration_enabled":false}}`)
		case "/tenant/workspace/v1/sub2api/billing":
			if r.Header.Get("Authorization") != "Bearer "+fixture || r.URL.Query().Get("include") != "group" {
				t.Error("billing probe did not send the expected credential and group query")
			}
			_, _ = io.WriteString(w, `{"object":"sub2api.key_billing","schema_version":1,"billing_scope":"token","group_name":"gpt-pro","group_rate_multiplier":0.8,"resolved_rate_multiplier":0.8,"peak_rate_enabled":true,"peak_start":"00:00","peak_end":"03:00","peak_rate_multiplier":1.5,"applied_peak_multiplier":1.5,"effective_rate_multiplier":1.2,"timezone":"UTC","observed_at":"2026-07-13T01:00:00Z"}`)
		case "/tenant/workspace/v1/usage":
			if r.Header.Get("Authorization") != "Bearer "+fixture {
				t.Error("usage probe did not send the expected credential")
			}
			_, _ = io.WriteString(w, `{"isValid":true,"mode":"quota_limited","remaining":1,"wallet_balance":52,"usage":{"today":{"actual_cost":8.3},"total":{"actual_cost":12.5}}}`)
		case "/tenant/workspace/v1/models":
			if r.Header.Get("Authorization") != "Bearer "+fixture {
				t.Error("model probe did not send the expected credential")
			}
			_, _ = fmt.Fprintf(w, `{"data":[{"id":"gpt-5"},{"id":"gpt-5-mini"},{"id":"gpt-4.1"},{"id":"gpt-4.1-mini"},{"id":"claude-opus-4"},{"id":%q}]}`, fixture)
		default:
			t.Errorf("unexpected upstream path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc := newUpstreamBillingProbeTestService(nil, &billingGroupQueryHTTP{client: server.Client()}, nil)
	svc.now = func() time.Time { return time.Date(2026, 7, 13, 1, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	site := svc.InspectProviderSite(ctx, server.URL+"/tenant%2Fworkspace/v1/")
	require.Equal(t, ProviderSiteSub2API, site.SiteType)
	observation := svc.InspectProviderKey(ctx, site, nil, ProviderKeyProbeInput{
		APIKey: fixture, IncludeModels: true, ChosenGroup: "Manual label", ChosenRate: new(10.0),
	})
	require.Empty(t, observation.FailureReason)
	require.Equal(t, "gpt-pro", observation.Group)
	require.InDelta(t, 0.8, *observation.BaseRate, 1e-9)
	require.InDelta(t, 1.2, *observation.Rate, 1e-9)
	require.InDelta(t, 0.8, *observation.EffectiveRateAt(svc.now().Add(3 * time.Hour)), 1e-9)
	require.Equal(t, ProviderBalanceWallet, observation.BalanceScope)
	require.Equal(t, 52.0, *observation.Balance)
	require.Equal(t, 8.3, *observation.TodaySpend)
	require.Equal(t, 12.5, *observation.TotalSpend)
	require.Equal(t, PlatformOpenAI, observation.SuggestedPlatform)
	require.Len(t, observation.Models, 5)

	response, err := json.Marshal(observation)
	require.NoError(t, err)
	require.NotContains(t, string(response), fixture)
	require.NotContains(t, string(response), "key_digest")
	stored, err := MarshalProviderKeyObservation(observation)
	require.NoError(t, err)
	require.NotContains(t, string(stored), fixture)
	reloaded, err := UnmarshalProviderKeyObservation(stored)
	require.NoError(t, err)
	require.Equal(t, ProviderObservationDigest(fixture, server.URL+"/tenant%2Fworkspace"), reloaded.KeyDigest)
}

func TestProviderKeyInspectionRedactsPeakScheduleCredential(t *testing.T) {
	const fixture = "Etc/UTC"
	observation := ProviderKeyObservation{CheckedAt: time.Date(2026, 7, 13, 1, 0, 0, 0, time.UTC)}
	applyProviderSub2APIRates(&observation, map[string]any{
		"resolved_rate_multiplier": 0.8,
		"peak_rate_enabled":        true,
		"peak_start":               "00:00",
		"peak_end":                 "03:00",
		"peak_rate_multiplier":     1.5,
		"timezone":                 fixture,
	}, []byte(`{}`), fixture)
	require.Empty(t, observation.Timezone)
	require.NotNil(t, observation.Rate)
	require.InDelta(t, 1.2, *observation.Rate, 1e-9)
	stored, err := MarshalProviderKeyObservation(observation)
	require.NoError(t, err)
	require.NotContains(t, string(stored), fixture)
}

func TestProviderKeyInspectionNewAPI(t *testing.T) {
	const fixture = "fixture-newapi-key"
	for _, tt := range []struct {
		name        string
		usage       string
		legacyLimit string
		hidePricing bool
		wantReason  string
		wantBalance *float64
		wantScope   string
	}{
		{name: "limited key", usage: `{"data":{"object":"token_usage","total_available":1000000,"total_used":100000,"unlimited_quota":false}}`, wantBalance: new(14.0), wantScope: ProviderBalanceKey},
		{name: "wallet allowed", usage: `{"data":{"object":"token_usage","total_available":1000000,"unlimited_quota":true,"user_quota":{"total_available":2000000}}}`, wantBalance: new(28.0), wantScope: ProviderBalanceWallet},
		{name: "wallet hidden", usage: `{"data":{"object":"token_usage","total_available":100000000,"unlimited_quota":true}}`, wantReason: ProviderProbeWalletHidden},
		{name: "pricing hidden", usage: `{"data":{"object":"token_usage","total_available":100000000,"unlimited_quota":true}}`, hidePricing: true, wantReason: ProviderProbeWalletHidden},
		{name: "legacy limited key", legacyLimit: "17", wantBalance: new(105.0), wantScope: ProviderBalanceKey},
		{name: "legacy hidden wallet", legacyLimit: "100000000", wantReason: ProviderProbeWalletHidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/status" || r.URL.Path == "/api/pricing" {
					if _, present := r.Header["Authorization"]; present {
						t.Error("public endpoint received an authorization header")
					}
				} else if r.Header.Get("Authorization") != "Bearer "+fixture {
					t.Error("key endpoint did not receive the expected credential")
				}
				switch r.URL.Path {
				case "/api/status":
					_, _ = io.WriteString(w, `{"success":true,"data":{"quota_per_unit":500000,"quota_display_type":"CNY","usd_exchange_rate":7}}`)
				case "/api/pricing":
					if tt.hidePricing {
						http.NotFound(w, r)
						return
					}
					_, _ = io.WriteString(w, `{"group_ratio":{"chosen":1.2,"saved":0.8},"usable_group":{"saved":"Bound group"}}`)
				case "/api/usage/token/":
					if tt.usage == "" {
						http.NotFound(w, r)
						return
					}
					_, _ = io.WriteString(w, tt.usage)
				case "/v1/dashboard/billing/subscription":
					_, _ = fmt.Fprintf(w, `{"hard_limit_usd":%s}`, tt.legacyLimit)
				case "/v1/dashboard/billing/usage":
					_, _ = io.WriteString(w, `{"total_usage":200}`)
				default:
					t.Errorf("unexpected upstream path %q", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": server.URL + "/v1", "api_key": fixture}}
			svc := newUpstreamBillingProbeTestService(nil, &billingGroupQueryHTTP{client: server.Client()}, nil)
			svc.SetNewAPIAuthorization(&newAPIAuthRepoFake{bindings: map[int64]*NewAPIAccountBinding{
				account.ID: {Group: "saved", Fingerprint: NewAPIAccountFingerprint(account)},
			}}, nil, false)
			site := svc.InspectProviderSite(context.Background(), server.URL)
			require.Equal(t, ProviderSiteNewAPI, site.SiteType)
			require.Equal(t, !tt.hidePricing, site.PricingPublic)
			got := svc.InspectProviderKey(context.Background(), site, account, ProviderKeyProbeInput{APIKey: "ignored-fixture", ChosenGroup: "chosen", ChosenRate: new(10.0)})
			require.Equal(t, tt.wantReason, got.FailureReason)
			require.Equal(t, tt.wantBalance, got.Balance)
			require.Equal(t, tt.wantScope, got.BalanceScope)
			require.Equal(t, "saved", got.Group)
			if tt.hidePricing {
				require.Empty(t, site.Groups)
				require.Equal(t, 10.0, *got.Rate)
			} else {
				require.Len(t, site.Groups, 2)
				require.Equal(t, 0.8, *got.Rate)
			}
			if got.Balance != nil {
				require.Equal(t, "CNY", got.Currency)
			}
		})
	}
}

func TestProviderKeyInspectionRejectsMismatchingSavedAddress(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	}))
	defer server.Close()
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": server.URL + "/saved/v1", "api_key": "fixture-key-identity",
	}}
	svc := newUpstreamBillingProbeTestService(nil, &billingGroupQueryHTTP{client: server.Client()}, nil)
	ctx := context.Background()
	site := svc.InspectProviderSite(ctx, server.URL+"/different")
	require.Equal(t, int32(2), hits.Load())
	got := svc.InspectProviderKey(ctx, site, account, ProviderKeyProbeInput{IncludeModels: true})
	require.Equal(t, ProviderProbeAddressBlocked, got.FailureReason)
	require.Equal(t, int32(2), hits.Load())
	svc.accountTestService.cfg.Security.URLAllowlist.AllowInsecureHTTP = false
	site = svc.InspectProviderSite(ctx, server.URL+"/saved")
	require.Equal(t, ProviderProbeAddressBlocked, site.FailureReason)
	got = svc.InspectProviderKey(ctx, site, account, ProviderKeyProbeInput{IncludeModels: true})
	require.Equal(t, ProviderProbeAddressBlocked, got.FailureReason)
	require.Equal(t, int32(2), hits.Load())
}

func TestProviderKeyInspectionSub2APIMultipleGroups(t *testing.T) {
	const body = `{
		"object":"sub2api.key_billing","schema_version":2,"billing_scope":"token","billing_mode":"multi_group","observed_at":"2026-07-13T01:00:00Z",
		"groups":[
			{"object":"sub2api.key_billing","schema_version":1,"billing_scope":"token","group_id":1,"group_name":"gpt-pro","platform":"openai","status":"active","group_rate_multiplier":0.8,"resolved_rate_multiplier":0.8,"effective_rate_multiplier":0.8,"peak_rate_enabled":false,"observed_at":"2026-07-13T01:00:00Z"},
			{"object":"sub2api.key_billing","schema_version":1,"billing_scope":"token","group_id":2,"group_name":"claude","platform":"anthropic","status":"active","group_rate_multiplier":1.2,"resolved_rate_multiplier":1.2,"effective_rate_multiplier":1.2,"peak_rate_enabled":false,"observed_at":"2026-07-13T01:00:00Z"}
		]
	}`
	data, err := parseUpstreamBillingProbeResponse([]byte(body))
	require.NoError(t, err)
	observation := ProviderKeyObservation{CheckedAt: time.Date(2026, 7, 13, 1, 0, 0, 0, time.UTC)}
	applyProviderSub2APIRates(&observation, data, []byte(body), "fixture-multi-group-key")
	observation = providerObservationWithManualChoice(observation, ProviderKeyProbeInput{
		ChosenGroup: "Manual label", ChosenRate: new(2.0),
	}, "fixture-multi-group-key")
	require.Empty(t, observation.Group)
	require.Nil(t, observation.Rate)
	require.Nil(t, observation.BaseRate)
	require.Len(t, observation.Groups, 2)
	require.Equal(t, "gpt-pro", observation.Groups[0].Name)
	require.Equal(t, 1.2, *observation.Groups[1].Rate)
}

func TestProviderKeyInspectionKeepsManualGroupAndRate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/usage" {
			_, _ = io.WriteString(w, `{"mode":"unrestricted","isValid":true,"balance":52}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	svc := newUpstreamBillingProbeTestService(nil, &billingGroupQueryHTTP{client: server.Client()}, nil)
	for _, siteType := range []string{ProviderSiteSub2API, ProviderSiteOther} {
		t.Run(siteType, func(t *testing.T) {
			got := svc.InspectProviderKey(context.Background(), ProviderSiteInspection{BaseURL: server.URL, SiteType: siteType}, nil,
				ProviderKeyProbeInput{APIKey: "fixture-manual-choice", ChosenGroup: "Manual label", ChosenRate: new(2.0)})
			require.Equal(t, "Manual label", got.Group)
			require.Equal(t, new(2.0), got.BaseRate)
			require.Equal(t, new(2.0), got.Rate)
			require.Equal(t, ProviderProbeUnsupported, got.FailureReason)
			if siteType == ProviderSiteSub2API {
				require.Equal(t, new(52.0), got.Balance)
			} else {
				require.Nil(t, got.Balance)
			}
		})
	}
}
