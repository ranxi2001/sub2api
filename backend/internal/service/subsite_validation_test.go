//go:build unit

package service

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestNormalizeSubsiteDomain(t *testing.T) {
	t.Run("accepts valid domains and IDN punycode", func(t *testing.T) {
		got, err := NormalizeSubsiteDomain("  API.Sub-Site.Example.COM. ")
		require.NoError(t, err)
		require.Equal(t, "api.sub-site.example.com", got)

		idn, err := NormalizeSubsiteDomain("测试.example.com")
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(idn, "xn--"))
		require.True(t, strings.HasSuffix(idn, ".example.com"))
	})

	t.Run("rejects malformed domains, wildcards, internal hosts, and IP/non-canonical IPv4 literals", func(t *testing.T) {
		bad := []string{
			"",
			"localhost",
			"foo.localhost",
			"api.internal",
			"app.local",
			"*.example.com",
			"https://sub.example.com",
			"sub.example.com:443",
			"sub.example.com/path",
			"sub.example.com\r\n",
			"sub\\example.com",
			"127.0.0.1",
			"8.8.8.8",
			"::1",
			"[::1]",
			"127.1",
			"2130706433",
			"0x7f000001",
			"0177.0.0.1",
			"0xa9fea9fe",
			"-bad.example.com",
			"bad-.example.com",
		}
		for _, raw := range bad {
			_, err := NormalizeSubsiteDomain(raw)
			require.Error(t, err, "expected domain %q to be rejected", raw)
		}
	})
}
func TestSanitizeSubsiteBrandURL(t *testing.T) {
	got, err := SanitizeSubsiteBrandURL("", true)
	require.NoError(t, err)
	require.Equal(t, "", got)

	got, err = SanitizeSubsiteBrandURL("https://cdn.example.com/assets/logo.png", true)
	require.NoError(t, err)
	require.Equal(t, "https://cdn.example.com/assets/logo.png", got)

	bad := []string{
		"http://cdn.example.com/logo.png",
		"javascript:alert(1)",
		"data:image/png;base64,AAAA",
		"https://cdn.example.com/logo.svg",
		"https://cdn.example.com/logo.svgz",
		"https://cdn.example.com/image?format=svg",
		"https://user:pass@cdn.example.com/logo.png",
		"https://127.0.0.1/logo.png",
		"https://169.254.169.254/latest/meta-data",
		"https://127.1/logo.png",
		"https://0xa9fea9fe/logo.png",
		"https://localhost/logo.png",
		"https://cdn.example.com/logo.png\r\nX-Injected: 1",
		"https://cdn.example.com\\evil.com/logo.png",
	}
	for _, raw := range bad {
		_, err := SanitizeSubsiteBrandURL(raw, true)
		require.Error(t, err, "expected brand url %q to be rejected", raw)
	}
}
