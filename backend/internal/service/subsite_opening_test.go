//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestValidateSubsitePlatformPrefix(t *testing.T) {
	cases := []struct {
		name    string
		prefix  string
		wantErr bool
	}{
		{"simple", "zhake", false},
		{"digits and hyphen", "shop-2026", false},
		{"single char below default minimum", "a", true},
		{"four chars below default minimum", "shop", true},
		{"five chars at default minimum", "shops", false},
		{"max length", strings.Repeat("a", 63), false},
		{"empty", "", true},
		{"too long", strings.Repeat("a", 64), true},
		{"uppercase", "Shop", true},
		{"leading hyphen", "-shop", true},
		{"trailing hyphen", "shop-", true},
		{"underscore", "my_shop", true},
		{"dot", "my.shop", true},
		{"space", "my shop", true},
		{"reserved www", "www", true},
		{"reserved api", "api", true},
		{"reserved admin", "admin", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSubsitePlatformPrefix(tc.prefix)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateSubsitePlatformPrefixWithPolicy(t *testing.T) {
	reserved := subsiteReservedPrefixSet([]string{"partner", "vipzone"})
	cases := []struct {
		name    string
		prefix  string
		minLen  int
		wantErr bool
	}{
		{"custom reserved word rejected", "partner", 5, true},
		{"custom reserved word with hyphen rejected", "vipzone", 5, true},
		{"default reserved word not in custom list passes", "admin", 5, false},
		{"lowered minimum allows four chars", "shop", 3, false},
		{"lowered minimum still rejects two chars", "ab", 3, true},
		{"raised minimum rejects seven chars", "shop-26", 8, true},
		{"raised minimum allows eight chars", "shop-266", 8, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSubsitePlatformPrefix(tc.prefix, tc.minLen, reserved)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestParseSubsiteReservedPlatformPrefixes(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    []string
		wantErr bool
	}{
		{"empty", "", []string{}, false},
		{"empty array", "[]", []string{}, false},
		{"normalized and deduped", `["Admin","api","ADMIN"]`, []string{"admin", "api"}, false},
		{"short infrastructure names allowed", `["api","www"]`, []string{"api", "www"}, false},
		{"not json", "admin", nil, true},
		{"underscore rejected", `["bad_word"]`, nil, true},
		{"leading hyphen rejected", `["-bad"]`, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseSubsiteReservedPlatformPrefixes(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestMarshalSubsiteReservedPlatformPrefixes(t *testing.T) {
	encoded, err := MarshalSubsiteReservedPlatformPrefixes([]string{"Admin", "", "admin", "vipzone"})
	require.NoError(t, err)
	require.JSONEq(t, `["admin","vipzone"]`, encoded)

	_, err = MarshalSubsiteReservedPlatformPrefixes([]string{"bad_word"})
	require.Error(t, err)
}

func TestParseSubsitePlatformPrefixMinLength(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    int
		wantErr bool
	}{
		{"empty is default", "", SubsitePlatformPrefixMinLenDefault, false},
		{"three", "3", 3, false},
		{"sixty three", "63", 63, false},
		{"zero", "0", 0, true},
		{"over max", "64", 0, true},
		{"garbage", "abc", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseSubsitePlatformPrefixMinLength(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestSubsitePlatformPrefixPolicySettingsFallback(t *testing.T) {
	ctx := context.Background()

	// Missing settings fall back to the built-in defaults.
	svc := NewSettingService(&stubTeamSettingRepo{values: map[string]string{}}, nil)
	require.Equal(t, DefaultSubsiteReservedPlatformPrefixes(), svc.GetSubsitePlatformReservedPrefixes(ctx))
	require.Len(t, svc.GetSubsitePlatformReservedPrefixes(ctx), 14)
	require.Equal(t, SubsitePlatformPrefixMinLenDefault, svc.GetSubsitePlatformPrefixMinLength(ctx))

	// Admin-configured values win and are normalized.
	svc = NewSettingService(&stubTeamSettingRepo{values: map[string]string{
		SettingKeySubsitePlatformReservedPrefixes: `["Partner","vipzone"]`,
		SettingKeySubsitePlatformPrefixMinLength:  "3",
	}}, nil)
	require.Equal(t, []string{"partner", "vipzone"}, svc.GetSubsitePlatformReservedPrefixes(ctx))
	require.Equal(t, 3, svc.GetSubsitePlatformPrefixMinLength(ctx))

	// An explicitly emptied reserved list still falls back to the defaults:
	// infrastructure names must never become registrable by accident.
	svc = NewSettingService(&stubTeamSettingRepo{values: map[string]string{
		SettingKeySubsitePlatformReservedPrefixes: `[]`,
	}}, nil)
	require.Equal(t, DefaultSubsiteReservedPlatformPrefixes(), svc.GetSubsitePlatformReservedPrefixes(ctx))

	// Read errors and corrupt values fall back to the defaults.
	svc = NewSettingService(&stubTeamSettingRepo{getErr: errors.New("store unavailable")}, nil)
	require.Equal(t, DefaultSubsiteReservedPlatformPrefixes(), svc.GetSubsitePlatformReservedPrefixes(ctx))
	require.Equal(t, SubsitePlatformPrefixMinLenDefault, svc.GetSubsitePlatformPrefixMinLength(ctx))
	svc = NewSettingService(&stubTeamSettingRepo{values: map[string]string{
		SettingKeySubsitePlatformReservedPrefixes: "not-json",
		SettingKeySubsitePlatformPrefixMinLength:  "abc",
	}}, nil)
	require.Equal(t, DefaultSubsiteReservedPlatformPrefixes(), svc.GetSubsitePlatformReservedPrefixes(ctx))
	require.Equal(t, SubsitePlatformPrefixMinLenDefault, svc.GetSubsitePlatformPrefixMinLength(ctx))
}

// openingFakeRepo is a minimal in-memory SubsiteRepository for the opening
// flow: it records the CreateOpening params and resolves exactly one host.
type openingFakeRepo struct {
	SubsiteRepository
	taken   map[string]bool
	created *SubsiteOpeningParams
	site    *Subsite
}

func (r *openingFakeRepo) Resolve(_ context.Context, host string) (*Subsite, bool, error) {
	if r.site != nil && host == "xxxxx.onefly.si" {
		return r.site, true, nil
	}
	return nil, false, nil
}

func (r *openingFakeRepo) DomainTaken(_ context.Context, domain string) (bool, error) {
	return r.taken[domain], nil
}

func (r *openingFakeRepo) UserPasswordHash(context.Context, int64) (string, error) {
	return "", nil
}

func (r *openingFakeRepo) CreateOpening(_ context.Context, _ int64, params SubsiteOpeningParams) (*Subsite, error) {
	cp := params
	r.created = &cp
	return &Subsite{ID: 7, Status: "pending"}, nil
}

func (r *openingFakeRepo) Domains(context.Context, int64) ([]SubsiteDomain, error) {
	if r.created != nil && r.created.InitialDomain != nil {
		return []SubsiteDomain{{Domain: r.created.InitialDomain.Domain, Kind: r.created.InitialDomain.Kind}}, nil
	}
	return nil, nil
}

// TestSubsiteOpeningWithHostedThirdPartySuffix covers the full chain for a
// platform suffix that is NOT a main-site domain: an admin hosts an unrelated
// domain (onefly.si) purely as a platform suffix, an applicant registers
// xxxxx.onefly.si, and the resulting host resolves back to the subsite.
func TestSubsiteOpeningWithHostedThirdPartySuffix(t *testing.T) {
	ctx := context.Background()

	// 1. The hosted suffix passes suffix parsing like any other domain.
	suffixes, err := ParseSubsitePlatformDomainSuffixes(`["onefly.si"]`)
	require.NoError(t, err)
	require.Equal(t, []string{"onefly.si"}, suffixes)

	settings := NewSettingService(&stubTeamSettingRepo{values: map[string]string{
		"subsites_enabled":                       "true",
		SettingKeySubsitePlatformDomainSuffixes: `["onefly.si"]`,
	}}, nil)
	repo := &openingFakeRepo{taken: map[string]bool{}, site: &Subsite{ID: 7, Status: "active"}}
	svc := NewSubsiteService(repo, settings)

	// The opening config advertises the hosted suffix and the prefix policy.
	cfg, err := svc.OpeningConfig(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"onefly.si"}, cfg.PlatformDomainSuffixes)
	require.Equal(t, SubsitePlatformPrefixMinLenDefault, cfg.PlatformPrefixMinLength)
	require.Contains(t, cfg.PlatformReservedPrefixes, "admin")

	// 2. Registration: prefix + hosted suffix combine into the full domain.
	result, err := svc.OpenSite(ctx, 42, SubsiteOpeningInput{
		SiteName:       "Example Shop",
		DomainMode:     "platform",
		PlatformPrefix: "xxxxx",
		PlatformSuffix: "onefly.si",
		AdminPassword:  "subsite-admin-pass",
	})
	require.NoError(t, err)
	require.NotNil(t, repo.created)
	require.NotNil(t, repo.created.InitialDomain)
	require.Equal(t, "xxxxx.onefly.si", repo.created.InitialDomain.Domain)
	require.Equal(t, "platform", repo.created.InitialDomain.Kind)
	require.True(t, repo.created.InitialDomain.Verified)
	require.NotNil(t, result.Domain)
	require.Equal(t, "xxxxx.onefly.si", result.Domain.Domain)

	// 3. Host routing: the registered host resolves to the subsite, with or
	// without an explicit port and regardless of case.
	site, known, err := svc.Resolve(ctx, "xxxxx.onefly.si")
	require.NoError(t, err)
	require.True(t, known)
	require.Equal(t, int64(7), site.ID)
	site, known, err = svc.Resolve(ctx, "XXXXX.onefly.si:8443")
	require.NoError(t, err)
	require.True(t, known)
	require.Equal(t, int64(7), site.ID)
	_, known, err = svc.Resolve(ctx, "other.onefly.si")
	require.NoError(t, err)
	require.False(t, known)

	// 4. Occupancy: once the domain row exists, the same prefix is taken.
	repo.taken["xxxxx.onefly.si"] = true
	_, err = svc.OpenSite(ctx, 43, SubsiteOpeningInput{
		SiteName:       "Copycat Shop",
		DomainMode:     "platform",
		PlatformPrefix: "xxxxx",
		PlatformSuffix: "onefly.si",
		AdminPassword:  "subsite-admin-pass",
	})
	require.ErrorIs(t, err, ErrSubsiteDomainTaken)
}

func TestParseSubsitePlatformDomainSuffixes(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    []string
		wantErr bool
	}{
		{"empty", "", []string{}, false},
		{"empty array", "[]", []string{}, false},
		{"single", `["zhake.win"]`, []string{"zhake.win"}, false},
		{"normalized and deduped", `["Zhake.WIN","zhake.win","Sub.Example.com"]`, []string{"zhake.win", "sub.example.com"}, false},
		{"not json", "zhake.win", nil, true},
		{"no dot", `["localhost"]`, nil, true},
		{"invalid domain", `["bad_domain.win"]`, nil, true},
		{"ip literal", `["1.2.3.4"]`, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseSubsitePlatformDomainSuffixes(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestMarshalSubsitePlatformDomainSuffixes(t *testing.T) {
	encoded, err := MarshalSubsitePlatformDomainSuffixes([]string{"Zhake.win", "", "zhake.win", "a.example.com"})
	require.NoError(t, err)
	require.JSONEq(t, `["zhake.win","a.example.com"]`, encoded)

	_, err = MarshalSubsitePlatformDomainSuffixes([]string{"nodot"})
	require.Error(t, err)
}

func TestParseSubsiteOpeningFee(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    float64
		wantErr bool
	}{
		{"empty is free", "", 0, false},
		{"zero", "0", 0, false},
		{"one dollar", "1.00", 1, false},
		{"cents rounded", "2.006", 2.01, false},
		{"negative", "-1", 0, true},
		{"garbage", "abc", 0, true},
		{"over cap", "100001", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseSubsiteOpeningFee(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestValidateSubsiteAdminPassword(t *testing.T) {
	mainHashBytes, err := bcrypt.GenerateFromPassword([]byte("main-account-password"), bcrypt.MinCost)
	require.NoError(t, err)
	mainHash := string(mainHashBytes)

	cases := []struct {
		name     string
		password string
		hash     string
		wantErr  error
	}{
		{"min length ok", "123456789012", "", nil},
		{"max length ok", strings.Repeat("a", 72), "", nil},
		{"too short", "12345678901", "", ErrSubsiteAdminPasswordLength},
		{"too long", strings.Repeat("a", 73), "", ErrSubsiteAdminPasswordLength},
		{"utf8 counted in bytes", strings.Repeat("é", 6), "", nil},                             // 12 bytes
		{"utf8 under byte minimum", strings.Repeat("é", 5), "", ErrSubsiteAdminPasswordLength}, // 10 bytes
		{"same as main rejected", "main-account-password", mainHash, ErrSubsiteAdminPasswordSame},
		{"different from main ok", "another-password-1", mainHash, nil},
		{"no main hash skips comparison", "main-account-password", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSubsiteAdminPassword(tc.password, tc.hash)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func encodeTestImage(t *testing.T, format string, width, height int, noisy bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if noisy {
		rng := rand.New(rand.NewSource(42))
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				img.Set(x, y, color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255})
			}
		}
	}
	var buf bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&buf, img)
	case "jpeg":
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	case "gif":
		err = gif.Encode(&buf, img, nil)
	}
	require.NoError(t, err)
	return buf.Bytes()
}

func dataURL(mime string, raw []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func TestValidateSubsiteLogoValue(t *testing.T) {
	pngSmall := encodeTestImage(t, "png", 64, 64, false)
	jpegSmall := encodeTestImage(t, "jpeg", 32, 32, false)
	gifSmall := encodeTestImage(t, "gif", 16, 16, false)
	pngWide := encodeTestImage(t, "png", 2049, 1, false)
	pngNoisy := encodeTestImage(t, "png", 500, 500, true)
	require.Greater(t, len(pngNoisy), SubsiteLogoMaxBytes)
	// 1x1 transparent WebP fixture.
	webpSmall, err := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAwA0JaQAA3AA/vuUAAA=")
	require.NoError(t, err)

	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"empty", "", false},
		{"https url", "https://cdn.example.com/logo.png", false},
		{"http url rejected", "http://cdn.example.com/logo.png", true},
		{"png data url", dataURL("image/png", pngSmall), false},
		{"jpeg data url", dataURL("image/jpeg", jpegSmall), false},
		{"gif data url", dataURL("image/gif", gifSmall), false},
		{"webp data url", dataURL("image/webp", webpSmall), false},
		{"svg data url rejected", dataURL("image/svg+xml", []byte("<svg/>")), true},
		{"mime mismatch rejected", dataURL("image/png", jpegSmall), true},
		{"over dimension rejected", dataURL("image/png", pngWide), true},
		{"over size rejected", dataURL("image/png", pngNoisy), true},
		{"invalid base64 rejected", "data:image/png;base64,!!!", true},
		{"not an image rejected", dataURL("image/png", []byte("plain text payload")), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateSubsiteLogoValue(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tc.raw != "" {
				require.NotEmpty(t, got)
			}
		})
	}
}

func TestShouldRefundOpeningFee(t *testing.T) {
	cases := []struct {
		name   string
		status string
		fee    string
		want   bool
	}{
		{"pending charged refunds", "pending", "charged", true},
		{"pending free has nothing to refund", "pending", "none", false},
		{"already refunded", "pending", "refunded", false},
		{"activated site keeps fee", "active", "charged", false},
		{"suspended site keeps fee", "suspended", "charged", false},
		{"already closed", "closed", "charged", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, ShouldRefundOpeningFee(tc.status, tc.fee))
		})
	}
}
