package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"golang.org/x/crypto/bcrypt"
)

// Settings for the substation-center (分站中心) self-service opening flow.
const (
	SettingKeySubsiteOpeningFee               = "subsite_opening_fee"
	SettingKeySubsitePlatformDomainSuffixes   = "subsite_platform_domain_suffixes"
	SubsiteOpeningFeeMax                      = 100000.0
	SubsiteAdminPasswordMinBytes              = 12
	SubsiteAdminPasswordMaxBytes              = 72
	SubsitePlatformPrefixMaxLen               = 63
	subsitePlatformDomainSuffixesSettingLimit = 50
)

var (
	ErrSubsiteInsufficientBalance = infraerrors.BadRequest("SUBSITE_INSUFFICIENT_BALANCE", "Insufficient balance for the subsite opening fee")
	ErrSubsiteDomainTaken         = infraerrors.Conflict("SUBSITE_DOMAIN_TAKEN", "This domain is already in use")
	ErrSubsiteAdminPasswordSame   = infraerrors.BadRequest("SUBSITE_ADMIN_PASSWORD_SAME_AS_MAIN", "The subsite admin password must differ from the main account password")
	ErrSubsiteAdminPasswordLength = infraerrors.BadRequest("SUBSITE_ADMIN_PASSWORD_LENGTH", "The subsite admin password must be 12-72 bytes")
)

// ParseSubsiteOpeningFee parses the stored opening-fee setting value. An empty
// or missing value means free opening (0).
func ParseSubsiteOpeningFee(raw string) (float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	fee, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(fee) || math.IsInf(fee, 0) || fee < 0 || fee > SubsiteOpeningFeeMax {
		return 0, teamInvalidInput("invalid subsite opening fee")
	}
	// Fees are charged against a NUMERIC(12,2) snapshot column; round to cents
	// so the charged amount and the displayed amount never diverge.
	return math.Round(fee*100) / 100, nil
}

// ParseSubsitePlatformDomainSuffixes parses the stored JSON array of platform
// domain suffixes, normalizing and de-duplicating entries.
func ParseSubsitePlatformDomainSuffixes(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}, nil
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, teamInvalidInput("invalid subsite platform domain suffix list")
	}
	if len(items) > subsitePlatformDomainSuffixesSettingLimit {
		return nil, teamInvalidInput("too many subsite platform domain suffixes")
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		suffix, err := NormalizeSubsiteDomain(item)
		if err != nil || !strings.Contains(suffix, ".") {
			return nil, teamInvalidInput("invalid subsite platform domain suffix: " + item)
		}
		if seen[suffix] {
			continue
		}
		seen[suffix] = true
		out = append(out, suffix)
	}
	return out, nil
}

// MarshalSubsitePlatformDomainSuffixes validates and encodes the suffix list
// for storage.
func MarshalSubsitePlatformDomainSuffixes(suffixes []string) (string, error) {
	normalized := make([]string, 0, len(suffixes))
	seen := make(map[string]bool, len(suffixes))
	for _, item := range suffixes {
		if strings.TrimSpace(item) == "" {
			continue
		}
		suffix, err := NormalizeSubsiteDomain(item)
		if err != nil || !strings.Contains(suffix, ".") {
			return "", teamInvalidInput("invalid subsite platform domain suffix: " + item)
		}
		if seen[suffix] {
			continue
		}
		seen[suffix] = true
		normalized = append(normalized, suffix)
	}
	if len(normalized) > subsitePlatformDomainSuffixesSettingLimit {
		return "", teamInvalidInput("too many subsite platform domain suffixes")
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func (s *SettingService) GetSubsiteOpeningFee(ctx context.Context) (float64, error) {
	if s == nil || s.settingRepo == nil {
		return 0, ErrServiceUnavailable
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeySubsiteOpeningFee)
	if errors.Is(err, ErrSettingNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, ErrServiceUnavailable.WithCause(err)
	}
	return ParseSubsiteOpeningFee(raw)
}

func (s *SettingService) GetSubsitePlatformDomainSuffixes(ctx context.Context) ([]string, error) {
	if s == nil || s.settingRepo == nil {
		return nil, ErrServiceUnavailable
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeySubsitePlatformDomainSuffixes)
	if errors.Is(err, ErrSettingNotFound) {
		return []string{}, nil
	}
	if err != nil {
		return nil, ErrServiceUnavailable.WithCause(err)
	}
	return ParseSubsitePlatformDomainSuffixes(raw)
}

// Reserved platform-domain prefixes that would collide with platform
// infrastructure or impersonate official entry points.
var subsiteReservedPlatformPrefixes = map[string]bool{
	"www": true, "api": true, "admin": true, "app": true, "mail": true,
	"support": true, "help": true, "blog": true, "static": true, "cdn": true,
	"main": true, "official": true, "sub2api": true, "tosky": true,
}

// ValidateSubsitePlatformPrefix enforces the platform-domain prefix rules:
// lowercase letters, digits and hyphens; a hyphen may not lead or trail.
func ValidateSubsitePlatformPrefix(prefix string) error {
	if prefix == "" || len(prefix) > SubsitePlatformPrefixMaxLen {
		return teamInvalidInput("invalid platform domain prefix length")
	}
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return teamInvalidInput("platform domain prefix may only contain lowercase letters, digits and hyphens")
		}
	}
	if prefix[0] == '-' || prefix[len(prefix)-1] == '-' {
		return teamInvalidInput("platform domain prefix may not start or end with a hyphen")
	}
	if subsiteReservedPlatformPrefixes[prefix] {
		return teamInvalidInput("platform domain prefix is reserved")
	}
	return nil
}

// ValidateSubsiteAdminPassword enforces the 12-72 UTF-8 byte window and, when
// the owner's main-account password hash is known, rejects a password equal to
// the main account password (bcrypt comparison, never plaintext).
func ValidateSubsiteAdminPassword(password, mainPasswordHash string) error {
	if len(password) < SubsiteAdminPasswordMinBytes || len(password) > SubsiteAdminPasswordMaxBytes {
		return ErrSubsiteAdminPasswordLength
	}
	if strings.TrimSpace(mainPasswordHash) != "" {
		if err := bcrypt.CompareHashAndPassword([]byte(mainPasswordHash), []byte(password)); err == nil {
			return ErrSubsiteAdminPasswordSame
		}
	}
	return nil
}

// ShouldRefundOpeningFee is the single refund rule for the opening fee: a fee
// is returned only when a site that was charged is closed while still pending
// (application rejected / opening failed) and was therefore never activated.
func ShouldRefundOpeningFee(currentStatus, feeStatus string) bool {
	return currentStatus == "pending" && feeStatus == "charged"
}

// SubsiteOpeningConfig is the public opening-page configuration.
type SubsiteOpeningConfig struct {
	Enabled                bool     `json:"enabled"`
	OpeningFee             float64  `json:"opening_fee"`
	PlatformDomainSuffixes []string `json:"platform_domain_suffixes"`
}

// SubsiteOpeningInput carries one self-service opening submission.
type SubsiteOpeningInput struct {
	SiteName       string
	LogoURL        string
	DomainMode     string // "platform", "custom" or "" (decide later)
	PlatformPrefix string
	PlatformSuffix string
	CustomDomain   string
	AdminPassword  string
	CaptchaProof   CaptchaProof
	RemoteIP       string
}

// SubsiteOpeningResult is returned after a successful opening submission.
type SubsiteOpeningResult struct {
	Site   *Subsite       `json:"site"`
	Domain *SubsiteDomain `json:"domain,omitempty"`
}

// SubsiteCaptchaVerifier verifies the platform captcha proof for sensitive
// actions. *AuthService satisfies it; it is attached after construction
// because the auth service is built later in the composition root.
type SubsiteCaptchaVerifier interface {
	VerifyCaptcha(ctx context.Context, proof CaptchaProof, remoteIP string) error
}

func (s *SubsiteService) SetCaptchaVerifier(v SubsiteCaptchaVerifier) { s.captcha = v }

func (s *SubsiteService) OpeningConfig(ctx context.Context) (*SubsiteOpeningConfig, error) {
	enabled, err := s.Enabled(ctx)
	if err != nil {
		return nil, err
	}
	fee, err := s.settings.GetSubsiteOpeningFee(ctx)
	if err != nil {
		return nil, err
	}
	suffixes, err := s.settings.GetSubsitePlatformDomainSuffixes(ctx)
	if err != nil {
		return nil, err
	}
	return &SubsiteOpeningConfig{Enabled: enabled, OpeningFee: fee, PlatformDomainSuffixes: suffixes}, nil
}

// OpenSite validates and records one self-service opening submission. The fee
// deduction, the subsite row and the initial domain row are written by the
// repository in a single transaction, so a failed submission never charges.
func (s *SubsiteService) OpenSite(ctx context.Context, userID int64, in SubsiteOpeningInput) (*SubsiteOpeningResult, error) {
	enabled, err := s.Enabled(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrSubsiteUnavailable
	}
	name := strings.TrimSpace(in.SiteName)
	if name == "" || len([]rune(name)) > 100 {
		return nil, teamInvalidInput("invalid site name")
	}
	logo := strings.TrimSpace(in.LogoURL)
	if logo != "" {
		cleaned, err := ValidateSubsiteLogoValue(logo)
		if err != nil {
			return nil, err
		}
		logo = cleaned
	}
	mainHash, err := s.repo.UserPasswordHash(ctx, userID)
	if err != nil {
		return nil, err
	}
	if err := ValidateSubsiteAdminPassword(in.AdminPassword, mainHash); err != nil {
		return nil, err
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(in.AdminPassword), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	fee, err := s.settings.GetSubsiteOpeningFee(ctx)
	if err != nil {
		return nil, err
	}

	params := SubsiteOpeningParams{
		SiteName:          name,
		LogoURL:           logo,
		AdminPasswordHash: string(passwordHash),
		Fee:               fee,
	}
	switch strings.TrimSpace(in.DomainMode) {
	case "", "none":
		// The owner adds a domain later from the workbench.
	case "platform":
		suffixes, err := s.settings.GetSubsitePlatformDomainSuffixes(ctx)
		if err != nil {
			return nil, err
		}
		prefix := strings.ToLower(strings.TrimSpace(in.PlatformPrefix))
		if err := ValidateSubsitePlatformPrefix(prefix); err != nil {
			return nil, err
		}
		suffix := ""
		for _, candidate := range suffixes {
			if strings.EqualFold(candidate, strings.TrimSpace(in.PlatformSuffix)) {
				suffix = candidate
				break
			}
		}
		if suffix == "" {
			return nil, teamInvalidInput("platform domain suffix is not available")
		}
		domain := prefix + "." + suffix
		if err := s.checkDomainAvailable(ctx, domain); err != nil {
			return nil, err
		}
		// Platform domains need no DNS proof: the platform assigns them, so
		// the row starts as verified and activates with the site approval.
		params.InitialDomain = &SubsiteInitialDomain{Domain: domain, Kind: "platform", Verified: true}
	case "custom":
		rawDomain := strings.TrimSpace(in.CustomDomain)
		if rawDomain == "" {
			return nil, teamInvalidInput("custom domain is required")
		}
		domain, err := NormalizeSubsiteDomain(rawDomain)
		if err != nil {
			return nil, err
		}
		if err := s.checkDomainAvailable(ctx, domain); err != nil {
			return nil, err
		}
		token, err := newSubsiteVerificationToken()
		if err != nil {
			return nil, err
		}
		params.InitialDomain = &SubsiteInitialDomain{Domain: domain, Kind: "custom", Token: token}
	default:
		return nil, teamInvalidInput("invalid domain mode")
	}

	// Captcha last: proofs are single-use, so verify only after every local
	// validation passed and immediately before the write.
	if s.captcha != nil {
		if err := s.captcha.VerifyCaptcha(ctx, in.CaptchaProof, in.RemoteIP); err != nil {
			return nil, err
		}
	}

	site, err := s.repo.CreateOpening(ctx, userID, params)
	if err != nil {
		return nil, err
	}
	result := &SubsiteOpeningResult{Site: site}
	if params.InitialDomain != nil {
		domains, err := s.repo.Domains(ctx, site.ID)
		if err != nil {
			return nil, err
		}
		for i := range domains {
			if domains[i].Domain == params.InitialDomain.Domain {
				d := domains[i]
				result.Domain = &d
				break
			}
		}
	}
	return result, nil
}

func (s *SubsiteService) checkDomainAvailable(ctx context.Context, domain string) error {
	if public, err := s.settings.GetPublicSettings(ctx); err == nil && public != nil {
		if u, e := url.Parse(public.APIBaseURL); e == nil && strings.EqualFold(u.Hostname(), domain) {
			return teamInvalidInput("main site domain is reserved")
		}
	}
	taken, err := s.repo.DomainTaken(ctx, domain)
	if err != nil {
		return err
	}
	if taken {
		return ErrSubsiteDomainTaken
	}
	return nil
}

func newSubsiteVerificationToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
