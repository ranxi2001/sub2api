package service

import (
	"context"
	"maps"
	"strconv"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Creation, identity edits and deletion share this transaction-scoped lock.
// Never hold it across a provider request: the committed pending order takes
// over identity protection before account validation starts.
func lockBinanceProviderInstance(ctx context.Context, tx *dbent.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('binance-instance:' || $1::text,0))`, id)
	return err
}

func (s *PaymentService) validateBinanceSelectionInTx(ctx context.Context, tx *dbent.Tx, req CreateOrderRequest, sel *payment.InstanceSelection) error {
	changed := func() error {
		return infraerrors.Conflict("BINANCE_INSTANCE_CHANGED", "payment instance changed; retry to select the current configuration")
	}
	id, err := strconv.ParseInt(sel.InstanceID, 10, 64)
	if err != nil || id <= 0 {
		return changed()
	}
	if err := lockBinanceProviderInstance(ctx, tx, id); err != nil {
		return err
	}
	current, err := tx.PaymentProviderInstance.Get(ctx, id)
	if dbent.IsNotFound(err) {
		return changed()
	}
	if err != nil {
		return err
	}
	if current.ProviderKey != payment.TypeBinancePay || !current.Enabled || !payment.InstanceSupportsType(current.SupportedTypes, req.PaymentType) {
		return changed()
	}
	configService := s.configService
	if configService == nil {
		configService = &PaymentConfigService{}
	}
	config, err := configService.decryptConfig(current.Config)
	if err != nil {
		return err
	}
	if current.PaymentMode != "" {
		if config == nil {
			config = map[string]string{}
		}
		config["paymentMode"] = current.PaymentMode
	}
	// Match what the load balancer selected, including optional config. A stale
	// request must retry rather than commit the old UID/credentials and later
	// reconcile using an administrator's replacement configuration.
	if !maps.Equal(config, sel.Config) {
		return changed()
	}
	return nil
}
