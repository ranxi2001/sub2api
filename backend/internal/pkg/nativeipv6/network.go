package nativeipv6

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const interfaceAddressFile = "/proc/net/if_inet6"

// Kernel address flags, see linux/if_addr.h.
const (
	flagDADFailed = 0x08
	flagTentative = 0x40
)

// AddressState is one address currently present on the interface.
type AddressState struct {
	PrefixLen int
	Tentative bool
	Duplicate bool
}

// Ready reports whether the kernel accepts the address as a source.
func (s AddressState) Ready() bool { return !s.Tentative && !s.Duplicate }

// Network changes and inspects the addresses of one interface.
type Network interface {
	List(ctx context.Context) (map[netip.Addr]AddressState, error)
	Add(ctx context.Context, address netip.Addr) error
	Remove(ctx context.Context, address netip.Addr) error
}

// LinuxNetwork reads the kernel's address table directly and changes it through
// iproute2, so only the ip command needs CAP_NET_ADMIN.
type LinuxNetwork struct{ Interface string }

func (n LinuxNetwork) List(context.Context) (map[netip.Addr]AddressState, error) {
	table, err := os.ReadFile(interfaceAddressFile)
	if err != nil {
		return nil, errors.New("cannot read IPv6 interface addresses; native IPv6 egress requires Linux with IPv6 enabled")
	}
	return parseInterfaceAddresses(table, n.Interface)
}

func parseInterfaceAddresses(table []byte, device string) (map[netip.Addr]AddressState, error) {
	addresses := map[netip.Addr]AddressState{}
	scanner := bufio.NewScanner(bytes.NewReader(table))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 6 {
			return nil, errors.New("unexpected IPv6 interface address table")
		}
		if fields[5] != device {
			continue
		}
		raw, err := hex.DecodeString(fields[0])
		if err != nil || len(raw) != 16 {
			return nil, errors.New("unexpected IPv6 interface address table")
		}
		_, indexErr := strconv.ParseUint(fields[1], 16, 32)
		_, scopeErr := strconv.ParseUint(fields[3], 16, 8)
		prefixLen, err := strconv.ParseUint(fields[2], 16, 8)
		if indexErr != nil || scopeErr != nil || err != nil || prefixLen > 128 {
			return nil, errors.New("unexpected IPv6 interface address table")
		}
		flags, err := strconv.ParseUint(fields[4], 16, 32)
		if err != nil {
			return nil, errors.New("unexpected IPv6 interface address table")
		}
		addresses[netip.AddrFrom16([16]byte(raw))] = AddressState{
			PrefixLen: int(prefixLen),
			Tentative: flags&flagTentative != 0,
			Duplicate: flags&flagDADFailed != 0,
		}
	}
	return addresses, scanner.Err()
}

// Add uses preferred_lft 0 so unrelated traffic of this host never selects the
// address by itself; explicit binding still works.
func (n LinuxNetwork) Add(ctx context.Context, address netip.Addr) error {
	return n.run(ctx, "add", address, "preferred_lft", "0", "valid_lft", "forever")
}

func (n LinuxNetwork) Remove(ctx context.Context, address netip.Addr) error {
	return n.run(ctx, "del", address)
}

func (n LinuxNetwork) run(ctx context.Context, action string, address netip.Addr, extra ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := append([]string{"-6", "address", action, address.String() + "/128", "dev", n.Interface}, extra...)
	output, err := exec.CommandContext(ctx, "ip", args...).CombinedOutput()
	if err == nil {
		return nil
	}
	detail := strings.TrimSpace(string(output))
	if detail == "" {
		detail = err.Error()
	}
	if len(detail) > 200 {
		detail = detail[:200]
	}
	return fmt.Errorf("cannot change IPv6 addresses on %s (needs iproute2 and CAP_NET_ADMIN): %s", n.Interface, detail)
}

// WaitReady polls until the kernel finished duplicate address detection for
// every address, and returns the last observed table.
func WaitReady(ctx context.Context, network Network, addresses []netip.Addr, timeout time.Duration) (map[netip.Addr]AddressState, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		current, err := network.List(ctx)
		if err != nil {
			return nil, err
		}
		pending := false
		for _, address := range addresses {
			state, present := current[address]
			if present && state.Tentative && !state.Duplicate {
				pending = true
				break
			}
		}
		if !pending {
			return current, nil
		}
		select {
		case <-ctx.Done():
			return current, nil
		case <-ticker.C:
		}
	}
}
