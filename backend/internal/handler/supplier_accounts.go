package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type supplyPolicy struct {
	Allow        *bool `json:"supply_allow_distillation_group"`
	Distillation *bool `json:"supply_forbid_distillation"`
	Coding       *bool `json:"supply_forbid_coding_annotation"`
}

type supplyCredentials struct {
	Key  string `json:"api_key" binding:"required"`
	Base string `json:"base_url"`
}

func (h *SupplierHandler) catalogue(ctx context.Context, platform string, in supplyCredentials) map[string]any {
	if platform != service.PlatformOpenAI && platform != service.PlatformAnthropic && platform != service.PlatformGemini {
		return nil
	}
	credentials := map[string]any{"api_key": strings.TrimSpace(in.Key)}
	if base := strings.TrimSpace(in.Base); base != "" {
		credentials["base_url"] = base
	}
	models, err := h.probe.FetchUpstreamSupportedModels(ctx, &service.Account{Platform: platform, Type: service.AccountTypeAPIKey, Credentials: credentials})
	if err != nil || len(models) == 0 {
		return nil
	}
	mapping := make(map[string]any, len(models))
	for _, model := range models {
		mapping[model] = model
	}
	credentials["model_mapping"] = mapping
	return credentials
}

type SupplierImportAccount struct {
	supplyPolicy
	Name        string            `json:"name" binding:"required,max=100"`
	Platform    string            `json:"platform" binding:"required"`
	Type        string            `json:"type" binding:"required,oneof=apikey"`
	Credentials supplyCredentials `json:"credentials" binding:"required"`
	Rate        *float64          `json:"declared_rate" binding:"required,gte=0"`
}

func (h *SupplierHandler) Import(c *gin.Context) {
	var request struct {
		*SupplierImportAccount
		Items []SupplierImportAccount `json:"items" binding:"omitempty,min=1,max=100,dive"`
	}
	if c.ShouldBindJSON(&request) != nil || (request.SupplierImportAccount == nil) == (request.Items == nil) {
		c.AbortWithStatus(400)
		return
	}
	items := request.Items
	if request.SupplierImportAccount != nil {
		items = []SupplierImportAccount{*request.SupplierImportAccount}
	}
	ctx := c.Request.Context()
	inputs := make([]service.CreateAccountInput, len(items))
	for index, item := range items {
		if strings.TrimSpace(item.Name) == "" || strings.TrimSpace(item.Credentials.Key) == "" {
			c.AbortWithStatus(400)
			return
		}
		credentials := h.catalogue(ctx, item.Platform, item.Credentials)
		if credentials == nil {
			c.AbortWithStatus(422)
			return
		}
		inputs[index] = service.CreateAccountInput{Name: item.Name, Platform: item.Platform, Type: item.Type, Credentials: credentials, Concurrency: 1, Priority: 50}
	}
	h.createSupplierAccounts(c, items, inputs, request.Items != nil)
}

func (h *SupplierHandler) createSupplierAccounts(c *gin.Context, items []SupplierImportAccount, inputs []service.CreateAccountInput, batch bool) {
	ctx := c.Request.Context()
	tx, err := h.client.Tx(ctx)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	ctx = ent.NewTxContext(ctx, tx)
	sid := supplierID(c)
	rate, err := service.LockSupplierDefaultRate(ctx, tx.Client(), sid)
	if errors.Is(err, sql.ErrNoRows) {
		c.AbortWithStatus(403)
		return
	}
	if err != nil {
		supplierError(c, err)
		return
	}
	review := "pending"
	results := make([]gin.H, 0, len(items))
	unit := 1.0
	for index, item := range items {
		input := &inputs[index]
		input.RateMultiplier, input.GroupRateMultiplier = rate, &unit
		input.SupplierImport, input.SkipDefaultGroupBind = true, true
		account, err := h.admin.CreateAccount(ctx, input)
		if err != nil {
			c.AbortWithStatus(422)
			return
		}
		result, err := tx.Client().ExecContext(ctx, `WITH imported AS (
 UPDATE accounts SET supplier_id=$2,supplier_review_status=$3,supplier_declared_rate=$4,supplier_rate_accepted=FALSE,schedulable=FALSE,
 supplier_reviewed_at=CASE WHEN $5 THEN NOW() END,supply_allow_distillation_group=COALESCE($6,false),
 supply_forbid_distillation=COALESCE($7,false),supply_forbid_coding_annotation=COALESCE($8,false)
 WHERE id=$1 AND supplier_id IS NULL RETURNING id)
 INSERT INTO scheduler_outbox(event_type,account_id) SELECT 'account_changed',id FROM imported`, account.ID, sid, review, item.Rate, false, item.Allow, item.Distillation, item.Coding)
		if err != nil {
			supplierError(c, err)
			return
		}
		if count, _ := result.RowsAffected(); count != 1 {
			c.AbortWithStatus(403)
			return
		}
		rows, err := tx.Client().QueryContext(ctx, `SELECT a.id,a.supplier_review_status review_status,`+supplierPriceColumns+` FROM accounts a WHERE a.id=$1 AND a.supplier_id=$2`, account.ID, sid)
		if err != nil {
			supplierError(c, err)
			return
		}
		var resultID, version int64
		var source, state string
		var price, previous *float64
		if !rows.Next() {
			_ = rows.Close()
			c.AbortWithStatus(500)
			return
		}
		err = rows.Scan(&resultID, &review, &price, &source, &version, &previous, &state)
		_ = rows.Close()
		if err != nil {
			supplierError(c, err)
			return
		}
		results = append(results, gin.H{"id": resultID, "review_status": review, "pricing_status": state, "applicable_rate": price, "rate_source": source, "rate_version": version, "schedulable": false})
	}
	if err = tx.Commit(); err != nil {
		supplierError(c, err)
		return
	}
	if !batch {
		c.JSON(201, results[0])
		return
	}
	c.JSON(201, gin.H{"items": results})
}

func (h *SupplierHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	tx, err := h.client.Tx(ctx)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	ctx = ent.NewTxContext(ctx, tx)
	id := supplierPathID(c)
	result, err := tx.Client().ExecContext(ctx, `UPDATE accounts SET schedulable=false WHERE id=$1 AND supplier_id=$2 AND deleted_at IS NULL`, id, supplierID(c))
	if err != nil {
		supplierError(c, err)
		return
	}
	if count, _ := result.RowsAffected(); count != 1 {
		c.AbortWithStatus(404)
		return
	}
	if err = h.admin.DeleteAccount(ctx, id); err != nil {
		supplierError(c, err)
		return
	}
	if err = tx.Commit(); err != nil {
		supplierError(c, err)
		return
	}
	c.Status(204)
}

func (h *SupplierHandler) Update(c *gin.Context) {
	var in struct {
		supplyPolicy
		Name        *string            `json:"name" binding:"omitempty,max=100"`
		Schedule    *bool              `json:"schedulable"`
		Credentials *supplyCredentials `json:"credentials"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		c.AbortWithStatus(400)
		return
	}
	ctx := c.Request.Context()
	id, sid := supplierPathID(c), supplierID(c)
	var platform, review string
	var accepted bool
	err := h.db.QueryRowContext(ctx, `SELECT platform,supplier_review_status,supplier_rate_accepted FROM accounts WHERE id=$1 AND supplier_id=$2 AND deleted_at IS NULL`, id, sid).Scan(&platform, &review, &accepted)
	if err != nil {
		supplierError(c, err)
		return
	}
	if in.Schedule != nil && *in.Schedule && (review != "approved" || !accepted) {
		c.AbortWithStatus(409)
		return
	}
	var replacement *string
	if in.Credentials != nil {
		// Pause before network I/O. Failed probes leave the old credentials stopped; success still requires an explicit restart.
		_, err = h.db.ExecContext(ctx, `WITH paused AS (UPDATE accounts SET schedulable=false,supplier_paused=true WHERE id=$1 AND supplier_id=$2 AND deleted_at IS NULL RETURNING id) INSERT INTO scheduler_outbox(event_type,account_id) SELECT 'account_changed',id FROM paused`, id, sid)
		if err != nil {
			supplierError(c, err)
			return
		}
		creds := h.catalogue(ctx, platform, *in.Credentials)
		if creds == nil {
			c.AbortWithStatus(422)
			return
		}
		data, err := json.Marshal(creds)
		if err != nil {
			supplierError(c, err)
			return
		}
		text := string(data)
		replacement = &text
		in.Schedule = new(bool)
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	err = tx.QueryRowContext(ctx, `UPDATE accounts SET name=COALESCE($3,name),schedulable=CASE WHEN $4::boolean IS NULL THEN schedulable ELSE ($4 AND supplier_rate_accepted AND supplier_review_status='approved') END,supplier_paused=COALESCE(NOT $4,supplier_paused),
 supply_allow_distillation_group=COALESCE($5,supply_allow_distillation_group),supply_forbid_distillation=COALESCE($6,supply_forbid_distillation),supply_forbid_coding_annotation=COALESCE($7,supply_forbid_coding_annotation),
 credentials=COALESCE($8::jsonb,credentials),updated_at=NOW() WHERE id=$1 AND supplier_id=$2 AND deleted_at IS NULL AND platform=$9 RETURNING id`, id, sid, in.Name, in.Schedule, in.Allow, in.Distillation, in.Coding, replacement, platform).Scan(&id)
	if err != nil {
		supplierError(c, err)
		return
	}
	if in.Allow != nil || in.Distillation != nil || in.Coding != nil {
		if _, err = tx.ExecContext(ctx, `SELECT supplier_unbind($1,NULL)`, id); err != nil {
			supplierError(c, err)
			return
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO scheduler_outbox(event_type,account_id) VALUES('account_changed',$1)`, id); err != nil {
		supplierError(c, err)
		return
	}
	if err = tx.Commit(); err != nil {
		supplierError(c, err)
		return
	}
	c.Status(204)
}
