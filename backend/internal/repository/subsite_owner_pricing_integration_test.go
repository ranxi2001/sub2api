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
		CREATE TEMP TABLE subsites AS SELECT id,owner_user_id,markup_rate FROM public.subsites WITH NO DATA;
		CREATE TEMP TABLE groups AS SELECT id,name,rate_multiplier,subsite_min_rate_multiplier,
			subsite_distributable,status,deleted_at FROM public.groups WITH NO DATA;
		CREATE TEMP TABLE subsite_groups AS SELECT subsite_id,group_id,display_name,enabled,
			markup_override,sell_multiplier FROM public.subsite_groups WITH NO DATA;
		INSERT INTO subsites VALUES (7,42,0.5);
		INSERT INTO groups SELECT id,'Model',0.08,NULL,true,'active',NULL FROM generate_series(1,4) id;
		UPDATE groups SET subsite_min_rate_multiplier=0.1 WHERE id=2;
		INSERT INTO subsite_groups VALUES (7,1,'First',true,NULL,0),(7,2,'Second',true,0.25,0),
			(7,3,'Third',true,NULL,0.15),(7,4,'Hidden',false,NULL,0)`)
	require.NoError(t, err)
	svc := service.NewSubsiteService(NewSubsiteRepository(db), nil)
	groups, err := svc.OwnerGroups(t.Context(), 7, 42)
	require.NoError(t, err)
	require.Len(t, groups, 3)
	require.Equal(t, "First", groups[0].DisplayName)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .08, EffectiveSellMultiplier: .12, Source: "markup_rate"}, groups[0].SubsiteOwnerPrice)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .1, EffectiveSellMultiplier: .125, Source: "markup_override"}, groups[1].SubsiteOwnerPrice)
	require.Equal(t, service.SubsiteOwnerPrice{Floor: .08, EffectiveSellMultiplier: .15, Source: "sell_multiplier"}, groups[2].SubsiteOwnerPrice)
	groups, err = svc.OwnerGroups(t.Context(), 7, 43)
	require.NoError(t, err)
	require.Empty(t, groups)
}
