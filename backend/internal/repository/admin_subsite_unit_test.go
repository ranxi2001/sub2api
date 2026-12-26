//go:build unit

package repository

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestSubsiteAuthorizeGroupsIdempotent(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE subsites(id INTEGER PRIMARY KEY, status TEXT);
		CREATE TABLE groups(id INTEGER PRIMARY KEY, name TEXT, subsite_distributable BOOLEAN, deleted_at TEXT);
		CREATE TABLE subsite_groups(subsite_id INTEGER, group_id INTEGER, enabled BOOLEAN,
			display_name TEXT DEFAULT '', purchase_multiplier REAL, sell_multiplier REAL, markup_override REAL, PRIMARY KEY(subsite_id, group_id));
		INSERT INTO subsites VALUES (7,'active'),(8,'closed');
		INSERT INTO groups VALUES (1,'one',TRUE,NULL),(2,'two',TRUE,NULL),(3,'private',FALSE,NULL),(4,'deleted',TRUE,'now');`)
	require.NoError(t, err)
	repo := NewSubsiteRepository(db)
	ctx := context.Background()
	added, err := repo.AuthorizeGroups(ctx, 7, false, []int64{1, 1, 3, 4})
	require.NoError(t, err)
	require.EqualValues(t, 1, added)
	_, err = db.Exec(`UPDATE subsite_groups SET enabled=FALSE,display_name='custom',markup_override=0.25 WHERE group_id=1`)
	require.NoError(t, err)
	for _, expected := range []int64{1, 0} {
		added, err = repo.AuthorizeGroups(ctx, 7, true, nil)
		require.NoError(t, err)
		require.Equal(t, expected, added)
	}
	groups, err := repo.AdminGroups(ctx, 7)
	require.NoError(t, err)
	require.Len(t, groups, 2)
	require.False(t, groups[0].Enabled)
	require.Equal(t, "custom", groups[0].DisplayName)
	var override float64
	require.NoError(t, db.QueryRow(`SELECT markup_override FROM subsite_groups WHERE group_id=1`).Scan(&override))
	require.Equal(t, 0.25, override)
	require.True(t, groups[1].Enabled)
	require.Nil(t, groups[1].PurchaseMultiplier)
	require.Nil(t, groups[1].SellMultiplier)
	added, err = repo.AuthorizeGroups(ctx, 8, true, nil)
	require.NoError(t, err)
	require.Zero(t, added)
}
