package repository

import (
	"database/sql/driver"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type timeRangeMatcher struct{ start, end time.Time }

func (matcher timeRangeMatcher) Match(value driver.Value) bool {
	valueTime, ok := value.(time.Time)
	return ok && !valueTime.Before(matcher.start) && !valueTime.After(matcher.end)
}

func TestAdminSubsiteGroupsBoundsIndexedUsageBySiteGroupAndTime(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := &subsiteRepository{db: db}
	today := timezone.Today()
	sevenDays := today.AddDate(0, 0, -6)
	before := time.Now().Add(-time.Second)
	after := time.Now().Add(time.Second)
	mock.ExpectQuery(regexp.QuoteMeta("l.group_id=sg.group_id AND l.created_at >= $3 AND l.created_at < $4")).
		WithArgs(int64(17), today, sevenDays, timeRangeMatcher{start: before, end: after}).
		WillReturnRows(sqlmock.NewRows([]string{"group_id", "name", "enabled", "display_name", "purchase", "sell", "today_requests", "today_amount", "week_requests", "week_amount"}).
			AddRow(int64(23), "Channel", true, "Local", 1.0, 1.5, int64(2), 0.25, int64(8), 1.75))
	groups, err := repo.AdminOpsGroups(t.Context(), 17)
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Equal(t, int64(23), groups[0].GroupID)
	require.Equal(t, service.SubsiteUsageWindow{Requests: 2, Amount: .25}, groups[0].Today)
	require.Equal(t, service.SubsiteUsageWindow{Requests: 8, Amount: 1.75}, groups[0].Last7Days)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSubsiteBillingTermsFreezeAbsoluteRates(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := &userGroupRateRepository{db: db}
	for _, distributable := range []bool{true, false} {
		mock.ExpectQuery("SELECT subsite_id FROM users").WithArgs(5).
			WillReturnRows(sqlmock.NewRows([]string{"subsite_id"}).AddRow(3))
		mock.ExpectQuery(`SELECT s.owner_user_id,.*g.rate_multiplier,.*sg.sell_multiplier.*FROM subsites`).WithArgs(3, 7).
			WillReturnRows(sqlmock.NewRows([]string{"owner", "markup", "rate", "distributable", "minimum", "override", "sale"}).
				AddRow(4, .5, 2, distributable, .8, .25, 0))
		if distributable {
			// Merged rate resolution consults the per-user group rate next;
			// no row means the override chain falls through to markup_override.
			mock.ExpectQuery("SELECT rate_multiplier FROM subsite_user_group_rates").WithArgs(3, 5, 7).
				WillReturnRows(sqlmock.NewRows([]string{"rate_multiplier"}))
		}
		terms, err := repo.GetAgentBillingTerms(t.Context(), 5, 7)
		require.NoError(t, err)
		if !distributable {
			require.Nil(t, terms)
			continue
		}
		require.Equal(t, &service.AgentBillingSnapshot{SubsiteID: new(int64(3)), AgentUserID: 4, GroupID: 7,
			CustomerRateMultiplier: 1, PurchaseMultiplier: .8, SellMultiplier: 1}, terms)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSubsiteBatchSettlementSplitsFrozenCharge(t *testing.T) {
	terms := &service.AgentBillingSnapshot{SubsiteID: new(int64(3)), PurchaseMultiplier: 1, SellMultiplier: 1.5}
	cmd, err := batchImageAgentSettlementCommand(&service.BatchImageBalanceHoldCommand{ActualAmount: 1, AgentPricing: terms})
	require.NoError(t, err)
	require.Equal(t, .66666666, cmd.AgentPricing.PurchaseAmount)
	require.Equal(t, .33333334, cmd.AgentPricing.CommissionAmount)
	require.Zero(t, terms.CustomerCost)
}
