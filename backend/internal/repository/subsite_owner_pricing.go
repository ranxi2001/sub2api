package repository

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

var _ service.SubsiteOwnerPricingStore = (*subsiteRepository)(nil)
var _ service.SubsiteOwnerPriceResolver = (*subsiteRepository)(nil)

// ResolveOwnerPrices prices every requested group for the subsite owner's
// catalog view, mirroring the customer-side ResolveSubsiteRates semantics:
// the floor honors the owner's personal group rate, and the configured sell
// price comes from the stored sell multiplier, else floor x (1 + markup)
// with the per-group markup override winning over the site markup rate.
// Every requested group that still exists gets an entry: the service layer
// treats a missing entry as ErrServiceUnavailable.
func (repo *subsiteRepository) ResolveOwnerPrices(ctx context.Context, siteID int64, groupIDs []int64) (map[int64]service.SubsiteOwnerPrice, error) {
	prices := make(map[int64]service.SubsiteOwnerPrice, len(groupIDs))
	if len(groupIDs) == 0 {
		return prices, nil
	}
	var ownerID int64
	var siteMarkup float64
	err := repo.db.QueryRowContext(ctx, `SELECT owner_user_id, markup_rate FROM subsites WHERE id=$1`, siteID).Scan(&ownerID, &siteMarkup)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrSubsiteForbidden
	}
	if err != nil {
		return nil, err
	}
	rows, err := repo.db.QueryContext(ctx, `SELECT g.id, g.rate_multiplier, g.subsite_min_rate_multiplier, sg.markup_override, COALESCE(sg.sell_multiplier, 0)
		FROM groups g
		LEFT JOIN subsite_groups sg ON sg.subsite_id = $1 AND sg.group_id = g.id
		WHERE g.id = ANY($2) AND g.deleted_at IS NULL
		ORDER BY g.id`, siteID, pq.Array(groupIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	type ownerGroupRow struct {
		id             int64
		rate           float64
		minRate        sql.NullFloat64
		markupOverride sql.NullFloat64
		sellMultiplier float64
	}
	var found []ownerGroupRow
	for rows.Next() {
		var row ownerGroupRow
		if err := rows.Scan(&row.id, &row.rate, &row.minRate, &row.markupOverride, &row.sellMultiplier); err != nil {
			return nil, err
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, row := range found {
		var minRate *float64
		if row.minRate.Valid {
			minRate = &row.minRate.Float64
		}
		personal, err := repo.GetUserGroupRate(ctx, siteID, ownerID, row.id)
		if err != nil {
			return nil, err
		}
		floor := service.ComputeSubsiteFloorRateWithOwnerDiscount(row.rate, minRate, personal)
		baseFloor := service.ComputeSubsiteFloorRate(row.rate, minRate)
		configured := floor
		source := "floor"
		switch {
		case row.sellMultiplier > 0:
			configured, source = row.sellMultiplier, "sell_multiplier"
		case row.markupOverride.Valid:
			source = "override"
			if markup := row.markupOverride.Float64; markup > 0 && !math.IsInf(markup, 0) {
				configured = decimal.NewFromFloat(floor).Mul(decimal.NewFromFloat(markup).Add(decimal.NewFromInt(1))).InexactFloat64()
			}
		case siteMarkup > 0 && !math.IsInf(siteMarkup, 0):
			source = "global"
			configured = decimal.NewFromFloat(floor).Mul(decimal.NewFromFloat(siteMarkup).Add(decimal.NewFromInt(1))).InexactFloat64()
		case personal != nil && *personal > 0 && *personal < baseFloor:
			source = "user"
		}
		prices[row.id] = service.SubsiteOwnerPrice{
			Floor:                   floor,
			EffectiveSellMultiplier: service.ComputeSubsiteEffectiveRate(floor, configured, 0),
			Source:                  source,
		}
	}
	return prices, nil
}

func (repo *subsiteRepository) OwnerMarkup(ctx context.Context, siteID, ownerID int64) (float64, error) {
	var rate float64
	err := repo.db.QueryRowContext(ctx, `SELECT markup_rate FROM subsites WHERE id=$1 AND owner_user_id=$2`, siteID, ownerID).Scan(&rate)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, service.ErrSubsiteForbidden
	}
	return rate, err
}

func (repo *subsiteRepository) SetOwnerMarkup(ctx context.Context, siteID, ownerID int64, rate float64) error {
	return subsiteAffected(repo.db.ExecContext(ctx, `UPDATE subsites SET markup_rate=$3, updated_at=now()
 WHERE id=$1 AND owner_user_id=$2 AND status='active'`, siteID, ownerID, rate))
}

const ownerGroupFilter = `sg.subsite_id=s.id AND sg.group_id=g.id AND s.id=$1 AND s.owner_user_id=$2
 AND sg.enabled AND g.is_exclusive IS NOT TRUE AND g.deleted_at IS NULL AND g.status='active'`

func (repo *subsiteRepository) OwnerGroups(ctx context.Context, siteID, ownerID int64) ([]service.SubsiteOwnerGroup, error) {
	rows, err := repo.db.QueryContext(ctx, `SELECT g.id,g.name,sg.display_name,sg.markup_override,NULLIF(sg.sell_multiplier,0)
 FROM subsite_groups sg, subsites s, groups g WHERE `+ownerGroupFilter+` ORDER BY g.id`, siteID, ownerID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	groups := []service.SubsiteOwnerGroup{}
	for rows.Next() {
		var group service.SubsiteOwnerGroup
		if err := rows.Scan(&group.GroupID, &group.GroupName, &group.DisplayName, &group.MarkupOverride, &group.SellMultiplier); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

func (repo *subsiteRepository) SetOwnerOverride(ctx context.Context, siteID, ownerID, groupID int64, override service.SubsiteOwnerOverride) error {
	if override.DisplayName != nil && override.MarkupOverride == nil && override.SellMultiplier == nil {
		return subsiteAffected(repo.db.ExecContext(ctx, `UPDATE subsite_groups sg SET display_name=$4,updated_at=now()
 FROM subsites s, groups g WHERE `+ownerGroupFilter+` AND s.status='active' AND sg.group_id=$3`, siteID, ownerID, groupID, *override.DisplayName))
	}
	return subsiteAffected(repo.db.ExecContext(ctx, `UPDATE subsite_groups sg SET markup_override=$4,
 sell_multiplier=COALESCE($5::numeric,0),purchase_multiplier=0,display_name=COALESCE($6,sg.display_name),updated_at=now()
 FROM subsites s, groups g WHERE `+ownerGroupFilter+` AND s.status='active' AND sg.group_id=$3`, siteID, ownerID, groupID, override.MarkupOverride, override.SellMultiplier, override.DisplayName))
}
