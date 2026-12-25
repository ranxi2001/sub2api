package handler

import (
	"database/sql"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

type SupplierHandler struct{ db *sql.DB }

func NewSupplierHandler(db *sql.DB) *SupplierHandler { return &SupplierHandler{db: db} }

func (h *SupplierHandler) Scope() gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		var supplierID int64
		var status string
		err := h.db.QueryRowContext(c.Request.Context(), `SELECT s.id,s.status FROM users u JOIN suppliers s ON s.id=u.supplier_id WHERE u.id=$1 AND u.deleted_at IS NULL AND s.deleted_at IS NULL`, subject.UserID).Scan(&supplierID, &status)
		if err != nil || status != "active" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "supplier access denied"})
			return
		}
		c.Set("supplier_id", supplierID)
		c.Next()
	}
}

func supplierID(c *gin.Context) int64 {
	id, _ := c.Get("supplier_id")
	value, _ := id.(int64)
	return value
}

func (h *SupplierHandler) Me(c *gin.Context) {
	var profile struct {
		ID             int64  `json:"id"`
		Name           string `json:"name"`
		ContactName    string `json:"contact_name"`
		ContactInfo    string `json:"contact_info"`
		SettlementNote string `json:"settlement_note"`
	}
	err := h.db.QueryRowContext(c.Request.Context(), `SELECT id,name,contact_name,contact_info,settlement_note FROM suppliers WHERE id=$1 AND status='active' AND deleted_at IS NULL`, supplierID(c)).Scan(&profile.ID, &profile.Name, &profile.ContactName, &profile.ContactInfo, &profile.SettlementNote)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "supplier not found"})
		return
	}
	c.JSON(http.StatusOK, profile)
}

func (h *SupplierHandler) Accounts(c *gin.Context) {
	rows, err := h.db.QueryContext(c.Request.Context(), `SELECT id,name,platform,type,status,supplier_review_status,rate_multiplier,supplier_declared_rate,supply_allow_distillation_group,supply_forbid_distillation,supply_forbid_coding_annotation FROM accounts WHERE supplier_id=$1 AND deleted_at IS NULL ORDER BY id DESC`, supplierID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not list accounts"})
		return
	}
	defer rows.Close()
	result := make([]gin.H, 0)
	for rows.Next() {
		var id int64
		var name, platform, accountType, status, review string
		var rate float64
		var declared sql.NullFloat64
		var allow, forbidDistill, forbidCoding bool
		if err := rows.Scan(&id, &name, &platform, &accountType, &status, &review, &rate, &declared, &allow, &forbidDistill, &forbidCoding); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "could not read account"})
			return
		}
		result = append(result, gin.H{"id": id, "name": name, "platform": platform, "type": accountType, "status": status, "review_status": review, "settlement_rate": rate, "declared_rate": declared.Float64, "supply_allow_distillation_group": allow, "supply_forbid_distillation": forbidDistill, "supply_forbid_coding_annotation": forbidCoding})
	}
	c.JSON(http.StatusOK, gin.H{"items": result})
}

func (h *SupplierHandler) Usage(c *gin.Context) {
	rows, err := h.db.QueryContext(c.Request.Context(), `SELECT a.id,a.name,u.model,date_trunc('day',u.created_at)::date,COUNT(*),COALESCE(SUM(u.input_tokens),0),COALESCE(SUM(u.output_tokens),0),COALESCE(SUM(u.cache_creation_tokens+u.cache_read_tokens),0),COALESCE(SUM(u.actual_cost),0) FROM usage_logs u JOIN accounts a ON a.id=u.account_id WHERE a.supplier_id=$1 AND u.created_at >= COALESCE(NULLIF($2,'')::timestamptz,NOW()-INTERVAL '30 days') AND u.created_at < COALESCE(NULLIF($3,'')::timestamptz,NOW()+INTERVAL '1 day') GROUP BY a.id,a.name,u.model,date_trunc('day',u.created_at)::date ORDER BY 4 DESC,a.id,u.model`, supplierID(c), c.Query("from"), c.Query("to"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not load usage"})
		return
	}
	defer rows.Close()
	items := make([]gin.H, 0)
	for rows.Next() {
		var id int64
		var name, model string
		var day any
		var requests, input, output, cache int64
		var cost float64
		if err := rows.Scan(&id, &name, &model, &day, &requests, &input, &output, &cache, &cost); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "could not read usage"})
			return
		}
		items = append(items, gin.H{"account_id": id, "account_name": name, "model": model, "day": day, "requests": requests, "input_tokens": input, "output_tokens": output, "cache_tokens": cache, "accrued_amount": cost})
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *SupplierHandler) AdminList(c *gin.Context) {
	rows, err := h.db.QueryContext(c.Request.Context(), `SELECT id,name,contact_name,contact_info,settlement_note,status,mature_provider_id,created_at FROM suppliers WHERE deleted_at IS NULL ORDER BY id DESC`)
	if err != nil {
		c.JSON(500, gin.H{"error": "could not list suppliers"})
		return
	}
	defer rows.Close()
	items := make([]gin.H, 0)
	for rows.Next() {
		var id int64
		var name, contact, info, note, status string
		var provider sql.NullInt64
		var created any
		if err := rows.Scan(&id, &name, &contact, &info, &note, &status, &provider, &created); err != nil {
			c.JSON(500, gin.H{"error": "could not read suppliers"})
			return
		}
		items = append(items, gin.H{"id": id, "name": name, "contact_name": contact, "contact_info": info, "settlement_note": note, "status": status, "mature_provider_id": provider, "created_at": created})
	}
	c.JSON(200, gin.H{"items": items})
}

func (h *SupplierHandler) AdminCreate(c *gin.Context) {
	var in struct {
		Name           string `json:"name"`
		ContactName    string `json:"contact_name"`
		ContactInfo    string `json:"contact_info"`
		SettlementNote string `json:"settlement_note"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Name == "" {
		c.JSON(400, gin.H{"error": "name is required"})
		return
	}
	var id int64
	if err := h.db.QueryRowContext(c.Request.Context(), `INSERT INTO suppliers(name,contact_name,contact_info,settlement_note) VALUES($1,$2,$3,$4) RETURNING id`, in.Name, in.ContactName, in.ContactInfo, in.SettlementNote).Scan(&id); err != nil {
		c.JSON(500, gin.H{"error": "could not create supplier"})
		return
	}
	c.JSON(201, gin.H{"id": id})
}

func (h *SupplierHandler) ReviewQueue(c *gin.Context) {
	rows, err := h.db.QueryContext(c.Request.Context(), `SELECT id,name,platform,type,supplier_id,supplier_declared_rate FROM accounts WHERE supplier_review_status='pending' AND supplier_id IS NOT NULL AND deleted_at IS NULL ORDER BY id`)
	if err != nil {
		c.JSON(500, gin.H{"error": "could not load review queue"})
		return
	}
	defer rows.Close()
	items := make([]gin.H, 0)
	for rows.Next() {
		var id, sid int64
		var name, platform, typ string
		var rate sql.NullFloat64
		if err := rows.Scan(&id, &name, &platform, &typ, &sid, &rate); err != nil {
			c.JSON(500, gin.H{"error": "could not read review queue"})
			return
		}
		items = append(items, gin.H{"id": id, "name": name, "platform": platform, "type": typ, "supplier_id": sid, "declared_rate": rate})
	}
	c.JSON(200, gin.H{"items": items})
}

func (h *SupplierHandler) Review(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		c.JSON(400, gin.H{"error": "invalid account id"})
		return
	}
	var in struct {
		Action string  `json:"action"`
		Rate   float64 `json:"rate"`
		Note   string  `json:"note"`
	}
	if c.ShouldBindJSON(&in) != nil || (in.Action != "approve" && in.Action != "reject") {
		c.JSON(400, gin.H{"error": "invalid review action"})
		return
	}
	var result sql.Result
	if in.Action == "approve" {
		result, err = h.db.ExecContext(c.Request.Context(), `UPDATE accounts SET supplier_review_status='approved',supplier_reviewed_by=$2,supplier_reviewed_at=NOW(),rate_multiplier=$3,schedulable=FALSE WHERE id=$1 AND supplier_id IS NOT NULL AND supplier_review_status='pending'`, id, userID(c), in.Rate)
	} else {
		result, err = h.db.ExecContext(c.Request.Context(), `UPDATE accounts SET supplier_review_status='rejected',supplier_reviewed_by=$2,supplier_reviewed_at=NOW(),schedulable=FALSE WHERE id=$1 AND supplier_id IS NOT NULL AND supplier_review_status='pending'`, id, userID(c))
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "review failed"})
		return
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		c.JSON(404, gin.H{"error": "pending account not found"})
		return
	}
	c.Status(204)
}

func userID(c *gin.Context) int64 {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		return 0
	}
	return subject.UserID
}
