//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/nativeipv6"
	"github.com/stretchr/testify/require"
)

type ipv6TestNetwork struct {
	addresses       map[netip.Addr]nativeipv6.AddressState
	addErr, listErr error
	duplicate       bool
	adds, removes   int
}

func (n *ipv6TestNetwork) List(context.Context) (map[netip.Addr]nativeipv6.AddressState, error) {
	return n.addresses, n.listErr
}

func (n *ipv6TestNetwork) Add(_ context.Context, addr netip.Addr) error {
	n.adds++
	if n.addErr != nil {
		return n.addErr
	}
	n.addresses[addr] = nativeipv6.AddressState{PrefixLen: 128, Duplicate: n.duplicate}
	return nil
}

func (n *ipv6TestNetwork) Remove(_ context.Context, addr netip.Addr) error {
	n.removes++
	delete(n.addresses, addr)
	return nil
}

type ipv6TestStore struct {
	ProxyRepository
	issued             []NativeIPv6Address
	readErr, writeErr  error
	owners             int64
	committed, publish chan struct{}
}

func (r *ipv6TestStore) ListNativeIPv6Addresses(context.Context) ([]NativeIPv6Address, error) {
	return r.issued, r.readErr
}

func (r *ipv6TestStore) CreateNativeIPv6Proxy(ctx context.Context, choose func(context.Context, []NativeIPv6Address) (string, error)) (*Proxy, error) {
	host, err := choose(ctx, r.issued)
	if err != nil {
		return nil, err
	}
	if r.writeErr != nil {
		return nil, r.writeErr
	}
	r.issued = append(r.issued, NativeIPv6Address{Host: host})
	if r.committed != nil {
		close(r.committed)
		<-r.publish
	}
	return r.GetByID(ctx, int64(len(r.issued)))
}

func (r *ipv6TestStore) GetByID(_ context.Context, id int64) (*Proxy, error) {
	if id == 99 {
		return &Proxy{ID: id, Protocol: "http", Host: "2001:db8::99", Port: 8080, Status: StatusActive}, nil
	}
	if id <= 0 || id > int64(len(r.issued)) || r.issued[id-1].Deleted {
		return nil, ErrProxyNotFound
	}
	return &Proxy{ID: id, Host: r.issued[id-1].Host, Protocol: nativeipv6.Scheme, Status: StatusActive}, nil
}

func (r *ipv6TestStore) ListByIDs(ctx context.Context, ids []int64) ([]Proxy, error) {
	var result []Proxy
	for _, id := range ids {
		p, err := r.GetByID(ctx, id)
		if err != nil {
			return nil, err
		}
		result = append(result, *p)
	}
	return result, nil
}

func (r *ipv6TestStore) CountAccountsByProxyID(context.Context, int64) (int64, error) {
	return r.owners, nil
}

func (r *ipv6TestStore) Delete(_ context.Context, id int64) error {
	r.issued[id-1].Deleted = true
	return nil
}

func (r *ipv6TestStore) Update(context.Context, *Proxy) error { return nil }

type ipv6TestSettings struct {
	SettingRepository
	values map[string]string
}

func (r *ipv6TestSettings) GetValue(_ context.Context, key string) (string, error) {
	if val, ok := r.values[key]; ok {
		return val, nil
	}
	return "", ErrSettingNotFound
}

func (r *ipv6TestSettings) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}

func newIPv6Fixture(t *testing.T) (*NativeIPv6Service, *ipv6TestStore, *ipv6TestNetwork) {
	t.Helper()
	store := &ipv6TestStore{}
	network := &ipv6TestNetwork{addresses: make(map[netip.Addr]nativeipv6.AddressState)}
	s := NewNativeIPv6Service(config.NativeIPv6Config{Prefix: "2001:db8::/120", Interface: "eth0"}, store, &ipv6TestSettings{values: map[string]string{}})
	s.network = network
	t.Cleanup(func() {
		s.Stop()
		for addr := range network.addresses {
			nativeipv6.SetReady(addr, false)
		}
	})
	return s, store, network
}

func TestNativeIPv6Lifecycle(t *testing.T) {
	ctx := t.Context()
	disabled := NewNativeIPv6Service(config.NativeIPv6Config{}, nil, nil)
	disabled.Start()
	disabled.Stop()
	status, err := disabled.Status(ctx)
	require.NoError(t, err)
	require.Equal(t, NativeIPv6Status{}, status)
	_, err = disabled.Allocate(ctx)
	require.ErrorIs(t, err, ErrNativeIPv6NotConfigured)
	require.ErrorIs(t, disabled.SetAutoAssign(ctx, true), ErrNativeIPv6NotConfigured)
	invalid := NewNativeIPv6Service(config.NativeIPv6Config{Prefix: "2001:db8::/64"}, nil, nil)
	status, err = invalid.Status(ctx)
	require.NoError(t, err)
	require.True(t, status.Configured)
	require.False(t, status.Available)
	require.Contains(t, status.Error, "interface")
	_, err = invalid.Allocate(ctx)
	require.ErrorIs(t, err, ErrNativeIPv6Unavailable)
	require.ErrorIs(t, invalid.SetAutoAssign(ctx, true), ErrNativeIPv6Unavailable)
	s, _, _ := newIPv6Fixture(t)
	done := make(chan struct{})
	go func() { s.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Stop blocked before Start")
	}
	s.Start()
}

func TestNativeIPv6Allocate(t *testing.T) {
	ctx := t.Context()
	s, store, network := newIPv6Fixture(t)
	status, err := s.Status(ctx)
	require.NoError(t, err)
	require.False(t, status.AutoAssign)
	require.NoError(t, s.SetAutoAssign(ctx, true))
	p, err := s.Allocate(ctx)
	require.NoError(t, err)
	require.True(t, p.IsNativeIPv6())
	require.Equal(t, "ipv6://["+p.Host+"]", p.URL())
	require.True(t, nativeipv6.IsReady(p.Host))
	require.Len(t, network.addresses, 1)
	require.Len(t, store.issued, 1)
	status, err = s.Status(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, status.Ready)
	require.True(t, status.AutoAssign)
	require.True(t, status.Available)
	for _, mode := range []string{"add", "duplicate", "write"} {
		t.Run(mode, func(t *testing.T) {
			s, r, n := newIPv6Fixture(t)
			switch mode {
			case "add":
				n.addErr = errors.New("add failed")
			case "duplicate":
				n.duplicate = true
			case "write":
				r.writeErr = errors.New("write failed")
			}
			_, err := s.Allocate(ctx)
			require.ErrorIs(t, err, ErrNativeIPv6Unavailable)
			require.Empty(t, r.issued)
			status, err := s.Status(ctx)
			require.NoError(t, err)
			require.True(t, status.Available, "a failed attempt can be retried")
			require.Equal(t, mode == "add", strings.Contains(status.Error, "add failed"))
			require.Empty(t, n.addresses)
			if mode == "add" {
				require.Zero(t, n.removes, "never remove a competing owner's address")
			} else {
				require.Equal(t, 1, n.removes)
			}
		})
	}
}

func TestNativeIPv6Reconcile(t *testing.T) {
	ctx := t.Context()
	s, store, network := newIPv6Fixture(t)
	a := netip.MustParseAddr("2001:db8::1")
	b, c := a.Next(), a.Next().Next()
	store.issued = []NativeIPv6Address{{Host: a.String()}, {Host: b.String(), Deleted: true}, {Host: c.String()}, {Host: "2001:db8:1::1"}}
	network.addresses[b] = nativeipv6.AddressState{PrefixLen: 128}
	network.addresses[c] = nativeipv6.AddressState{PrefixLen: 128, Duplicate: true}
	nativeipv6.SetReady(b, true)
	s.reconcile(ctx)
	require.Equal(t, 2, network.adds)
	require.Equal(t, 2, network.removes)
	require.NotContains(t, network.addresses, b)
	require.False(t, nativeipv6.IsReady(b.String()))
	for _, phase := range []string{"database", "interface", "recovery"} {
		store.readErr, network.listErr = nil, nil
		if phase == "database" {
			store.readErr = errors.New("database")
		}
		if phase == "interface" {
			network.listErr = errors.New("interface")
		}
		s.reconcile(ctx)
		status, err := s.Status(ctx)
		require.NoError(t, err)
		require.Equal(t, phase == "recovery", status.Available)
		require.Equal(t, phase != "interface", nativeipv6.IsReady(a.String()))
		require.Equal(t, phase != "interface", nativeipv6.IsReady(c.String()))
		if phase == "interface" {
			require.Equal(t, 2, status.Pending)
			require.Zero(t, status.Ready)
		} else {
			require.Zero(t, status.Pending)
			require.Equal(t, 2, status.Ready)
		}
	}
}

// One address taken by another machine must not stop the others, or allocation.
func TestNativeIPv6ReconcileConflict(t *testing.T) {
	ctx := t.Context()
	s, store, network := newIPv6Fixture(t)
	network.duplicate = true
	taken := netip.MustParseAddr("2001:db8::1")
	store.issued = []NativeIPv6Address{{Host: taken.String()}}
	s.reconcile(ctx)
	status, err := s.Status(ctx)
	require.NoError(t, err)
	require.False(t, nativeipv6.IsReady(taken.String()))
	require.Equal(t, 1, status.Pending)
	require.Contains(t, status.Error, taken.String())
	require.True(t, status.Available)
	network.duplicate = false
	_, err = s.Allocate(ctx)
	require.NoError(t, err)
	network.addErr = errors.New("not permitted")
	s.reconcile(ctx)
	status, err = s.Status(ctx)
	require.NoError(t, err)
	require.False(t, status.Available)
}

func TestNativeIPv6ReconcileDuringCommit(t *testing.T) {
	s, store, network := newIPv6Fixture(t)
	store.committed, store.publish = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.Allocate(t.Context())
		done <- err
	}()
	select {
	case <-store.committed:
	case err := <-done:
		t.Fatalf("allocation stopped before commit: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	s.reconcile(ctx)
	close(store.publish)
	require.NoError(t, <-done)
	status, err := s.Status(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, status.Ready)
	require.Zero(t, network.removes)
}

func TestNativeIPv6AccountPriority(t *testing.T) {
	ctx := t.Context()
	s, store, _ := newIPv6Fixture(t)
	admin := &adminServiceImpl{nativeIPv6: s, proxyRepo: store}
	require.NoError(t, s.SetAutoAssign(ctx, true))
	zero, ordinary := int64(0), int64(99)
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		account Account
		want    *int64
	}{
		{"direct", ctx, Account{ProxyID: &zero}, nil},
		{"manual", ctx, Account{ProxyID: &ordinary}, &ordinary},
		{"static", ctx, Account{InitialProxyIDs: []int64{99}}, nil},
		{"gateway", ctx, Account{Platform: PlatformGateway, Type: AccountTypeGateway}, nil},
		{"request", ctx, Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{OpenAIProxyModeKey: OpenAIProxyModeRequest}}, nil},
		{"observer", WithObserverScope(ctx, []int64{1}), Account{}, nil},
		{"restricted", adminaccess.WithPrincipal(ctx, &adminaccess.Principal{}), Account{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := admin.prepareNativeIPv6ForCreate(tc.ctx, &tc.account)
			require.NoError(t, err)
			require.Equal(t, tc.want, tc.account.ProxyID)
			require.Empty(t, store.issued)
		})
	}
	cfg := DefaultOAuthAutoConfig()
	cfg.Enabled, cfg.AutoProxyEnabled = true, true
	cfg.GroupIDs, cfg.StaticProxyIDs = []int64{2}, []int64{12}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, s.settings.Set(ctx, SettingKeyOAuthAutoConfig, string(raw)))
	admin.settingService = NewSettingService(s.settings, nil)
	admin.groupRepo = autoConfigGroups{group: &Group{ID: 2, Platform: PlatformOpenAI, Status: StatusActive}}
	for _, selection := range []*int64{&ordinary, &zero, nil} {
		input := &CreateAccountInput{Platform: PlatformOpenAI, Type: AccountTypeOAuth, ProxyID: selection}
		require.NoError(t, admin.ApplyOAuthAutoConfig(ctx, input))
		require.Equal(t, selection, input.ProxyID)
		if selection == nil {
			require.Equal(t, cfg.StaticProxyIDs, input.InitialProxyIDs)
		} else {
			require.Empty(t, input.InitialProxyIDs)
		}
	}
	status, err := s.Status(ctx)
	require.NoError(t, err)
	require.Equal(t, PlatformOpenAI, status.StaticPoolPlatform)
}

func TestNativeIPv6CreateDuplicateAndConflict(t *testing.T) {
	ctx := t.Context()
	s, store, network := newIPv6Fixture(t)
	repo := newDuplicateAccountRepoStub()
	admin := &adminServiceImpl{nativeIPv6: s, proxyRepo: store, accountRepo: repo, accountDuplicateRepo: repo}
	require.NoError(t, s.SetAutoAssign(ctx, true))
	create := func() (*Account, error) {
		return admin.CreateAccount(ctx, &CreateAccountInput{Name: "native", Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{}, SkipDefaultGroupBind: true})
	}
	repo.atomicCreateErr = errors.New("account write failed")
	_, err := create()
	require.ErrorIs(t, err, repo.atomicCreateErr)
	require.True(t, store.issued[0].Deleted)
	require.Empty(t, network.addresses)
	repo.atomicCreateErr = nil
	a, err := create()
	require.NoError(t, err)
	require.True(t, a.Proxy.IsNativeIPv6())
	require.True(t, a.IsSchedulable())
	require.NoError(t, s.SetAutoAssign(ctx, false))
	copyAccount, err := admin.DuplicateAccount(ctx, a.ID, "admin", "")
	require.NoError(t, err)
	require.NotEqual(t, *a.ProxyID, *copyAccount.ProxyID)
	require.NotEqual(t, a.Proxy.Host, copyAccount.Proxy.Host)
	store.owners = 1
	_, err = admin.UpdateAccount(ctx, copyAccount.ID, &UpdateAccountInput{ProxyID: a.ProxyID})
	require.ErrorIs(t, err, ErrNativeIPv6Assigned)
	require.Equal(t, http.StatusConflict, infraerrors.Code(err))
	store.owners = 0
	free, err := s.Allocate(ctx)
	require.NoError(t, err)
	_, err = admin.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{a.ID, copyAccount.ID}, ProxyID: &free.ID})
	require.ErrorIs(t, err, ErrNativeIPv6Assigned)
	nativeipv6.SetReady(netip.MustParseAddr(a.Proxy.Host), false)
	require.False(t, a.IsSchedulable())
	_, err = resolveInitialProxy(ctx, a, store)
	require.ErrorIs(t, err, ErrNativeIPv6Unavailable)
}

func TestNativeIPv6ManagedProxy(t *testing.T) {
	ctx := t.Context()
	s, store, _ := newIPv6Fixture(t)
	admin := &adminServiceImpl{nativeIPv6: s, proxyRepo: store}
	p, err := s.Allocate(ctx)
	require.NoError(t, err)
	require.False(t, IsInitialStaticProxy(p, time.Now()))
	_, err = admin.CreateProxy(ctx, &CreateProxyInput{Protocol: nativeipv6.Scheme})
	require.ErrorIs(t, err, ErrNativeIPv6Managed)
	_, err = admin.CreateProxy(ctx, &CreateProxyInput{Protocol: "http", BackupProxyID: &p.ID})
	require.ErrorIs(t, err, ErrNativeIPv6Backup)
	now := time.Now()
	for _, update := range []UpdateProxyInput{{Host: "2001:db8::abcd"}, {Port: 80}, {Protocol: "http"}, {ExpiresAt: &now}, {FallbackMode: FallbackModeDirect}} {
		_, err = admin.UpdateProxy(ctx, p.ID, &update)
		require.Error(t, err)
	}
	updated, err := admin.UpdateProxy(ctx, p.ID, &UpdateProxyInput{Name: "renamed", Status: "disabled"})
	require.NoError(t, err)
	require.Equal(t, "renamed", updated.Name)
	require.False(t, (&Account{Proxy: updated, ProxyID: &p.ID, Status: StatusActive, Schedulable: true}).IsSchedulable())
	_, err = admin.UpdateProxy(ctx, 99, &UpdateProxyInput{BackupProxyID: &p.ID, FallbackMode: FallbackModeProxy})
	require.ErrorIs(t, err, ErrNativeIPv6Backup)
	ordinary, err := admin.UpdateProxy(ctx, 99, &UpdateProxyInput{Port: 8888, FallbackMode: FallbackModeDirect})
	require.NoError(t, err)
	require.Equal(t, 8888, ordinary.Port)
	_, change := ResolveProxyFallbackTarget(Proxy{FallbackMode: FallbackModeProxy, BackupProxyID: &p.ID}, map[int64]Proxy{p.ID: *p}, now)
	require.False(t, change)
	for _, keys := range [][2]string{{OpenAIProxyModeKey, OpenAIProxyIDsKey}, {ExcelBPSProxyModeKey, ExcelBPSProxyIDsKey}} {
		a := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{keys[0]: "request", keys[1]: []int64{p.ID}}}
		require.Error(t, admin.validateExcelBPSProxySettings(ctx, a))
		a.Extra[keys[1]] = []int64{99}
		require.NoError(t, admin.validateExcelBPSProxySettings(ctx, a))
	}
}

func TestNativeIPv6ExplicitOAuthProxy(t *testing.T) {
	s, store, _ := newIPv6Fixture(t)
	p, err := s.Allocate(t.Context())
	require.NoError(t, err)
	ctx := WithExplicitOAuthProxy(t.Context(), p.ID)
	raw, err := initialOAuthProxyURL(ctx, store, "")
	require.NoError(t, err)
	require.Equal(t, p.URL(), raw)
	raw, err = initialOAuthProxyURL(WithExplicitOAuthProxy(ctx, 0), store, p.URL())
	require.NoError(t, err)
	require.Empty(t, raw)
	nativeipv6.SetReady(netip.MustParseAddr(p.Host), false)
	_, err = initialOAuthProxyURL(ctx, store, "")
	require.ErrorIs(t, err, ErrNativeIPv6Unavailable)
	_, err = initialOAuthProxyURL(WithExplicitOAuthProxy(ctx, 77), store, "")
	require.ErrorIs(t, err, ErrProxyNotFound)
}

func TestNativeIPv6CustomRelay(t *testing.T) {
	const relay = "https://[2001:db8::8]"
	proxy := &Proxy{ID: 1, Host: "2001:db8::1", Protocol: nativeipv6.Scheme, Status: StatusActive}
	account := &Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth, ProxyID: &proxy.ID, Proxy: proxy,
		Extra: map[string]any{"custom_base_url_enabled": true, "custom_base_url": relay}}
	gateway := &GatewayService{}
	for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
		require.Equal(t, proxy.URL(), account.anthropicTransportProxyURL())
		require.Equal(t, relay+path+"?beta=true", gateway.buildCustomRelayURL(relay, path, account))
	}
	proxy.Protocol, proxy.Port = "http", 8080
	require.Empty(t, account.anthropicTransportProxyURL())
	require.Contains(t, gateway.buildCustomRelayURL(relay, "/v1/messages", account), "&proxy=")
}

func TestNativeIPv6OtherTransports(t *testing.T) {
	const raw = "ipv6://[2001:db8::a]"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://[2001:db8::2]/", nil)
	require.NoError(t, err)
	mint, _, err := codexMintHTTPClient(req, raw, "")
	require.NoError(t, err)
	vertex, err := newVertexServiceAccountHTTPClient(raw)
	require.NoError(t, err)
	dialer := &coderOpenAIWSClientDialer{proxyClients: make(map[string]*openAIWSProxyClientEntry)}
	ws, err := dialer.proxyHTTPClient(raw)
	require.NoError(t, err)
	// Vertex wraps its transport in server timing. Exercise the wrapper too.
	resp, err := vertex.Transport.RoundTrip(req)
	require.Nil(t, resp)
	require.ErrorIs(t, err, nativeipv6.ErrSourceNotReady)
	for _, c := range []*http.Client{mint, ws} {
		tr := c.Transport.(*http.Transport)
		require.Nil(t, tr.Proxy)
		_, err := tr.DialContext(t.Context(), "tcp", "[2001:db8::2]:443")
		require.ErrorIs(t, err, nativeipv6.ErrSourceNotReady)
	}
	p := &Proxy{ID: 1, Protocol: nativeipv6.Scheme, Host: "2001:db8::a", Status: StatusActive}
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Proxy: p, ProxyID: &p.ID}
	require.False(t, isOpenAICodexTicketAccount(a))
	manager := &PluginManager{}
	manager.route.Store(&pluginRoute{rolloutPercent: 100})
	_, handled, err := manager.RoundTripOpenAIOAuth(t.Context(), req, raw, a)
	require.True(t, handled)
	require.ErrorContains(t, err, "IPv6")
}
