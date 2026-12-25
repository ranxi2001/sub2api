// Package nativeipv6 sends outbound connections from a fixed IPv6 source
// address owned by this host. An ipv6://[address] route names a local source
// address, not a proxy server that something listens on.
//
// Ported from lsmallice/sub2api@de671608f1ba (internal/pkg/nativeipv6).
package nativeipv6

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"sync"
	"time"
)

// Scheme is both the proxy URL scheme and the stored proxy protocol.
const Scheme = "ipv6"

const (
	dialTimeout   = 10 * time.Second
	dialKeepAlive = 30 * time.Second
)

var (
	ErrSourceNotReady = errors.New("IPv6 source address is not ready on this server")
	errSourceInvalid  = errors.New("IPv6 egress requires a public IPv6 source address")
	errTargetNoIPv6   = errors.New("IPv6 egress target has no IPv6 (AAAA) address")
	errTargetPrivate  = errors.New("IPv6 egress target must resolve to public IPv6 addresses only")
)

// ready holds the source addresses verified on this host by the reconciler.
var ready sync.Map

// SetReady publishes whether a source address may be used by this process.
func SetReady(address netip.Addr, ok bool) {
	if ok {
		ready.Store(address, struct{}{})
		return
	}
	ready.Delete(address)
}

// IsReady reports whether the stored proxy host is usable by this process.
func IsReady(host string) bool {
	address, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	_, ok := ready.Load(address)
	return ok
}

// SourceURL renders a stored source address as a route.
func SourceURL(host string) string {
	return (&url.URL{Scheme: Scheme, Host: "[" + host + "]"}).String()
}

// ParseSource accepts only ipv6://[public address] without credentials, port,
// path or zone.
func ParseSource(u *url.URL) (netip.Addr, error) {
	if u == nil || u.Scheme != Scheme || u.Opaque != "" || u.User != nil || u.Host != "["+u.Hostname()+"]" ||
		u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return netip.Addr{}, errSourceInvalid
	}
	address, err := netip.ParseAddr(u.Hostname())
	if err != nil || !isPublicIPv6(address) {
		return netip.Addr{}, errSourceInvalid
	}
	return address, nil
}

// Dialer returns a DialContext bound to the source address. It never falls back
// to IPv4, to another source address or to the host's default route selection.
func Dialer(u *url.URL) (func(context.Context, string, string) (net.Conn, error), error) {
	source, err := ParseSource(u)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: dialKeepAlive,
		LocalAddr: &net.TCPAddr{IP: net.IP(source.AsSlice())},
	}
	return func(ctx context.Context, network, target string) (net.Conn, error) {
		if network != "tcp" && network != "tcp6" {
			return nil, errTargetNoIPv6
		}
		if _, ok := ready.Load(source); !ok {
			return nil, ErrSourceNotReady
		}
		ctx, cancel := context.WithTimeout(ctx, dialTimeout)
		defer cancel()
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return nil, err
		}
		addresses, err := resolveTarget(ctx, host)
		if err != nil {
			return nil, err
		}
		var last error
		for _, address := range addresses {
			if _, ok := ready.Load(source); !ok {
				return nil, ErrSourceNotReady
			}
			conn, err := dialer.DialContext(ctx, "tcp6", net.JoinHostPort(address.String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
			if ctx.Err() != nil {
				break
			}
		}
		return nil, last
	}, nil
}

func resolveTarget(ctx context.Context, host string) ([]netip.Addr, error) {
	if literal, err := netip.ParseAddr(host); err == nil {
		if !literal.Is6() || literal.Is4In6() {
			return nil, errTargetNoIPv6
		}
		if !isPublicTarget(literal) {
			return nil, errTargetPrivate
		}
		return []netip.Addr{literal}, nil
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip6", host)
	if err != nil {
		var dnsErr *net.DNSError
		// AddrError: the name exists, for example in /etc/hosts, with IPv4 only.
		var addrErr *net.AddrError
		if errors.As(err, &addrErr) || (errors.As(err, &dnsErr) && dnsErr.IsNotFound) {
			return nil, errTargetNoIPv6
		}
		return nil, err
	}
	if len(addresses) == 0 {
		return nil, errTargetNoIPv6
	}
	for _, address := range addresses {
		if address.Is4In6() {
			return nil, errTargetNoIPv6
		}
		if !isPublicTarget(address) {
			return nil, errTargetPrivate
		}
	}
	return addresses, nil
}

func isPublicIPv6(address netip.Addr) bool {
	// Restrict sources to global unicast space, excluding transition mechanisms.
	return address.Is6() && address.Zone() == "" && globalUnicast.Contains(address) &&
		!teredo.Contains(address) && !sixToFour.Contains(address)
}

// Translation and tunnel ranges are excluded too: they would leave through an
// IPv4 address, which is not the fixed source the account was given.
var (
	globalUnicast    = netip.MustParsePrefix("2000::/3")
	teredo           = netip.MustParsePrefix("2001::/32")
	sixToFour        = netip.MustParsePrefix("2002::/16")
	nonPublicTargets = []netip.Prefix{
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("3fff::/20"),
	}
)

func isPublicTarget(address netip.Addr) bool {
	if !isPublicIPv6(address) {
		return false
	}
	for _, prefix := range nonPublicTargets {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}
