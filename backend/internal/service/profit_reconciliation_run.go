package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const SettingKeyProfitReconciliationEnabled = "profit_reconciliation_enabled"

type ReconciliationReport struct {
	Enabled    bool                `json:"enabled"`
	Day        string              `json:"day"`
	ComputedAt *time.Time          `json:"computed_at"`
	Rows       []ReconciliationRow `json:"rows"`
}

type ReconciliationStore interface {
	ReconciliationEnabled(context.Context) (bool, error)
	SetReconciliationEnabled(context.Context, bool) error
	ReadReconciliation(context.Context, *ReconciliationReport) error
	ReplaceReconciliation(context.Context, time.Time, bool, func(ReconciliationInput) []ReconciliationRow) error
}

func (s *ChannelService) reconciliationStore() (ReconciliationStore, error) {
	if s != nil {
		if r, ok := s.repo.(ReconciliationStore); ok {
			return r, nil
		}
	}
	return nil, infraerrors.ServiceUnavailable("RECONCILIATION_UNAVAILABLE", "Reconciliation unavailable")
}

func (s *ChannelService) SetReconciliationEnabled(ctx context.Context, on bool) error {
	r, err := s.reconciliationStore()
	if err != nil {
		return err
	}
	return r.SetReconciliationEnabled(ctx, on)
}

func (s *ChannelService) Reconciliation(ctx context.Context, day time.Time) (*ReconciliationReport, error) {
	r, err := s.reconciliationStore()
	if err != nil {
		return nil, err
	}
	enabled, err := r.ReconciliationEnabled(ctx)
	if err != nil {
		return nil, err
	}
	out := &ReconciliationReport{Day: day.Format(time.DateOnly), Enabled: enabled, Rows: []ReconciliationRow{}}
	if enabled {
		err = r.ReadReconciliation(ctx, out)
	}
	return out, err
}

func (s *ChannelService) RunReconciliation(ctx context.Context, day time.Time, scheduled bool, billing *BillingService) error {
	start, end := ProfitConsumptionDay(day)
	if end.After(time.Now()) {
		return infraerrors.BadRequest("INVALID_DAY", "Expected a completed consumption day")
	}
	r, err := s.reconciliationStore()
	if err != nil {
		return err
	}
	enabled, err := r.ReconciliationEnabled(ctx)
	if err != nil || !enabled {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return r.ReplaceReconciliation(ctx, start, scheduled, func(in ReconciliationInput) []ReconciliationRow { return reconcileProfit(in, billing) })
}

func (s *ChannelService) ScheduleReconciliation(ctx context.Context, now time.Time, billing *BillingService) error {
	today, _ := ProfitConsumptionDay(now)
	// Limit retries to the low-traffic window, including after a restart.
	if now.Before(today.Add(4*time.Hour+30*time.Minute)) || !now.Before(today.Add(5*time.Hour)) {
		return nil
	}
	return s.RunReconciliation(ctx, today.AddDate(0, 0, -1), true, billing)
}
