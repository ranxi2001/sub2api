package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/ent/setting"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// SetBillingSettlement records the first CNY cutover in the same transaction as
// the policy. The setting row serializes concurrent USD and CNY saves.
func (r *settingRepository) SetBillingSettlement(ctx context.Context, value, currency string) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	const key = service.SettingKeyBillingSettlement
	if err := client.Setting.Create().SetKey(key).SetValue(`{"billing_settlement_currency":"USD"}`).
		OnConflictColumns(setting.FieldKey).Ignore().Exec(ctx); err != nil {
		return err
	}
	current, err := client.Setting.Query().Where(setting.KeyEQ(key)).ForUpdate().Only(ctx)
	if err != nil {
		return err
	}
	var previous service.BillingSettlementConfig
	unknownCutover := json.Unmarshal([]byte(current.Value), &previous) != nil || previous.Currency != "USD"
	if currency == "CNY" || unknownCutover {
		cutover := time.Now().UTC()
		if unknownCutover {
			// A site already in CNY mode with no recorded cutover has no proven USD window.
			cutover = time.Time{}
		}
		if err := client.Setting.Create().SetKey(service.SettingKeyBillingFirstCNY).
			SetValue(cutover.Format(time.RFC3339Nano)).OnConflictColumns(setting.FieldKey).Ignore().Exec(ctx); err != nil {
			return err
		}
	}
	if _, err := current.Update().SetValue(value).Save(ctx); err != nil {
		return err
	}
	return tx.Commit()
}

// profitWindowCurrencyUnknown identifies windows without a proven common
// denomination. Historical usage and supplier records have no common FX snapshot.
func profitWindowCurrencyUnknown(ctx context.Context, tx *sql.Tx, until time.Time) (bool, error) {
	var cutover, active string
	err := tx.QueryRowContext(ctx, `SELECT
 COALESCE((SELECT value FROM settings WHERE key=$1),''),
 COALESCE((SELECT value FROM settings WHERE key=$2),'')`,
		service.SettingKeyBillingFirstCNY, service.SettingKeyBillingSettlement).Scan(&cutover, &active)
	if err != nil {
		return false, fmt.Errorf("read profit settlement currency: %w", err)
	}
	if cutover != "" {
		at, err := time.Parse(time.RFC3339Nano, cutover)
		return err != nil || at.Before(until), nil
	}
	if active == "" {
		return false, nil
	}
	var cfg service.BillingSettlementConfig
	return json.Unmarshal([]byte(active), &cfg) != nil || cfg.Currency != "USD", nil
}

const profitUnverifiedCurrency = "Settlement currency unverified for this window"
