package repository

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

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
