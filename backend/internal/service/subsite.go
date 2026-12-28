package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrSubsiteForbidden = infraerrors.Forbidden("SITE_ACCESS_DENIED", "This account or resource does not belong to this site")
var ErrSubsiteUnavailable = infraerrors.ServiceUnavailable("SITE_UNAVAILABLE", "This site is unavailable")

type Subsite struct {
	RebateMode   string    `json:"rebate_mode"`
	ID           int64     `json:"id"`
	OwnerUserID  int64     `json:"owner_user_id"`
	Status       string    `json:"status"`
	SiteName     string    `json:"site_name"`
	SiteSubtitle string    `json:"site_subtitle"`
	LogoURL      string    `json:"logo_url"`
	ContactURL   string    `json:"contact_url"`
	FooterText   string    `json:"footer_text"`
	CreatedAt    time.Time `json:"created_at"`
	// AdminPasswordSet reports whether an independent subsite admin password
	// was set at opening time. The hash itself is never exposed.
	AdminPasswordSet bool `json:"admin_password_set"`
	// OpeningFeeAmount is the fee snapshot charged at opening (0 = free) and
	// OpeningFeeStatus is "none", "charged" or "refunded".
	OpeningFeeAmount float64 `json:"opening_fee_amount"`
	OpeningFeeStatus string  `json:"opening_fee_status"`
	MarkupRate       float64 `json:"markup_rate"`

	// MatchedDomain is set only after resolving a registered, active domain.
	MatchedDomain string `json:"-"`
}
type SubsiteTenant = Subsite

func (s *Subsite) IsActive() bool { return s != nil && s.Status == "active" }

type subsiteContextKey struct{}

func WithSubsiteTenant(ctx context.Context, site *Subsite) context.Context {
	return context.WithValue(ctx, subsiteContextKey{}, site)
}
func SubsiteTenantFromContext(ctx context.Context) (*Subsite, bool) {
	if ctx == nil {
		return nil, false
	}
	s, ok := ctx.Value(subsiteContextKey{}).(*Subsite)
	return s, ok && s != nil
}
func SubsiteIDFromContext(ctx context.Context) *int64 {
	if s, ok := SubsiteTenantFromContext(ctx); ok {
		id := s.ID
		return &id
	}
	return nil
}
func CheckSubsiteUser(ctx context.Context, u *User) error {
	if u == nil {
		return ErrSubsiteForbidden
	}
	s, ok := SubsiteTenantFromContext(ctx)
	if !ok {
		return nil
	} // Main API endpoint remains usable, with the user's immutable site pricing.
	if !s.IsActive() || u.SubsiteID == nil || *u.SubsiteID != s.ID {
		return ErrSubsiteForbidden
	}
	return nil
}

type SubsiteDomain struct {
	ID                int64  `json:"id"`
	SubsiteID         int64  `json:"subsite_id"`
	Domain            string `json:"domain"`
	VerificationToken string `json:"verification_token,omitempty"`
	Status            string `json:"status"`
	// Kind is "custom" (owner-supplied, TXT-verified) or "platform"
	// (assigned from a configured suffix at opening time).
	Kind string `json:"kind"`
}

// SubsiteInitialDomain is the optional domain recorded together with an
// opening submission, inside the same transaction as the fee deduction.
type SubsiteInitialDomain struct {
	Domain string
	Kind   string // "custom" or "platform"
	Token  string // TXT verification token for custom domains
	// Verified marks platform domains as ownership-proven at assignment time,
	// so the existing approval flow activates them with the site.
	Verified bool
}

// SubsiteOpeningParams is the repository input for one opening submission.
type SubsiteOpeningParams struct {
	SiteName          string
	LogoURL           string
	AdminPasswordHash string
	Fee               float64
	InitialDomain     *SubsiteInitialDomain
}
type SubsiteGroup struct {
	SelfOperated       bool     `json:"self_operated"`
	PricingGroup       *Group   `json:"-"`
	GroupID            int64    `json:"group_id"`
	GroupName          string   `json:"group_name"`
	Enabled            bool     `json:"enabled"`
	DisplayName        string   `json:"display_name"`
	PurchaseMultiplier float64  `json:"purchase_multiplier"`
	SellMultiplier     float64  `json:"sell_multiplier"`
	MarkupOverride     *float64 `json:"markup_override"`
}
type AdminSubsiteGroup struct {
	GroupID     int64  `json:"group_id"`
	GroupName   string `json:"group_name"`
	Enabled     bool   `json:"enabled"`
	DisplayName string `json:"display_name"`
	// Deprecated: legacy prices are read-only for existing admin clients.
	PurchaseMultiplier *float64 `json:"purchase_multiplier"`
	SellMultiplier     *float64 `json:"sell_multiplier"`
}

type SubsiteUsageWindow struct {
	Requests int64   `json:"requests"`
	Amount   float64 `json:"amount"`
}

type AdminSubsiteOpsOverview struct {
	TotalSites   int64              `json:"total_sites"`
	ActiveSites  int64              `json:"active_sites"`
	PendingSites int64              `json:"pending_sites"`
	Today        SubsiteUsageWindow `json:"today"`
	Last7Days    SubsiteUsageWindow `json:"last_7_days"`
}

type AdminSubsiteGroupOps struct {
	AdminSubsiteGroup
	Today     SubsiteUsageWindow `json:"today"`
	Last7Days SubsiteUsageWindow `json:"last_7_days"`
}

type SubsiteAdminOpsReader interface {
	AdminOpsOverview(context.Context) (*AdminSubsiteOpsOverview, error)
	AdminOpsGroups(context.Context, int64) ([]AdminSubsiteGroupOps, error)
	PendingCount(context.Context) (int64, error)
}

type SubsiteCustomer struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Email     string    `json:"email"`
	Status    string    `json:"status"`
	Balance   float64   `json:"balance"`
	CreatedAt time.Time `json:"created_at"`
}
type SubsiteRepository interface {
	EmailSite(ctx context.Context, userID int64, requested *Subsite) (*Subsite, error)
	Resolve(context.Context, string) (*Subsite, bool, error)
	Get(context.Context, int64) (*Subsite, error)
	List(context.Context, int64, bool) ([]Subsite, error)
	Create(context.Context, int64, string) (*Subsite, error)
	UpdateBrand(context.Context, int64, int64, Subsite) error
	SetStatus(context.Context, int64, string) error
	Domains(context.Context, int64) ([]SubsiteDomain, error)
	AddDomain(context.Context, int64, int64, string, string) (*SubsiteDomain, error)
	VerifyDomain(context.Context, int64, int64, int64, string) error
	RevokeDomain(context.Context, int64, int64, int64) error
	Groups(context.Context, int64) ([]SubsiteGroup, error)
	AuthorizeGroups(context.Context, int64, bool, []int64) (int64, error)
	AdminGroups(context.Context, int64) ([]AdminSubsiteGroup, error)
	SetGroup(context.Context, int64, int64, bool, SubsiteGroup) error
	SetMarkupRate(ctx context.Context, subsiteID, ownerID int64, rate float64) error
	GetUserGroupRate(ctx context.Context, subsiteID, userID, groupID int64) (*float64, error)
	SetUserGroupRate(ctx context.Context, subsiteID, userID, groupID int64, rate *float64) error
	Customers(context.Context, int64, int, int) ([]SubsiteCustomer, error)
	SetCustomerStatus(context.Context, int64, int64, int64, string) error
	// UserPasswordHash returns the owner's main-account password hash ("" when
	// the account has none, e.g. OAuth-only), for opening-time comparisons.
	UserPasswordHash(context.Context, int64) (string, error)
	// DomainTaken reports whether any subsite domain row already uses the
	// given (normalized) domain, regardless of its status.
	DomainTaken(context.Context, string) (bool, error)
	// CreateOpening writes the fee deduction, the subsite and the optional
	// initial domain in one transaction.
	CreateOpening(context.Context, int64, SubsiteOpeningParams) (*Subsite, error)
}
type SubsiteService struct {
	afterTransfer func(context.Context, int64)
	repo          SubsiteRepository
	settings      *SettingService
	dnsResolver   SubsiteDNSResolver
	captcha       SubsiteCaptchaVerifier
}

func NewSubsiteService(repo SubsiteRepository, settings *SettingService) *SubsiteService {
	return &SubsiteService{repo: repo, settings: settings, dnsResolver: NewDefaultSubsiteDNSResolver()}
}
func (s *SubsiteService) Repository() SubsiteRepository { return s.repo }
func (s *SubsiteService) Enabled(ctx context.Context) (bool, error) {
	return s.settings.IsSubsitesEnabled(ctx)
}
func (s *SubsiteService) Resolve(ctx context.Context, host string) (*Subsite, bool, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	site, known, err := s.repo.Resolve(ctx, host)
	if err != nil || !known {
		return site, known, err
	}
	enabled, err := s.Enabled(ctx)
	if err != nil {
		return nil, true, err
	}
	if !enabled || !site.IsActive() {
		return nil, true, ErrSubsiteUnavailable
	}
	matched := *site
	matched.MatchedDomain = host
	return &matched, true, nil
}
func (s *SubsiteService) Authorize(ctx context.Context, id, user int64, admin bool) (*Subsite, error) {
	enabled, err := s.Enabled(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrSubsiteUnavailable
	}
	site, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !admin && site.OwnerUserID != user {
		return nil, ErrSubsiteForbidden
	}
	return site, nil
}

func (s *SubsiteService) AddDomain(ctx context.Context, id, user int64, raw string) (*SubsiteDomain, error) {
	if _, err := s.Authorize(ctx, id, user, false); err != nil {
		return nil, err
	}
	d, err := NormalizeSubsiteDomain(raw)
	if err != nil {
		return nil, err
	}
	settings, err := s.settings.GetPublicSettings(ctx)
	if err != nil {
		return nil, err
	}
	if u, e := url.Parse(settings.APIBaseURL); e == nil && strings.EqualFold(u.Hostname(), d) {
		return nil, teamInvalidInput("main site domain is reserved")
	}
	b := make([]byte, 24)
	if _, err = rand.Read(b); err != nil {
		return nil, err
	}
	return s.repo.AddDomain(ctx, id, user, d, hex.EncodeToString(b))
}
func (s *SubsiteService) VerifyDomain(ctx context.Context, id, user, domainID int64) error {
	if _, err := s.Authorize(ctx, id, user, false); err != nil {
		return err
	}
	domains, err := s.repo.Domains(ctx, id)
	if err != nil {
		return err
	}
	for _, d := range domains {
		if d.ID != domainID {
			continue
		}
		_, verified, e := VerifySubsiteDomainDNS(ctx, s.dnsResolver, d.Domain, d.VerificationToken, "")
		if e != nil {
			return teamInvalidInput("DNS verification record was not found")
		}
		if verified {
			return s.repo.VerifyDomain(ctx, id, user, domainID, d.VerificationToken)
		}
	}
	return teamInvalidInput("DNS verification did not match")
}
func ValidateSubsiteBrand(s Subsite) error {
	if strings.TrimSpace(s.SiteName) == "" || len([]rune(s.SiteName)) > 100 || len([]rune(s.SiteSubtitle)) > 200 || len([]rune(s.FooterText)) > 500 {
		return teamInvalidInput("invalid branding text length")
	}
	if s.LogoURL != "" {
		if _, err := ValidateSubsiteLogoValue(s.LogoURL); err != nil {
			return teamInvalidInput("logo must be an HTTPS URL or an uploaded PNG/JPEG/GIF/WebP image within the size limits")
		}
	}
	if s.ContactURL != "" {
		if _, err := SanitizeSubsiteBrandURL(s.ContactURL, false); err != nil {
			return teamInvalidInput("branding links must be HTTPS URLs without credentials")
		}
	}
	return nil
}

func (s *SubsiteService) AuthorizeGroups(ctx context.Context, id int64, all bool, groupIDs []int64) (int64, error) {
	if id <= 0 || all == (len(groupIDs) > 0) {
		return 0, ErrTeamInvalidInput
	}
	for _, groupID := range groupIDs {
		if groupID <= 0 {
			return 0, ErrTeamInvalidInput
		}
	}
	site, err := s.repo.Get(ctx, id)
	if err != nil {
		return 0, err
	}
	if site.Status == "closed" {
		return 0, ErrSubsiteForbidden
	}
	return s.repo.AuthorizeGroups(ctx, id, all, groupIDs)
}

type CollaborationSettings struct {
	TeamsEnabled bool `json:"teams_enabled"`
}

type SubsiteSettings struct {
	CommissionDays    *int     `json:"commission_freeze_days,omitempty"`
	CommissionPercent *float64 `json:"commission_platform_percent,omitempty"`
	SubsitesEnabled   bool     `json:"subsites_enabled"`
	// SubsiteOpeningFee is the one-time opening fee charged from the
	// applicant's main-site balance (0 = free opening).
	SubsiteOpeningFee float64 `json:"subsite_opening_fee"`
	// SubsitePlatformDomainSuffixes lists the platform domain suffixes an
	// applicant may pick for a platform-assigned domain.
	SubsitePlatformDomainSuffixes []string `json:"subsite_platform_domain_suffixes"`
	// SubsitePlatformReservedPrefixes lists the platform-domain prefixes an
	// applicant may not register. An empty submission keeps the built-in
	// defaults in effect (see GetSubsitePlatformReservedPrefixes).
	SubsitePlatformReservedPrefixes []string `json:"subsite_platform_reserved_prefixes"`
	// SubsitePlatformPrefixMinLength is the minimum length of a
	// platform-domain prefix.
	SubsitePlatformPrefixMinLength int `json:"subsite_platform_prefix_min_length"`
}

func (s *SubsiteService) CollaborationSettings(ctx context.Context) (CollaborationSettings, error) {
	enabled, err := s.settings.IsTeamsEnabled(ctx)
	return CollaborationSettings{TeamsEnabled: enabled}, err
}

func (s *SubsiteService) SaveCollaborationSettings(ctx context.Context, v CollaborationSettings) error {
	return s.settings.settingRepo.SetMultiple(ctx, map[string]string{"teams_enabled": fmt.Sprint(v.TeamsEnabled)})
}

func (s *SubsiteService) SubsiteSettings(ctx context.Context) (SubsiteSettings, error) {
	var v SubsiteSettings
	var err error
	v.SubsitesEnabled, err = s.settings.IsSubsitesEnabled(ctx)
	if err != nil {
		return v, err
	}
	v.SubsiteOpeningFee, err = s.settings.GetSubsiteOpeningFee(ctx)
	if err != nil {
		return v, err
	}
	v.SubsitePlatformDomainSuffixes, err = s.settings.GetSubsitePlatformDomainSuffixes(ctx)
	if err != nil {
		return v, err
	}
	v.SubsitePlatformReservedPrefixes = s.settings.GetSubsitePlatformReservedPrefixes(ctx)
	v.SubsitePlatformPrefixMinLength = s.settings.GetSubsitePlatformPrefixMinLength(ctx)
	values, err := s.settings.settingRepo.GetMultiple(ctx, []string{SettingCommissionDays, SettingCommissionPercent})
	if err != nil {
		return v, err
	}
	days, percent := 7, 4.0
	if raw, ok := values[SettingCommissionDays]; ok {
		days, err = strconv.Atoi(raw)
		if err != nil {
			return v, err
		}
	}
	if raw, ok := values[SettingCommissionPercent]; ok {
		percent, err = strconv.ParseFloat(raw, 64)
		if err != nil {
			return v, err
		}
	}
	v.CommissionDays, v.CommissionPercent = &days, &percent
	return v, nil
}
func (s *SubsiteService) SaveSubsiteSettings(ctx context.Context, v SubsiteSettings) error {
	fee, err := ParseSubsiteOpeningFee(strconv.FormatFloat(v.SubsiteOpeningFee, 'f', -1, 64))
	if err != nil {
		return err
	}
	suffixes, err := MarshalSubsitePlatformDomainSuffixes(v.SubsitePlatformDomainSuffixes)
	if err != nil {
		return err
	}
	reserved, err := MarshalSubsiteReservedPlatformPrefixes(v.SubsitePlatformReservedPrefixes)
	if err != nil {
		return err
	}
	if v.SubsitePlatformPrefixMinLength < 1 || v.SubsitePlatformPrefixMinLength > SubsitePlatformPrefixMaxLen {
		return teamInvalidInput("invalid subsite platform prefix minimum length")
	}
	values := map[string]string{
		"subsites_enabled":                        fmt.Sprint(v.SubsitesEnabled),
		SettingKeySubsiteOpeningFee:               strconv.FormatFloat(fee, 'f', -1, 64),
		SettingKeySubsitePlatformDomainSuffixes:   suffixes,
		SettingKeySubsitePlatformReservedPrefixes: reserved,
		SettingKeySubsitePlatformPrefixMinLength:  strconv.Itoa(v.SubsitePlatformPrefixMinLength),
	}
	if v.CommissionDays != nil {
		days := *v.CommissionDays
		if days < 0 || days > 3650 {
			return ErrTeamInvalidInput
		}
		values[SettingCommissionDays] = strconv.Itoa(days)
	}
	if v.CommissionPercent != nil {
		percent := *v.CommissionPercent
		if !(percent >= 0 && percent <= 100) {
			return ErrTeamInvalidInput
		}
		values[SettingCommissionPercent] = strconv.FormatFloat(percent, 'f', 6, 64)
	}
	return s.settings.settingRepo.SetMultiple(ctx, values)
}

type SubsiteLedger struct {
	Totals  AgentLedgerTotals      `json:"totals"`
	Entries []AgentUsageSettlement `json:"entries"`
}
type SubsiteLedgerReader interface {
	Ledger(context.Context, int64) (*SubsiteLedger, error)
	Settle(context.Context, int64, int64, string, time.Time, time.Time) (*AgentSettlementBatch, error)
}
