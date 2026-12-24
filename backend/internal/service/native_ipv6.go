package service

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/nativeipv6"
)

const (
	settingKeyNativeIPv6AutoAssign = "native_ipv6_auto_assign"

	nativeIPv6ReconcileInterval = 10 * time.Second
	nativeIPv6ReconcileTimeout  = 30 * time.Second
	nativeIPv6AllocateTimeout   = 30 * time.Second
	nativeIPv6ReadyTimeout      = 6 * time.Second
)

var (
	ErrNativeIPv6NotConfigured = infraerrors.BadRequest("NATIVE_IPV6_NOT_CONFIGURED", "尚未配置 IPv6 地址段")
	ErrNativeIPv6Unavailable   = infraerrors.ServiceUnavailable("NATIVE_IPV6_UNAVAILABLE", "IPv6 未就绪，请检查服务器网络配置")
	ErrNativeIPv6Assigned      = infraerrors.Conflict("NATIVE_IPV6_ASSIGNED", "这个 IPv6 已分配给其他账号，每个账号需要单独分配")
	ErrNativeIPv6Managed       = infraerrors.BadRequest("NATIVE_IPV6_MANAGED", "IPv6 出口由服务器分配，不能手动创建或修改地址")
	ErrNativeIPv6Backup        = infraerrors.BadRequest("NATIVE_IPV6_BACKUP", "IPv6 出口只能给一个账号使用，不能作为备用代理")
)

// NativeIPv6Address is a stored source address. Deleted entries stay listed so
// an address is never handed to a second account later.
type NativeIPv6Address struct {
	Host    string
	Deleted bool
}

// NativeIPv6Store keeps allocated addresses as proxy entries.
type NativeIPv6Store interface {
	ListNativeIPv6Addresses(ctx context.Context) ([]NativeIPv6Address, error)
	// CreateNativeIPv6Proxy serializes allocation across instances. choose
	// receives every address ever issued and returns the one to store.
	CreateNativeIPv6Proxy(ctx context.Context, choose func(context.Context, []NativeIPv6Address) (string, error)) (*Proxy, error)
}

// NativeIPv6Status is the administrator view of this instance.
type NativeIPv6Status struct {
	Configured bool   `json:"configured"`
	Available  bool   `json:"available"`
	Prefix     string `json:"prefix"`
	Interface  string `json:"interface"`
	Ready      int    `json:"ready"`
	Pending    int    `json:"pending"`
	Error      string `json:"error,omitempty"`
	AutoAssign bool   `json:"auto_assign"`
	// StaticPoolPlatform names the platform whose new OAuth accounts already get
	// an address from the static proxy pool, which takes precedence.
	StaticPoolPlatform string `json:"static_pool_platform,omitempty"`
}

// NativeIPv6Service keeps allocated addresses present on this host and hands out
// new ones. Every process runs it, including workers without background jobs,
// because each process must know which sources it can really use.
type NativeIPv6Service struct {
	cfg      *nativeipv6.Config
	cfgErr   error
	network  nativeipv6.Network
	store    NativeIPv6Store
	settings SettingRepository

	// Serialize the interface snapshot and publication of committed allocations
	// before taking a database connection. Waiters can still cancel.
	networkOp chan struct{}
	statusMu  sync.RWMutex
	ready     int
	pending   int
	lastErr   error
	blocked   bool  // lastErr also prevents allocating new addresses
	allocErr  error // why the interface refused the latest allocation

	startOnce sync.Once
	stopOnce  sync.Once
	stop      chan struct{}
	done      chan struct{}
}

func NewNativeIPv6Service(cfg config.NativeIPv6Config, store NativeIPv6Store, settings SettingRepository) *NativeIPv6Service {
	parsed, err := nativeipv6.ParseConfig(cfg.Prefix, cfg.Interface)
	s := &NativeIPv6Service{cfg: parsed, cfgErr: err, store: store, settings: settings, networkOp: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	if parsed != nil {
		s.network = nativeipv6.LinuxNetwork{Interface: parsed.Interface}
	}
	return s
}

// Configured also reports partial configuration so errors stay visible.
func (s *NativeIPv6Service) Configured() bool {
	return s != nil && (s.cfg != nil || s.cfgErr != nil)
}

// Start restores addresses once before serving, then keeps them present.
func (s *NativeIPv6Service) Start() {
	if s == nil {
		return
	}
	s.startOnce.Do(func() {
		if s.cfg == nil {
			if s.cfgErr != nil {
				slog.Error("native_ipv6_config_invalid", "error", s.cfgErr)
			}
			close(s.done)
			return
		}
		s.reconcileOnce()
		go s.run()
	})
}

func (s *NativeIPv6Service) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() { close(s.stop) })
	// Never started: there is no loop to wait for.
	s.startOnce.Do(func() { close(s.done) })
	<-s.done
}

func (s *NativeIPv6Service) run() {
	defer close(s.done)
	ticker := time.NewTicker(nativeIPv6ReconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.reconcileOnce()
		}
	}
}

func (s *NativeIPv6Service) reconcileOnce() {
	ctx, cancel := context.WithTimeout(context.Background(), nativeIPv6ReconcileTimeout)
	defer cancel()
	s.reconcile(ctx)
}

// reconcile makes the interface match the stored addresses of this prefix. A
// failed database read keeps the last known state: ownership did not change, and
// closing healthy exits would turn a database blip into an egress outage.
func (s *NativeIPv6Service) reconcile(ctx context.Context) {
	if s.cfg == nil {
		return
	}
	select {
	case s.networkOp <- struct{}{}:
		defer func() { <-s.networkOp }()
	case <-ctx.Done():
		return
	}
	stored, err := s.store.ListNativeIPv6Addresses(ctx)
	if err != nil {
		s.setStatus(-1, -1, err, true)
		return
	}
	var wanted, released []netip.Addr
	for _, item := range stored {
		address, err := netip.ParseAddr(item.Host)
		if err != nil || !s.cfg.Prefix.Contains(address) {
			continue
		}
		if item.Deleted {
			released = append(released, address)
		} else {
			wanted = append(wanted, address)
		}
	}
	for _, address := range released {
		nativeipv6.SetReady(address, false)
	}
	current, err := s.network.List(ctx)
	if err != nil {
		for _, address := range wanted {
			nativeipv6.SetReady(address, false)
		}
		s.setStatus(0, len(wanted), err, true)
		return
	}
	// A conflict affects one address only; firstErr affects every allocation.
	var firstErr, conflict error
	note := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, address := range released {
		if state, present := current[address]; present && state.PrefixLen == 128 {
			note(s.network.Remove(ctx, address))
		}
	}
	var added []netip.Addr
	for _, address := range wanted {
		state, present := current[address]
		if present && !state.Ready() {
			nativeipv6.SetReady(address, false)
		}
		if present && state.Duplicate {
			// Another machine answered for this address. Retry detection later
			// instead of sending from an address that is not exclusively ours.
			if state.PrefixLen != 128 {
				continue
			}
			if err := s.network.Remove(ctx, address); err != nil {
				note(err)
				continue
			}
			present = false
		}
		if !present {
			nativeipv6.SetReady(address, false)
			if err := s.network.Add(ctx, address); err != nil {
				note(err)
				// Missing privileges fail for every address; do not repeat it.
				break
			}
			added = append(added, address)
		}
	}
	if current, err = nativeipv6.WaitReady(ctx, s.network, wanted, nativeIPv6ReadyTimeout); err != nil {
		for _, address := range wanted {
			nativeipv6.SetReady(address, false)
		}
		s.setStatus(0, len(wanted), err, true)
		return
	}
	ready := 0
	for _, address := range wanted {
		state, present := current[address]
		usable := present && state.Ready()
		nativeipv6.SetReady(address, usable)
		if usable {
			ready++
		} else if present && state.Duplicate {
			conflict = errors.New("IPv6 address " + address.String() + " is already used by another machine")
		}
	}
	restored := 0
	for _, address := range added {
		if current[address].Ready() {
			restored++
		}
	}
	// A lasting conflict is retried every cycle; log only real recoveries.
	if restored > 0 {
		slog.Info("native_ipv6_addresses_restored", "count", restored, "ready", ready, "total", len(wanted))
	}
	if firstErr != nil {
		s.setStatus(ready, len(wanted)-ready, firstErr, true)
		return
	}
	s.setStatus(ready, len(wanted)-ready, conflict, false)
}

// setStatus keeps the previous counts when they are unknown (-1).
func (s *NativeIPv6Service) setStatus(ready, pending int, err error, blocked bool) {
	s.statusMu.Lock()
	previous := s.lastErr
	if ready >= 0 {
		s.ready, s.pending = ready, pending
	}
	s.lastErr, s.blocked = err, blocked
	s.statusMu.Unlock()
	if err != nil && (previous == nil || previous.Error() != err.Error()) {
		slog.Warn("native_ipv6_not_ready", "error", err)
	}
}

func (s *NativeIPv6Service) Status(ctx context.Context) (NativeIPv6Status, error) {
	if !s.Configured() {
		return NativeIPv6Status{}, nil
	}
	status := NativeIPv6Status{Configured: true}
	if s.cfgErr != nil {
		status.Error = s.cfgErr.Error()
	} else {
		status.Prefix, status.Interface = s.cfg.Prefix.String(), s.cfg.Interface
		s.statusMu.RLock()
		status.Ready, status.Pending = s.ready, s.pending
		if s.lastErr != nil {
			status.Error = s.lastErr.Error()
		} else if s.allocErr != nil {
			status.Error = s.allocErr.Error()
		}
		status.Available = !s.blocked
		s.statusMu.RUnlock()
	}
	auto, err := s.AutoAssign(ctx)
	if err != nil {
		return NativeIPv6Status{}, err
	}
	status.AutoAssign = auto
	pool, err := GetOAuthAutoConfig(ctx, s.settings)
	if err != nil {
		return NativeIPv6Status{}, err
	}
	if pool.Enabled && pool.AutoProxyEnabled {
		status.StaticPoolPlatform = pool.Platform
	}
	return status, nil
}

// AutoAssign is off until an administrator turns it on, and has no effect on a
// deployment without a configured prefix.
func (s *NativeIPv6Service) AutoAssign(ctx context.Context) (bool, error) {
	if !s.Configured() || s.settings == nil {
		return false, nil
	}
	raw, err := s.settings.GetValue(ctx, settingKeyNativeIPv6AutoAssign)
	if errors.Is(err, ErrSettingNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return raw == "true", nil
}

func (s *NativeIPv6Service) SetAutoAssign(ctx context.Context, enabled bool) error {
	if enabled && s.Configured() && s.cfgErr != nil {
		return ErrNativeIPv6Unavailable.WithCause(s.cfgErr)
	}
	if enabled && !s.Configured() {
		return ErrNativeIPv6NotConfigured
	}
	if s == nil || s.settings == nil {
		return ErrNativeIPv6Unavailable
	}
	return s.settings.Set(ctx, settingKeyNativeIPv6AutoAssign, strconv.FormatBool(enabled))
}

// Allocate puts a new address on the interface, waits until the kernel accepts
// it and only then stores it. A failure leaves neither an entry nor an address.
func (s *NativeIPv6Service) Allocate(ctx context.Context) (*Proxy, error) {
	if !s.Configured() {
		return nil, ErrNativeIPv6NotConfigured
	}
	if s.cfgErr != nil {
		return nil, ErrNativeIPv6Unavailable.WithCause(s.cfgErr)
	}
	ctx, cancel := context.WithTimeout(ctx, nativeIPv6AllocateTimeout)
	defer cancel()
	select {
	case s.networkOp <- struct{}{}:
		defer func() { <-s.networkOp }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var bound netip.Addr
	proxy, err := s.store.CreateNativeIPv6Proxy(ctx, func(ctx context.Context, issued []NativeIPv6Address) (string, error) {
		address, err := s.bindNewAddress(ctx, issued)
		if err != nil {
			return "", err
		}
		bound = address
		return address.String(), nil
	})
	if err != nil {
		if bound.IsValid() {
			s.dropAddress(ctx, bound)
		}
		if errors.Is(err, nativeipv6.ErrPoolExhausted) {
			return nil, infraerrors.Conflict("NATIVE_IPV6_EXHAUSTED", "IPv6 地址段已用完")
		}
		var known *infraerrors.ApplicationError
		if errors.As(err, &known) {
			return nil, err
		}
		slog.Warn("native_ipv6_allocate_failed", "error", err)
		return nil, ErrNativeIPv6Unavailable.WithCause(err)
	}
	if !bound.IsValid() || proxy == nil || proxy.Host != bound.String() {
		return nil, ErrNativeIPv6Unavailable
	}
	nativeipv6.SetReady(bound, true)
	s.statusMu.Lock()
	s.ready++
	s.statusMu.Unlock()
	return proxy, nil
}

func (s *NativeIPv6Service) bindNewAddress(ctx context.Context, issued []NativeIPv6Address) (netip.Addr, error) {
	used := make(map[netip.Addr]struct{}, len(issued))
	active := 0
	for _, item := range issued {
		address, err := netip.ParseAddr(item.Host)
		if err != nil || !s.cfg.Prefix.Contains(address) {
			continue
		}
		used[address] = struct{}{}
		if !item.Deleted {
			active++
		}
	}
	if active >= nativeipv6.MaxAddresses {
		return netip.Addr{}, nativeipv6.ErrPoolExhausted
	}
	current, err := s.network.List(ctx)
	if err != nil {
		return netip.Addr{}, err
	}
	for address := range current {
		used[address] = struct{}{}
	}
	address, err := nativeipv6.Pick(s.cfg.Prefix, used)
	if err != nil {
		return netip.Addr{}, err
	}
	err = s.network.Add(ctx, address)
	s.statusMu.Lock()
	s.allocErr = err
	s.statusMu.Unlock()
	if err != nil {
		return netip.Addr{}, err
	}
	current, err = nativeipv6.WaitReady(ctx, s.network, []netip.Addr{address}, nativeIPv6ReadyTimeout)
	if err == nil {
		if state, present := current[address]; !present || !state.Ready() {
			err = errors.New("the kernel did not accept the new IPv6 address (duplicate address detection failed or timed out)")
		}
	}
	if err != nil {
		s.dropAddress(ctx, address)
		return netip.Addr{}, err
	}
	return address, nil
}

func (s *NativeIPv6Service) dropAddress(ctx context.Context, address netip.Addr) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	nativeipv6.SetReady(address, false)
	if err := s.network.Remove(ctx, address); err != nil {
		slog.Warn("native_ipv6_cleanup_failed", "address", address.String(), "error", err)
	}
}
