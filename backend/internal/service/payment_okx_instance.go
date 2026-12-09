package service

import (
	"context"
	"maps"
	"strconv"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Provider edits, deletion and order creation use one transaction lock so a
// selected OKX UID cannot change between checkout selection and reservation.
func lockOKXProviderInstance(ctx context.Context, tx *dbent.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('okx-instance:' || $1::text,0))`, id)
	return err
}

func (s *PaymentService) validateOKXSelectionInTx(ctx context.Context, tx *dbent.Tx, req CreateOrderRequest, sel *payment.InstanceSelection) error {
	changed := func() error {
		return infraerrors.Conflict("OKX_INSTANCE_CHANGED", "payment instance changed; retry to select the current configuration")
	}
	id, err := strconv.ParseInt(sel.InstanceID, 10, 64)
	if err != nil || id <= 0 {
		return changed()
	}
	if err := lockOKXProviderInstance(ctx, tx, id); err != nil {
		return err
	}
	current, err := tx.PaymentProviderInstance.Get(ctx, id)
	if dbent.IsNotFound(err) {
		return changed()
	}
	if err != nil {
		return err
	}
	if current.ProviderKey != payment.TypeOKXPay || !current.Enabled || !payment.InstanceSupportsType(current.SupportedTypes, req.PaymentType) {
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
	if !maps.Equal(config, sel.Config) {
		return changed()
	}
	return nil
}

func (s *PaymentConfigService) updateOKXProviderInstance(ctx context.Context, id int64, req UpdateProviderInstanceRequest) (*dbent.PaymentProviderInstance, error) {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockOKXProviderInstance(ctx, tx, id); err != nil {
		return nil, err
	}
	current, err := tx.PaymentProviderInstance.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.ProviderKey != payment.TypeOKXPay {
		return nil, infraerrors.Conflict("OKX_INSTANCE_CHANGED", "payment instance changed; reload before saving")
	}
	transactional := *s
	transactional.entClient = tx.Client()
	updated, err := transactional.updateProviderInstance(ctx, id, req, current)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated.Unwrap(), nil
}

func (s *PaymentConfigService) deleteOKXProviderInstance(ctx context.Context, id int64) error {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockOKXProviderInstance(ctx, tx, id); err != nil {
		return err
	}
	current, err := tx.PaymentProviderInstance.Get(ctx, id)
	if err != nil {
		return err
	}
	if current.ProviderKey != payment.TypeOKXPay {
		return infraerrors.Conflict("OKX_INSTANCE_CHANGED", "payment instance changed; reload before deleting")
	}
	transactional := *s
	transactional.entClient = tx.Client()
	if err := transactional.deleteProviderInstance(ctx, id); err != nil {
		return err
	}
	return tx.Commit()
}
