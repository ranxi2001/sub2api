//go:build integration

package repository

import (
	"database/sql"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSubsiteOwnerGroupPricesPostgres(t *testing.T) {
	db, err := sql.Open("postgres", integrationDSN)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TEMP TABLE subsites (LIKE public.subsites INCLUDING DEFAULTS);
		CREATE TEMP TABLE groups AS SELECT * FROM public.groups WITH NO DATA;
		CREATE TEMP TABLE subsite_groups AS SELECT * FROM public.subsite_groups WITH NO DATA;
		INSERT INTO subsites (id, owner_user_id, site_name, status, markup_rate) VALUES (7,42,'Local','active',0.5);
		INSERT INTO groups (id, name, rate_multiplier, subsite_min_rate_multiplier, subsite_distributable, status)
			SELECT id,'Model',0.08,NULL,true,'active' FROM generate_series(1,4) id;
		UPDATE groups SET subsite_min_rate_multiplier=0.1 WHERE id=2;
		INSERT INTO subsite_groups (subsite_id, group_id, display_name, enabled, markup_override, sell_multiplier)
			VALUES (7,1,'First',true,NULL,0),(7,2,'Second',true,0.25,0),
			(7,3,'Third',true,NULL,0.15),(7,4,'Hidden',false,NULL,0)`)
	require.NoError(t, err)
	svc := service.NewSubsiteService(NewSubsiteRepository(db), nil)
	groups, err := svc.OwnerGroups(t.Context(), 7, 42)
	require.NoError(t, err)
	require.Len(t, groups, 3)
	require.Equal(t, "First", groups[0].DisplayName)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .08, EffectiveSellMultiplier: .12, Source: "global"}, groups[0].SubsiteOwnerPrice)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .1, EffectiveSellMultiplier: .125, Source: "override"}, groups[1].SubsiteOwnerPrice)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .08, EffectiveSellMultiplier: .15, Source: "sell_multiplier"}, groups[2].SubsiteOwnerPrice)

	global, zero := .25, 0.0
	require.NoError(t, svc.SetOwnerMarkup(t.Context(), 7, 42, &global))
	groups, err = svc.OwnerGroups(t.Context(), 7, 42)
	require.NoError(t, err)
	require.Len(t, groups, 3)
	require.Equal(t, .1, groups[0].EffectiveSellMultiplier)
	require.Equal(t, .125, groups[1].EffectiveSellMultiplier)
	require.Equal(t, .15, groups[2].EffectiveSellMultiplier)

	require.NoError(t, svc.SetOwnerOverride(t.Context(), 7, 42, 1, service.SubsiteOwnerOverride{MarkupOverride: &zero}))
	groups, err = svc.OwnerGroups(t.Context(), 7, 42)
	require.NoError(t, err)
	require.NotEmpty(t, groups)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .08, EffectiveSellMultiplier: .08, Source: "override"}, groups[0].SubsiteOwnerPrice)

	require.NoError(t, svc.SetOwnerOverride(t.Context(), 7, 42, 1, service.SubsiteOwnerOverride{}))
	groups, err = svc.OwnerGroups(t.Context(), 7, 42)
	require.NoError(t, err)
	require.NotEmpty(t, groups)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .08, EffectiveSellMultiplier: .1, Source: "global"}, groups[0].SubsiteOwnerPrice)
	alias := "Local customer name"
	require.NoError(t, svc.SetOwnerOverride(t.Context(), 7, 42, 1, service.SubsiteOwnerOverride{DisplayName: &alias}))
	groups, err = svc.OwnerGroups(t.Context(), 7, 42)
	require.NoError(t, err)
	require.Equal(t, alias, groups[0].DisplayName)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .08, EffectiveSellMultiplier: .1, Source: "global"}, groups[0].SubsiteOwnerPrice)
	emptyAlias := ""
	require.NoError(t, svc.SetOwnerOverride(t.Context(), 7, 42, 1, service.SubsiteOwnerOverride{DisplayName: &emptyAlias}))
	groups, err = svc.OwnerGroups(t.Context(), 7, 42)
	require.NoError(t, err)
	require.Empty(t, groups[0].DisplayName)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .08, EffectiveSellMultiplier: .1, Source: "global"}, groups[0].SubsiteOwnerPrice)

	groups, err = svc.OwnerGroups(t.Context(), 7, 43)
	require.NoError(t, err)
	require.Empty(t, groups)
}
