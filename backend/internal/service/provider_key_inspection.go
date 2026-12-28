package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

const (
	ProviderSiteSub2API = "sub2api"
	ProviderSiteNewAPI  = "newapi"
	ProviderSiteOther   = "other"

	ProviderProbeKeyRejected    = "key_rejected"
	ProviderProbeUnreachable    = "unreachable"
	ProviderProbeAddressBlocked = "address_blocked"
	ProviderProbeUnsupported    = "unsupported"
	ProviderProbeBadReply       = "bad_reply"
	ProviderProbeWalletHidden   = "wallet_hidden"

	ProviderBalanceWallet       = "wallet"
	ProviderBalanceSubscription = "subscription"
	ProviderBalanceKey          = "key"

	providerProbeCatalogueMaxBytes = 256 * 1024
	providerProbeMaxModels         = 500
	providerProbePublicTimeout     = 4 * time.Second
)

// ProviderSiteRoot matches stored account and upstream addresses without
// performing a network request. The request path separately applies the
// upstream address policy before sending anything.
func ProviderSiteRoot(raw string) (string, error) {
	if len(raw) > 2048 || strings.ContainsAny(raw, "?#") {
		return "", ErrMatureProviderValidation
	}
	root, err := CanonicalNewAPISite(raw)
	if err != nil {
		return "", ErrMatureProviderValidation
	}
	return root, nil
}

// ProviderAccountSiteRoot uses the saved Chat Completions URL for adaptive
// accounts. An official endpoint inferred from account defaults is not a
// saved address and cannot become the destination of an upstream probe.
func ProviderAccountSiteRoot(account *Account) (string, error) {
	if account == nil || (account.Type != AccountTypeAPIKey && account.Type != AccountTypeGateway) {
		return "", ErrMatureProviderValidation
	}
	baseURL := account.GetCredential("base_url")
	protocol := strings.TrimSpace(account.GetCredential("api_protocol"))
	if profile := account.providerProfile(); protocol == "" && profile != nil {
		protocol = profile.DefaultAPIProtocol
	}
	if protocol == APIProtocolAdaptive && account.RoutesProtocolByInbound() {
		if bases, ok := account.Credentials["api_base_urls"].(map[string]any); ok {
			if chat, ok := bases[APIProtocolChatCompletions].(string); ok && strings.TrimSpace(chat) != "" {
				baseURL = chat
			}
		}
	}
	return ProviderSiteRoot(baseURL)
}

func ProviderAccountUsesOfficialSite(account *Account) bool {
	root, err := ProviderAccountSiteRoot(account)
	if err != nil || upstreamBillingProbeTargetIsOfficialAPI(root) {
		return true
	}
	_, official := providerAccountOfficialSiteRoots[root]
	return official
}

var providerAccountOfficialSiteRoots = func() map[string]struct{} {
	roots := make(map[string]struct{})
	for _, profile := range providerProfiles {
		for _, endpoints := range profile.Modes {
			for _, baseURL := range endpoints.BaseURLs {
				if root, err := ProviderSiteRoot(baseURL); err == nil {
					roots[root] = struct{}{}
				}
			}
		}
	}
	return roots
}()

func ProviderObservationDigest(key, root string) string {
	digest := sha256.Sum256([]byte(key + "\n" + root))
	return hex.EncodeToString(digest[:])
}

func ProviderAccountKeyDigest(account *Account) string {
	root, err := ProviderAccountSiteRoot(account)
	if err != nil {
		return ""
	}
	key := account.GetCredential("api_key")
	if key == "" {
		return ""
	}
	return ProviderObservationDigest(key, root)
}

type ProviderKeyGroup struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Platform    string   `json:"platform,omitempty"`
	Rate        *float64 `json:"rate,omitempty"`
}

type ProviderSiteInspection struct {
	BaseURL       string             `json:"-"`
	SiteType      string             `json:"site_type"`
	Groups        []ProviderKeyGroup `json:"groups"`
	PricingPublic bool               `json:"pricing_public"`
	FailureReason string             `json:"failure_reason,omitempty"`
	wallet        newAPIWalletSettings
}

type ProviderKeyProbeInput struct {
	APIKey        string
	ChosenGroup   string
	ChosenRate    *float64
	IncludeModels bool
}

type ProviderKeyObservation struct {
	SiteType           string             `json:"site_type"`
	Group              string             `json:"group,omitempty"`
	Groups             []ProviderKeyGroup `json:"groups,omitempty"`
	BaseRate           *float64           `json:"base_rate,omitempty"`
	Rate               *float64           `json:"rate,omitempty"`
	PeakRateEnabled    bool               `json:"peak_rate_enabled,omitempty"`
	PeakStart          string             `json:"peak_start,omitempty"`
	PeakEnd            string             `json:"peak_end,omitempty"`
	Timezone           string             `json:"timezone,omitempty"`
	PeakRateMultiplier *float64           `json:"peak_rate_multiplier,omitempty"`
	Balance            *float64           `json:"balance,omitempty"`
	BalanceScope       string             `json:"balance_scope,omitempty"`
	Currency           string             `json:"currency,omitempty"`
	Unlimited          bool               `json:"unlimited,omitempty"`
	TodaySpend         *float64           `json:"today_spend,omitempty"`
	TotalSpend         *float64           `json:"total_spend,omitempty"`
	CheckedAt          time.Time          `json:"checked_at"`
	FailureReason      string             `json:"failure_reason,omitempty"`
	Models             []string           `json:"models,omitempty"`
	SuggestedPlatform  string             `json:"suggested_platform,omitempty"`
	KeyDigest          string             `json:"-"`
}

func MarshalProviderKeyObservation(observation ProviderKeyObservation) ([]byte, error) {
	return json.Marshal(struct {
		ProviderKeyObservation
		KeyDigest string `json:"key_digest"`
	}{observation, observation.KeyDigest})
}

func UnmarshalProviderKeyObservation(data []byte) (ProviderKeyObservation, error) {
	var stored struct {
		ProviderKeyObservation
		KeyDigest string `json:"key_digest"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return ProviderKeyObservation{}, err
	}
	stored.ProviderKeyObservation.KeyDigest = stored.KeyDigest
	return stored.ProviderKeyObservation, nil
}

// EffectiveRateAt updates the displayed rate from the recorded peak schedule.
func (o ProviderKeyObservation) EffectiveRateAt(now time.Time) *float64 {
	if o.BaseRate == nil || !o.PeakRateEnabled {
		return o.BaseRate
	}
	if o.PeakRateMultiplier == nil {
		return nil
	}
	data := map[string]any{
		"billing_scope": "token", "resolved_rate_multiplier": *o.BaseRate,
		"peak_rate_enabled": true, "peak_start": o.PeakStart, "peak_end": o.PeakEnd,
		"timezone": o.Timezone, "peak_rate_multiplier": *o.PeakRateMultiplier,
	}
	if rate, ok := upstreamBillingRateAt(data, now); ok {
		return &rate
	}
	return nil
}

// InspectProviderSite calls only public endpoints and sends no credentials.
func (s *UpstreamBillingProbeService) InspectProviderSite(ctx context.Context, baseURL string) ProviderSiteInspection {
	return s.inspectProviderSite(ctx, baseURL, &Account{}, upstreamBillingProbeTarget{})
}

// InspectProviderSiteForAccount reaches the same public endpoints through a
// saved account's proxy when an upstream is not directly reachable.
func (s *UpstreamBillingProbeService) InspectProviderSiteForAccount(ctx context.Context, baseURL string, account *Account) ProviderSiteInspection {
	root, err := ProviderAccountSiteRoot(account)
	if err != nil || root != baseURL {
		return ProviderSiteInspection{SiteType: ProviderSiteOther, FailureReason: ProviderProbeAddressBlocked}
	}
	if account.ProxyID == nil || account.Proxy == nil || account.Proxy.ID != *account.ProxyID {
		return ProviderSiteInspection{BaseURL: root, SiteType: ProviderSiteOther, FailureReason: ProviderProbeUnreachable}
	}
	return s.inspectProviderSite(ctx, root, account, upstreamBillingProbeTarget{proxyURL: account.Proxy.URL()})
}

func (s *UpstreamBillingProbeService) inspectProviderSite(ctx context.Context, baseURL string, account *Account, target upstreamBillingProbeTarget) ProviderSiteInspection {
	site := ProviderSiteInspection{SiteType: ProviderSiteOther, Groups: []ProviderKeyGroup{}}
	root, err := ProviderSiteRoot(baseURL)
	if err != nil {
		site.FailureReason = ProviderProbeAddressBlocked
		return site
	}
	site.BaseURL = root
	validated, reason := s.validateProviderProbeAddress(root)
	if reason != "" {
		site.FailureReason = reason
		return site
	}
	status := s.fetchUpstreamProbeBody(ctx, account, target, validated+"/api/status", providerProbeCatalogueMaxBytes, providerProbePublicTimeout)
	var newAPIStatus struct {
		Success bool                 `json:"success"`
		Data    newAPIWalletSettings `json:"data"`
	}
	if providerProbeFailure(status) == "" && json.Unmarshal(status.body, &newAPIStatus) == nil && newAPIStatus.Success &&
		newAPIStatus.Data.QuotaPerUnit != nil && *newAPIStatus.Data.QuotaPerUnit > 0 {
		site.SiteType = ProviderSiteNewAPI
		site.wallet = newAPIStatus.Data
		site.Groups, site.PricingPublic = s.inspectProviderPricing(ctx, account, target, validated)
		return site
	}
	settings := s.fetchUpstreamProbeBody(ctx, account, target, validated+"/api/v1/settings/public", providerProbeCatalogueMaxBytes, providerProbePublicTimeout)
	var sub2APISettings struct {
		Code *int `json:"code"`
		Data struct {
			Name          *string `json:"site_name"`
			Registrations *bool   `json:"registration_enabled"`
		} `json:"data"`
	}
	if providerProbeFailure(settings) == "" && json.Unmarshal(settings.body, &sub2APISettings) == nil &&
		sub2APISettings.Code != nil && *sub2APISettings.Code == 0 && sub2APISettings.Data.Name != nil && sub2APISettings.Data.Registrations != nil {
		site.SiteType = ProviderSiteSub2API
		return site
	}
	switch {
	case status.addressBlocked || settings.addressBlocked:
		site.FailureReason = ProviderProbeAddressBlocked
	case providerProbeFailure(status) == ProviderProbeUnreachable && providerProbeFailure(settings) == ProviderProbeUnreachable:
		site.FailureReason = ProviderProbeUnreachable
	}
	return site
}

func (s *UpstreamBillingProbeService) validateProviderProbeAddress(root string) (string, string) {
	if s == nil || s.accountTestService == nil || s.accountTestService.httpUpstream == nil {
		return "", ProviderProbeUnreachable
	}
	if _, err := s.accountTestService.validateUpstreamBaseURL(root); err != nil {
		return "", ProviderProbeAddressBlocked
	}
	// Preserve an escaped tenant path. The validator enforces the address
	// policy, but its normalized display value may decode path separators.
	return root, ""
}

func (s *UpstreamBillingProbeService) fetchProviderProbeEndpoint(ctx context.Context, account *Account, target upstreamBillingProbeTarget, endpoint string) upstreamBillingProbeHTTPResult {
	return s.fetchUpstreamProbeBody(ctx, account, target, endpoint, providerProbeCatalogueMaxBytes, upstreamBillingProbeRequestTimeout)
}

func (s *UpstreamBillingProbeService) inspectProviderPricing(ctx context.Context, account *Account, target upstreamBillingProbeTarget, root string) ([]ProviderKeyGroup, bool) {
	result := s.fetchUpstreamProbeBody(ctx, account, target, root+"/api/pricing", providerProbeCatalogueMaxBytes, providerProbePublicTimeout)
	var pricing struct {
		Ratios map[string]float64 `json:"group_ratio"`
		Groups map[string]string  `json:"usable_group"`
	}
	if providerProbeFailure(result) != "" || json.Unmarshal(result.body, &pricing) != nil || pricing.Ratios == nil {
		return []ProviderKeyGroup{}, false
	}
	groups := make([]ProviderKeyGroup, 0, len(pricing.Ratios))
	for name, ratio := range pricing.Ratios {
		cleanName := providerProbeText(name, "", 100)
		if cleanName == "" || ratio < 0 || ratio > 1e9 {
			continue
		}
		groups = append(groups, ProviderKeyGroup{Name: cleanName, Description: providerProbeText(pricing.Groups[name], "", 256), Rate: &ratio})
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return groups, true
}

// InspectProviderKey accepts either a newly entered key or a saved account.
// For saved accounts the request URL, key and proxy all come from that account.
func (s *UpstreamBillingProbeService) InspectProviderKey(ctx context.Context, site ProviderSiteInspection, account *Account, input ProviderKeyProbeInput) ProviderKeyObservation {
	ctx = withoutHeaderOverrideRequestScope(ctx)
	observation := ProviderKeyObservation{SiteType: site.SiteType, CheckedAt: s.currentTime().UTC()}
	root := site.BaseURL
	target := upstreamBillingProbeTarget{apiKey: strings.TrimSpace(input.APIKey)}
	if account == nil {
		account = &Account{}
	} else {
		var err error
		root, err = ProviderAccountSiteRoot(account)
		if err != nil || root != site.BaseURL {
			observation.FailureReason = ProviderProbeAddressBlocked
			return observation
		}
		target.apiKey = account.GetCredential("api_key")
		if account.ProxyID != nil {
			if account.Proxy == nil || account.Proxy.ID != *account.ProxyID {
				observation.FailureReason = ProviderProbeUnreachable
				return observation
			}
			target.proxyURL = account.Proxy.URL()
		}
	}
	if target.apiKey == "" || len(target.apiKey) > 4096 || strings.IndexFunc(target.apiKey, unicode.IsControl) >= 0 {
		observation.FailureReason = ProviderProbeKeyRejected
		return observation
	}
	observation.KeyDigest = ProviderObservationDigest(target.apiKey, root)
	if site.FailureReason == ProviderProbeAddressBlocked {
		observation.FailureReason = ProviderProbeAddressBlocked
		return providerObservationWithManualChoice(observation, input, target.apiKey)
	}
	validated, reason := s.validateProviderProbeAddress(root)
	if reason != "" {
		observation.FailureReason = reason
		return providerObservationWithManualChoice(observation, input, target.apiKey)
	}
	switch site.SiteType {
	case ProviderSiteSub2API:
		s.inspectSub2APIProviderKey(ctx, account, target, validated, &observation)
	case ProviderSiteNewAPI:
		s.inspectNewAPIProviderKey(ctx, site, account, target, validated, input, &observation)
	default:
		observation.FailureReason = ProviderProbeUnsupported
	}
	// During a public endpoint outage, try the saved account once before the
	// caller decides whether to stop refreshing the rest of the upstream.
	if input.IncludeModels || (site.SiteType == ProviderSiteOther && site.FailureReason == ProviderProbeUnreachable) {
		models, failed := s.inspectProviderModels(ctx, account, target, validated)
		observation.Models = models[:min(len(models), providerProbeMaxModels)]
		if site.SiteType == ProviderSiteOther && failed != "" {
			observation.FailureReason = failed
		}
		if observation.SuggestedPlatform == "" {
			observation.SuggestedPlatform = providerPlatformFromModels(models)
		}
	}
	if input.IncludeModels && observation.SuggestedPlatform == "" && site.SiteType != ProviderSiteOther {
		observation.SuggestedPlatform = PlatformGateway
	}
	return providerObservationWithManualChoice(observation, input, target.apiKey)
}

func providerObservationWithManualChoice(observation ProviderKeyObservation, input ProviderKeyProbeInput, key string) ProviderKeyObservation {
	// New API already handles choices alongside its public pricing table.
	if observation.SiteType == ProviderSiteNewAPI || len(observation.Groups) > 0 {
		return observation
	}
	if observation.Group == "" {
		observation.Group = providerProbeText(input.ChosenGroup, key, 100)
	}
	if observation.BaseRate == nil && input.ChosenRate != nil && *input.ChosenRate >= 0 {
		observation.BaseRate = providerObservationNumber(*input.ChosenRate)
		observation.Rate = observation.BaseRate
	}
	return observation
}

func providerProbeFailure(result upstreamBillingProbeHTTPResult) string {
	switch {
	case result.addressBlocked:
		return ProviderProbeAddressBlocked
	case result.statusCode == http.StatusUnauthorized || result.statusCode == http.StatusForbidden:
		return ProviderProbeKeyRejected
	case result.statusCode == http.StatusNotFound || result.statusCode == http.StatusMethodNotAllowed:
		return ProviderProbeUnsupported
	case result.statusCode >= 500 || result.failure == "request_failed" || result.failure == "response_read_failed":
		return ProviderProbeUnreachable
	case result.failure != "" || result.statusCode < 200 || result.statusCode >= 300:
		return ProviderProbeBadReply
	default:
		return ""
	}
}

func providerProbeText(value, key string, maxRunes int) string {
	// New API may echo the token with its sk- prefix removed.
	key = newAPIKey(key)
	value = strings.TrimSpace(value)
	if key != "" && strings.Contains(value, key) {
		return ""
	}
	value = sanitizeUpstreamBalanceText(value, maxRunes)
	if key != "" && strings.Contains(value, key) {
		return ""
	}
	return value
}

func (s *UpstreamBillingProbeService) inspectProviderModels(ctx context.Context, account *Account, target upstreamBillingProbeTarget, root string) ([]string, string) {
	result := s.fetchProviderProbeEndpoint(ctx, account, target, root+"/v1/models")
	if reason := providerProbeFailure(result); reason != "" {
		return nil, reason
	}
	var data struct {
		Models []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(result.body, &data) != nil || data.Models == nil {
		return nil, ProviderProbeBadReply
	}
	models := make([]string, 0, len(data.Models))
	seen := make(map[string]bool, len(data.Models))
	for _, model := range data.Models {
		id := providerProbeText(model.ID, target.apiKey, 256)
		if id == "" || strings.IndexFunc(id, unicode.IsSpace) >= 0 || seen[id] {
			continue
		}
		seen[id] = true
		models = append(models, id)
	}
	return models, ""
}

func providerPlatformFromModels(models []string) string {
	platforms := make(map[string]int)
	for _, model := range models {
		if platform, ok := DetectModelPlatform(model); ok {
			platforms[platform]++
		}
	}
	for platform, count := range platforms {
		if 5*count >= 4*len(models) {
			return platform
		}
	}
	return ""
}

func providerObservationNumber(value float64) *float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 1e12 {
		return nil
	}
	return &value
}

func (s *UpstreamBillingProbeService) inspectSub2APIProviderKey(ctx context.Context, account *Account, target upstreamBillingProbeTarget, root string, observation *ProviderKeyObservation) {
	billing := s.fetchUpstreamProbeBody(ctx, account, target, root+"/v1/sub2api/billing?include=group", upstreamBillingProbeMaxBodyBytes, upstreamBillingProbeRequestTimeout)
	observation.FailureReason = providerProbeFailure(billing)
	if observation.FailureReason == "" {
		data, err := parseUpstreamBillingProbeResponse(billing.body)
		if err != nil {
			observation.FailureReason = ProviderProbeBadReply
		} else {
			applyProviderSub2APIRates(observation, data, billing.body, target.apiKey)
		}
	}
	if ctx.Err() != nil || (billing.failure == "request_failed" && !billing.timedOut) {
		return
	}
	usageURL := upstreamBalanceProbeEndpoint(root+upstreamBalanceProbePath, observation.CheckedAt)
	usage := s.fetchUpstreamProbeBody(ctx, account, target, usageURL, upstreamBalanceProbeMaxBodyBytes, upstreamBalanceProbeTimeout)
	if reason := providerProbeFailure(usage); reason != "" {
		observation.FailureReason = reason
		return
	}
	if reason := applyProviderSub2APIUsage(observation, usage.body); reason != "" {
		observation.FailureReason = reason
	}
}

func applyProviderSub2APIRates(observation *ProviderKeyObservation, data map[string]any, body []byte, key string) {
	if groups, ok := data["groups"].([]map[string]any); ok {
		var commonPlatform string
		for index, group := range groups {
			name, _ := group["group_name"].(string)
			platform, _ := group["platform"].(string)
			if !domain.IsConcretePlatform(platform) {
				platform = ""
			}
			if index == 0 {
				commonPlatform = platform
			} else if commonPlatform != platform {
				commonPlatform = ""
			}
			var rate *float64
			if value, ok := upstreamBillingRateAt(group, observation.CheckedAt); ok {
				rate = providerObservationNumber(value)
			}
			observation.Groups = append(observation.Groups, ProviderKeyGroup{Name: providerProbeText(name, key, 100), Platform: platform, Rate: rate})
		}
		observation.SuggestedPlatform = commonPlatform
		return
	}
	group := upstreamBillingGroupInfo(body)
	observation.Group = providerProbeText(group.Name, key, 100)
	if value, ok := resolveAccountExtraNumber(data, "resolved_rate_multiplier"); ok {
		observation.BaseRate = providerObservationNumber(value)
	}
	observation.PeakRateEnabled, _ = data["peak_rate_enabled"].(bool)
	observation.PeakStart, _ = data["peak_start"].(string)
	observation.PeakEnd, _ = data["peak_end"].(string)
	observation.Timezone, _ = data["timezone"].(string)
	if value, ok := resolveAccountExtraNumber(data, "peak_rate_multiplier"); ok {
		observation.PeakRateMultiplier = providerObservationNumber(value)
	}
	observation.Rate = observation.EffectiveRateAt(observation.CheckedAt)
	// The parser validates the schedule, but its text still comes from the
	// upstream. Keep the calculated rate when a field must be redacted.
	observation.PeakStart = providerProbeText(observation.PeakStart, key, 5)
	observation.PeakEnd = providerProbeText(observation.PeakEnd, key, 5)
	observation.Timezone = providerProbeText(observation.Timezone, key, 128)
	var platform struct {
		Platform      string `json:"platform"`
		GroupPlatform string `json:"group_platform"`
	}
	if json.Unmarshal(body, &platform) == nil {
		switch {
		case domain.IsConcretePlatform(platform.GroupPlatform):
			observation.SuggestedPlatform = platform.GroupPlatform
		case domain.IsConcretePlatform(platform.Platform):
			observation.SuggestedPlatform = platform.Platform
		}
	}
}

func applyProviderSub2APIUsage(observation *ProviderKeyObservation, body []byte) string {
	data, err := parseUpstreamBalanceResponse(body)
	if err != nil {
		return ProviderProbeBadReply
	}
	if valid, _ := data["is_valid"].(bool); !valid {
		return ProviderProbeKeyRejected
	}
	var details struct {
		Wallet *float64 `json:"wallet_balance"`
		Usage  struct {
			Today struct {
				Cost *float64 `json:"actual_cost"`
			} `json:"today"`
			Total struct {
				Cost *float64 `json:"actual_cost"`
			} `json:"total"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &details) == nil {
		if value, ok := finiteUpstreamBalanceNumber(details.Wallet); ok {
			data["wallet_balance"] = value
		}
		if value, ok := finiteUpstreamBalanceNumber(details.Usage.Today.Cost); ok {
			observation.TodaySpend = providerObservationNumber(value)
		}
		if value, ok := finiteUpstreamBalanceNumber(details.Usage.Total.Cost); ok {
			observation.TotalSpend = providerObservationNumber(value)
		}
	}
	observation.Currency = "USD"
	observation.Unlimited, _ = data["unlimited"].(bool)
	if value, ok := resolveAccountExtraNumber(data, "wallet_balance"); ok {
		observation.Balance, observation.BalanceScope = providerObservationNumber(value), ProviderBalanceWallet
	} else if value, ok := resolveAccountExtraNumber(data, "remaining"); ok {
		observation.Balance, observation.BalanceScope = providerObservationNumber(value), ProviderBalanceSubscription
		if data["mode"] == "quota_limited" {
			observation.BalanceScope = ProviderBalanceKey
		}
	}
	if observation.Balance == nil {
		return ProviderProbeWalletHidden
	}
	return ""
}

func (s *UpstreamBillingProbeService) inspectNewAPIProviderKey(ctx context.Context, site ProviderSiteInspection, account *Account, target upstreamBillingProbeTarget, root string, input ProviderKeyProbeInput, observation *ProviderKeyObservation) {
	group := input.ChosenGroup
	if s.newAPIRepo != nil && account.ID > 0 {
		if binding, err := s.newAPIRepo.GetBinding(ctx, account.ID); err == nil && binding != nil && binding.Fingerprint == NewAPIAccountFingerprint(account) {
			group = binding.Group
		}
	}
	observation.Group = providerProbeText(group, target.apiKey, 100)
	if site.PricingPublic {
		for _, entry := range site.Groups {
			if entry.Name == observation.Group {
				observation.BaseRate, observation.Rate = entry.Rate, entry.Rate
				break
			}
		}
	} else if input.ChosenRate != nil && *input.ChosenRate >= 0 {
		observation.BaseRate = providerObservationNumber(*input.ChosenRate)
		observation.Rate = observation.BaseRate
	}

	result := s.fetchProviderProbeEndpoint(ctx, account, target, root+"/api/usage/token/")
	observation.FailureReason = providerProbeFailure(result)
	if observation.FailureReason == ProviderProbeUnsupported ||
		(observation.FailureReason == "" && strings.HasPrefix(result.header.Get("Content-Type"), "text/html")) {
		s.inspectLegacyNewAPIProviderKey(ctx, account, target, root, site.wallet, observation)
		return
	}
	if observation.FailureReason != "" {
		return
	}
	var usage struct {
		Data struct {
			Object    string   `json:"object"`
			Available *float64 `json:"total_available"`
			Used      *float64 `json:"total_used"`
			Unlimited *bool    `json:"unlimited_quota"`
			UserQuota struct {
				Available *float64 `json:"total_available"`
			} `json:"user_quota"`
		} `json:"data"`
	}
	if json.Unmarshal(result.body, &usage) != nil || usage.Data.Object != "token_usage" || usage.Data.Unlimited == nil {
		observation.FailureReason = ProviderProbeBadReply
		return
	}
	observation.Unlimited = *usage.Data.Unlimited
	if usage.Data.UserQuota.Available == nil && observation.Unlimited {
		observation.FailureReason = ProviderProbeWalletHidden
	}
	if site.wallet.QuotaPerUnit == nil {
		if observation.FailureReason == "" {
			observation.FailureReason = ProviderProbeBadReply
		}
		return
	}
	quotaPerUnit := *site.wallet.QuotaPerUnit
	if usage.Data.Used != nil {
		observation.TotalSpend = providerObservationNumber(*usage.Data.Used / quotaPerUnit)
	}
	switch {
	case usage.Data.UserQuota.Available != nil:
		observation.setNewAPIBalance(*usage.Data.UserQuota.Available/quotaPerUnit, ProviderBalanceWallet, site.wallet, target.apiKey)
	case observation.Unlimited:
		return
	case usage.Data.Available != nil:
		observation.setNewAPIBalance(*usage.Data.Available/quotaPerUnit, ProviderBalanceKey, site.wallet, target.apiKey)
	default:
		observation.FailureReason = ProviderProbeBadReply
	}
}

func (s *UpstreamBillingProbeService) inspectLegacyNewAPIProviderKey(ctx context.Context, account *Account, target upstreamBillingProbeTarget, root string, wallet newAPIWalletSettings, observation *ProviderKeyObservation) {
	result := s.fetchProviderProbeEndpoint(ctx, account, target, root+"/v1/dashboard/billing/subscription")
	observation.FailureReason = providerProbeFailure(result)
	if observation.FailureReason != "" {
		return
	}
	var subscription struct {
		Limit *float64 `json:"hard_limit_usd"`
	}
	if json.Unmarshal(result.body, &subscription) != nil || subscription.Limit == nil || *subscription.Limit < 0 {
		observation.FailureReason = ProviderProbeBadReply
		return
	}
	if *subscription.Limit >= 100000000 {
		observation.Unlimited, observation.FailureReason = true, ProviderProbeWalletHidden
		return
	}
	result = s.fetchProviderProbeEndpoint(ctx, account, target, root+"/v1/dashboard/billing/usage")
	observation.FailureReason = providerProbeFailure(result)
	if observation.FailureReason != "" {
		return
	}
	var usage struct {
		Total *float64 `json:"total_usage"`
	}
	if json.Unmarshal(result.body, &usage) != nil || usage.Total == nil || *usage.Total < 0 {
		observation.FailureReason = ProviderProbeBadReply
		return
	}
	observation.TotalSpend = providerObservationNumber(*usage.Total / 100)
	observation.setNewAPIBalance(*subscription.Limit-*usage.Total/100, ProviderBalanceKey, wallet, target.apiKey)
}

func (o *ProviderKeyObservation) setNewAPIBalance(amount float64, scope string, settings newAPIWalletSettings, key string) {
	if providerObservationNumber(amount) == nil {
		o.FailureReason = ProviderProbeBadReply
		return
	}
	converted, currency, _ := settings.displayWallet(amount)
	if currency != "USD" && providerProbeText(currency, key, 32) != currency {
		converted, currency = amount, "USD"
	}
	o.Balance, o.BalanceScope, o.Currency = &converted, scope, currency
}
