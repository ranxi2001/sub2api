package handler

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type supplierWrite struct {
	supplyPolicy
	Name        string         `json:"name" binding:"required,max=100"`
	Notes       *string        `json:"notes"`
	Platform    string         `json:"platform" binding:"required"`
	Type        string         `json:"type" binding:"required,oneof=oauth setup-token apikey upstream bedrock service_account gateway"`
	Credentials map[string]any `json:"credentials"`
	Extra       map[string]any `json:"extra"`
	ProxyID     *int64         `json:"proxy_id"`
	Concurrency *int           `json:"concurrency"`
	Priority    *int           `json:"priority"`
	LoadFactor  *int           `json:"load_factor"`
	StreamOnly  *bool          `json:"stream_only"`
	ExpiresAt   *int64         `json:"expires_at"`
	AutoPause   *bool          `json:"auto_pause_on_expired"`
	Rate        *float64       `json:"declared_rate" binding:"required,gte=0"`
	Status      string         `json:"status" binding:"omitempty,oneof=active inactive error"`
}

func cleanSupplierFields(value any) {
	switch fields := value.(type) {
	case map[string]any:
		for key, child := range fields {
			name := strings.ToLower(key)
			if strings.Contains(name, "group") || strings.Contains(name, "bind") || strings.Contains(name, "settlement") || strings.HasPrefix(name, "supplier_") || strings.HasPrefix(name, "upstream_billing") || strings.HasPrefix(name, "upstream_channel") || strings.HasPrefix(name, "provider_") || strings.Contains(name, "rate_multiplier") || name == "parent_account_id" {
				delete(fields, key)
				continue
			}
			cleanSupplierFields(child)
		}
	case []any:
		for _, child := range fields {
			cleanSupplierFields(child)
		}
	}
}

func (input *supplierWrite) bind(c *gin.Context) bool {
	if c.ShouldBindJSON(input) != nil || strings.TrimSpace(input.Name) == "" {
		c.AbortWithStatus(400)
		return false
	}
	cleanSupplierFields(input.Credentials)
	cleanSupplierFields(input.Extra)
	return true
}

func (h *SupplierHandler) CreateFull(c *gin.Context) {
	var input supplierWrite
	if !input.bind(c) {
		return
	}
	if input.Credentials == nil {
		c.AbortWithStatus(400)
		return
	}
	create := service.CreateAccountInput{Name: input.Name, Notes: input.Notes, Platform: input.Platform, Type: input.Type, Credentials: input.Credentials, Extra: input.Extra, ProxyID: input.ProxyID, Concurrency: 1, Priority: 50, LoadFactor: input.LoadFactor, StreamOnly: input.StreamOnly, ExpiresAt: input.ExpiresAt, AutoPauseOnExpired: input.AutoPause}
	if input.Concurrency != nil {
		create.Concurrency = *input.Concurrency
	}
	if input.Priority != nil {
		create.Priority = *input.Priority
	}
	h.createSupplierAccounts(c, []SupplierImportAccount{{supplyPolicy: input.supplyPolicy, Rate: input.Rate}}, []service.CreateAccountInput{create}, false)
}

func (h *SupplierHandler) EditFull(c *gin.Context) {
	ctx := c.Request.Context()
	id, sid := supplierPathID(c), supplierID(c)
	tx, err := h.client.Tx(ctx)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	ctx = ent.NewTxContext(ctx, tx)
	client := tx.Client()
	rows, err := client.QueryContext(ctx, `SELECT extra->'supplier_auto_bind' FROM accounts WHERE id=$1 AND supplier_id=$2 AND deleted_at IS NULL FOR UPDATE`, id, sid)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if rows.Err() != nil {
			supplierError(c, rows.Err())
		} else {
			c.AbortWithStatus(404)
		}
		return
	}
	var binding []byte
	if err = rows.Scan(&binding); err != nil {
		supplierError(c, err)
		return
	}
	_ = rows.Close()
	var input supplierWrite
	if !input.bind(c) {
		return
	}
	if len(binding) > 0 && input.Extra != nil {
		input.Extra["supplier_auto_bind"] = json.RawMessage(binding)
	}
	unit := 1.0
	_, err = h.admin.UpdateAccount(ctx, id, &service.UpdateAccountInput{Name: input.Name, Notes: input.Notes, Platform: input.Platform, Type: input.Type, Credentials: input.Credentials, Extra: input.Extra, ProxyID: input.ProxyID, Concurrency: input.Concurrency, Priority: input.Priority, LoadFactor: input.LoadFactor, StreamOnly: input.StreamOnly, ExpiresAt: input.ExpiresAt, AutoPauseOnExpired: input.AutoPause, Status: input.Status, GroupRateMultiplier: &unit})
	if err != nil {
		c.AbortWithStatus(422)
		return
	}
	_, err = client.ExecContext(ctx, `UPDATE accounts SET supplier_declared_rate=$3,supply_allow_distillation_group=COALESCE($4,supply_allow_distillation_group),supply_forbid_distillation=COALESCE($5,supply_forbid_distillation),supply_forbid_coding_annotation=COALESCE($6,supply_forbid_coding_annotation),schedulable=(schedulable AND supplier_review_status='approved' AND supplier_rate_accepted AND NOT supplier_paused) WHERE id=$1 AND supplier_id=$2 AND deleted_at IS NULL`, id, sid, input.Rate, input.Allow, input.Distillation, input.Coding)
	if err == nil {
		_, err = client.ExecContext(ctx, `SELECT supplier_unbind($1,NULL)`, id)
	}
	if err == nil {
		_, err = client.ExecContext(ctx, `INSERT INTO scheduler_outbox(event_type,account_id) VALUES('account_changed',$1)`, id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		supplierError(c, err)
		return
	}
	h.Detail(c)
}

const supplierColumns = `a.id,a.name,a.notes,a.platform,a.type,a.status,a.proxy_id,a.concurrency,a.priority,a.load_factor,a.stream_only,a.created_at,a.updated_at,extract(epoch from a.expires_at)::bigint expires_at,a.auto_pause_on_expired,a.schedulable,a.rate_limited_at,a.rate_limit_reset_at,a.overload_until,a.temp_unschedulable_until,a.session_window_start,a.session_window_end,a.session_window_status,a.supplier_review_status review_status,a.supplier_declared_rate declared_rate,a.supplier_rate_accepted,
 ` + supplierPriceColumns + `,
 a.supply_allow_distillation_group,a.supply_forbid_distillation,a.supply_forbid_coding_annotation`

func (h *SupplierHandler) Detail(c *gin.Context) {
	var raw []byte
	err := h.db.QueryRowContext(c.Request.Context(), `SELECT row_to_json(item) FROM (SELECT `+supplierColumns+`,credentials,extra FROM accounts a WHERE a.id=$1 AND a.supplier_id=$2 AND a.deleted_at IS NULL) item`, supplierPathID(c), supplierID(c)).Scan(&raw)
	if err != nil {
		supplierError(c, err)
		return
	}
	var item map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err = decoder.Decode(&item); err != nil {
		supplierError(c, err)
		return
	}
	cleanSupplierFields(item["credentials"])
	cleanSupplierFields(item["extra"])
	c.JSON(200, item)
}

func (h *SupplierHandler) Accounts(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("page_size"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	sort := c.Query("sort_by")
	switch sort {
	case "name", "id", "priority", "created_at", "status", "schedulable":
	case "capacity", "current_concurrency":
		sort = "concurrency"
	default:
		sort = "id"
	}
	order := " DESC"
	if c.Query("sort_order") == "asc" {
		order = " ASC"
	}
	ctx := c.Request.Context()
	var raw []byte
	err := h.db.QueryRowContext(ctx, `WITH matching AS (SELECT `+supplierColumns+` FROM accounts a
 WHERE a.supplier_id=$1 AND a.deleted_at IS NULL AND ($2='' OR a.platform=$2) AND ($3='' OR a.type=$3)
 AND ($4='' OR a.status=$4 OR ($4='rate_limited' AND a.rate_limit_reset_at>NOW())
 OR ($4='temp_unschedulable' AND a.temp_unschedulable_until>NOW()) OR ($4='unschedulable' AND NOT a.schedulable))
 AND ($5='' OR a.name ILIKE '%'||$5||'%')),
 page_rows AS (SELECT * FROM matching ORDER BY `+sort+order+`,id DESC LIMIT $6 OFFSET $7)
 SELECT json_build_object('items',COALESCE((SELECT json_agg(item) FROM (
 SELECT p.*,w.* FROM page_rows p CROSS JOIN LATERAL (
 SELECT count(*) FILTER(WHERE u.created_at>=CURRENT_DATE) today_requests,
 count(*) FILTER(WHERE u.created_at>=NOW()-interval '60 minutes') hour_requests,
 COALESCE(sum(u.input_tokens+u.output_tokens+u.cache_creation_tokens+u.cache_read_tokens) FILTER(WHERE u.created_at>=CURRENT_DATE),0) today_tokens, COALESCE(sum(u.input_tokens+u.output_tokens+u.cache_creation_tokens+u.cache_read_tokens) FILTER(WHERE u.created_at>=NOW()-interval '60 minutes'),0) hour_tokens, COALESCE(sum(`+supplierCost+`) FILTER(WHERE u.created_at>=CURRENT_DATE),0) today_cost
 FROM usage_logs u WHERE u.account_id=p.id AND u.created_at>=LEAST(CURRENT_DATE,NOW()-interval '60 minutes')) w
 ORDER BY p.`+sort+order+`,p.id DESC) item),'[]'),'total',count(*),'page',$8::int,'page_size',$6::int,'pages',ceil(count(*)::numeric/$6)) FROM matching`, supplierID(c), c.Query("platform"), c.Query("type"), c.Query("status"), strings.TrimSpace(c.Query("search")), size, (page-1)*size, page).Scan(&raw)
	if err != nil {
		supplierError(c, err)
		return
	}
	var result struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
		Page  int              `json:"page"`
		Size  int              `json:"page_size"`
		Pages int              `json:"pages"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err = decoder.Decode(&result); err != nil {
		supplierError(c, err)
		return
	}
	ids := make([]int64, len(result.Items))
	for index, item := range result.Items {
		id, ok := item["id"].(json.Number)
		if !ok {
			c.AbortWithStatus(500)
			return
		}
		ids[index], err = id.Int64()
		if err != nil {
			supplierError(c, err)
			return
		}
	}
	if len(ids) > 0 && h.performance != nil {
		metrics, _ := h.performance(ctx, ids)
		for index, id := range ids {
			if metric, ok := metrics[id]; ok {
				result.Items[index]["performance"] = metric
			}
		}
	}
	if len(ids) > 0 && h.concurrency != nil {
		if loads, loadErr := h.concurrency.GetAccountConcurrencyBatch(ctx, ids); loadErr == nil {
			for index, id := range ids {
				result.Items[index]["current_concurrency"] = loads[id]
			}
		}
	}
	c.JSON(200, result)
}

func (h *SupplierHandler) ProxyOptions(c *gin.Context) {
	h.list(c, `SELECT id,name,protocol,status FROM proxies WHERE deleted_at IS NULL AND status='active' ORDER BY name`)
}

func (h *SupplierHandler) TestConnection(c *gin.Context) {
	var id int64
	err := h.db.QueryRowContext(c.Request.Context(), `SELECT id FROM accounts WHERE id=$1 AND supplier_id=$2 AND deleted_at IS NULL`, supplierPathID(c), supplierID(c)).Scan(&id)
	if err != nil {
		supplierError(c, err)
		return
	}
	tester, ok := h.probe.(*service.AccountTestService)
	if !ok {
		c.AbortWithStatus(503)
		return
	}
	var request struct {
		Model  string `json:"model_id"`
		Prompt string `json:"prompt"`
		Mode   string `json:"mode"`
	}
	if c.ShouldBindJSON(&request) != nil {
		c.AbortWithStatus(400)
		return
	}
	_ = tester.TestAccountConnection(c, id, request.Model, request.Prompt, request.Mode)
}
