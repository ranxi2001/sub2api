package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type upstreamModelMappingRepoStub struct {
	AccountRepository
	account    *Account
	next       time.Time
	claimCalls int
	applyCalls int
	mapping    map[string]string
	changed    bool
}

func (r *upstreamModelMappingRepoStub) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func (r *upstreamModelMappingRepoStub) UpdateExtra(context.Context, int64, map[string]any) error {
	return nil
}

func (r *upstreamModelMappingRepoStub) ClaimAutomaticUpstreamModelSync(_ context.Context, _ int64, now, next time.Time) (bool, error) {
	r.claimCalls++
	if now.Before(r.next) {
		return false, nil
	}
	r.next = next
	if r.account.Extra == nil {
		r.account.Extra = make(map[string]any)
	}
	r.account.Extra[UpstreamModelSyncExtraKey] = map[string]any{"next_attempt_unix": next.Unix()}
	return true, nil
}

func (r *upstreamModelMappingRepoStub) UpdateUpstreamModelMappingIfUnchanged(_ context.Context, expected *Account, mapping map[string]string) (bool, error) {
	r.applyCalls++
	if r.changed || !reflect.DeepEqual(expected.Credentials, r.account.Credentials) {
		return false, nil
	}
	r.mapping = mapping
	return true, nil
}

func modelMappingSyncFixture(status int, body string) (*AccountTestService, *upstreamModelMappingRepoStub, *httpUpstreamRecorder) {
	account := &Account{
		ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"api_key": "test-key", "base_url": "https://provider.example/v1",
			"model_mapping": map[string]any{"old": "old", "public-new": "new", "public-old": "old"},
		},
	}
	repo := &upstreamModelMappingRepoStub{account: account}
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)),
	}}
	svc := &AccountTestService{
		accountRepo: repo, httpUpstream: upstream, cfg: upstreamModelSyncTestConfig(),
		modelMetadataRegistry:   map[string]modelsDevProvider{"test": {API: "https://provider.example/v1"}},
		modelMetadataRegistryAt: time.Now(),
	}
	return svc, repo, upstream
}

func TestApplyUpstreamModelsReplacesStaleModelsAndPreservesLiveRedirects(t *testing.T) {
	svc, repo, upstream := modelMappingSyncFixture(http.StatusOK, `{"data":[{"id":"new"}]}`)
	catalog, err := svc.SyncUpstreamModelCatalogWithOptions(context.Background(), repo.account, UpstreamModelSyncOptions{Apply: true})
	require.NoError(t, err)
	require.True(t, catalog.Applied)
	require.True(t, catalog.Changed)
	require.Equal(t, "upstream", catalog.DiscoverySource)
	require.Equal(t, map[string]string{"new": "new", "public-new": "new"}, repo.mapping)
	require.Equal(t, 0, repo.claimCalls, "explicit apply is not subject to the automatic interval")
	require.Len(t, upstream.requests, 1, "model sync must not send a generation/probe request")
	require.Equal(t, "/v1/models", upstream.requests[0].URL.Path)
}

func TestAutomaticUpstreamModelsFailureConsumesRefreshWindow(t *testing.T) {
	svc, repo, upstream := modelMappingSyncFixture(http.StatusBadGateway, `{"error":"upstream failed"}`)
	options := UpstreamModelSyncOptions{Apply: true, Automatic: true}
	_, err := svc.SyncUpstreamModelCatalogWithOptions(context.Background(), repo.account, options)
	require.Error(t, err)
	catalog, err := svc.SyncUpstreamModelCatalogWithOptions(context.Background(), repo.account, options)
	require.NoError(t, err)
	require.Equal(t, "throttled", catalog.Skipped)
	require.NotNil(t, catalog.NextSyncAt)
	require.WithinDuration(t, repo.next, *catalog.NextSyncAt, time.Second)
	require.Len(t, upstream.requests, 1, "the next page poll must not retry a failed upstream")
	require.Zero(t, repo.applyCalls)
}

func TestApplyUpstreamModelsDoesNotTrustConfiguredFallbackOrEmptyList(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"unsupported_list", http.StatusNotFound, `{"error":"missing list endpoint"}`},
		{"empty_list", http.StatusOK, `{"data":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, _ := modelMappingSyncFixture(tc.status, tc.body)
			catalog, err := svc.SyncUpstreamModelCatalogWithOptions(context.Background(), repo.account, UpstreamModelSyncOptions{Apply: true})
			if tc.status == http.StatusNotFound {
				require.NoError(t, err)
				require.Equal(t, "configured_fallback", catalog.DiscoverySource)
				require.Equal(t, "unverified_catalog", catalog.Skipped)
			} else {
				require.Error(t, err)
			}
			require.Zero(t, repo.applyCalls)
			require.Nil(t, repo.mapping)
		})
	}
}

func TestApplyUpstreamModelsSkipsConcurrentAccountChange(t *testing.T) {
	svc, repo, _ := modelMappingSyncFixture(http.StatusOK, `{"data":[{"id":"new"}]}`)
	repo.changed = true
	catalog, err := svc.SyncUpstreamModelCatalogWithOptions(context.Background(), repo.account, UpstreamModelSyncOptions{Apply: true})
	require.NoError(t, err)
	require.False(t, catalog.Applied)
	require.False(t, catalog.Changed)
	require.Equal(t, "account_changed", catalog.Skipped)
	require.Nil(t, repo.mapping)
}

func TestApplyUpstreamModelsDoesNotApplyWildcardOnlyCatalog(t *testing.T) {
	svc, repo, _ := modelMappingSyncFixture(http.StatusOK, `{"data":[{"id":"*"}]}`)
	catalog, err := svc.SyncUpstreamModelCatalogWithOptions(context.Background(), repo.account, UpstreamModelSyncOptions{Apply: true})
	require.NoError(t, err)
	require.False(t, catalog.Applied)
	require.Equal(t, "empty", catalog.Skipped)
	require.Zero(t, repo.applyCalls)
}

func TestAutomaticUpstreamModelsPreservesShadowAndAliasPolicies(t *testing.T) {
	for _, policy := range []string{"shadow", "aliases", "inactive", "observer"} {
		t.Run(policy, func(t *testing.T) {
			svc, repo, upstream := modelMappingSyncFixture(http.StatusOK, `{"data":[{"id":"new"}]}`)
			ctx := context.Background()
			switch policy {
			case "shadow":
				parent := int64(10)
				repo.account.ParentAccountID = &parent
			case "aliases":
				repo.account.Type = AccountTypeOAuth
				repo.account.Credentials[OpenAIModelMappingModeKey] = "aliases"
			case "inactive":
				repo.account.Schedulable = false
			case "observer":
				ctx = WithObserverScope(ctx, []int64{1})
			}
			catalog, err := svc.SyncUpstreamModelCatalogWithOptions(ctx, repo.account, UpstreamModelSyncOptions{Apply: true, Automatic: true})
			if policy == "observer" {
				require.ErrorIs(t, err, ErrObserverScope)
			} else {
				require.NoError(t, err)
				require.NotEmpty(t, catalog.Skipped)
			}
			require.Empty(t, upstream.requests)
			require.Zero(t, repo.claimCalls)
		})
	}
}

func TestReconciledUpstreamModelsDoesNotRetainChainedOrWildcardIdentityTargets(t *testing.T) {
	existing := map[string]string{
		"new": "new", "old": "old", "gpt-*": "gpt-*",
		"alias": "new", "chain": "alias", "alias-*": "new", "stale": "old",
	}
	for i := 0; i < 20; i++ {
		mapping := reconciledUpstreamModelMapping(existing, []string{"new", "next"})
		require.Equal(t, map[string]string{"new": "new", "next": "next", "alias": "new", "alias-*": "new"}, mapping)
	}
}

func TestOAuthDegradationNativeAutomaticModelSync(t *testing.T) {
	for _, withHistory := range []bool{false, true} {
		t.Run(fmt.Sprintf("history-%v", withHistory), func(t *testing.T) {
			svc, repo, upstream := modelMappingSyncFixture(http.StatusOK, `{"models":[{"slug":"gpt-6-luna"},{"slug":"gpt-6-astra"}]}`)
			repo.account.Type = AccountTypeOAuth
			repo.account.Credentials["access_token"] = "test-oauth-token"
			repo.account.Credentials[OpenAIModelMappingModeKey] = "whitelist"
			repo.account.Credentials["model_mapping"] = map[string]any{"gpt-6-luna": "gpt-6-luna"}
			repo.account.Extra = map[string]any{}
			if withHistory {
				repo.account.Extra[OAuthDegradationActionExtraKey] = map[string]any{"native_controls": true, "models": []string{"gpt-6-luna"}}
			}
			catalog, err := svc.SyncUpstreamModelCatalogWithOptions(context.Background(), repo.account, UpstreamModelSyncOptions{Apply: true, Automatic: true})
			require.NoError(t, err)
			require.Equal(t, "account_policy", catalog.Skipped)
			require.False(t, catalog.Applied)
			require.Empty(t, upstream.requests, "automatic refresh cannot expand a native whitelist")
			require.Zero(t, repo.claimCalls)
			require.Zero(t, repo.applyCalls)

			catalog, err = svc.SyncUpstreamModelCatalogWithOptions(context.Background(), repo.account, UpstreamModelSyncOptions{Apply: true})
			require.NoError(t, err)
			require.True(t, catalog.Applied, "an explicit administrator sync can restore models without erasing historical action evidence")
			require.Equal(t, map[string]string{"gpt-6-luna": "gpt-6-luna", "gpt-6-astra": "gpt-6-astra"}, repo.mapping)
			require.Equal(t, 1, repo.applyCalls)
		})
	}
}

func TestAutomaticModelSyncHonorsExplicitDisable(t *testing.T) {
	svc, repo, upstream := modelMappingSyncFixture(http.StatusOK, `{"data":[{"id":"new"}]}`)
	repo.account.Extra = map[string]any{ModelWhitelistAutoSyncExtraKey: map[string]any{"enabled": false}}
	catalog, err := svc.SyncUpstreamModelCatalogWithOptions(t.Context(), repo.account, UpstreamModelSyncOptions{Apply: true, Automatic: true})
	require.NoError(t, err)
	require.Equal(t, "disabled", catalog.Skipped)
	require.Zero(t, repo.claimCalls)
	require.Zero(t, repo.applyCalls)
	require.Empty(t, upstream.requests)
	catalog, err = svc.SyncUpstreamModelCatalogWithOptions(t.Context(), repo.account, UpstreamModelSyncOptions{Apply: true, WhitelistOnly: true})
	require.NoError(t, err)
	require.True(t, catalog.Applied, "explicit manual application remains available")
}

func TestModelSyncCreateProtectsManualWhitelistAndHonorsOptIn(t *testing.T) {
	credentials := map[string]any{"model_mapping": map[string]any{"selected": "selected"}}
	account := &Account{Extra: applyDefaultModelWhitelistAutoSyncOnCreate(AccountTypeAPIKey, credentials, nil)}
	require.False(t, account.ModelWhitelistAutoSyncEnabled())
	optIn := map[string]any{ModelWhitelistAutoSyncExtraKey: map[string]any{"enabled": true}}
	account.Extra = applyDefaultModelWhitelistAutoSyncOnCreate(AccountTypeAPIKey, credentials, optIn)
	require.True(t, account.ModelWhitelistAutoSyncEnabled())
	require.True(t, (&Account{}).ModelWhitelistAutoSyncEnabled())
	require.Error(t, ValidateModelWhitelistAutoSyncExtra(map[string]any{ModelWhitelistAutoSyncExtraKey: map[string]any{"enabled": "false"}}))
}

func TestAutomaticModelSyncRejectsPartialCatalog(t *testing.T) {
	svc, repo, _ := modelMappingSyncFixture(http.StatusOK, `{"data":[{"id":"new"}],"has_more":true}`)
	catalog, err := svc.SyncUpstreamModelCatalogWithOptions(t.Context(), repo.account, UpstreamModelSyncOptions{Apply: true, Automatic: true})
	require.NoError(t, err)
	require.Equal(t, "unverified_catalog", catalog.Skipped)
	require.Zero(t, repo.applyCalls)
}

func TestAutomaticModelSyncDistinguishesEmptyFromInvalidCatalog(t *testing.T) {
	for _, body := range []string{`{"data":[]}`, `{}`, `{"data":[{"unknown":"value"}]}`} {
		svc, repo, _ := modelMappingSyncFixture(http.StatusOK, body)
		catalog, err := svc.SyncUpstreamModelCatalogWithOptions(t.Context(), repo.account, UpstreamModelSyncOptions{Apply: true, Automatic: true})
		if body == `{"data":[]}` {
			require.NoError(t, err)
			require.Equal(t, "empty", catalog.Skipped)
		} else {
			require.Error(t, err)
		}
		require.Zero(t, repo.applyCalls)
	}
}

type modelSyncMaintenanceRepo struct {
	*upstreamModelMappingRepoStub
	required  bool
	proxy     string
	err       error
	calls     int
	onResolve func(int)
}

func (r *modelSyncMaintenanceRepo) ResolveOAuthMaintenanceProxy(context.Context, *Account) (string, bool, error) {
	r.calls++
	if r.onResolve != nil {
		r.onResolve(r.calls)
	}
	return r.proxy, r.required, r.err
}
func TestModelSyncHonorsPersistedMaintenanceProxy(t *testing.T) {
	for _, entry := range []struct {
		name    string
		options UpstreamModelSyncOptions
	}{
		{"automatic", UpstreamModelSyncOptions{Apply: true, Automatic: true}},
		{"manual", UpstreamModelSyncOptions{Apply: true}},
		{"whitelist_only", UpstreamModelSyncOptions{Apply: true, WhitelistOnly: true}},
		{"discovery", UpstreamModelSyncOptions{}},
	} {
		for _, mode := range []string{"required", "missing", "resolver_failure", "bps_conflict", "marked_during_fetch", "cancelled", "ordinary"} {
			t.Run(entry.name+"/"+mode, func(t *testing.T) {
				svc, repo, upstream := modelMappingSyncFixture(http.StatusOK, `{"data":[{"id":"new"}]}`)
				account := repo.account
				account.Type = AccountTypeOAuth
				account.Credentials["access_token"] = "fixture-token"
				protected := &modelSyncMaintenanceRepo{upstreamModelMappingRepoStub: repo, required: true, proxy: "http://proxy.example:8080"}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if mode == "missing" {
					protected.proxy = ""
				}
				if mode == "resolver_failure" {
					protected.err = fmt.Errorf("policy unavailable")
				}
				if mode == "bps_conflict" {
					account.Extra = map[string]any{"openai_excel_bps": true}
				}
				if mode == "ordinary" {
					protected.required = false
					protected.proxy = ""
				}
				if mode == "marked_during_fetch" {
					protected.required = false
					protected.onResolve = func(calls int) {
						if calls >= 3 {
							protected.required = true
							protected.err = ErrOAuthInitialProxyUnavailable
						}
					}
				}
				if mode == "cancelled" {
					cancel()
				}
				svc.accountRepo = protected
				_, err := svc.SyncUpstreamModelCatalogWithOptions(ctx, account, entry.options)
				if mode != "required" && mode != "ordinary" {
					require.Error(t, err)
					require.Empty(t, upstream.requests)
					require.Zero(t, repo.applyCalls)
					return
				}
				require.NoError(t, err)
				if mode == "required" {
					require.Equal(t, "http://proxy.example:8080", upstream.lastProxyURL)
				} else {
					require.Empty(t, upstream.lastProxyURL)
				}
				require.GreaterOrEqual(t, protected.calls, 3, "entry policy must be rechecked at final transport")
			})
		}
	}
}
func TestModelSyncMissingMaintenanceCapabilityFailsClosedWhenRequired(t *testing.T) {
	svc, repo, upstream := modelMappingSyncFixture(http.StatusOK, `{"data":[{"id":"new"}]}`)
	repo.account.Type = AccountTypeOAuth
	repo.account.Extra = map[string]any{OAuthInitialProxyRequiredExtraKey: true}
	_, _, err := svc.modelCatalogMaintenanceProxy(t.Context(), repo.account)
	require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable)
	require.Empty(t, upstream.requests)
}

func TestNativeCNSharedKeyCatalogKeepsPlatformMappingsIsolated(t *testing.T) {
	for _, tc := range []struct{ platform, model string }{
		{PlatformMiMo, "mimo-v2.6-pro"}, {PlatformDoubao, "doubao-seed-2.1-pro"}, {PlatformHunyuan, "Hy4"},
	} {
		for _, apply := range []bool{false, true} {
			svc, repo, upstream := modelMappingSyncFixture(http.StatusOK, `{"data":[{"id":"mimo-v2.6-pro"},{"id":"doubao-seed-2.1-pro"},{"id":"Hy4"},{"id":"gpt-unrelated"}]}`)
			repo.account.Platform = tc.platform
			repo.account.Credentials["model_mapping"] = map[string]any{tc.model: tc.model, "publicAlias": tc.model}
			catalog, err := svc.SyncUpstreamModelCatalogWithOptions(context.Background(), repo.account, UpstreamModelSyncOptions{Apply: apply, WhitelistOnly: apply})
			require.NoError(t, err)
			require.Equal(t, []string{tc.model}, catalog.Models)
			if apply {
				require.Equal(t, map[string]string{tc.model: tc.model, "publicAlias": tc.model}, repo.mapping)
			}
			require.Len(t, upstream.requests, 1)
			require.Equal(t, http.MethodGet, upstream.requests[0].Method)
			require.Equal(t, "/v1/models", upstream.requests[0].URL.Path)
		}
	}
}
