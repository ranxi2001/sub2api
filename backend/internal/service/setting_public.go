package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"golang.org/x/net/http/httpguts"
)

func normalizeLoginAgreementMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "checkbox":
		return "checkbox"
	default:
		return defaultLoginAgreementMode
	}
}

func defaultLoginAgreementDocuments() []LoginAgreementDocument {
	return []LoginAgreementDocument{
		{
			ID:        "terms",
			Title:     "服务条款",
			ContentMD: "",
		},
		{
			ID:        "usage-policy",
			Title:     "使用政策",
			ContentMD: "",
		},
		{
			ID:        "supported-regions",
			Title:     "支持的国家和地区",
			ContentMD: "",
		},
		{
			ID:        "service-specific-terms",
			Title:     "服务特定条款",
			ContentMD: "",
		},
	}
}

func normalizeLoginAgreementDocumentID(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastSeparator := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			_, _ = b.WriteRune(r)
			lastSeparator = false
			continue
		}
		if r == '-' || r == '_' || r == ' ' || r == '.' || r == '/' {
			if !lastSeparator && b.Len() > 0 {
				if r == '_' {
					_, _ = b.WriteRune('_')
				} else {
					_, _ = b.WriteRune('-')
				}
				lastSeparator = true
			}
		}
	}
	return strings.Trim(b.String(), "-_")
}

func normalizeLoginAgreementDocuments(docs []LoginAgreementDocument) []LoginAgreementDocument {
	normalized := make([]LoginAgreementDocument, 0, len(docs))
	seen := make(map[string]int, len(docs))
	for i, doc := range docs {
		title := strings.TrimSpace(doc.Title)
		content := strings.TrimSpace(doc.ContentMD)
		if title == "" && content == "" {
			continue
		}
		id := normalizeLoginAgreementDocumentID(doc.ID)
		if id == "" {
			sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%s", i, title, content)))
			id = hex.EncodeToString(sum[:])[:12]
		}
		baseID := id
		for suffix := 2; seen[id] > 0; suffix++ {
			id = fmt.Sprintf("%s-%d", baseID, suffix)
		}
		seen[id]++
		normalized = append(normalized, LoginAgreementDocument{
			ID:        id,
			Title:     title,
			ContentMD: content,
		})
	}
	return normalized
}

func parseLoginAgreementDocuments(raw string) []LoginAgreementDocument {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultLoginAgreementDocuments()
	}
	var docs []LoginAgreementDocument
	if err := json.Unmarshal([]byte(raw), &docs); err != nil {
		return defaultLoginAgreementDocuments()
	}
	docs = normalizeLoginAgreementDocuments(docs)
	if len(docs) == 0 {
		return defaultLoginAgreementDocuments()
	}
	return docs
}

func marshalLoginAgreementDocuments(docs []LoginAgreementDocument) (string, error) {
	normalized := normalizeLoginAgreementDocuments(docs)
	if len(normalized) == 0 {
		normalized = defaultLoginAgreementDocuments()
	}
	b, err := json.Marshal(normalized)
	if err != nil {
		return "", fmt.Errorf("marshal login agreement documents: %w", err)
	}
	return string(b), nil
}

func buildLoginAgreementRevision(updatedAt string, docs []LoginAgreementDocument) string {
	normalized := normalizeLoginAgreementDocuments(docs)
	payload, err := json.Marshal(struct {
		UpdatedAt string                   `json:"updated_at"`
		Documents []LoginAgreementDocument `json:"documents"`
	}{
		UpdatedAt: strings.TrimSpace(updatedAt),
		Documents: normalized,
	})
	if err != nil {
		payload = []byte(strings.TrimSpace(updatedAt))
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])[:16]
}

// GetFrontendURL 获取前端基础URL（数据库优先，fallback 到配置文件）
func (s *SettingService) GetFrontendURL(ctx context.Context) string {
	if s == nil {
		return ""
	}
	if s.settingRepo != nil {
		val, err := s.settingRepo.GetValue(ctx, SettingKeyFrontendURL)
		if err == nil && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	if s.cfg != nil {
		return strings.TrimSpace(s.cfg.Server.FrontendURL)
	}
	return ""
}

// GetFrontendURLAllowlist 获取允许生成密码重置链接的前端基础URL白名单（数据库优先，未设置时 fallback 到配置文件）
func (s *SettingService) GetFrontendURLAllowlist(ctx context.Context) []string {
	if s == nil {
		return []string{}
	}
	if s.settingRepo != nil {
		val, err := s.settingRepo.GetValue(ctx, SettingKeyFrontendURLAllowlist)
		if err == nil && strings.TrimSpace(val) != "" {
			parsed, parseErr := parseFrontendURLAllowlistSetting(val)
			if parseErr != nil {
				slog.Warn("invalid persisted frontend_url_allowlist; ignoring persisted value", "error", parseErr)
				return []string{}
			}
			return parsed
		}
	}
	if s.cfg != nil && len(s.cfg.Server.FrontendURLAllowlist) > 0 {
		parsed, err := config.NormalizeFrontendURLAllowlist(s.cfg.Server.FrontendURLAllowlist)
		if err == nil {
			return parsed
		}
	}
	return []string{}
}

// ResolvePasswordResetFrontendURL resolves the password reset base URL for a request Origin.
// Only an exact origin match against the admin-configured allowlist selects an allowlist URL;
// all other requests silently fall back to the default frontend_url.
func (s *SettingService) ResolvePasswordResetFrontendURL(ctx context.Context, origin string) string {
	defaultURL := s.GetFrontendURL(ctx)
	if normalizeFrontendOrigin(origin, true) == "" {
		return strings.TrimRight(strings.TrimSpace(defaultURL), "/")
	}
	return ResolveFrontendBaseURL(origin, defaultURL, s.GetFrontendURLAllowlist(ctx))
}

// ResolveFrontendBaseURL selects a configured base URL from allowed when origin matches its
// canonical origin (scheme + host + normalized port) exactly. Otherwise returns defaultURL
// with trailing slashes removed. Never returns the raw origin string.
func ResolveFrontendBaseURL(origin, defaultURL string, allowed []string) string {
	fallback := strings.TrimRight(strings.TrimSpace(defaultURL), "/")
	if len(allowed) == 0 {
		return fallback
	}
	requestOrigin := normalizeFrontendOrigin(origin, true)
	if requestOrigin == "" {
		return fallback
	}
	for _, entry := range allowed {
		cleaned, err := config.ValidateFrontendBaseURL(entry)
		if err != nil {
			continue
		}
		if entryOrigin := normalizeFrontendOrigin(cleaned, false); entryOrigin != "" && entryOrigin == requestOrigin {
			return cleaned
		}
	}
	return fallback
}

// normalizeFrontendOrigin normalizes an http(s) URL or Origin header to canonical
// "scheme://host[:port]" form (lowercase scheme/host, default ports stripped, IPv6 bracketed).
// When requireEmptyPath is true, any non-empty path is rejected (strict Origin header validation).
func normalizeFrontendOrigin(raw string, requireEmptyPath bool) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "null") {
		return ""
	}
	if strings.ContainsAny(trimmed, " \t\r\n#") {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || !u.IsAbs() {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return ""
	}
	if requireEmptyPath && u.Path != "" {
		return ""
	}
	if u.Host == "" || strings.HasSuffix(u.Host, ":") || strings.ContainsAny(u.Host, "*%") || !httpguts.ValidHostHeader(u.Host) {
		return ""
	}
	hostname := strings.ToLower(u.Hostname())
	if hostname == "" {
		return ""
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return ""
		}
		if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
			port = ""
		}
	}
	var hostPort string
	if port != "" {
		hostPort = net.JoinHostPort(hostname, port)
	} else if strings.Contains(hostname, ":") {
		hostPort = "[" + hostname + "]"
	} else {
		hostPort = hostname
	}
	return scheme + "://" + hostPort
}

// GetPublicSettings 获取公开设置（无需登录）
func (s *SettingService) getBasePublicSettings(ctx context.Context) (*PublicSettings, error) {
	keys := []string{
		SettingKeyTeamsEnabled,
		"subsites_enabled",
		SettingKeyRegistrationEnabled,
		SettingKeyEmailVerifyEnabled,
		SettingKeyForceEmailOnThirdPartySignup,
		SettingKeyRegistrationEmailSuffixWhitelist,
		SettingKeyRegistrationEmailDomainQuotaEnabled,
		SettingKeyPromoCodeEnabled,
		SettingKeyPasswordResetEnabled,
		SettingKeyInvitationCodeEnabled,
		SettingKeyTotpEnabled,
		SettingKeyPasskeyEnabled,
		SettingKeyLoginAgreementEnabled,
		SettingKeyLoginAgreementMode,
		SettingKeyLoginAgreementUpdatedAt,
		SettingKeyLoginAgreementDocuments,
		SettingKeyTurnstileEnabled,
		SettingKeyTurnstileSiteKey,
		SettingKeyTencentCaptchaEnabled,
		SettingKeyTencentCaptchaAppID,
		SettingKeyTencentCaptchaRegion,
		SettingKeyAliyunCaptchaEnabled,
		SettingKeyAliyunCaptchaSceneID,
		SettingKeyAliyunCaptchaPrefix,
		SettingKeyAliyunCaptchaRegion,
		SettingKeyAPIKeyACLTrustForwardedIP,
		SettingKeySiteName,
		SettingKeySiteLogo,
		SettingKeySiteSubtitle,
		SettingKeyAPIBaseURL,
		SettingKeyContactInfo,
		SettingKeyDocURL,
		SettingKeyHomeContent,
		SettingKeyCompactHomeEnabled,
		SettingKeyHideCcsImportButton,
		SettingKeyPurchaseSubscriptionEnabled,
		SettingKeyPurchaseSubscriptionURL,
		SettingKeyTableDefaultPageSize,
		SettingKeyTablePageSizeOptions,
		SettingKeyCatfkEnabled,
		SettingKeyCatfkShopURL,
		SettingKeyCustomMenuItems,
		SettingKeyCustomEndpoints,
		SettingKeyLinuxDoConnectEnabled,
		SettingKeyDingTalkConnectEnabled,
		SettingKeyWeChatConnectEnabled,
		SettingKeyWeChatConnectAppID,
		SettingKeyWeChatConnectAppSecret,
		SettingKeyWeChatConnectOpenAppID,
		SettingKeyWeChatConnectOpenAppSecret,
		SettingKeyWeChatConnectMPAppID,
		SettingKeyWeChatConnectMPAppSecret,
		SettingKeyWeChatConnectMobileAppID,
		SettingKeyWeChatConnectMobileAppSecret,
		SettingKeyWeChatConnectOpenEnabled,
		SettingKeyWeChatConnectMPEnabled,
		SettingKeyWeChatConnectMobileEnabled,
		SettingKeyWeChatConnectMode,
		SettingKeyWeChatConnectScopes,
		SettingKeyWeChatConnectRedirectURL,
		SettingKeyWeChatConnectFrontendRedirectURL,
		SettingKeyBackendModeEnabled,
		SettingPaymentEnabled,
		SettingBalancePayDisabled,
		SettingKeyOIDCConnectEnabled,
		SettingKeyOIDCConnectProviderName,
		SettingKeyGitHubOAuthEnabled,
		SettingKeyGitHubOAuthClientID,
		SettingKeyGitHubOAuthClientSecret,
		SettingKeyGoogleOAuthEnabled,
		SettingKeyGoogleOAuthClientID,
		SettingKeyGoogleOAuthClientSecret,
		SettingKeyBalanceLowNotifyEnabled,
		SettingKeyBalanceLowNotifyThreshold,
		SettingKeyBalanceLowNotifyRechargeURL,
		SettingKeyAccountQuotaNotifyEnabled,
		SettingKeyChannelMonitorEnabled,
		SettingKeyExcelBPSEnabled,
		SettingKeyPrismBrowserEnabled,
		SettingKeyChannelMonitorMode,
		SettingKeyChannelMonitorDefaultIntervalSeconds,
		SettingKeyChannelMonitorHideThroughput,
		SettingKeyChannelMonitorShowQuota,
		SettingKeyChannelMonitorHideUserRanking,
		SettingKeyAvailableChannelsEnabled,
		SettingKeySidebarHiddenMenuItems,
		SettingKeyPelicanShowcaseEnabled,
		SettingKeySubscriptionEnabled,
		SettingKeyAPIKeyMultiGroupEnabled,
		SettingKeyPublicTransitEnabled,
		SettingKeyPublicTransitPageEnabled,
		SettingKeyModelPlazaEnabled,
		SettingKeyModelPlazaMode,
		SettingKeyModelPlazaRequireAuth,
		SettingKeyPluginManagementEnabled,
		SettingKeySupportTicketEnabled,
		SettingKeyLotteryEnabled,
		SettingKeyAffiliateEnabled,
		SettingKeyAgentResellerEnabled,
		SettingKeyRiskControlEnabled,
		SettingKeyAllowUserViewErrorRequests,
		SettingKeyUsageShowLongContextBadge,
		SettingKeyUsageShowCacheRate,
		SettingKeyUsageShowCacheRateToUsers,
		SettingKeyUsageShowUpstreamResponseModelToUsers,
	}
	keys = append(keys, siteThemeSettingKeys()...)

	keys = append(keys, qqConnectSettingKeys...)
	settings, err := s.settingRepo.GetMultiple(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("get public settings: %w", err)
	}

	linuxDoEnabled := false
	if raw, ok := settings[SettingKeyLinuxDoConnectEnabled]; ok {
		linuxDoEnabled = raw == "true"
	} else {
		linuxDoEnabled = s.cfg != nil && s.cfg.LinuxDo.Enabled
	}
	qq := s.qqConnectConfig(settings)
	dingTalkEnabled := false
	if raw, ok := settings[SettingKeyDingTalkConnectEnabled]; ok {
		dingTalkEnabled = raw == "true"
	} else {
		dingTalkEnabled = s.cfg != nil && s.cfg.DingTalk.Enabled
	}
	oidcEnabled := false
	if raw, ok := settings[SettingKeyOIDCConnectEnabled]; ok {
		oidcEnabled = raw == "true"
	} else {
		oidcEnabled = s.cfg != nil && s.cfg.OIDC.Enabled
	}
	oidcProviderName := strings.TrimSpace(settings[SettingKeyOIDCConnectProviderName])
	if oidcProviderName == "" && s.cfg != nil {
		oidcProviderName = strings.TrimSpace(s.cfg.OIDC.ProviderName)
	}
	if oidcProviderName == "" {
		oidcProviderName = "OIDC"
	}
	gitHubEnabled := s.emailOAuthPublicEnabled(settings, "github")
	googleEnabled := s.emailOAuthPublicEnabled(settings, "google")
	weChatEnabled, weChatOpenEnabled, weChatMPEnabled, weChatMobileEnabled := s.weChatOAuthCapabilitiesFromSettings(settings)

	// Password reset requires email verification to be enabled
	emailVerifyEnabled := settings[SettingKeyEmailVerifyEnabled] == "true"
	passwordResetEnabled := emailVerifyEnabled && settings[SettingKeyPasswordResetEnabled] == "true"
	registrationEmailSuffixWhitelist := ParseRegistrationEmailSuffixWhitelist(
		settings[SettingKeyRegistrationEmailSuffixWhitelist],
	)
	tableDefaultPageSize, tablePageSizeOptions := parseTablePreferences(
		settings[SettingKeyTableDefaultPageSize],
		settings[SettingKeyTablePageSizeOptions],
	)
	loginAgreementDocuments := parseLoginAgreementDocuments(settings[SettingKeyLoginAgreementDocuments])
	loginAgreementUpdatedAt := strings.TrimSpace(settings[SettingKeyLoginAgreementUpdatedAt])
	if loginAgreementUpdatedAt == "" {
		loginAgreementUpdatedAt = defaultLoginAgreementDate
	}

	var balanceLowNotifyThreshold float64
	if v, err := strconv.ParseFloat(settings[SettingKeyBalanceLowNotifyThreshold], 64); err == nil && v >= 0 {
		balanceLowNotifyThreshold = v
	}

	catfkShopURL := enabledCatfkShopURL(settings)
	return &PublicSettings{
		TeamsEnabled:                        settings[SettingKeyTeamsEnabled] == "true",
		SubsitesEnabled:                     settings["subsites_enabled"] == "true",
		RegistrationEnabled:                 settings[SettingKeyRegistrationEnabled] == "true",
		EmailVerifyEnabled:                  emailVerifyEnabled,
		ForceEmailOnThirdPartySignup:        settings[SettingKeyForceEmailOnThirdPartySignup] == "true",
		RegistrationEmailSuffixWhitelist:    registrationEmailSuffixWhitelist,
		RegistrationEmailDomainQuotaEnabled: settings[SettingKeyRegistrationEmailDomainQuotaEnabled] == "true",
		PromoCodeEnabled:                    settings[SettingKeyPromoCodeEnabled] != "false", // 默认启用
		PasswordResetEnabled:                passwordResetEnabled,
		InvitationCodeEnabled:               settings[SettingKeyInvitationCodeEnabled] == "true",
		TotpEnabled:                         settings[SettingKeyTotpEnabled] == "true",
		PasskeyEnabled:                      s.passkeyConfigured() && s.passkeySettingEnabled(settings),
		LoginAgreementEnabled:               settings[SettingKeyLoginAgreementEnabled] == "true" && len(loginAgreementDocuments) > 0,
		LoginAgreementMode:                  normalizeLoginAgreementMode(settings[SettingKeyLoginAgreementMode]),
		LoginAgreementUpdatedAt:             loginAgreementUpdatedAt,
		LoginAgreementRevision:              buildLoginAgreementRevision(loginAgreementUpdatedAt, loginAgreementDocuments),
		LoginAgreementDocuments:             loginAgreementDocuments,
		TurnstileEnabled:                    settings[SettingKeyTurnstileEnabled] == "true",
		TurnstileSiteKey:                    settings[SettingKeyTurnstileSiteKey],
		TencentCaptchaEnabled:               settings[SettingKeyTencentCaptchaEnabled] == "true",
		TencentCaptchaAppID:                 settings[SettingKeyTencentCaptchaAppID],
		TencentCaptchaRegion:                normalizeTencentCaptchaRegion(settings[SettingKeyTencentCaptchaRegion]),
		AliyunCaptchaEnabled:                settings[SettingKeyAliyunCaptchaEnabled] == "true",
		AliyunCaptchaSceneID:                settings[SettingKeyAliyunCaptchaSceneID],
		AliyunCaptchaPrefix:                 settings[SettingKeyAliyunCaptchaPrefix],
		AliyunCaptchaRegion:                 normalizeAliyunCaptchaRegion(settings[SettingKeyAliyunCaptchaRegion]),
		SiteName:                            s.getStringOrDefault(settings, SettingKeySiteName, "Sub2API"),
		SiteLogo:                            settings[SettingKeySiteLogo],
		SiteSubtitle:                        s.getStringOrDefault(settings, SettingKeySiteSubtitle, "Subscription to API Conversion Platform"),
		APIBaseURL:                          settings[SettingKeyAPIBaseURL],
		ContactInfo:                         settings[SettingKeyContactInfo],
		DocURL:                              settings[SettingKeyDocURL],
		HomeContent:                         settings[SettingKeyHomeContent],
		CompactHomeEnabled:                  settings[SettingKeyCompactHomeEnabled] == "true",
		HideCcsImportButton:                 settings[SettingKeyHideCcsImportButton] == "true",
		PurchaseSubscriptionEnabled:         settings[SettingKeyPurchaseSubscriptionEnabled] == "true",
		PurchaseSubscriptionURL:             strings.TrimSpace(settings[SettingKeyPurchaseSubscriptionURL]),
		TableDefaultPageSize:                tableDefaultPageSize,
		TablePageSizeOptions:                tablePageSizeOptions,
		CatfkEnabled:                        catfkShopURL != "",
		CustomMenuItems:                     settings[SettingKeyCustomMenuItems],
		CustomEndpoints:                     settings[SettingKeyCustomEndpoints],
		LinuxDoOAuthEnabled:                 linuxDoEnabled,
		QQOAuthEnabled:                      qq.Enabled && qq.Validate() == nil,
		DingTalkOAuthEnabled:                dingTalkEnabled,
		WeChatOAuthEnabled:                  weChatEnabled,
		WeChatOAuthOpenEnabled:              weChatOpenEnabled,
		WeChatOAuthMPEnabled:                weChatMPEnabled,
		WeChatOAuthMobileEnabled:            weChatMobileEnabled,
		BackendModeEnabled:                  settings[SettingKeyBackendModeEnabled] == "true",
		MCPEnabled:                          s.cfg != nil && s.cfg.MCP.Enabled(),
		PaymentEnabled:                      settings[SettingPaymentEnabled] == "true",
		PaymentBalanceDisabled:              settings[SettingBalancePayDisabled] == "true",
		OIDCOAuthEnabled:                    oidcEnabled,
		OIDCOAuthProviderName:               oidcProviderName,
		GitHubOAuthEnabled:                  gitHubEnabled,
		GoogleOAuthEnabled:                  googleEnabled,
		BalanceLowNotifyEnabled:             settings[SettingKeyBalanceLowNotifyEnabled] == "true",
		AccountQuotaNotifyEnabled:           settings[SettingKeyAccountQuotaNotifyEnabled] == "true",
		BalanceLowNotifyThreshold:           balanceLowNotifyThreshold,
		BalanceLowNotifyRechargeURL:         settings[SettingKeyBalanceLowNotifyRechargeURL],

		ChannelMonitorEnabled:                !isFalseSettingValue(settings[SettingKeyChannelMonitorEnabled]),
		ExcelBPSEnabled:                      !isFalseSettingValue(settings[SettingKeyExcelBPSEnabled]),
		PrismBrowserEnabled:                  settings[SettingKeyPrismBrowserEnabled] == "true",
		ChannelMonitorMode:                   normalizeChannelMonitorMode(settings[SettingKeyChannelMonitorMode]),
		ChannelMonitorDefaultIntervalSeconds: parseChannelMonitorInterval(settings[SettingKeyChannelMonitorDefaultIntervalSeconds]),
		ChannelMonitorHideThroughput:         !isFalseSettingValue(settings[SettingKeyChannelMonitorHideThroughput]),
		ChannelMonitorShowQuota:              settings[SettingKeyChannelMonitorShowQuota] == "true",
		ChannelMonitorHideUserRanking:        isTrueSettingValue(settings[SettingKeyChannelMonitorHideUserRanking]),

		AvailableChannelsEnabled: settings[SettingKeyAvailableChannelsEnabled] == "true",
		SidebarHiddenMenuItems:   parseSidebarHiddenMenuItems(settings[SettingKeySidebarHiddenMenuItems], true),
		PelicanShowcaseEnabled:   settings[SettingKeyPelicanShowcaseEnabled] == "true",

		SubscriptionEnabled:      !isFalseSettingValue(settings[SettingKeySubscriptionEnabled]),
		APIKeyMultiGroupEnabled:  !isFalseSettingValue(settings[SettingKeyAPIKeyMultiGroupEnabled]),
		PublicTransitEnabled:     settings[SettingKeyPublicTransitEnabled] == "true",
		PublicTransitPageEnabled: publicTransitPageEnabledFromSettings(settings),

		BillingSettlementCurrency: s.GetBillingSettlement(ctx).Currency,

		ModelPlazaEnabled:       settings[SettingKeyModelPlazaEnabled] == "true",
		ModelPlazaMode:          normalizeModelPlazaMode(settings[SettingKeyModelPlazaMode]),
		ModelPlazaRequireAuth:   settings[SettingKeyModelPlazaRequireAuth] == "true",
		PluginManagementEnabled: settings[SettingKeyPluginManagementEnabled] == "true",
		SupportTicketEnabled:    settings[SettingKeySupportTicketEnabled] == "true",
		LotteryEnabled:          settings[SettingKeyLotteryEnabled] == "true",

		AffiliateEnabled:     settings[SettingKeyAffiliateEnabled] == "true",
		AgentResellerEnabled: settings[SettingKeyAgentResellerEnabled] == "true",

		RiskControlEnabled: settings[SettingKeyRiskControlEnabled] == "true",

		AllowUserViewErrorRequests: settings[SettingKeyAllowUserViewErrorRequests] == "true",

		UsageShowLongContextBadge: settings[SettingKeyUsageShowLongContextBadge] != "false",

		UsageShowCacheRate:                    settings[SettingKeyUsageShowCacheRate] != "false",
		UsageShowCacheRateToUsers:             settings[SettingKeyUsageShowCacheRateToUsers] == "true",
		UsageShowUpstreamResponseModelToUsers: settings[SettingKeyUsageShowUpstreamResponseModelToUsers] == "true",
		SiteTheme:                             parseSiteThemeSettings(settings),
	}, nil
}

// channelMonitorIntervalMin / channelMonitorIntervalMax bound the default interval
// (mirrors the monitor-level constraint but lives here so setting_service stays decoupled).
const (
	channelMonitorIntervalMin      = 15
	channelMonitorIntervalMax      = 3600
	channelMonitorIntervalFallback = 60
	defaultChannelMonitorMode      = ChannelMonitorModeV1
)

// normalizeChannelMonitorMode accepts only v1/v2/v3; empty/invalid → v1 (safe default).
func normalizeChannelMonitorMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ChannelMonitorModeV1, "":
		return ChannelMonitorModeV1
	case ChannelMonitorModeV2:
		return ChannelMonitorModeV2
	case ChannelMonitorModeV3:
		return ChannelMonitorModeV3
	default:
		return defaultChannelMonitorMode
	}
}

// parseChannelMonitorInterval parses the stored string and clamps to [15, 3600].
// Empty / invalid input falls back to channelMonitorIntervalFallback.
func parseChannelMonitorInterval(raw string) int {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return channelMonitorIntervalFallback
	}
	return clampChannelMonitorInterval(v)
}

// clampChannelMonitorInterval clamps v to the allowed range. 0 means "not provided".
func clampChannelMonitorInterval(v int) int {
	if v <= 0 {
		return 0
	}
	if v < channelMonitorIntervalMin {
		return channelMonitorIntervalMin
	}
	if v > channelMonitorIntervalMax {
		return channelMonitorIntervalMax
	}
	return v
}

// ChannelMonitorRuntime is the lightweight view of the channel monitor feature
// consumed by the runner, V2 aggregator, and user-facing handlers.
type ChannelMonitorRuntime struct {
	Enabled                bool
	Mode                   string // ChannelMonitorModeV1, ChannelMonitorModeV2 or ChannelMonitorModeV3
	DefaultIntervalSeconds int
	// HideThroughput: when true, user-facing V2 APIs omit RPM/TPM scale signals.
	HideThroughput bool
	// ShowQuota: when true, user-facing monitor views keep the quota/balance
	// snapshots; otherwise the user handler strips them server-side.
	// Parsed fail-closed (only literal "true" enables). Admin always sees them.
	ShowQuota bool
	// HideUserRanking: when true, user-facing V2 views hide the user ranking tab
	// and the /users payload. Parsed fail-open (only literal "true" hides it).
	HideUserRanking bool
}

// ActiveProbesAllowed reports whether V1 active provider probes may run.
func (r ChannelMonitorRuntime) ActiveProbesAllowed() bool {
	return r.Enabled && r.Mode == ChannelMonitorModeV1
}

// PassiveAggregationAllowed reports whether the passive aggregation of real
// traffic may run: V2 shows it directly and V3 builds its status page on it.
func (r ChannelMonitorRuntime) PassiveAggregationAllowed() bool {
	return r.Enabled && (r.Mode == ChannelMonitorModeV2 || r.Mode == ChannelMonitorModeV3)
}

// V2Active reports whether the V2 views (and its candy probes) are the site's monitor.
func (r ChannelMonitorRuntime) V2Active() bool {
	return r.Enabled && r.Mode == ChannelMonitorModeV2
}

// V3Active reports whether the V3 component status page is the site's monitor.
func (r ChannelMonitorRuntime) V3Active() bool {
	return r.Enabled && r.Mode == ChannelMonitorModeV3
}

// GetChannelMonitorRuntime reads the channel monitor feature flags directly from
// the settings store. Fail-open: on error returns Enabled=true, Mode=v1, default interval.
func (s *SettingService) GetChannelMonitorRuntime(ctx context.Context) ChannelMonitorRuntime {
	if s == nil || s.settingRepo == nil {
		return ChannelMonitorRuntime{
			Enabled:                true,
			Mode:                   defaultChannelMonitorMode,
			DefaultIntervalSeconds: channelMonitorIntervalFallback,
			HideThroughput:         true,
		}
	}
	vals, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyChannelMonitorEnabled,
		SettingKeyChannelMonitorMode,
		SettingKeyChannelMonitorDefaultIntervalSeconds,
		SettingKeyChannelMonitorHideThroughput,
		SettingKeyChannelMonitorShowQuota,
		SettingKeyChannelMonitorHideUserRanking,
	})
	if err != nil {
		return ChannelMonitorRuntime{
			Enabled:                true,
			Mode:                   defaultChannelMonitorMode,
			DefaultIntervalSeconds: channelMonitorIntervalFallback,
			HideThroughput:         true,
		}
	}
	return ChannelMonitorRuntime{
		Enabled:                !isFalseSettingValue(vals[SettingKeyChannelMonitorEnabled]),
		Mode:                   normalizeChannelMonitorMode(vals[SettingKeyChannelMonitorMode]),
		DefaultIntervalSeconds: parseChannelMonitorInterval(vals[SettingKeyChannelMonitorDefaultIntervalSeconds]),
		HideThroughput:         !isFalseSettingValue(vals[SettingKeyChannelMonitorHideThroughput]),
		ShowQuota:              vals[SettingKeyChannelMonitorShowQuota] == "true",
		HideUserRanking:        isTrueSettingValue(vals[SettingKeyChannelMonitorHideUserRanking]),
	}
}

// SetChannelMonitorMode switches the exclusive monitor implementation and
// nothing else, so the monitor page can flip it without a full settings save.
func (s *SettingService) SetChannelMonitorMode(ctx context.Context, mode string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(mode))
	switch normalized {
	case ChannelMonitorModeV1, ChannelMonitorModeV2, ChannelMonitorModeV3:
	default:
		return "", ErrChannelMonitorInvalidMode
	}
	if err := s.settingRepo.Set(ctx, SettingKeyChannelMonitorMode, normalized); err != nil {
		return "", fmt.Errorf("set channel monitor mode: %w", err)
	}
	if s.onUpdate != nil {
		s.onUpdate() // injected public settings carry the mode
	}
	s.notifyChannelMonitorRuntimeListeners()
	return normalized, nil
}

// AvailableChannelsRuntime is the lightweight view of the available-channels feature
// switch consumed by the user-facing handler.
type AvailableChannelsRuntime struct {
	Enabled bool
}

// GetAvailableChannelsRuntime reads the available-channels feature switch directly
// from the settings store. Fail-closed: on error returns Enabled=false, matching
// the opt-in default (unknown ↔ disabled).
func (s *SettingService) GetAvailableChannelsRuntime(ctx context.Context) AvailableChannelsRuntime {
	vals, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyAvailableChannelsEnabled})
	if err != nil {
		return AvailableChannelsRuntime{Enabled: false}
	}
	return AvailableChannelsRuntime{
		Enabled: vals[SettingKeyAvailableChannelsEnabled] == "true",
	}
}

// Older installations and unknown stored values keep the original view.
func normalizeModelPlazaMode(raw string) string {
	if raw == ModelPlazaModeV2 {
		return ModelPlazaModeV2
	}
	return ModelPlazaModeV1
}

// ModelPlazaRuntime is the lightweight view of the model-plaza feature consumed
// by the public plaza handler.
type ModelPlazaRuntime struct {
	PerformanceEnabled bool
	ScoresEnabled      bool
	Monitor            ChannelMonitorRuntime
	Enabled            bool
	Mode               string
	RequireAuth        bool
	Description        string
	USDToCNYRate       float64
	Currency           ModelPlazaCurrencySettings
}

// GetModelPlazaRuntime reads the model-plaza feature switches directly from the
// settings store. Fail-closed: on error returns Enabled=false, matching the
// opt-in default (unknown ↔ disabled).
func (s *SettingService) GetModelPlazaRuntime(ctx context.Context) ModelPlazaRuntime {
	vals, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyModelPlazaEnabled,
		SettingKeyModelPlazaMode,
		SettingKeyModelPlazaRequireAuth,
		SettingKeyModelPlazaPerformanceEnabled,
		SettingKeyModelPlazaScoresEnabled,
		SettingKeyChannelMonitorEnabled,
		SettingKeyChannelMonitorMode,
		SettingKeyModelPlazaDescription,
		SettingKeyModelPlazaUSDToCNYRate,
		SettingKeyModelPlazaCurrency,
	})
	if err != nil {
		return ModelPlazaRuntime{Enabled: false, Mode: ModelPlazaModeV1}
	}
	return ModelPlazaRuntime{
		Enabled:            vals[SettingKeyModelPlazaEnabled] == "true",
		Mode:               normalizeModelPlazaMode(vals[SettingKeyModelPlazaMode]),
		RequireAuth:        vals[SettingKeyModelPlazaRequireAuth] == "true",
		PerformanceEnabled: vals[SettingKeyModelPlazaPerformanceEnabled] == "true",
		ScoresEnabled:      vals[SettingKeyModelPlazaScoresEnabled] != "false",
		Monitor: ChannelMonitorRuntime{
			Enabled: !isFalseSettingValue(vals[SettingKeyChannelMonitorEnabled]),
			Mode:    normalizeChannelMonitorMode(vals[SettingKeyChannelMonitorMode]),
		},
		Description:  vals[SettingKeyModelPlazaDescription],
		USDToCNYRate: modelPlazaUSDToCNYRate(vals[SettingKeyModelPlazaUSDToCNYRate]),
		Currency:     parseModelPlazaCurrency(vals[SettingKeyModelPlazaCurrency]),
	}
}

// IsUserErrorViewAllowed reads the user-facing error-requests visibility switch
// directly from the settings store. Fail-closed: on error returns false (opt-in default).
func (s *SettingService) IsUserErrorViewAllowed(ctx context.Context) bool {
	vals, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyAllowUserViewErrorRequests})
	if err != nil {
		slog.Warn("failed to get allow_user_view_error_requests setting, defaulting to false", "error", err)
		return false
	}
	return vals[SettingKeyAllowUserViewErrorRequests] == "true"
}

// IsUserUpstreamResponseModelVisible reads whether end users may see the
// model declared by the upstream response. Fail-closed: missing service,
// read errors, and any value other than "true" stay hidden.
func (s *SettingService) IsUserUpstreamResponseModelVisible(ctx context.Context) bool {
	if s == nil || s.settingRepo == nil {
		return false
	}
	vals, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyUsageShowUpstreamResponseModelToUsers})
	if err != nil {
		slog.Warn("failed to get usage_show_upstream_response_model_to_users setting, defaulting to false", "error", err)
		return false
	}
	return vals[SettingKeyUsageShowUpstreamResponseModelToUsers] == "true"
}

func (s *SettingService) IsUserUsageCacheRateVisible(ctx context.Context) bool {
	if s == nil || s.settingRepo == nil {
		return false
	}
	vals, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyUsageShowCacheRate, SettingKeyUsageShowCacheRateToUsers})
	return err == nil && vals[SettingKeyUsageShowCacheRate] != "false" && vals[SettingKeyUsageShowCacheRateToUsers] == "true"
}

// PublicSettingsInjectionPayload is the JSON shape embedded into HTML as
// `window.__APP_CONFIG__` so the frontend can hydrate feature flags & site
// config before the first XHR finishes.
//
// INVARIANT: every `json` tag here MUST also exist on handler/dto.PublicSettings.
// If you forget a feature-flag field here, the frontend's
// `cachedPublicSettings.xxx_enabled` will be `undefined` on refresh until the
// async `/api/v1/settings/public` call returns — which causes opt-in menus
// (strict `=== true`) to flicker off/on. See
// frontend/src/utils/featureFlags.ts for the matching registry.
//
// A unit test diffs this struct's JSON keys against dto.PublicSettings to catch
// drift automatically (see setting_service_injection_test.go).
type PublicSettingsInjectionPayload struct {
	TeamsEnabled                        bool                     `json:"teams_enabled"`
	SubsitesEnabled                     bool                     `json:"subsites_enabled"`
	SubsiteID                           *int64                   `json:"subsite_id,omitempty"`
	RegistrationEnabled                 bool                     `json:"registration_enabled"`
	EmailVerifyEnabled                  bool                     `json:"email_verify_enabled"`
	RegistrationEmailSuffixWhitelist    []string                 `json:"registration_email_suffix_whitelist"`
	RegistrationEmailDomainQuotaEnabled bool                     `json:"registration_email_domain_quota_enabled"`
	PromoCodeEnabled                    bool                     `json:"promo_code_enabled"`
	PasswordResetEnabled                bool                     `json:"password_reset_enabled"`
	InvitationCodeEnabled               bool                     `json:"invitation_code_enabled"`
	TotpEnabled                         bool                     `json:"totp_enabled"`
	PasskeyEnabled                      bool                     `json:"passkey_enabled"`
	LoginAgreementEnabled               bool                     `json:"login_agreement_enabled"`
	LoginAgreementMode                  string                   `json:"login_agreement_mode"`
	LoginAgreementUpdatedAt             string                   `json:"login_agreement_updated_at"`
	LoginAgreementRevision              string                   `json:"login_agreement_revision"`
	LoginAgreementDocuments             []LoginAgreementDocument `json:"login_agreement_documents"`
	TurnstileEnabled                    bool                     `json:"turnstile_enabled"`
	TurnstileSiteKey                    string                   `json:"turnstile_site_key"`
	TencentCaptchaEnabled               bool                     `json:"tencent_captcha_enabled"`
	TencentCaptchaAppID                 string                   `json:"tencent_captcha_app_id"`
	TencentCaptchaRegion                string                   `json:"tencent_captcha_region"`
	AliyunCaptchaEnabled                bool                     `json:"aliyun_captcha_enabled"`
	AliyunCaptchaSceneID                string                   `json:"aliyun_captcha_scene_id"`
	AliyunCaptchaPrefix                 string                   `json:"aliyun_captcha_prefix"`
	AliyunCaptchaRegion                 string                   `json:"aliyun_captcha_region"`
	SiteName                            string                   `json:"site_name"`
	SiteLogo                            string                   `json:"site_logo"`
	SiteSubtitle                        string                   `json:"site_subtitle"`
	APIBaseURL                          string                   `json:"api_base_url"`
	ContactInfo                         string                   `json:"contact_info"`
	DocURL                              string                   `json:"doc_url"`
	HomeContent                         string                   `json:"home_content"`
	CompactHomeEnabled                  bool                     `json:"compact_home_enabled"`
	HideCcsImportButton                 bool                     `json:"hide_ccs_import_button"`
	PurchaseSubscriptionEnabled         bool                     `json:"purchase_subscription_enabled"`
	PurchaseSubscriptionURL             string                   `json:"purchase_subscription_url"`
	TableDefaultPageSize                int                      `json:"table_default_page_size"`
	TablePageSizeOptions                []int                    `json:"table_page_size_options"`
	CatfkEnabled                        bool                     `json:"catfk_enabled"`
	CustomMenuItems                     json.RawMessage          `json:"custom_menu_items"`
	CustomEndpoints                     json.RawMessage          `json:"custom_endpoints"`
	LinuxDoOAuthEnabled                 bool                     `json:"linuxdo_oauth_enabled"`
	QQOAuthEnabled                      bool                     `json:"qq_oauth_enabled"`
	DingTalkOAuthEnabled                bool                     `json:"dingtalk_oauth_enabled"`
	WeChatOAuthEnabled                  bool                     `json:"wechat_oauth_enabled"`
	WeChatOAuthOpenEnabled              bool                     `json:"wechat_oauth_open_enabled"`
	WeChatOAuthMPEnabled                bool                     `json:"wechat_oauth_mp_enabled"`
	WeChatOAuthMobileEnabled            bool                     `json:"wechat_oauth_mobile_enabled"`
	OIDCOAuthEnabled                    bool                     `json:"oidc_oauth_enabled"`
	OIDCOAuthProviderName               string                   `json:"oidc_oauth_provider_name"`
	GitHubOAuthEnabled                  bool                     `json:"github_oauth_enabled"`
	GoogleOAuthEnabled                  bool                     `json:"google_oauth_enabled"`
	BackendModeEnabled                  bool                     `json:"backend_mode_enabled"`
	MCPEnabled                          bool                     `json:"mcp_enabled"`
	PaymentEnabled                      bool                     `json:"payment_enabled"`
	PaymentBalanceDisabled              bool                     `json:"payment_balance_disabled"`
	Version                             string                   `json:"version"`
	// 服务器全局时区（IANA 名称与当前 UTC 偏移），高峰时段等服务端本地时间窗口的展示标注用
	ServerTimezone              string  `json:"server_timezone"`
	ServerUTCOffset             string  `json:"server_utc_offset"`
	BalanceLowNotifyEnabled     bool    `json:"balance_low_notify_enabled"`
	AccountQuotaNotifyEnabled   bool    `json:"account_quota_notify_enabled"`
	BalanceLowNotifyThreshold   float64 `json:"balance_low_notify_threshold"`
	BalanceLowNotifyRechargeURL string  `json:"balance_low_notify_recharge_url"`

	// Feature flags — MUST match the opt-in/opt-out registry in
	// frontend/src/utils/featureFlags.ts. Missing a field here is the bug
	// that hid the "可用渠道" menu on page refresh.
	ExcelBPSEnabled                      bool   `json:"excel_bps_enabled"`
	PrismBrowserEnabled                  bool   `json:"prism_browser_enabled"`
	ChannelMonitorEnabled                bool   `json:"channel_monitor_enabled"`
	ChannelMonitorMode                   string `json:"channel_monitor_mode"`
	ChannelMonitorDefaultIntervalSeconds int    `json:"channel_monitor_default_interval_seconds"`
	// ChannelMonitorHideThroughput is public so the user UI can hide RPM/TPM
	// without waiting for API redaction alone (defense in depth).
	ChannelMonitorHideThroughput bool `json:"channel_monitor_hide_throughput"`
	// ChannelMonitorShowQuota gates the user-facing quota/balance display on
	// monitors; fail-closed (absent/false = hidden). Admin UI always shows it.
	// ChannelMonitorHideUserRanking hides the user ranking tab and /users payload
	// from non-admin channel-monitor v2 viewers; default false (visible).
	ChannelMonitorHideUserRanking         bool `json:"channel_monitor_hide_user_ranking"`
	ChannelMonitorShowQuota               bool `json:"channel_monitor_show_quota"`
	AvailableChannelsEnabled              bool `json:"available_channels_enabled"`
	PelicanShowcaseEnabled                bool `json:"pelican_showcase_enabled"`
	SubscriptionEnabled                   bool `json:"subscription_enabled"`
	APIKeyMultiGroupEnabled               bool `json:"api_key_multi_group_enabled"`
	ModelPlazaEnabled                     bool `json:"model_plaza_enabled"`
	ModelPlazaRequireAuth                 bool `json:"model_plaza_require_auth"`
	PluginManagementEnabled               bool `json:"plugin_management_enabled"`
	SupportTicketEnabled                  bool `json:"support_ticket_enabled"`
	LotteryEnabled                        bool `json:"lottery_enabled"`
	AffiliateEnabled                      bool `json:"affiliate_enabled"`
	AgentResellerEnabled                  bool `json:"agent_reseller_enabled"`
	RiskControlEnabled                    bool `json:"risk_control_enabled"`
	AllowUserViewErrorRequests            bool `json:"allow_user_view_error_requests"`
	UsageShowLongContextBadge             bool `json:"usage_show_long_context_badge"`
	UsageShowCacheRate                    bool `json:"usage_show_cache_rate"`
	UsageShowCacheRateToUsers             bool `json:"usage_show_cache_rate_to_users"`
	UsageShowUpstreamResponseModelToUsers bool `json:"usage_show_upstream_response_model_to_users"`

	SidebarHiddenMenuItems []string `json:"sidebar_hidden_menu_items"`

	// Presentation only. ModelPlazaEnabled and ModelPlazaRequireAuth still gate access.
	ModelPlazaMode string `json:"model_plaza_mode"`

	BillingSettlementCurrency string `json:"billing_settlement_currency"`
	// Site theme: allowlisted names only; the frontend maps them to built-in palettes.
	ThemePrimary             string  `json:"theme_primary"`
	ThemeNeutral             string  `json:"theme_neutral"`
	ThemeRadius              float64 `json:"theme_radius"`
	ThemeFont                string  `json:"theme_font"`
	ThemeDefaultMode         string  `json:"theme_default_mode"`
	PublicTransitEnabled     bool    `json:"public_transit_enabled"`
	PublicTransitPageEnabled bool    `json:"public_transit_page_enabled"`
}

// GetPublicSettingsForInjection returns public settings in a format suitable for HTML injection.
// This implements the web.PublicSettingsProvider interface.
func (s *SettingService) GetPublicSettingsForInjection(ctx context.Context) (any, error) {
	settings, err := s.GetPublicSettings(ctx)
	if err != nil {
		return nil, err
	}

	return &PublicSettingsInjectionPayload{
		TeamsEnabled: settings.TeamsEnabled, SubsitesEnabled: settings.SubsitesEnabled, SubsiteID: settings.SubsiteID,
		RegistrationEnabled:                 settings.RegistrationEnabled,
		EmailVerifyEnabled:                  settings.EmailVerifyEnabled,
		RegistrationEmailSuffixWhitelist:    settings.RegistrationEmailSuffixWhitelist,
		RegistrationEmailDomainQuotaEnabled: settings.RegistrationEmailDomainQuotaEnabled,
		PromoCodeEnabled:                    settings.PromoCodeEnabled,
		PasswordResetEnabled:                settings.PasswordResetEnabled,
		InvitationCodeEnabled:               settings.InvitationCodeEnabled,
		TotpEnabled:                         settings.TotpEnabled,
		PasskeyEnabled:                      settings.PasskeyEnabled,
		LoginAgreementEnabled:               settings.LoginAgreementEnabled,
		LoginAgreementMode:                  settings.LoginAgreementMode,
		LoginAgreementUpdatedAt:             settings.LoginAgreementUpdatedAt,
		LoginAgreementRevision:              settings.LoginAgreementRevision,
		LoginAgreementDocuments:             settings.LoginAgreementDocuments,
		TurnstileEnabled:                    settings.TurnstileEnabled,
		TurnstileSiteKey:                    settings.TurnstileSiteKey,
		TencentCaptchaEnabled:               settings.TencentCaptchaEnabled,
		TencentCaptchaAppID:                 settings.TencentCaptchaAppID,
		TencentCaptchaRegion:                settings.TencentCaptchaRegion,
		AliyunCaptchaEnabled:                settings.AliyunCaptchaEnabled,
		AliyunCaptchaSceneID:                settings.AliyunCaptchaSceneID,
		AliyunCaptchaPrefix:                 settings.AliyunCaptchaPrefix,
		AliyunCaptchaRegion:                 settings.AliyunCaptchaRegion,
		SiteName:                            settings.SiteName,
		SiteLogo:                            settings.SiteLogo,
		SiteSubtitle:                        settings.SiteSubtitle,
		APIBaseURL:                          settings.APIBaseURL,
		ContactInfo:                         settings.ContactInfo,
		DocURL:                              settings.DocURL,
		HomeContent:                         settings.HomeContent,
		CompactHomeEnabled:                  settings.CompactHomeEnabled,
		HideCcsImportButton:                 settings.HideCcsImportButton,
		PurchaseSubscriptionEnabled:         settings.PurchaseSubscriptionEnabled,
		PurchaseSubscriptionURL:             settings.PurchaseSubscriptionURL,
		TableDefaultPageSize:                settings.TableDefaultPageSize,
		TablePageSizeOptions:                settings.TablePageSizeOptions,
		CatfkEnabled:                        settings.CatfkEnabled,
		CustomMenuItems:                     filterUserVisibleMenuItems(settings.CustomMenuItems),
		CustomEndpoints:                     safeRawJSONArray(settings.CustomEndpoints),
		LinuxDoOAuthEnabled:                 settings.LinuxDoOAuthEnabled,
		QQOAuthEnabled:                      settings.QQOAuthEnabled,
		DingTalkOAuthEnabled:                settings.DingTalkOAuthEnabled,
		WeChatOAuthEnabled:                  settings.WeChatOAuthEnabled,
		WeChatOAuthOpenEnabled:              settings.WeChatOAuthOpenEnabled,
		WeChatOAuthMPEnabled:                settings.WeChatOAuthMPEnabled,
		WeChatOAuthMobileEnabled:            settings.WeChatOAuthMobileEnabled,
		OIDCOAuthEnabled:                    settings.OIDCOAuthEnabled,
		OIDCOAuthProviderName:               settings.OIDCOAuthProviderName,
		GitHubOAuthEnabled:                  settings.GitHubOAuthEnabled,
		GoogleOAuthEnabled:                  settings.GoogleOAuthEnabled,
		BackendModeEnabled:                  settings.BackendModeEnabled,
		MCPEnabled:                          settings.MCPEnabled,
		PaymentEnabled:                      settings.PaymentEnabled,
		PaymentBalanceDisabled:              settings.PaymentBalanceDisabled,
		Version:                             s.version,
		ServerTimezone:                      timezone.Name(),
		ServerUTCOffset:                     timezone.UTCOffset(),
		BalanceLowNotifyEnabled:             settings.BalanceLowNotifyEnabled,
		AccountQuotaNotifyEnabled:           settings.AccountQuotaNotifyEnabled,
		BalanceLowNotifyThreshold:           settings.BalanceLowNotifyThreshold,
		BalanceLowNotifyRechargeURL:         settings.BalanceLowNotifyRechargeURL,

		ChannelMonitorEnabled:                 settings.ChannelMonitorEnabled,
		ExcelBPSEnabled:                       settings.ExcelBPSEnabled,
		PrismBrowserEnabled:                   settings.PrismBrowserEnabled,
		ChannelMonitorMode:                    settings.ChannelMonitorMode,
		ChannelMonitorDefaultIntervalSeconds:  settings.ChannelMonitorDefaultIntervalSeconds,
		ChannelMonitorHideThroughput:          settings.ChannelMonitorHideThroughput,
		ChannelMonitorShowQuota:               settings.ChannelMonitorShowQuota,
		ChannelMonitorHideUserRanking:         settings.ChannelMonitorHideUserRanking,
		AvailableChannelsEnabled:              settings.AvailableChannelsEnabled,
		SidebarHiddenMenuItems:                settings.SidebarHiddenMenuItems,
		PelicanShowcaseEnabled:                settings.PelicanShowcaseEnabled,
		SubscriptionEnabled:                   settings.SubscriptionEnabled,
		APIKeyMultiGroupEnabled:               settings.APIKeyMultiGroupEnabled,
		BillingSettlementCurrency:             settings.BillingSettlementCurrency,
		ModelPlazaEnabled:                     settings.ModelPlazaEnabled,
		ModelPlazaMode:                        settings.ModelPlazaMode,
		ModelPlazaRequireAuth:                 settings.ModelPlazaRequireAuth,
		PluginManagementEnabled:               settings.PluginManagementEnabled,
		SupportTicketEnabled:                  settings.SupportTicketEnabled,
		LotteryEnabled:                        settings.LotteryEnabled,
		AffiliateEnabled:                      settings.AffiliateEnabled,
		AgentResellerEnabled:                  settings.AgentResellerEnabled,
		RiskControlEnabled:                    settings.RiskControlEnabled,
		AllowUserViewErrorRequests:            settings.AllowUserViewErrorRequests,
		UsageShowLongContextBadge:             settings.UsageShowLongContextBadge,
		UsageShowCacheRate:                    settings.UsageShowCacheRate,
		UsageShowCacheRateToUsers:             settings.UsageShowCacheRateToUsers,
		UsageShowUpstreamResponseModelToUsers: settings.UsageShowUpstreamResponseModelToUsers,
		ThemePrimary:                          settings.SiteTheme.Primary,
		ThemeNeutral:                          settings.SiteTheme.Neutral,
		ThemeRadius:                           settings.SiteTheme.Radius,
		ThemeFont:                             settings.SiteTheme.Font,
		ThemeDefaultMode:                      settings.SiteTheme.DefaultMode,
		PublicTransitEnabled:                  settings.PublicTransitEnabled,
		PublicTransitPageEnabled:              settings.PublicTransitPageEnabled,
	}, nil
}

// filterUserVisibleMenuItems filters out admin-only menu items from a raw JSON
// array string, returning only items with visibility != "admin".
func filterUserVisibleMenuItems(raw string) json.RawMessage {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return json.RawMessage("[]")
	}
	var items []struct {
		Visibility string `json:"visibility"`
	}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return json.RawMessage("[]")
	}

	// Parse full items to preserve all fields
	var fullItems []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fullItems); err != nil {
		return json.RawMessage("[]")
	}

	var filtered []json.RawMessage
	for i, item := range items {
		if item.Visibility != "admin" {
			filtered = append(filtered, fullItems[i])
		}
	}
	if len(filtered) == 0 {
		return json.RawMessage("[]")
	}
	result, err := json.Marshal(filtered)
	if err != nil {
		return json.RawMessage("[]")
	}
	return result
}

// safeRawJSONArray returns raw as json.RawMessage if it's valid JSON, otherwise "[]".
func safeRawJSONArray(raw string) json.RawMessage {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return json.RawMessage("[]")
	}
	if json.Valid([]byte(raw)) {
		return json.RawMessage(raw)
	}
	return json.RawMessage("[]")
}

// GetFrameSrcOrigins returns deduplicated http(s) origins from home_content URL,
// purchase_subscription_url, and all custom_menu_items URLs. Used by the router layer for CSP frame-src injection.
func (s *SettingService) GetFrameSrcOrigins(ctx context.Context) ([]string, error) {
	settings, err := s.GetPublicSettings(ctx)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	var origins []string

	addOrigin := func(rawURL string) {
		if origin := extractOriginFromURL(rawURL); origin != "" {
			if _, ok := seen[origin]; !ok {
				seen[origin] = struct{}{}
				origins = append(origins, origin)
			}
		}
	}

	// home content URL (when home_content is set to a URL for iframe embedding)
	addOrigin(settings.HomeContent)

	// purchase subscription URL
	if settings.PurchaseSubscriptionEnabled {
		addOrigin(settings.PurchaseSubscriptionURL)
	}

	// all custom menu items (including admin-only, since CSP must allow all iframes)
	for _, item := range parseCustomMenuItemURLs(settings.CustomMenuItems) {
		addOrigin(item)
	}

	return origins, nil
}

// extractOriginFromURL returns the scheme+host origin from rawURL.
// Only http and https schemes are accepted.
func extractOriginFromURL(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// parseCustomMenuItemURLs extracts URLs from a raw JSON array of custom menu items.
func parseCustomMenuItemURLs(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil
	}
	var items []struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil
	}
	urls := make([]string, 0, len(items))
	for _, item := range items {
		if item.URL != "" {
			urls = append(urls, item.URL)
		}
	}
	return urls
}
