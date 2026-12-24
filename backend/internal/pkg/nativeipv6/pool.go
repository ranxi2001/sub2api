package nativeipv6

import (
	"crypto/rand"
	"errors"
	"io"
	"math/big"
	"net/netip"
	"strings"
	"unicode"
)

// MaxAddresses bounds the addresses one deployment may put on an interface.
const MaxAddresses = 8192

var (
	ErrPoolExhausted = errors.New("IPv6 allocation range is exhausted")
	errConfigPrefix  = errors.New("native_ipv6.prefix must be a public IPv6 network from /64 to /120, written without host bits")
	errConfigDevice  = errors.New("native_ipv6.interface must be a network interface name")
)

// Config names the address range this host may allocate from and the interface
// that carries it.
type Config struct {
	Prefix    netip.Prefix
	Interface string
}

// ParseConfig returns nil when the feature is not configured at all. A partial
// or invalid configuration is an error, never a silently disabled feature.
func ParseConfig(prefix, device string) (*Config, error) {
	prefix, device = strings.TrimSpace(prefix), strings.TrimSpace(device)
	if prefix == "" && device == "" {
		return nil, nil
	}
	network, err := netip.ParsePrefix(prefix)
	if err != nil || !isPublicIPv6(network.Addr()) || network != network.Masked() || network.Bits() < 64 || network.Bits() > 120 {
		return nil, errConfigPrefix
	}
	if device == "" || device == "." || device == ".." || len(device) > 15 || strings.HasPrefix(device, "-") || strings.ContainsAny(device, ":/\\") ||
		strings.IndexFunc(device, unicode.IsControl) >= 0 || strings.IndexFunc(device, unicode.IsSpace) >= 0 {
		return nil, errConfigDevice
	}
	return &Config{Prefix: network, Interface: device}, nil
}

// Pick chooses a random unused address. Random choice keeps clear of the low
// addresses that gateways and the host itself usually occupy, and of a second
// deployment sharing the same on-link network.
func Pick(prefix netip.Prefix, used map[netip.Addr]struct{}) (netip.Addr, error) {
	return pick(prefix, used, rand.Reader)
}

func pick(prefix netip.Prefix, used map[netip.Addr]struct{}, random io.Reader) (netip.Addr, error) {
	size := new(big.Int).Lsh(big.NewInt(1), uint(128-prefix.Bits()))
	offset, err := rand.Int(random, size)
	if err != nil {
		return netip.Addr{}, err
	}
	network := prefix.Masked().Addr().As16()
	base := new(big.Int).SetBytes(network[:])
	// At most len(used) candidates are taken and one is the reserved
	// subnet-router address, so this many steps must reach a free one.
	steps := big.NewInt(int64(len(used)) + 2)
	if steps.Cmp(size) > 0 {
		steps = size
	}
	for i := int64(0); i < steps.Int64(); i++ {
		if offset.Sign() != 0 {
			var raw [16]byte
			new(big.Int).Add(base, offset).FillBytes(raw[:])
			address := netip.AddrFrom16(raw)
			if _, taken := used[address]; !taken {
				return address, nil
			}
		}
		offset.Add(offset, big.NewInt(1))
		if offset.Cmp(size) >= 0 {
			offset.SetInt64(0)
		}
	}
	return netip.Addr{}, ErrPoolExhausted
}
