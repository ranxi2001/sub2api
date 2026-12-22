//go:build unit

package service

import (
	"bytes"
	"encoding/base64"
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
		{"single char", "a", false},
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
