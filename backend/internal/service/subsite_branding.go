package service

import "context"

// Brand settings are request-local; no tenant may mutate the shared main-site cache.
func (s *SettingService) GetPublicSettings(ctx context.Context) (*PublicSettings, error) {
	base, err := s.getBasePublicSettings(ctx)
	if err != nil {
		return nil, err
	}
	v := *base
	if tenant, ok := SubsiteTenantFromContext(ctx); ok {
		if !v.SubsitesEnabled || !tenant.IsActive() {
			return nil, ErrSubsiteUnavailable
		}
		v.SiteName = tenant.SiteName
		v.SiteLogo = tenant.LogoURL
		v.SiteSubtitle = tenant.SiteSubtitle
		v.ContactInfo = tenant.ContactURL
		v.HomeContent = ""
		v.DocURL = ""
		v.APIBaseURL = ""
		v.CustomMenuItems = "[]"
		v.BalanceLowNotifyRechargeURL = "/purchase"
		v.SubsiteID = &tenant.ID
		// A bound callback broker is required for third-party login on custom domains;
		// ordinary email/password registration remains tenant-scoped.
		v.LinuxDoOAuthEnabled = false
		v.GitHubOAuthEnabled = false
		v.GoogleOAuthEnabled = false
		v.QQOAuthEnabled = false
		v.DingTalkOAuthEnabled = false
		v.WeChatOAuthEnabled = false
		v.WeChatOAuthOpenEnabled = false
		v.WeChatOAuthMPEnabled = false
		v.WeChatOAuthMobileEnabled = false
		v.OIDCOAuthEnabled = false
	}
	return &v, nil
}
