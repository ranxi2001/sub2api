package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var _ service.SubsiteOwnerPricingStore = (*subsiteRepository)(nil)
var _ service.SubsiteOwnerPriceResolver = (*subsiteRepository)(nil)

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
 AND sg.enabled AND g.subsite_distributable AND g.deleted_at IS NULL AND g.status='active'`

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

// ResolveOwnerPrices previews the public sale price for the owner's authorized
// groups. A customer's personal override must not affect this reference price.
func (repo *subsiteRepository) ResolveOwnerPrices(ctx context.Context, siteID int64, groupIDs []int64) (map[int64]service.SubsiteOwnerPrice, error) {
	rows, err := repo.db.QueryContext(ctx, `SELECT sg.group_id, s.markup_rate, g.rate_multiplier,
		g.subsite_min_rate_multiplier, sg.markup_override, sg.sell_multiplier
		FROM subsite_groups sg JOIN subsites s ON s.id=sg.subsite_id JOIN groups g ON g.id=sg.group_id
		WHERE sg.subsite_id=$1 AND sg.group_id=ANY($2) AND sg.enabled
		  AND g.subsite_distributable AND g.deleted_at IS NULL AND g.status='active'`, siteID, pq.Array(groupIDs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	site := service.Subsite{ID: siteID}
	prices := make(map[int64]service.SubsiteOwnerPrice, len(groupIDs))
	for rows.Next() {
		group := service.Group{SubsiteDistributable: true}
		offer := service.SubsiteGroup{Enabled: true, PricingGroup: &group}
		if err := rows.Scan(&offer.GroupID, &site.MarkupRate, &group.RateMultiplier,
			&group.SubsiteMinRateMultiplier, &offer.MarkupOverride, &offer.SellMultiplier); err != nil {
			return nil, err
		}
		floor, sell, _, err := service.ResolveSubsiteRates(ctx, &site, offer, 0, nil)
		if err != nil {
			return nil, err
		}
		source := "markup_rate"
		if offer.SellMultiplier > 0 {
			source = "sell_multiplier"
		} else if offer.MarkupOverride != nil {
			source = "markup_override"
		}
		prices[offer.GroupID] = service.SubsiteOwnerPrice{Floor: floor, EffectiveSellMultiplier: sell, Source: source}
	}
	return prices, rows.Err()
}

func (repo *subsiteRepository) SetOwnerOverride(ctx context.Context, siteID, ownerID, groupID int64, override service.SubsiteOwnerOverride) error {
	return subsiteAffected(repo.db.ExecContext(ctx, `UPDATE subsite_groups sg SET markup_override=$4,
 sell_multiplier=COALESCE($5::numeric,0),purchase_multiplier=0,updated_at=now()
 FROM subsites s, groups g WHERE `+ownerGroupFilter+` AND s.status='active' AND sg.group_id=$3`, siteID, ownerID, groupID, override.MarkupOverride, override.SellMultiplier))
}
