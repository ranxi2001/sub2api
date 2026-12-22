package service

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestAppOAuthCumulativeQuota(t *testing.T) {
	p := postUsageBillingParams{Cost: &CostBreakdown{ActualCost: 0.25}, APIKey: &APIKey{Key: "personal"}, APIKeyService: &APIKeyService{}}
	require.False(t, p.shouldDeductAPIKeyQuota())
	p.APIKey.Key = "app:managed"
	require.True(t, p.shouldDeductAPIKeyQuota())
	p.Cost.ActualCost = 0
	require.False(t, p.shouldDeductAPIKeyQuota())
}

func TestAppOAuthConfiguration(t *testing.T) {
	a := OAuthApp{ClientID: "sample", Name: "Sample"}
	require.NoError(t, a.validate())
	require.Equal(t, "disabled", a.Status)
	require.Equal(t, "confirm", a.Consent)
	a.Status = "active"
	a.Allowed = []string{"profile"}
	a.Launch = "https://app.example/start"
	for _, bad := range []string{"https://*.example/callback", "http://app.example/callback", "https://app.example/callback#fragment", "https://app.example/callback?return_url=other", "https://user@app.example/"} {
		a.Redirects = []string{bad}
		require.Error(t, a.validate(), bad)
	}
	a.Redirects = []string{"https://app.example/callback"}
	require.NoError(t, a.validate())
	a.Display = "iframe"
	require.Error(t, a.validate())
	a.Parents = []string{"https://parent.example"}
	require.NoError(t, a.validate())
	a.Parents = []string{"https://PARENT.example:443/"}
	require.NoError(t, a.validate())
	require.Equal(t, []string{"https://parent.example"}, a.Parents)
	a.Required = []string{"email"}
	require.ErrorIs(t, a.validate(), invalidScope)
	a.Required = nil
	a.Allowed = append(a.Allowed, "inference:invoke")
	require.ErrorIs(t, a.validate(), groupUnavailable)
	a.GroupID = 1
	a.Model = "model"
	a.Models = []string{"other"}
	require.ErrorIs(t, a.validate(), modelUnavailable)
}

func TestAppOAuthIconValidation(t *testing.T) {
	webpFixture := "UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA"
	for _, icon := range []string{"", "builtin:chat:#2563eb", "https://cdn.example.com/icon.png?v=2", appIconPrefix + webpFixture} {
		require.True(t, validAppIcon(icon), icon)
	}
	for _, icon := range []string{"builtin:script:#000000", "builtin:chat:red", "http://cdn.example/icon.png", "https://user@cdn.example/icon.png", "javascript:alert(1)", appIconPrefix + "not-base64!", appIconPrefix + "UklGRgAAAABXRUJQ", appIconPrefix + strings.Repeat("A", 140000)} {
		require.False(t, validAppIcon(icon))
	}
}

func TestAppOAuthSameAuthorization(t *testing.T) {
	old := OAuthApp{ClientID: "sample", Name: "Sample", Icon: "builtin:chat:#2563eb", Allowed: []string{"profile"}}
	new := old
	new.Icon = "https://cdn.example.com/icon.png"
	new.Parents = []string{}
	require.True(t, sameAppAuthorization(old, new))
	for _, change := range []func(*OAuthApp){
		func(a *OAuthApp) { a.Quota = 1 },
		func(a *OAuthApp) { a.GroupID = 2 },
		func(a *OAuthApp) { a.Allowed = []string{"email"} },
		func(a *OAuthApp) { a.Redirects = []string{"https://app.example/callback"} },
		func(a *OAuthApp) { a.Display = "iframe" },
	} {
		changed := old
		change(&changed)
		require.False(t, sameAppAuthorization(old, changed))
	}
	new = old
	new.Name = "Renamed"
	new.Description, new.Model = "updated", "other"
	require.True(t, sameAppAuthorization(old, new))
}

func TestAppOAuthRetention(t *testing.T) {
	dsn := os.Getenv("APP_OAUTH_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`SET search_path TO pg_temp;
 CREATE TEMP TABLE oauth_app_codes AS SELECT i AS digest, now()-interval '1 minute' AS expires_at FROM generate_series(1,1001) i;
 INSERT INTO oauth_app_codes VALUES (1002,now()+interval '1 hour');
 CREATE TEMP TABLE oauth_app_sessions AS SELECT i AS id, now()-interval '1 minute' AS expires_at,now()-interval '1 minute' AS deadline FROM generate_series(1,1001) i;
 INSERT INTO oauth_app_sessions VALUES (1002,now()-interval '1 minute',now()+interval '1 day')`)
	require.NoError(t, err)
	require.NoError(t, cleanupExpiredAppOAuth(context.Background(), db))
	var digest, id int
	require.NoError(t, db.QueryRow(`SELECT (SELECT digest FROM oauth_app_codes),(SELECT id FROM oauth_app_sessions)`).Scan(&digest, &id))
	require.Equal(t, 1002, digest)
	require.Equal(t, 1002, id)
}
