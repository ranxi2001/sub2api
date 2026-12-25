//go:build unit

package config

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestNativeIPv6Env(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("NATIVE_IPV6_PREFIX", "2001:db8::/64")
	t.Setenv("NATIVE_IPV6_INTERFACE", "eth0")
	cfg, err := LoadForBootstrap()
	require.NoError(t, err)
	require.Equal(t, NativeIPv6Config{Prefix: "2001:db8::/64", Interface: "eth0"}, cfg.NativeIPv6)
}
