package service

import (
	"context"
	"log/slog"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/nativeipv6"
)

// NativeIPv6 exposes address allocation to the admin proxy handler.
func (s *adminServiceImpl) NativeIPv6() *NativeIPv6Service { return s.nativeIPv6 }

func noNativeIPv6Release() {}

// prepareNativeIPv6ForCreate resolves the exit of a new account right before it
// is stored. An explicit choice and the static OAuth pool take precedence over
// automatic assignment; a failed assignment stops creation instead of silently
// connecting the account directly.
func (s *adminServiceImpl) prepareNativeIPv6ForCreate(ctx context.Context, account *Account) (func(), error) {
	if account.ProxyID != nil && *account.ProxyID == 0 {
		// Explicitly direct, as in account updates.
		account.ProxyID = nil
		return noNativeIPv6Release, nil
	}
	if s.nativeIPv6 == nil {
		return noNativeIPv6Release, nil
	}
	if account.ProxyID != nil {
		return noNativeIPv6Release, s.checkNativeIPv6Binding(ctx, *account.ProxyID, []*Account{account})
	}
	if len(account.InitialProxyIDs) > 0 || account.IsGateway() || account.OpenAIRequestProxyEnabled() {
		return noNativeIPv6Release, nil
	}
	if _, observer := ObserverGroupIDs(ctx); observer {
		return noNativeIPv6Release, nil
	}
	auto, err := s.nativeIPv6.AutoAssign(ctx)
	if err != nil || !auto {
		return noNativeIPv6Release, err
	}
	return s.allocateNativeIPv6For(ctx, account)
}

func (s *adminServiceImpl) replaceNativeIPv6ForDuplicate(ctx context.Context, account *Account) (func(), error) {
	if s.nativeIPv6 == nil || account.ProxyID == nil {
		return noNativeIPv6Release, nil
	}
	proxy, err := s.proxyRepo.GetByID(ctx, *account.ProxyID)
	if err != nil {
		return noNativeIPv6Release, err
	}
	if !proxy.IsNativeIPv6() {
		return noNativeIPv6Release, nil
	}
	return s.allocateNativeIPv6For(ctx, account)
}

// allocateNativeIPv6For returns a release function for an account that could not
// be stored. Release refuses to delete an address that did get bound.
func (s *adminServiceImpl) allocateNativeIPv6For(ctx context.Context, account *Account) (func(), error) {
	proxy, err := s.nativeIPv6.Allocate(ctx)
	if err != nil {
		return noNativeIPv6Release, err
	}
	account.ProxyID = &proxy.ID
	return func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := s.DeleteProxy(cleanup, proxy.ID); err != nil {
			slog.Warn("native_ipv6_release_failed", "proxy_id", proxy.ID, "error", err)
		}
	}, nil
}

// checkNativeIPv6Binding turns the database ownership rule into a readable error
// before anything is written. The trigger in migration 445 remains the final
// guard against concurrent writers.
func (s *adminServiceImpl) checkNativeIPv6Binding(ctx context.Context, proxyID int64, accounts []*Account) error {
	if s.nativeIPv6 == nil || proxyID <= 0 {
		return nil
	}
	binding := 0
	for _, account := range accounts {
		if account != nil && (account.ID == 0 || account.ProxyID == nil || *account.ProxyID != proxyID) {
			binding++
		}
	}
	if binding == 0 {
		return nil
	}
	proxy, err := s.proxyRepo.GetByID(ctx, proxyID)
	if err != nil {
		return err
	}
	if !proxy.IsNativeIPv6() {
		return nil
	}
	if binding > 1 {
		return ErrNativeIPv6Assigned
	}
	count, err := s.proxyRepo.CountAccountsByProxyID(ctx, proxyID)
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrNativeIPv6Assigned
	}
	if !proxy.IsActive() || !nativeipv6.IsReady(proxy.Host) {
		return ErrNativeIPv6Unavailable
	}
	return nil
}

func (s *adminServiceImpl) rejectNativeIPv6Backup(ctx context.Context, backupID *int64) error {
	if s.nativeIPv6 == nil || backupID == nil || *backupID <= 0 {
		return nil
	}
	backup, err := s.proxyRepo.GetByID(ctx, *backupID)
	if err != nil {
		return err
	}
	if backup.IsNativeIPv6() {
		return ErrNativeIPv6Backup
	}
	return nil
}

// validateNativeIPv6ProxyUpdate leaves only the name and the switch editable.
// Expiry and fallback would move the account to another exit on their own.
func validateNativeIPv6ProxyUpdate(proxy *Proxy, input *UpdateProxyInput) error {
	if !proxy.IsNativeIPv6() || (input.Protocol != "" && input.Protocol != proxy.Protocol) ||
		(input.Host != "" && input.Host != proxy.Host) || input.Port != 0 ||
		(input.Username != nil && *input.Username != "") || (input.Password != nil && *input.Password != "") {
		return ErrNativeIPv6Managed
	}
	if input.ExpiresAt != nil || input.BackupProxyID != nil || (input.FallbackMode != "" && input.FallbackMode != FallbackModeNone) {
		return infraerrors.BadRequest("NATIVE_IPV6_FALLBACK", "IPv6 出口不支持到期改投和备用代理")
	}
	return nil
}
