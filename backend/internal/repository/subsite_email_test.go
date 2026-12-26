//go:build unit

package repository

import (
	"database/sql"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestSubsiteEmailSiteUsesActiveVerifiedDomain(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT);
	CREATE TABLE users(id INTEGER PRIMARY KEY, subsite_id INTEGER, deleted_at TEXT);
	CREATE TABLE subsites(id INTEGER PRIMARY KEY, site_name TEXT, status TEXT);
	CREATE TABLE subsite_domains(id INTEGER PRIMARY KEY, subsite_id INTEGER, domain TEXT, status TEXT, verified_at TEXT);
	INSERT INTO settings VALUES ('subsites_enabled','true');
	INSERT INTO users VALUES (1,NULL,NULL),(2,7,NULL),(3,8,NULL);
	INSERT INTO subsites VALUES (7,'Local','active'),(8,'Other','suspended');
	INSERT INTO subsite_domains VALUES (1,7,'unverified.example.org','active',NULL),
	(2,7,'first.example.org','active','y'),(3,7,'second.example.org','active','y'),
	(4,8,'other.example.org','active','y');`)
	require.NoError(t, err)
	r := NewSubsiteRepository(db)
	ctx := t.Context()
	main, err := r.EmailSite(ctx, 1, nil)
	require.NoError(t, err)
	require.Nil(t, main)
	site, err := r.EmailSite(ctx, 2, nil)
	require.NoError(t, err)
	require.Equal(t, "first.example.org", site.MatchedDomain)
	request := &service.Subsite{ID: 7, MatchedDomain: "second.example.org"}
	for _, userID := range []int64{0, 2} {
		site, err = r.EmailSite(ctx, userID, request)
		require.NoError(t, err)
		require.Equal(t, "second.example.org", site.MatchedDomain)
	}
	_, err = r.EmailSite(ctx, 1, request)
	require.ErrorIs(t, err, service.ErrSubsiteForbidden)
	_, err = r.EmailSite(ctx, 3, nil)
	require.ErrorIs(t, err, service.ErrSubsiteUnavailable)
	_, err = db.Exec("UPDATE subsite_domains SET status='revoked' WHERE id=3")
	require.NoError(t, err)
	_, err = r.EmailSite(ctx, 2, request)
	require.ErrorIs(t, err, service.ErrSubsiteUnavailable)
	_, err = db.Exec("UPDATE settings SET value='false'")
	require.NoError(t, err)
	_, err = r.EmailSite(ctx, 2, nil)
	require.ErrorIs(t, err, service.ErrSubsiteUnavailable)
}
