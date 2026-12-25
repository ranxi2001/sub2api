//go:build integration

package repository

import (
	"database/sql"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSubsiteEmailVerifiedDomainPostgres(t *testing.T) {
	// Use migrated column types on a private session without changing shared settings.
	db, err := sql.Open("postgres", integrationDSN)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TEMP TABLE users AS SELECT id, subsite_id, deleted_at FROM public.users WITH NO DATA;
		CREATE TEMP TABLE settings AS SELECT key, value FROM public.settings WITH NO DATA;
		CREATE TEMP TABLE subsites AS SELECT id, site_name, status FROM public.subsites WITH NO DATA;
		CREATE TEMP TABLE subsite_domains AS SELECT id, subsite_id, domain, status, verified_at FROM public.subsite_domains WITH NO DATA;
		INSERT INTO users VALUES (1,7,NULL);
		INSERT INTO settings VALUES ('subsites_enabled','true');
		INSERT INTO subsites VALUES (7,'Local','active');
		INSERT INTO subsite_domains VALUES
			(1,7,'pending.example.org','active',NULL),
			(2,7,'first.example.org','active',now()),
			(3,7,'other.example.org','active',now())`)
	require.NoError(t, err)
	r := NewSubsiteRepository(db)
	site, err := r.EmailSite(t.Context(), 1, nil)
	require.NoError(t, err)
	require.Equal(t, "first.example.org", site.MatchedDomain)
	site, err = r.EmailSite(t.Context(), 1, &service.Subsite{ID: 7, MatchedDomain: "other.example.org"})
	require.NoError(t, err)
	require.Equal(t, "other.example.org", site.MatchedDomain)
	_, err = db.Exec("UPDATE subsite_domains SET status='revoked' WHERE id=3")
	require.NoError(t, err)
	_, err = r.EmailSite(t.Context(), 1, site)
	require.ErrorIs(t, err, service.ErrSubsiteUnavailable)
}
