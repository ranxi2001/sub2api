package handler

import (
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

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
	mock.ExpectQuery("SELECT id FROM accounts WHERE id=\\$1 AND supplier_id=\\$2").WithArgs(int64(44), int64(12)).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	engine := gin.New()
	handler := NewSupplierHandler(db)
	engine.GET("/supplier/usage", func(c *gin.Context) { c.Set("supplier_id", int64(12)); handler.Usage(c) })
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest("GET", "/supplier/usage?account_id=44", nil))
	require.Equal(t, 404, response.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}
