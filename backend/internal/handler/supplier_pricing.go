package handler

import (
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const supplierPriceColumns = `CASE WHEN a.supplier_rate_source<>'none' THEN a.rate_multiplier END applicable_rate,
 a.supplier_rate_source rate_source,a.supplier_rate_version rate_version,a.supplier_rate_previous,
 CASE WHEN a.supplier_review_status='rejected' THEN 'rejected' WHEN a.supplier_rate_accepted THEN 'accepted' WHEN a.supplier_rate_source='none' THEN 'unpriced' ELSE 'awaiting_acceptance' END pricing_status`

func (h *SupplierHandler) Prices(c *gin.Context) {
	h.list(c, `SELECT a.id,a.name,`+supplierPriceColumns+` FROM accounts a WHERE a.supplier_id=$1 AND a.deleted_at IS NULL ORDER BY a.id`, supplierID(c))
}

type supplierRateProductInput struct {
	Name        string   `json:"name" binding:"required,max=120"`
	Platform    string   `json:"platform" binding:"max=64"`
	AccountType string   `json:"account_type" binding:"max=64"`
	PlanKey     string   `json:"plan_key" binding:"max=120"`
	PlanValue   string   `json:"plan_value" binding:"max=120"`
	Rate        *float64 `json:"rate" binding:"required,gte=0"`
	Enabled     *bool    `json:"enabled"`
}

func (h *SupplierHandler) RateProducts(c *gin.Context) {
	h.list(c, `SELECT id,name,platform,account_type,plan_key,plan_value,rate FROM supplier_rate_products WHERE enabled ORDER BY name,id`)
}

func (h *SupplierHandler) AdminRateProducts(c *gin.Context) {
	h.list(c, `SELECT id,name,platform,account_type,plan_key,plan_value,rate,enabled,created_at,updated_at FROM supplier_rate_products ORDER BY name,id`)
}

func (h *SupplierHandler) SaveProduct(c *gin.Context) {
	var input supplierRateProductInput
	if c.Request.Method != "DELETE" && (c.ShouldBindJSON(&input) != nil || strings.TrimSpace(input.Name) == "" || input.Enabled == nil || (input.PlanKey != "" && input.PlanKey != "plan_type" && input.PlanKey != "subscription_type") || (input.PlanKey == "") != (input.PlanValue == "")) {
		c.AbortWithStatus(400)
		return
	}
	ctx := c.Request.Context()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `LOCK TABLE supplier_rate_products IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		supplierError(c, err)
		return
	}
	id := supplierPathID(c)
	args := []any{strings.TrimSpace(input.Name), input.Platform, input.AccountType, input.PlanKey, input.PlanValue, input.Rate, input.Enabled}
	switch c.Request.Method {
	case "POST":
		err = tx.QueryRowContext(ctx, `INSERT INTO supplier_rate_products(name,platform,account_type,plan_key,plan_value,rate,enabled) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, args...).Scan(&id)
	case "PUT":
		err = tx.QueryRowContext(ctx, `UPDATE supplier_rate_products SET name=$1,platform=$2,account_type=$3,plan_key=$4,plan_value=$5,rate=$6,enabled=$7,updated_at=NOW() WHERE id=$8 RETURNING id`, append(args, id)...).Scan(&id)
	case "DELETE":
		err = tx.QueryRowContext(ctx, `DELETE FROM supplier_rate_products WHERE id=$1 RETURNING id`, id).Scan(&id)
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, `UPDATE accounts a SET supplier_product_id=a.supplier_product_id FROM suppliers s WHERE a.supplier_id=s.id AND a.deleted_at IS NULL AND NOT a.supplier_rate_override AND s.default_settlement_rate IS NULL`)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		supplierError(c, err)
		return
	}
	if c.Request.Method == "POST" {
		c.JSON(201, gin.H{"id": id})
		return
	}
	c.Status(204)
}

func (h *SupplierHandler) AdminAssignRateProduct(c *gin.Context) {
	var input struct {
		ProductID *int64 `json:"product_id" binding:"required,gte=0"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.AbortWithStatus(400)
		return
	}
	var id int64
	err := h.db.QueryRowContext(c.Request.Context(), `UPDATE accounts SET supplier_product_id=NULLIF($2::bigint,0) WHERE id=$1 AND supplier_id IS NOT NULL AND deleted_at IS NULL AND ($2=0 OR EXISTS(SELECT 1 FROM supplier_rate_products WHERE id=$2 AND enabled)) RETURNING id`, supplierPathID(c), input.ProductID).Scan(&id)
	if err != nil {
		supplierError(c, err)
		return
	}
	c.Status(204)
}

type supplierOffer struct {
	ID      int64 `json:"id" binding:"gt=0"`
	Version int64 `json:"rate_version" binding:"gt=0"`
}

func (h *SupplierHandler) AcceptRate(c *gin.Context) {
	var input struct {
		Version int64 `json:"rate_version" binding:"gt=0"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.AbortWithStatus(400)
		return
	}
	h.acceptRates(c, []supplierOffer{{supplierPathID(c), input.Version}})
}

func (h *SupplierHandler) AcceptAllRates(c *gin.Context) {
	var input struct {
		Offers []supplierOffer `json:"offers" binding:"required,min=1,dive"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.AbortWithStatus(400)
		return
	}
	sort.Slice(input.Offers, func(left, right int) bool { return input.Offers[left].ID < input.Offers[right].ID })
	h.acceptRates(c, input.Offers)
}

func (h *SupplierHandler) acceptRates(c *gin.Context, offers []supplierOffer) {
	ctx := c.Request.Context()
	sid := supplierID(c)
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	settings, err := service.LoadSupplierBindings(ctx, tx)
	if err != nil {
		supplierError(c, err)
		return
	}
	for _, offer := range offers {
		var version int64
		var available bool
		err = tx.QueryRowContext(ctx, `SELECT supplier_rate_version,supplier_review_status='pending' AND supplier_rate_source<>'none' AND NOT supplier_rate_accepted FROM accounts WHERE id=$1 AND supplier_id=$2 AND deleted_at IS NULL FOR UPDATE`, offer.ID, sid).Scan(&version, &available)
		if err != nil {
			supplierError(c, err)
			return
		}
		if version != offer.Version || !available {
			c.AbortWithStatus(409)
			return
		}
		result, err := tx.ExecContext(ctx, `WITH accepted AS (UPDATE accounts SET supplier_rate_accepted=true,supplier_review_status='approved',supplier_reviewed_at=NOW(),supplier_rate_previous=NULL,schedulable=NOT supplier_paused AND status='active',updated_at=NOW() WHERE id=$1 AND supplier_id=$2 AND supplier_rate_version=$3 RETURNING id,supplier_rate_accepted) INSERT INTO scheduler_outbox(event_type,account_id) SELECT 'account_changed',id FROM accepted WHERE supplier_rate_accepted`, offer.ID, sid, version)
		if err != nil {
			supplierError(c, err)
			return
		}
		if count, _ := result.RowsAffected(); count != 1 {
			c.AbortWithStatus(409)
			return
		}
		if err = settings.ApplySupplierAutoBind(ctx, tx, offer.ID); err != nil {
			supplierError(c, err)
			return
		}
	}
	if err = tx.Commit(); err != nil {
		supplierError(c, err)
		return
	}
	c.JSON(200, gin.H{"accepted": len(offers)})
}
