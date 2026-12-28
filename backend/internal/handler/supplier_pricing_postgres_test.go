package handler

import (
	"database/sql"
	"net/url"
	"os"
	"testing"

	"github.com/Wei-Shaw/sub2api/migrations"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestSupplierPricingPostgres(t *testing.T) {
	dsn := os.Getenv("SUB2API_SUPPLIER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable local PostgreSQL")
	}
	address, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", address.Hostname())
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	exec := func(query string) { t.Helper(); _, err := db.Exec(query); require.NoError(t, err) }
	exec(`CREATE SCHEMA supplier_pricing_test; SET search_path=supplier_pricing_test`)
	defer exec(`DROP SCHEMA supplier_pricing_test CASCADE`)
	exec(`CREATE TABLE suppliers(id bigint primary key,default_settlement_rate double precision);
    CREATE TABLE accounts(id bigint primary key,name text,supplier_id bigint,platform text,type text,credentials jsonb,extra jsonb,rate_multiplier numeric(10,4) default 1,supplier_rate_override boolean default false,supplier_review_status text default 'pending',supplier_paused boolean default false,schedulable boolean default false,status text default 'active',updated_at timestamptz,deleted_at timestamptz,supplier_reviewed_at timestamptz);
    CREATE TABLE settings(key text,value text); CREATE TABLE scheduler_outbox(event_type text,account_id bigint,payload jsonb);
    CREATE TABLE account_groups(account_id bigint,group_id bigint,unique(account_id,group_id));
    INSERT INTO suppliers VALUES(42,NULL),(43,0.88);
    INSERT INTO accounts(id,name,supplier_id,platform,type) VALUES(11,'mine',42,'openai','oauth'),(12,'private',43,'openai','oauth')`)
	ddl, err := migrations.FS.ReadFile("463_supplier_rate_acceptance_catalog.sql")
	require.NoError(t, err)
	exec(string(ddl))
	exec(`UPDATE accounts SET credentials='{"plan_type":"pro","access_token":"old"}' WHERE id=11`)
	handler := NewSupplierHandler(db)
	check := func(source string, price float64, accepted bool) {
		t.Helper()
		var origin string
		var rate float64
		var active, schedule bool
		require.NoError(t, db.QueryRow(`SELECT supplier_rate_source,rate_multiplier,supplier_rate_accepted,schedulable FROM accounts WHERE id=11`).Scan(&origin, &rate, &active, &schedule))
		require.Equal(t, source, origin)
		require.Equal(t, price, rate)
		require.Equal(t, accepted, active)
		require.Equal(t, accepted, schedule)
	}
	check("none", 1, false)
	require.Equal(t, 201, supplierRequest("POST", `{"name":"Pro","plan_key":"plan_type","plan_value":"pro","platform":"openai","rate":0.05,"enabled":true}`, handler.SaveProduct).Code)
	check("standard_product", 0.05, false)
	_, err = db.Exec(`UPDATE accounts SET schedulable=true WHERE id=11`)
	require.Error(t, err)
	require.Equal(t, 200, supplierRequest("POST", `{"rate_version":1}`, handler.AcceptRate).Code)
	check("standard_product", 0.05, true)
	exec(`INSERT INTO account_groups VALUES(11,7)`)
	t.Run("CredentialRotationPreservesAcceptance", func(t *testing.T) {
		exec(`UPDATE accounts SET credentials=jsonb_set(credentials,'{access_token}','"new"') WHERE id=11`)
		var version int64
		var accepted, schedulable, bound bool
		require.NoError(t, db.QueryRow(`SELECT supplier_rate_version,supplier_rate_accepted,schedulable,
            EXISTS(SELECT 1 FROM account_groups WHERE account_id=11 AND group_id=7)
            FROM accounts WHERE id=11 AND credentials->>'access_token'='new' AND credentials->>'plan_type'='pro'`).Scan(&version, &accepted, &schedulable, &bound))
		require.Equal(t, int64(1), version)
		require.True(t, accepted)
		require.True(t, schedulable)
		require.True(t, bound)
	})
	exec(`UPDATE suppliers SET default_settlement_rate=0.06 WHERE id=42; UPDATE accounts SET supplier_rate_override=false WHERE supplier_id=42`)
	check("supplier_custom", 0.06, false)
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM account_groups`).Scan(&count))
	require.Zero(t, count)
	require.Equal(t, 409, supplierRequest("POST", `{"rate_version":1}`, handler.AcceptRate).Code)
	require.Equal(t, 204, supplierRequest("PUT", `{"rate":0.07}`, handler.AdminRate).Code)
	check("account_custom", 0.07, false)
	response := supplierRequest("GET", "", handler.Prices)
	require.Equal(t, 200, response.Code)
	require.Contains(t, response.Body.String(), "0.07")
	require.NotContains(t, response.Body.String(), "0.88")
	require.NotContains(t, response.Body.String(), "private")
}
