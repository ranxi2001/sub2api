package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type supplierModelProbe interface {
	FetchUpstreamSupportedModels(context.Context, *service.Account) ([]string, error)
}

type SupplierHandler struct {
	db          *sql.DB
	client      *ent.Client
	settings    *service.SettingService
	admin       service.AdminService
	accounts    service.AccountRepository
	probe       supplierModelProbe
	concurrency *service.ConcurrencyService
	ops         service.OpsRepository
}

func NewSupplierHandler(db *sql.DB) *SupplierHandler { return &SupplierHandler{db: db} }

func (h *SupplierHandler) Scope() gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok {
			c.AbortWithStatus(401)
			return
		}
		var id int64
		err := h.db.QueryRowContext(c.Request.Context(), `SELECT s.id FROM users u JOIN suppliers s ON s.id=u.supplier_id WHERE u.id=$1 AND u.deleted_at IS NULL AND s.deleted_at IS NULL AND s.status='active'`, subject.UserID).Scan(&id)
		if err != nil {
			c.AbortWithStatus(403)
			return
		}
		c.Set("supplier_id", id)
		c.Next()
	}
}

func supplierID(c *gin.Context) int64 { return c.GetInt64("supplier_id") }
func supplierPathID(c *gin.Context) int64 {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	return id
}

func supplierError(c *gin.Context, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		c.AbortWithStatus(404)
		return
	}
	if strings.Contains(strings.ToLower(err.Error()), "supplier account unavailable") || strings.Contains(strings.ToLower(err.Error()), "supplier policy forbids") {
		c.AbortWithStatus(409)
		return
	}
	c.AbortWithStatus(500)
}

func (h *SupplierHandler) list(c *gin.Context, query string, args ...any) {
	rows, err := h.db.QueryContext(c.Request.Context(), `SELECT row_to_json(item) FROM (`+query+`) item`, args...)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = rows.Close() }()
	items := []json.RawMessage{}
	for rows.Next() {
		var item []byte
		if err = rows.Scan(&item); err != nil {
			supplierError(c, err)
			return
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		supplierError(c, err)
		return
	}
	c.JSON(200, gin.H{"items": items})
}

// Use the request snapshot: usage_logs.account_stats_cost (free-tier quote or total_cost fallback) × account_rate_multiplier, never the current account rate.
const supplierCost = `COALESCE(u.account_stats_cost,usage_free_tier_quote(u.customer_cost_details,u.rate_multiplier),u.total_cost)*COALESCE(u.account_rate_multiplier,1)`

func (h *SupplierHandler) summary(c *gin.Context) (json.RawMessage, error) {
	var data []byte
	err := h.db.QueryRowContext(c.Request.Context(), `SELECT json_build_object('id',s.id,'name',s.name,'contact_name',s.contact_name,'contact_info',s.contact_info,'settlement_note',s.settlement_note,'status',s.status,'default_settlement_rate',s.default_settlement_rate,
 'counts',(SELECT json_build_object('accountCount',COUNT(*),'supplyingCount',COUNT(*) FILTER(WHERE schedulable AND status='active'),'paused',COUNT(*) FILTER(WHERE supplier_paused),'awaiting_acceptance',COUNT(*) FILTER(WHERE supplier_review_status='pending' AND supplier_rate_source<>'none'),'unpriced',COUNT(*) FILTER(WHERE supplier_review_status='pending' AND supplier_rate_source='none')) FROM accounts WHERE supplier_id=s.id AND deleted_at IS NULL),
 'today',(SELECT json_build_object('requests',COUNT(*),'accrued_amount',COALESCE(SUM(`+supplierCost+`),0)) FROM usage_logs u JOIN accounts a ON a.id=u.account_id WHERE a.supplier_id=s.id AND u.created_at>=CURRENT_DATE))
 FROM suppliers s WHERE s.id=$1 AND s.deleted_at IS NULL AND s.status='active'`, supplierID(c)).Scan(&data)
	return data, err
}

func (h *SupplierHandler) Me(c *gin.Context) {
	data, err := h.summary(c)
	if err != nil {
		supplierError(c, err)
		return
	}
	c.JSON(200, data)
}

func (h *SupplierHandler) Overview(c *gin.Context) {
	ctx := c.Request.Context()
	profile, err := h.summary(c)
	if err != nil {
		supplierError(c, err)
		return
	}
	rows, err := h.db.QueryContext(ctx, `SELECT id,platform FROM accounts WHERE supplier_id=$1 AND deleted_at IS NULL ORDER BY platform`, supplierID(c))
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = rows.Close() }()
	platforms := map[int64]string{}
	ids := []int64{}
	active := map[string]int{}
	for rows.Next() {
		var id int64
		var platform string
		if err = rows.Scan(&id, &platform); err != nil {
			supplierError(c, err)
			return
		}
		platforms[id] = platform
		ids = append(ids, id)
		active[platform] = 0
	}
	if err = rows.Err(); err != nil {
		supplierError(c, err)
		return
	}
	loads, err := h.concurrency.GetAccountConcurrencyBatch(ctx, ids)
	if err != nil {
		supplierError(c, err)
		return
	}
	for _, id := range ids {
		active[platforms[id]] += loads[id]
	}
	items := []gin.H{}
	for platform, load := range active {
		var requests, tokens, hourRequests, hourTokens int64
		err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FILTER(WHERE u.created_at>=NOW()-interval '1 minute'),COALESCE(SUM(u.input_tokens+u.output_tokens+u.cache_creation_tokens+u.cache_read_tokens) FILTER(WHERE u.created_at>=NOW()-interval '1 minute'),0),COUNT(*),COALESCE(SUM(u.input_tokens+u.output_tokens+u.cache_creation_tokens+u.cache_read_tokens),0) FROM usage_logs u JOIN accounts a ON u.account_id=a.id WHERE a.supplier_id=$1 AND a.platform=$2 AND a.deleted_at IS NULL AND u.created_at>=NOW()-interval '60 minutes'`, supplierID(c), platform).Scan(&requests, &tokens, &hourRequests, &hourTokens)
		if err != nil {
			supplierError(c, err)
			return
		}
		items = append(items, gin.H{"platform": platform, "rpm": requests, "tpm": tokens, "hour_requests": hourRequests, "hour_tokens": hourTokens, "concurrency": load})
	}
	c.JSON(200, gin.H{"profile": profile, "items": items})
}

func (h *SupplierHandler) Accounts(c *gin.Context) {
	h.list(c, `SELECT a.id,a.name,a.platform,a.type,a.status,a.schedulable,a.supplier_rate_accepted,`+supplierPriceColumns+`,a.supplier_review_status review_status,a.supplier_review_note review_note,
 CASE WHEN a.supplier_review_status='approved' THEN a.rate_multiplier END settlement_rate,a.supplier_declared_rate declared_rate,
 a.supply_allow_distillation_group,a.supply_forbid_distillation,a.supply_forbid_coding_annotation,
 COUNT(u.id) FILTER(WHERE u.created_at>=CURRENT_DATE) today_requests,COUNT(u.id) total_requests,
 COUNT(u.id) FILTER(WHERE u.created_at>=NOW()-interval '60 minutes') hour_requests,
 COALESCE(sum(u.input_tokens+u.output_tokens+u.cache_creation_tokens+u.cache_read_tokens) FILTER(WHERE u.created_at>=CURRENT_DATE),0) today_tokens,
 COALESCE(sum(u.input_tokens+u.output_tokens+u.cache_creation_tokens+u.cache_read_tokens) FILTER(WHERE u.created_at>=NOW()-interval '60 minutes'),0) hour_tokens,
 COALESCE(sum(`+supplierCost+`) FILTER(WHERE u.created_at>=CURRENT_DATE),0) today_cost
 FROM accounts a LEFT JOIN usage_logs u ON u.account_id=a.id WHERE a.supplier_id=$1 AND a.deleted_at IS NULL GROUP BY a.id ORDER BY a.id DESC`, supplierID(c))
}

func (h *SupplierHandler) accountFilter(c *gin.Context) (int64, bool) {
	raw, exists := c.GetQuery("account_id")
	if !exists {
		return 0, true
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		c.AbortWithStatus(400)
		return 0, false
	}
	err = h.db.QueryRowContext(c.Request.Context(), `SELECT id FROM accounts WHERE id=$1 AND supplier_id=$2`, id, supplierID(c)).Scan(&id)
	if err != nil {
		supplierError(c, err)
		return 0, false
	}
	return id, true
}

func (h *SupplierHandler) Rates(c *gin.Context) {
	id, ok := h.accountFilter(c)
	if !ok {
		return
	}
	h.list(c, `SELECT r.account_id,a.name account_name,r.old_rate,r.new_rate,r.created_at FROM supplier_rate_changes r JOIN accounts a ON a.id=r.account_id AND a.supplier_id=r.supplier_id WHERE r.supplier_id=$1 AND ($2::bigint=0 OR r.account_id=$2) ORDER BY r.id DESC`, supplierID(c), id)
}

func (h *SupplierHandler) Billing(c *gin.Context) { h.report(c, true) }
func (h *SupplierHandler) Usage(c *gin.Context)   { h.report(c, false) }

func (h *SupplierHandler) report(c *gin.Context, billing bool) {
	id, ok := h.accountFilter(c)
	if !ok {
		return
	}
	now := time.Now()
	from, err := time.Parse(time.DateOnly, c.DefaultQuery("from", now.AddDate(0, 0, -29).Format(time.DateOnly)))
	to, endErr := time.Parse(time.DateOnly, c.DefaultQuery("to", now.Format(time.DateOnly)))
	if err != nil || endErr != nil || to.Before(from) || to.Sub(from) >= 93*24*time.Hour {
		c.AbortWithStatus(400)
		return
	}
	model, group, failures := "u.model", ",model", ` UNION ALL SELECT account_id,created_at::date,COALESCE(model,''),0,0,0,0,0,1 FROM ops_error_logs WHERE created_at >= $2::date AND created_at < $3::date+1 AND (status_code>=400 OR error_type='transport_error')`
	if billing {
		model, group, failures = "NULL::text", "", ""
	}
	h.list(c, `WITH events(account_id,day,model,requests,input_tokens,output_tokens,cache_tokens,cost,errors) AS (
 SELECT u.account_id,u.created_at::date,`+model+`,1,u.input_tokens,u.output_tokens,u.cache_creation_tokens+u.cache_read_tokens,`+supplierCost+`,0 FROM usage_logs u WHERE u.created_at >= $2::date AND u.created_at < $3::date+1`+failures+`)
 SELECT a.id account_id,a.name account_name,day`+group+`,SUM(requests) requests,SUM(input_tokens) input_tokens,SUM(output_tokens) output_tokens,SUM(cache_tokens) cache_tokens,SUM(errors) errors,SUM(cost) accrued_amount
 FROM events JOIN accounts a ON a.id=events.account_id WHERE a.supplier_id=$1 AND ($4::bigint=0 OR a.id=$4) GROUP BY a.id,day`+group+` ORDER BY day DESC,a.id`+group, supplierID(c), from.Format(time.DateOnly), to.Format(time.DateOnly), id)
}
