package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type supplierTestAdmin struct {
	service.AdminService
	created []*service.CreateAccountInput
	updated *service.UpdateAccountInput
	deleted int64
	rate    *float64
}

func (admin *supplierTestAdmin) CreateAccount(_ context.Context, input *service.CreateAccountInput) (*service.Account, error) {
	admin.created = append(admin.created, input)
	return &service.Account{ID: int64(len(admin.created))}, nil
}

func (admin *supplierTestAdmin) DeleteAccount(_ context.Context, id int64) error {
	admin.deleted = id
	return nil
}

func (admin *supplierTestAdmin) UpdateAccount(_ context.Context, id int64, input *service.UpdateAccountInput) (*service.Account, error) {
	admin.rate = input.RateMultiplier
	admin.updated = input
	return &service.Account{ID: id}, nil
}

func (admin *supplierTestAdmin) FetchUpstreamSupportedModels(context.Context, *service.Account) ([]string, error) {
	return []string{"gpt-test"}, nil
}

func supplierHandlerFixture(t *testing.T) (*SupplierHandler, sqlmock.Sqlmock, *supplierTestAdmin) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, mock.ExpectationsWereMet())
		_ = db.Close()
	})
	admin := &supplierTestAdmin{}
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	return &SupplierHandler{db: db, client: client, admin: admin, probe: admin}, mock, admin
}

func supplierRequest(method, body string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(method, "/", strings.NewReader(body))
	ctx.Set("supplier_id", int64(42))
	ctx.Params = gin.Params{{Key: "id", Value: "11"}}
	handler(ctx)
	ctx.Writer.WriteHeaderNow()
	return rec
}

func TestSupplierPortalImport(t *testing.T) {
	const item = `{"name":"test","platform":"openai","type":"apikey","credentials":{"api_key":"key"},"declared_rate":4,"supply_forbid_distillation":true}`
	for _, batch := range []bool{false, true} {
		handler, mock, admin := supplierHandlerFixture(t)
		body, count, review := item, 1, "pending"
		var rate *float64
		if batch {
			body, count, review = `{"items":[`+item+`,`+item+`]}`, 2, "pending"
			rate = new(float64)
		}
		mock.ExpectBegin()

		mock.ExpectQuery("SELECT default_settlement_rate FROM suppliers.*FOR SHARE").WithArgs(42).WillReturnRows(sqlmock.NewRows([]string{"rate"}).AddRow(rate))
		for index := 1; index <= count; index++ {
			mock.ExpectExec("UPDATE accounts SET supplier_id=.*supplier_review_status=").WithArgs(index, 42, review, 4.0, false, nil, true, nil).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery("SELECT a.id,a.supplier_review_status").WithArgs(index, 42).WillReturnRows(sqlmock.NewRows([]string{"id", "review", "price", "source", "version", "previous", "state"}).AddRow(index, "pending", rate, "supplier_custom", 1, nil, "awaiting_acceptance"))
		}
		mock.ExpectCommit()
		response := supplierRequest("POST", body, handler.Import)
		require.Equal(t, 201, response.Code, response.Body.String())
		require.Len(t, admin.created, count)
		for _, input := range admin.created {
			require.Equal(t, rate, input.RateMultiplier)
			require.True(t, input.SkipDefaultGroupBind && input.SupplierImport)
			require.Contains(t, input.Credentials["model_mapping"], "gpt-test")
		}
		require.Equal(t, count, strings.Count(response.Body.String(), review))
		require.NotContains(t, response.Body.String(), "group")
		require.NotContains(t, response.Body.String(), "api_key")
	}
}

func TestSupplierDeleteScope(t *testing.T) {
	for _, owned := range []bool{true, false} {
		handler, mock, admin := supplierHandlerFixture(t)
		mock.ExpectBegin()
		guard := mock.ExpectExec(`UPDATE accounts SET schedulable=false WHERE id=\$1 AND supplier_id=\$2 AND deleted_at IS NULL`).WithArgs(11, 42)
		if owned {
			guard.WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			require.Equal(t, 204, supplierRequest("DELETE", "", handler.Delete).Code)
			require.Equal(t, int64(11), admin.deleted)
		} else {
			guard.WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectRollback()
			require.Equal(t, 404, supplierRequest("DELETE", "", handler.Delete).Code)
			require.Zero(t, admin.deleted)
		}
	}
}

func TestSupplierAcceptance(t *testing.T) {
	for _, test := range []struct {
		status  int
		version int64
	}{{404, 0}, {409, 2}, {200, 1}} {
		handler, mock, _ := supplierHandlerFixture(t)
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT key,value FROM settings").WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("supplier_auto_bind_rules", `[{"platform":"openai","group_ids":[7]}]`))
		rows := sqlmock.NewRows([]string{"version", "available"})
		if test.version > 0 {
			rows.AddRow(test.version, true)
		}
		mock.ExpectQuery("SELECT supplier_rate_version.*WHERE id=.*AND supplier_id=.*FOR UPDATE").WithArgs(11, 42).WillReturnRows(rows)
		if test.status == 200 {
			mock.ExpectExec("UPDATE accounts SET supplier_rate_accepted=true.*schedulable=NOT supplier_paused.*supplier_id=").WithArgs(11, 42, 1).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery("SELECT supplier_id,platform.*AND supplier_rate_accepted").WithArgs(11).WillReturnRows(sqlmock.NewRows([]string{"id", "platform", "mapping"}).AddRow(42, "openai", `{}`))
			mock.ExpectExec("SAVEPOINT supplier_bind").WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectQuery("INSERT INTO account_groups").WithArgs(11, 7).WillReturnRows(sqlmock.NewRows([]string{"live"}).AddRow(true))
			mock.ExpectExec("RELEASE SAVEPOINT").WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectExec("UPDATE accounts SET extra").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
		} else {
			mock.ExpectRollback()
		}
		require.Equal(t, test.status, supplierRequest("POST", `{"rate_version":1,"supplier_id":77}`, handler.AcceptRate).Code)
	}
}
func TestSupplierCannotStartUnaccepted(t *testing.T) {
	handler, mock, _ := supplierHandlerFixture(t)
	mock.ExpectQuery("SELECT platform,supplier_review_status,supplier_rate_accepted").WithArgs(11, 42).WillReturnRows(sqlmock.NewRows([]string{"platform", "review", "accepted"}).AddRow("openai", "approved", false))
	require.Equal(t, 409, supplierRequest("PUT", `{"schedulable":true}`, handler.Update).Code)
}
func TestSupplierPricesScoped(t *testing.T) {
	handler, mock, _ := supplierHandlerFixture(t)
	mock.ExpectQuery(`SELECT row_to_json.*WHERE a.supplier_id=\$1 AND a.deleted_at IS NULL`).WithArgs(42).WillReturnRows(sqlmock.NewRows([]string{"row"}).AddRow(`{"id":11,"applicable_rate":0.05}`))
	require.JSONEq(t, `{"items":[{"id":11,"applicable_rate":0.05}]}`, supplierRequest("GET", "", handler.Prices).Body.String())
}

func TestSupplierDefaultRatePatch(t *testing.T) {
	var omitted, cleared, free supplierProfile
	require.NoError(t, json.Unmarshal([]byte(`{"name":"vendor"}`), &omitted))
	require.False(t, omitted.Rate.set)
	require.NoError(t, json.Unmarshal([]byte(`{"default_settlement_rate":null}`), &cleared))
	require.True(t, cleared.Rate.set)
	require.Nil(t, cleared.Rate.value)
	require.NoError(t, json.Unmarshal([]byte(`{"default_settlement_rate":0}`), &free))
	require.True(t, free.Rate.set)
	require.Equal(t, 0.0, *free.Rate.value)
	require.Error(t, json.Unmarshal([]byte(`{"default_settlement_rate":-1}`), &free))
}

func TestSupplierBoardGroupsAndUnbound(t *testing.T) {
	handler, mock, _ := supplierHandlerFixture(t)
	mock.ExpectQuery("SELECT g.id,g.name.*supplier_rate_source.*LEFT JOIN .*account_groups").WillReturnRows(
		sqlmock.NewRows([]string{"gid", "group", "id", "name", "sid", "supplier", "platform", "status", "schedule", "paused", "rate", "rate_source", "pricing_status", "rate_accepted", "product_id", "skipped"}).
			AddRow(7, "group A", 1, "one", 42, "vendor", "openai", "active", true, false, 0.5, "account_custom", "accepted", true, nil, nil).
			AddRow(7, "group A", 2, "two", 42, "vendor", "openai", "active", false, true, 0, "account_custom", "accepted", true, nil, nil).
			AddRow(nil, nil, 3, "three", 42, "vendor", "openai", "active", false, false, 1, "supplier_custom", "awaiting_acceptance", false, nil, `[{"group_id":7,"reason":"supplier_binding_forbidden"}]`).
			AddRow(nil, nil, 4, "four", 42, "vendor", "openai", "active", false, false, 1, "standard_product", "awaiting_acceptance", false, nil, `[]`))
	response := supplierRequest("GET", "", handler.AdminBoard)
	require.Equal(t, 200, response.Code)
	var board struct {
		Groups  []supplierBoardGroup   `json:"groups"`
		Unbound []supplierBoardAccount `json:"unbound"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &board))
	require.Len(t, board.Groups, 1)
	require.Len(t, board.Groups[0].Accounts, 2)
	require.Equal(t, 0.5, *board.Groups[0].Accounts[0].EffectiveRate)
	require.True(t, board.Groups[0].Accounts[1].SupplierPaused)
	require.Len(t, board.Unbound, 2)
	require.Equal(t, "7: supplier_binding_forbidden", board.Unbound[0].Reason)
	require.Equal(t, "no_rule_matched", board.Unbound[1].Reason)
}

func TestSupplierSettingsOnlyReevaluateUnbound(t *testing.T) {
	handler, mock, _ := supplierHandlerFixture(t)
	for _, invalid := range []string{`{}`, `{"rules":[],"overrides":{"0":[1]}}`, `{"rules":[{"platform":"openai","group_ids":[-1]}],"overrides":{}}`} {
		require.Equal(t, 400, supplierRequest("PUT", invalid, handler.AdminSaveSettings).Code)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO settings").WithArgs(`{"42":[]}`, `[]`).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectQuery("SELECT a.id FROM accounts.*NOT EXISTS .*account_groups").WithArgs(0).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectCommit()
	require.Equal(t, 204, supplierRequest("PUT", `{"rules":[],"overrides":{"42":[]}}`, handler.AdminSaveSettings).Code)
}

func TestSupplierScopeRejectsMissingAndDisabledSupplier(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		name string
	}{{"missing"}, {"disabled"}} {
		t.Run(test.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			mock.ExpectQuery("SELECT s.id FROM users").WithArgs(int64(12)).WillReturnRows(sqlmock.NewRows([]string{"id"}))
			engine := gin.New()
			engine.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 12})
				c.Next()
			})
			engine.GET("/supplier", NewSupplierHandler(db).Scope(), func(c *gin.Context) { c.Status(204) })
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, httptest.NewRequest("GET", "/supplier", nil))
			require.Equal(t, 403, response.Code)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestSupplierBillingUsesFrozenAccountCost(t *testing.T) {
	require.Contains(t, supplierCost, "account_stats_cost")
	require.Contains(t, supplierCost, "account_rate_multiplier")
	require.NotContains(t, supplierCost, "supplier_declared_rate")
}

func TestSupplierAccountFilterHidesOtherSupplierAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectQuery("SELECT id FROM accounts WHERE (a.)?id=\\$1 AND (a.)?supplier_id=\\$2").WithArgs(int64(44), int64(12)).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	engine := gin.New()
	handler := NewSupplierHandler(db)
	engine.GET("/supplier/usage", func(c *gin.Context) { c.Set("supplier_id", int64(12)); handler.Usage(c) })
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest("GET", "/supplier/usage?account_id=44", nil))
	require.Equal(t, 404, response.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSupplierFullCreate(t *testing.T) {
	h, m, admin := supplierHandlerFixture(t)
	m.ExpectBegin()
	m.ExpectQuery("SELECT default_settlement_rate FROM suppliers.*FOR SHARE").WithArgs(42).WillReturnRows(sqlmock.NewRows([]string{"rate"}).AddRow(nil))
	m.ExpectExec("UPDATE accounts SET supplier_id=.*supplier_rate_accepted=FALSE,schedulable=FALSE").WithArgs(1, 42, "pending", 0.0, false, nil, nil, true).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectQuery("SELECT a.id,a.supplier_review_status").WithArgs(1, 42).WillReturnRows(sqlmock.NewRows([]string{"id", "review", "price", "source", "version", "previous", "state"}).AddRow(1, "pending", nil, "none", 0, nil, "unpriced"))
	m.ExpectCommit()
	result := supplierRequest("POST", `{"name":"edge","platform":"openai","type":"oauth","credentials":{"access_token":"secret","nested":[{"provider_id":4}]},"extra":{"supplier_auto_bind":true},"concurrency":8,"declared_rate":0,"supply_forbid_coding_annotation":true}`, h.CreateFull)
	require.Equal(t, 201, result.Code)
	require.NotContains(t, result.Body.String(), "secret")
	input := admin.created[0]
	require.True(t, input.SupplierImport && input.SkipDefaultGroupBind)
	require.Equal(t, 8, input.Concurrency)
	require.Empty(t, input.Extra)
	require.Equal(t, "secret", input.Credentials["access_token"])
	nested, ok := input.Credentials["nested"].([]any)
	require.True(t, ok)
	require.Len(t, nested, 1)
	require.Empty(t, nested[0])
}

func TestSupplierFullEditScope(t *testing.T) {
	h, m, _ := supplierHandlerFixture(t)
	m.ExpectBegin()
	m.ExpectQuery("SELECT extra.*supplier_id=.*FOR UPDATE").WithArgs(11, 42).WillReturnRows(sqlmock.NewRows([]string{"binding"}))
	m.ExpectRollback()
	require.Equal(t, 404, supplierRequest("PATCH", "{}", h.EditFull).Code)
	m.ExpectQuery("SELECT id FROM accounts.*supplier_id=").WithArgs(11, 42).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	require.Equal(t, 404, supplierRequest("POST", "{}", h.TestConnection).Code)
}

func TestSupplierFullEdit(t *testing.T) {
	h, m, admin := supplierHandlerFixture(t)
	m.ExpectBegin()
	m.ExpectQuery("SELECT extra.*supplier_id=.*FOR UPDATE").WithArgs(11, 42).WillReturnRows(sqlmock.NewRows([]string{"binding"}).AddRow(`{"rule":7}`))
	m.ExpectExec("UPDATE accounts SET supplier_declared_rate=.*supplier_rate_accepted AND NOT supplier_paused").WithArgs(11, 42, 0.25, true, nil, nil).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("SELECT supplier_unbind").WithArgs(11).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("INSERT INTO scheduler_outbox").WithArgs(11).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectCommit()
	m.ExpectQuery("SELECT row_to_json.*a.supplier_id=").WithArgs(11, 42).WillReturnRows(sqlmock.NewRows([]string{"item"}).AddRow(`{"id":11,"extra":{"supplier_auto_bind":{"rule":7}}}`))
	response := supplierRequest("PATCH", `{"name":"edge","platform":"openai","type":"apikey","declared_rate":0.25,"supply_allow_distillation_group":true,"credentials":{"api_key":"new","provider_key":42},"extra":{"supplier_auto_bind":false,"parent_account_id":1}}`, h.EditFull)
	require.Equal(t, 200, response.Code)
	require.JSONEq(t, `{"id":11,"extra":{}}`, response.Body.String())
	require.Equal(t, map[string]any{"api_key": "new"}, admin.updated.Credentials)
	require.Equal(t, map[string]any{"supplier_auto_bind": json.RawMessage(`{"rule":7}`)}, admin.updated.Extra)
	require.Nil(t, admin.updated.RateMultiplier)
}
