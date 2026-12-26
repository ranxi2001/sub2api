package repository

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Regression for Issue #1483: SubsiteService.OwnerGroups asserts the
// SubsiteOwnerPriceResolver interface, which had no production implementation,
// so every subsite with at least one authorized group got a 503 on the owner
// pricing page. These tests pin the repository implementation and the full
// OwnerGroups chain with authorized (non-empty) groups.

func expectOwnerSite(t *testing.T, mock sqlmock.Sqlmock, siteID, ownerID int64, siteMarkup float64) {
	t.Helper()
	mock.ExpectQuery(`SELECT owner_user_id, markup_rate FROM subsites WHERE id=\$1`).
		WithArgs(siteID).
		WillReturnRows(sqlmock.NewRows([]string{"owner_user_id", "markup_rate"}).AddRow(ownerID, siteMarkup))
}

func expectOwnerPersonalRate(mock sqlmock.Sqlmock, siteID, ownerID, groupID int64, rate *float64) {
	expectation := mock.ExpectQuery(`SELECT rate_multiplier FROM subsite_user_group_rates`).
		WithArgs(siteID, ownerID, groupID)
	rows := sqlmock.NewRows([]string{"rate_multiplier"})
	if rate != nil {
		rows = rows.AddRow(*rate)
	}
	expectation.WillReturnRows(rows)
}

func TestResolveOwnerPricesMarkupSources(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := &subsiteRepository{db: db}
	ctx := context.Background()

	expectOwnerSite(t, mock, 3, 4, 0.5)
	mock.ExpectQuery(`FROM groups g`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id", "rate_multiplier", "subsite_min_rate_multiplier", "markup_override", "sell_multiplier"}).
			AddRow(7, 2.0, nil, nil, 0.0).
			AddRow(8, 1.0, 0.8, 0.25, 0.0).
			AddRow(9, 2.0, nil, nil, 1.5))
	expectOwnerPersonalRate(mock, 3, 4, 7, nil)
	expectOwnerPersonalRate(mock, 3, 4, 8, nil)
	personal := 1.2
	expectOwnerPersonalRate(mock, 3, 4, 9, &personal)

	prices, err := repo.ResolveOwnerPrices(ctx, 3, []int64{7, 8, 9})
	require.NoError(t, err)
	require.Len(t, prices, 3)
	// Site markup applies: floor 2.0 x (1 + 0.5).
	require.Equal(t, service.SubsiteOwnerPrice{Floor: 2.0, EffectiveSellMultiplier: 3.0, Source: "global"}, prices[7])
	// Min rate caps the floor; per-group markup override wins over site markup.
	require.Equal(t, service.SubsiteOwnerPrice{Floor: 0.8, EffectiveSellMultiplier: 1.0, Source: "override"}, prices[8])
	// Owner personal rate lowers the floor; the stored sell multiplier prices the group.
	require.Equal(t, service.SubsiteOwnerPrice{Floor: 1.2, EffectiveSellMultiplier: 1.5, Source: "sell_multiplier"}, prices[9])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestResolveOwnerPricesPersonalAndFloorSources(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := &subsiteRepository{db: db}
	ctx := context.Background()

	expectOwnerSite(t, mock, 3, 4, 0)
	mock.ExpectQuery(`FROM groups g`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id", "rate_multiplier", "subsite_min_rate_multiplier", "markup_override", "sell_multiplier"}).
			AddRow(10, 2.0, nil, nil, 0.0).
			AddRow(11, 2.0, nil, nil, 0.0))
	personal := 1.2
	expectOwnerPersonalRate(mock, 3, 4, 10, &personal)
	expectOwnerPersonalRate(mock, 3, 4, 11, nil)

	prices, err := repo.ResolveOwnerPrices(ctx, 3, []int64{10, 11})
	require.NoError(t, err)
	require.Len(t, prices, 2)
	// No markup anywhere: the owner's personal rate is the effective price.
	require.Equal(t, service.SubsiteOwnerPrice{Floor: 1.2, EffectiveSellMultiplier: 1.2, Source: "user"}, prices[10])
	// Nothing configured at all: sell at the floor.
	require.Equal(t, service.SubsiteOwnerPrice{Floor: 2.0, EffectiveSellMultiplier: 2.0, Source: "floor"}, prices[11])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSubsiteOwnerGroupsReturnsPricedGroups(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := &subsiteRepository{db: db}
	svc := service.NewSubsiteService(repo, nil)
	ctx := context.Background()

	mock.ExpectQuery(`FROM subsite_groups sg, subsites s, groups g`).
		WithArgs(3, 4).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "display_name", "markup_override", "sell_multiplier"}).
			AddRow(7, "GPT Standard", "", nil, nil).
			AddRow(8, "Claude Max", "Claude 专线", 0.25, nil))
	expectOwnerSite(t, mock, 3, 4, 0.5)
	mock.ExpectQuery(`FROM groups g`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id", "rate_multiplier", "subsite_min_rate_multiplier", "markup_override", "sell_multiplier"}).
			AddRow(7, 2.0, nil, nil, 0.0).
			AddRow(8, 1.0, 0.8, 0.25, 0.0))
	expectOwnerPersonalRate(mock, 3, 4, 7, nil)
	expectOwnerPersonalRate(mock, 3, 4, 8, nil)

	groups, err := svc.OwnerGroups(ctx, 3, 4)
	require.NoError(t, err)
	require.Len(t, groups, 2)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: 2.0, EffectiveSellMultiplier: 3.0, Source: "global"}, groups[0].SubsiteOwnerPrice)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: 0.8, EffectiveSellMultiplier: 1.0, Source: "override"}, groups[1].SubsiteOwnerPrice)
	require.NoError(t, mock.ExpectationsWereMet())
}
