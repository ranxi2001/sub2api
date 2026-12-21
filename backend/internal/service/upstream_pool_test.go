package service

import (
	"context"
	"encoding/json"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestUpstreamPoolOutcomes(t *testing.T) {
	for _, tc := range []struct {
		code       int
		body, want string
	}{
		{400, `{"error":{"message":"Unsupported value disabled for reasoning.effort"}}`, "unsupported"},
		{422, `{"error":{"param":"reasoning.effort","message":"Persistent is not supported"}}`, "unsupported"},
		{400, `{"error":{"message":"unsupported model"}}`, "unknown"},
		{429, `{"error":{"param":"reasoning.effort","message":"Persistent is not supported"}}`, "unknown"},
		{503, "", "unknown"}, {200, "data: [DONE]", "unknown"},
		{200, `data: {"type":"response.incomplete"}`, "unknown"},
		{200, `data: {"type":"response.completed","response":{"status":"completed","output":[]}}`, "unknown"},
		{200, `data: {"type":"response.completed","response":{"status":"completed","output":[{"content":[{"type":"output_text","text":"OK"}]}]}}`, "passed"},
	} {
		require.Equal(t, tc.want, poolProbeOutcome(tc.code, []byte(tc.body)), tc.body)
	}
}
func TestUpstreamPoolHoldScope(t *testing.T) {
	now := time.Now()
	r := poolDefaultRule()
	r.Enabled = true
	r.Mode = "persistent"
	r.GroupIDs = []int64{7}
	l := UpstreamLine{Rule: r}
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	for _, s := range []string{"unsupported", "unknown", "unsupported"} {
		l.Health.apply(r, now, s, "")
		require.False(t, l.Health.Isolated)
	}
	l.Health.apply(r, now, "unsupported", "")
	require.True(t, l.Health.Isolated)
	require.Equal(t, now.Add(15*time.Minute), *l.Health.RestUntil)
	a.Extra = l.fields(&UpstreamPool{ID: 1, Concurrency: 400}, a)
	g, other := int64(7), int64(9)
	require.True(t, UpstreamCapabilityBlocked(a, &g, r.Model, "responses", "disabled"))
	require.True(t, UpstreamCapabilityBlocked(a, &g, r.Model, "responses", "persistent"))
	require.False(t, UpstreamCapabilityBlocked(a, &other, r.Model, "responses", "disabled"))
	require.False(t, UpstreamCapabilityBlocked(a, &g, r.Model, "responses", "high"))
	require.False(t, UpstreamCapabilityBlocked(a, &g, "gpt-6-luna", "responses", "disabled"))
	require.Error(t, inheritPoolState(&UpstreamLine{}, &l))
	for _, status := range []string{"passed", "unknown", "passed"} {
		l.Health.apply(r, now, status, "")
		require.True(t, l.Health.Isolated)
	}
	l.Health.apply(r, now, "passed", "")
	require.False(t, l.Health.Isolated)
	r.Mode = "observe"
	for i := 0; i < 30; i++ {
		l.Health.apply(r, now, "unsupported", "")
	}
	require.False(t, l.Health.Isolated)
	require.Len(t, l.Health.History, 20)
}

func TestUpstreamPoolValidationAndRedaction(t *testing.T) {
	p := UpstreamPool{Kind: "sub2api", BaseURL: "https://example.invalid/", Name: "example", Concurrency: 400, Lines: []UpstreamLine{{Name: "one", Secret: "private-value", Platform: "openai", Provenance: map[string]any{"key": "private-value"}}}}
	require.NoError(t, p.Validate())
	require.Equal(t, 400, p.Lines[0].Concurrency)
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-value")
	p.Lines[0].Health.Isolated = true
	p.Lines[0].RemoteDescription = "forged"
	require.NoError(t, inheritPoolState(&p.Lines[0], nil))
	require.False(t, p.Lines[0].Health.Isolated)
	require.Empty(t, p.Lines[0].RemoteDescription)
	p.Lines[0].ModelCosts = map[string]float64{"astra": -1}
	require.Error(t, p.Validate())
	p.Lines[0].ModelCosts = nil
	p.Lines[0].AccountID = 2
	p.Lines = append(p.Lines, p.Lines[0])
	require.Error(t, p.Validate())
	p.Lines = p.Lines[:1]
	p.BaseURL = "https://user:password@example.invalid"
	require.Error(t, p.Validate())
}

type poolSyncTransport struct {
	HTTPUpstream
	billing string
}

func (f *poolSyncTransport) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	body := f.billing
	if req.URL.Path == "/v1/models" {
		body = `{"data":[{"id":"b"},{"id":"a"},{"id":"a"}]}`
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}
func TestUpstreamPoolInspect(t *testing.T) {
	f := &poolSyncTransport{billing: `{"object":"sub2api.key_billing","schema_version":1,"billing_scope":"token","group_rate_multiplier":0.2,"resolved_rate_multiplier":0.2,"peak_rate_enabled":false,"effective_rate_multiplier":0.2,"group_name":"remote","group_description":"note","observed_at":"2026-07-26T01:00:00Z"}`}
	tester := NewAccountTestService(nil, nil, nil, nil, nil, f, &config.Config{}, nil)
	s := NewUpstreamBillingProbeService(nil, tester, nil)
	defer s.Stop()
	l := UpstreamLine{Name: "local", Platform: "openai", Secret: "private-value", Concurrency: 10}
	p := UpstreamPool{BaseURL: "https://relay.example/v1", Kind: "sub2api", Lines: []UpstreamLine{l, l}}
	rows, err := s.InspectPool(context.Background(), &p, nil)
	require.NoError(t, err)
	require.Equal(t, "ok", rows[0].Status)
	require.Equal(t, "remote", rows[0].RemoteGroup)
	require.Equal(t, 0.2, *rows[0].Rate)
	require.Equal(t, []string{"a", "b"}, rows[0].Models)
	require.Equal(t, "conflict", rows[1].Status)
	require.Empty(t, p.Lines[0].RemoteGroup)
	f.billing = string(multiGroupBillingBody(t))
	rows, err = s.InspectPool(context.Background(), &p, nil)
	require.NoError(t, err)
	require.Equal(t, "mixed", rows[0].Status)
	require.NotEmpty(t, rows[0].Groups)
	require.Positive(t, rows[0].Groups[0].ID)
	require.Nil(t, rows[0].Rate)
	p.Kind = "new_api"
	p.Lines[0].ProviderKeyID = "42"
	rate := .36
	rows, err = s.InspectPool(context.Background(), &p, map[string]PoolRemoteGroup{"42": {ID: "stable", Name: "premium", Rate: &rate, Available: true}})
	require.NoError(t, err)
	require.Equal(t, "premium", rows[0].RemoteGroup)
	require.Equal(t, rate, *rows[0].Rate)
	require.Equal(t, "local", p.Lines[0].Name)
}

type poolMockAdmin struct {
	AdminService
	group *Group
}

func (a poolMockAdmin) GetGroup(context.Context, int64) (*Group, error) { return a.group, nil }
func TestUpstreamPoolLocalPolicy(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, GroupIDs: []int64{12}}
	r := poolDefaultRule()
	require.NoError(t, poolPolicyCheck(context.Background(), poolMockAdmin{group: &Group{}}, a, r))
	require.Error(t, poolPolicyCheck(context.Background(), poolMockAdmin{group: &Group{MaxReasoningEffort: "high"}}, a, r))
	r.GroupIDs = []int64{13}
	require.Error(t, poolPolicyCheck(context.Background(), poolMockAdmin{group: &Group{}}, a, r))
}

func TestUpstreamPoolQuoteUsesFreshComparableReadings(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	price := .28
	a := &Account{ID: 1}
	p := &UpstreamPool{ID: 2, Concurrency: 400, UseGroupRate: true}
	l := UpstreamLine{RemoteID: "vip", ModelCosts: map[string]float64{}}
	l.SyncStatus, _ = poolGroupSnapshot(&l, PoolRemoteGroup{ID: "vip", Name: "new name", Available: true, Rate: &price, Source: "new_api_pricing"}, now, "")
	a.Extra = l.fields(p, a)
	cost, source, ok := upstreamModelCost(a, "m", now.Add(29*time.Minute))
	require.True(t, ok)
	require.Equal(t, price, cost)
	require.Equal(t, "new_api_pricing", source)
	_, _, ok = upstreamModelCost(a, "m", now.Add(31*time.Minute))
	require.False(t, ok)
	_, _, ok = upstreamModelCost(a, "m", now.Add(-time.Minute))
	require.False(t, ok)
	l.SyncStatus, _ = poolGroupSnapshot(&l, PoolRemoteGroup{ID: "other", Name: "other", Available: true, Rate: &price}, now, "")
	require.Equal(t, "changed", l.SyncStatus)
	require.Equal(t, "new name", l.RemoteGroup)
	a.Extra = l.fields(p, a)
	_, _, ok = upstreamModelCost(a, "m", now)
	require.False(t, ok)
	l.ModelCosts["m"] = .13
	cost, source, ok = upstreamModelCost(a, "m", now)
	require.True(t, ok)
	require.Equal(t, "model_override", source)
	require.Equal(t, .13, cost)
	l.SyncStatus = "ok"
	l.RateSource = "sub2api_peak"
	require.Empty(t, l.quote())
	l.SyncStatus, _ = poolGroupSnapshot(&l, PoolRemoteGroup{ID: "vip", Mixed: true, Available: true, Rate: &price}, now, "")
	require.Equal(t, "mixed", l.SyncStatus)
	require.Nil(t, l.ObservedRate)
	require.Empty(t, l.quote())
}

func TestPoolConfigurableEffortOutcomeAndIsolation(t *testing.T) {
	require.Equal(t, "unsupported", poolProbeOutcomeForEffort(400, []byte(`{"error":{"param":"reasoning.effort","message":"high is not supported"}}`), "high", false))
	require.Equal(t, "unknown", poolProbeOutcomeForEffort(400, []byte(`{"error":{"param":"reasoning.effort","message":"highlight is unsupported"}}`), "high", false))
	require.Equal(t, "unknown", poolProbeOutcomeForEffort(400, []byte(`{"error":{"param":"reasoning.effort","message":"model gpt-high does not support reasoning.effort"}}`), "high", false))
	require.Equal(t, "unknown", poolProbeOutcomeForEffort(400, []byte(`{"error":{"param":"reasoning.effort","message":"persistent is unsupported"}}`), "disabled", false))
	require.Equal(t, "unsupported", poolProbeOutcomeForEffort(400, []byte(`{"error":{"param":"reasoning.effort","message":"persistent is unsupported"}}`), "disabled", true))
	r := poolDefaultRule()
	r.Model = "another-model"
	r.ControlEffort = "low"
	r.TargetEffort = "high"
	r.Mode = "model"
	r.Enabled = true
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, GroupIDs: []int64{12}}
	require.NoError(t, poolPolicyCheck(context.Background(), poolMockAdmin{group: &Group{}}, a, r))
	require.Error(t, poolPolicyCheck(context.Background(), poolMockAdmin{group: &Group{MaxReasoningEffort: "low"}}, a, r))
	require.Error(t, poolPolicyCheck(context.Background(), poolMockAdmin{group: &Group{ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"other"}}}}, a, r))
	r.Mode = "persistent"
	require.Error(t, poolPolicyCheck(context.Background(), poolMockAdmin{group: &Group{}}, a, r))
	r.Mode = "model"
	h := PoolHealth{}
	h.apply(r, time.Now(), "unknown", "")
	require.False(t, h.Isolated)
	h.apply(r, time.Now(), "unsupported", "")
	h.apply(r, time.Now(), "unsupported", "")
	require.True(t, h.Isolated)
}
func TestPoolRuleScopeChangeClearsPreviousResults(t *testing.T) {
	oldRule := poolDefaultRule()
	old := UpstreamLine{Rule: oldRule, Health: PoolHealth{Status: "unsupported", Detail: "old", Failures: 1, History: []PoolEvent{{Status: "unsupported"}}}}
	nextRule := *oldRule
	nextRule.TargetEffort = "low"
	next := UpstreamLine{Rule: &nextRule}
	require.NoError(t, inheritPoolState(&next, &old))
	require.Empty(t, next.Health.Status)
	require.Empty(t, next.Health.Detail)
	require.Empty(t, next.Health.History)
	require.Zero(t, next.Health.Failures)
	old.Health.Isolated = true
	require.Error(t, inheritPoolState(&next, &old))
}
func TestPoolAstraAliasHoldMatchesMappedModel(t *testing.T) {
	a := &Account{Extra: map[string]any{"upstream_capability_hold": map[string]any{"model": "gpt-6.3-astra", "mode": "persistent", "groups": map[string]any{"7": true}}}}
	g := int64(7)
	require.True(t, UpstreamCapabilityBlocked(a, &g, "gpt-6.3-astra-high", "responses", "persistent"))
	require.False(t, UpstreamCapabilityBlocked(a, &g, "gpt-6.3-astra-high", "responses", "high"))
}
