//go:build unit

package nativeipv6

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNativeIPv6Source(t *testing.T) {
	_, err := ParseSource(nil)
	require.ErrorIs(t, err, errSourceInvalid)
	for _, raw := range []string{
		"http://[2001:db8::1]", "ipv6:opaque", "ipv6://", "ipv6://host", "ipv6://2001:db8::1:123",
		"ipv6://[2001:db8::1]:", "ipv6://[2001:db8::1]:443", "ipv6://user@[2001:db8::1]",
		"ipv6://[2001:db8::1]/", "ipv6://[2001:db8::1]?", "ipv6://[2001:db8::1]?a",
		"ipv6://[2001:db8::1]#f", "ipv6://[2001:db8::1%25eth0]", "ipv6://[::]",
		"ipv6://[::1]", "ipv6://[fd00::1]", "ipv6://[fe80::1]", "ipv6://[ff02::1]",
		"ipv6://[::ffff:c000:201]", "ipv6://[64:ff9b::1]", "ipv6://[2002::1]", "ipv6://[2001::1]",
	} {
		u, err := url.Parse(raw)
		require.NoError(t, err, raw)
		_, err = Dialer(u)
		require.ErrorIs(t, err, errSourceInvalid, raw)
	}
	source := netip.MustParseAddr("2001:db8::1")
	u, err := url.Parse(SourceURL(source.String()))
	require.NoError(t, err)
	dial, err := Dialer(u)
	require.NoError(t, err)
	_, err = dial(t.Context(), "tcp", "[2606:4700::1]:443")
	require.ErrorIs(t, err, ErrSourceNotReady)
	SetReady(source, true)
	t.Cleanup(func() { SetReady(source, false) })
	require.True(t, IsReady(source.String()))
	require.False(t, IsReady("invalid"))
	for _, target := range []string{"192.0.2.1:443", "[::ffff:c000:201]:443"} {
		_, err := dial(t.Context(), "tcp", target)
		require.ErrorIs(t, err, errTargetNoIPv6)
	}
	_, err = dial(t.Context(), "tcp4", "192.0.2.1:443")
	require.ErrorIs(t, err, errTargetNoIPv6)
	for _, host := range []string{"::", "::1", "fe80::1", "fc00::1", "ff02::1", "fec0::1", "100::1",
		"2001:db8::1", "64:ff9b::c000:201", "64:ff9b:1::1", "2002:c000:201::1", "2001::1", "2606:4700::1%eth0"} {
		_, err := dial(t.Context(), "tcp6", "["+host+"]:443")
		require.ErrorIs(t, err, errTargetPrivate, host)
	}
	got, err := resolveTarget(t.Context(), "2606:4700::1")
	require.NoError(t, err)
	require.Equal(t, []netip.Addr{netip.MustParseAddr("2606:4700::1")}, got)
}

func TestNativeIPv6Config(t *testing.T) {
	cfg, err := ParseConfig("", " ")
	require.NoError(t, err)
	require.Nil(t, cfg)
	for _, prefix := range []string{"", "invalid", "::/64", "192.0.2.0/24", "fd00::/64", "fe80::/64",
		"2001:db8::1/64", "2001:db8::/63", "2001:db8::/121", "64:ff9b::/96", "2002::/64", "2001::/64"} {
		_, err := ParseConfig(prefix, "eth0")
		require.ErrorIs(t, err, errConfigPrefix, prefix)
	}
	for _, device := range []string{"", ".", "..", "-dev", "a/b", "a:b", "a b", "a\tb", "a\x00b", strings.Repeat("x", 16)} {
		_, err := ParseConfig("2001:db8::/64", device)
		require.ErrorIs(t, err, errConfigDevice, device)
	}
	for _, prefix := range []string{"2001:db8::/64", "2001:db8:1::/120"} {
		cfg, err := ParseConfig(" "+prefix, " vlan.123 ")
		require.NoError(t, err)
		require.Equal(t, "vlan.123", cfg.Interface)
		require.Equal(t, prefix, cfg.Prefix.String())
	}
}

func TestNativeIPv6Pick(t *testing.T) {
	p := netip.MustParsePrefix("2001:db8::ab00/120")
	used := map[netip.Addr]struct{}{}
	for _, tc := range []struct {
		start byte
		want  string
	}{{0, "2001:db8::ab01"}, {1, "2001:db8::ab02"}, {255, "2001:db8::abff"}, {255, "2001:db8::ab03"}} {
		got, err := pick(p, used, bytes.NewReader(bytes.Repeat([]byte{tc.start}, 16)))
		require.NoError(t, err)
		require.Equal(t, tc.want, got.String())
		used[got] = struct{}{}
	}
	for a := p.Addr().Next(); p.Contains(a); a = a.Next() {
		used[a] = struct{}{}
	}
	_, err := pick(p, used, bytes.NewReader(make([]byte, 16)))
	require.ErrorIs(t, err, ErrPoolExhausted)
	for bits := 64; bits <= 120; bits++ {
		prefix := netip.PrefixFrom(netip.MustParseAddr("2001:db8:1::"), bits)
		for _, b := range []byte{0, 1, 127, 255} {
			got, err := pick(prefix, nil, bytes.NewReader(bytes.Repeat([]byte{b}, 16)))
			require.NoError(t, err)
			require.True(t, prefix.Contains(got))
			require.NotEqual(t, prefix.Addr(), got)
		}
	}
}

func TestNativeIPv6InterfaceTable(t *testing.T) {
	const table = "20010db8000000000000000000000001 02 80 00 20 eth0\n" +
		"20010db8000000000000000000000002 02 40 00 c0 eth0\n" +
		"20010db8000000000000000000000003 02 80 00 48 eth0\n" +
		"20010db8000000000000000000000004 03 80 00 80 eth1\n"
	got, err := parseInterfaceAddresses([]byte(table), "eth0")
	require.NoError(t, err)
	require.Len(t, got, 3)
	a := netip.MustParseAddr("2001:db8::1")
	require.True(t, got[a].Ready())
	require.Equal(t, 128, got[a].PrefixLen)
	require.True(t, got[a.Next()].Tentative)
	require.False(t, got[a.Next()].Ready())
	require.True(t, got[a.Next().Next()].Duplicate)
	for _, bad := range []string{"bad row", "00 02 80 00 20 eth0", strings.Replace(table, "2001", "zzzz", 1),
		strings.Replace(table, "02 80", "xx 80", 1), strings.Replace(table, "80 00", "81 00", 1),
		strings.Replace(table, "20 eth0", "gg eth0", 1)} {
		_, err := parseInterfaceAddresses([]byte(bad), "eth0")
		require.Error(t, err)
	}
}

type pollingNetwork struct {
	Network
	addr   netip.Addr
	states []AddressState
}

func (n *pollingNetwork) List(context.Context) (map[netip.Addr]AddressState, error) {
	if len(n.states) == 0 {
		return nil, errors.New("list failed")
	}
	state := n.states[0]
	n.states = n.states[1:]
	return map[netip.Addr]AddressState{n.addr: state}, nil
}

func TestNativeIPv6WaitReady(t *testing.T) {
	addr := netip.MustParseAddr("2001:db8::8")
	n := &pollingNetwork{addr: addr, states: []AddressState{{Tentative: true}, {}, {Tentative: true, Duplicate: true}, {Tentative: true}}}
	wait := func(timeout time.Duration) AddressState {
		t.Helper()
		got, err := WaitReady(t.Context(), n, []netip.Addr{addr}, timeout)
		require.NoError(t, err)
		return got[addr]
	}
	require.True(t, wait(time.Second).Ready())
	require.True(t, wait(time.Second).Duplicate)
	require.True(t, wait(time.Millisecond).Tentative)
	_, err := WaitReady(t.Context(), n, []netip.Addr{addr}, time.Second)
	require.ErrorContains(t, err, "list failed")
}
