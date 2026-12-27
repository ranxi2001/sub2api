package handler

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type supplierDefaultRate struct {
	set   bool
	value *float64
}

func (rate *supplierDefaultRate) UnmarshalJSON(data []byte) error {
	rate.set = true
	if err := json.Unmarshal(data, &rate.value); err != nil {
		return err
	}
	if rate.value != nil && *rate.value < 0 {
		return errors.New("negative settlement rate")
	}
	return nil
}

type supplierProfile struct {
	Rate     supplierDefaultRate `json:"default_settlement_rate"`
	Name     *string             `json:"name" binding:"omitempty,min=1,max=255"`
	Contact  *string             `json:"contact_name" binding:"omitempty,max=255"`
	Info     *string             `json:"contact_info"`
	Note     *string             `json:"settlement_note"`
	Provider *int64              `json:"mature_provider_id" binding:"omitempty,gte=0"`
	Status   *string             `json:"status" binding:"omitempty,oneof=active disabled"`
}

const supplierFields = `s.id,s.name,s.contact_name,s.contact_info,s.settlement_note,s.status,s.mature_provider_id,s.created_at,s.source,s.default_settlement_rate`

func (h *SupplierHandler) AdminInvite(c *gin.Context) {
	token, err := h.settings.SupplierInviteToken(c.Request.Context(), c.Request.Method == "POST")
	if err != nil {
		supplierError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"token": token, "register_path": "/register?supplier_invite=" + url.QueryEscape(token)})
}

func (h *SupplierHandler) AdminList(c *gin.Context) {
	h.list(c, `SELECT `+supplierFields+` FROM suppliers s WHERE s.deleted_at IS NULL ORDER BY s.id DESC`)
}

func (h *SupplierHandler) AdminGet(c *gin.Context) {
	var data []byte
	err := h.db.QueryRowContext(c.Request.Context(), `SELECT row_to_json(profile) FROM (SELECT `+supplierFields+`,
 COALESCE((SELECT json_agg(json_build_object('id',id,'name',name,'settlement_rate',rate_multiplier) ORDER BY id) FROM accounts WHERE supplier_id=s.id AND supplier_review_status='approved' AND deleted_at IS NULL),'[]') accounts
 FROM suppliers s WHERE s.id=$1 AND s.deleted_at IS NULL) profile`, supplierPathID(c)).Scan(&data)
	if err != nil {
		supplierError(c, err)
		return
	}
	c.JSON(200, json.RawMessage(data))
}

func (h *SupplierHandler) AdminCreate(c *gin.Context) {
	var in supplierProfile
	if c.ShouldBindJSON(&in) != nil || in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		c.AbortWithStatus(400)
		return
	}
	var id int64
	err := h.db.QueryRowContext(c.Request.Context(), `INSERT INTO suppliers(name,contact_name,contact_info,settlement_note,mature_provider_id,status,default_settlement_rate) VALUES($1,COALESCE($2,''),COALESCE($3,''),COALESCE($4,''),NULLIF($5::bigint,0),COALESCE($6,'active'),$7) RETURNING id`, in.Name, in.Contact, in.Info, in.Note, in.Provider, in.Status, in.Rate.value).Scan(&id)
	if err != nil {
		supplierError(c, err)
		return
	}
	c.JSON(201, gin.H{"id": id})
}

func (h *SupplierHandler) AdminUpdate(c *gin.Context) { h.saveProfile(c, false) }
func (h *SupplierHandler) AdminDelete(c *gin.Context) { h.saveProfile(c, true) }

func (h *SupplierHandler) saveProfile(c *gin.Context, remove bool) {
	var in supplierProfile
	if !remove && (c.ShouldBindJSON(&in) != nil || in.Name != nil && strings.TrimSpace(*in.Name) == "") {
		c.AbortWithStatus(400)
		return
	}
	ctx := c.Request.Context()
	id := supplierPathID(c)
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	var settings service.SupplierBindingSettings
	if in.Rate.set {
		settings, err = service.LoadSupplierBindings(ctx, tx)
		if err != nil {
			supplierError(c, err)
			return
		}
	}
	var status string
	err = tx.QueryRowContext(ctx, `UPDATE suppliers SET name=COALESCE($2,name),contact_name=COALESCE($3,contact_name),contact_info=COALESCE($4,contact_info),settlement_note=COALESCE($5,settlement_note),
 default_settlement_rate=CASE WHEN $9 THEN $10::double precision ELSE default_settlement_rate END,
 mature_provider_id=NULLIF(COALESCE($6,mature_provider_id),0),status=CASE WHEN $8 THEN 'disabled' ELSE COALESCE($7,status) END,updated_at=NOW(),deleted_at=CASE WHEN $8 THEN NOW() END WHERE id=$1 AND deleted_at IS NULL RETURNING status`, id, in.Name, in.Contact, in.Info, in.Note, in.Provider, in.Status, remove, in.Rate.set, in.Rate.value).Scan(&status)
	if err != nil {
		supplierError(c, err)
		return
	}
	if in.Rate.set {
		if err = settings.ApplySupplierDefaultRate(ctx, tx, id, in.Rate.value, status == "active"); err != nil {
			supplierError(c, err)
			return
		}
	}
	if status == "disabled" {
		_, err = tx.ExecContext(ctx, `WITH stopped AS (UPDATE accounts SET schedulable=false,updated_at=NOW() WHERE supplier_id=$1 AND schedulable RETURNING id) INSERT INTO scheduler_outbox(event_type,account_id) SELECT 'account_changed',id FROM stopped`, id)
		if err != nil {
			supplierError(c, err)
			return
		}
	}
	if err = tx.Commit(); err != nil {
		supplierError(c, err)
		return
	}
	c.Status(204)
}

func (h *SupplierHandler) AdminLogin(c *gin.Context) {
	var in struct {
		Email    string `json:"email" binding:"required,email"`
		Password string `json:"password" binding:"required,min=8,max=72"`
	}
	if c.ShouldBindJSON(&in) != nil {
		c.AbortWithStatus(400)
		return
	}
	ctx := c.Request.Context()
	id := supplierPathID(c)
	if err := h.db.QueryRowContext(ctx, `SELECT id FROM suppliers WHERE id=$1 AND status='active' AND deleted_at IS NULL`, id).Scan(&id); err != nil {
		supplierError(c, err)
		return
	}
	zero := 0.0
	user, err := h.admin.CreateUser(ctx, &service.CreateUserInput{SupplierID: &id, Email: strings.ToLower(in.Email), Password: in.Password, Balance: &zero, Concurrency: 1, RestrictPublicGroups: true})
	if err != nil {
		c.AbortWithStatus(422)
		return
	}
	c.JSON(201, gin.H{"id": user.ID})
}

func (h *SupplierHandler) AdminRate(c *gin.Context) {
	var in struct {
		Rate *float64 `json:"rate" binding:"required,gte=0"`
	}
	if c.ShouldBindJSON(&in) != nil {
		c.AbortWithStatus(400)
		return
	}
	ctx := c.Request.Context()
	id := supplierPathID(c)
	tx, err := h.client.Tx(ctx)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	ctx = ent.NewTxContext(ctx, tx)
	settings, err := service.LoadSupplierBindings(ctx, tx.Client())
	if err != nil {
		supplierError(c, err)
		return
	}
	result, err := tx.Client().ExecContext(ctx, `UPDATE accounts SET supplier_rate_override=true WHERE id=$1 AND supplier_id IS NOT NULL AND supplier_review_status IN ('pending','approved') AND deleted_at IS NULL`, id)
	if err != nil {
		supplierError(c, err)
		return
	}
	if count, _ := result.RowsAffected(); count != 1 {
		c.AbortWithStatus(404)
		return
	}
	if _, err := h.admin.UpdateAccount(ctx, id, &service.UpdateAccountInput{RateMultiplier: in.Rate}); err != nil {
		c.AbortWithStatus(422)
		return
	}
	_, err = tx.Client().ExecContext(ctx, `WITH approved AS (
 UPDATE accounts SET supplier_review_status='approved',supplier_reviewed_by=$2,supplier_reviewed_at=NOW(),schedulable=NOT supplier_paused,updated_at=NOW()
 WHERE id=$1 AND supplier_review_status='pending' RETURNING id)
 INSERT INTO scheduler_outbox(event_type,account_id) SELECT 'account_changed',id FROM approved`, id, service.SupplierActor(ctx))
	if err != nil {
		supplierError(c, err)
		return
	}
	if err = settings.ApplySupplierAutoBind(ctx, tx.Client(), id); err != nil {
		supplierError(c, err)
		return
	}
	if err = tx.Commit(); err != nil {
		supplierError(c, err)
		return
	}
	c.Status(204)
}

func (h *SupplierHandler) ReviewQueue(c *gin.Context) {
	h.list(c, `SELECT a.id,a.name,a.platform,a.type,a.supplier_id,s.name supplier_name,a.supplier_declared_rate declared_rate,a.supply_allow_distillation_group,a.supply_forbid_distillation,a.supply_forbid_coding_annotation FROM accounts a JOIN suppliers s ON s.id=a.supplier_id WHERE a.supplier_review_status='pending' AND a.deleted_at IS NULL AND s.deleted_at IS NULL AND s.status='active' ORDER BY a.id`)
}

func (h *SupplierHandler) Review(c *gin.Context) {
	var in struct {
		Action string   `json:"action" binding:"required,oneof=approve reject"`
		Rate   *float64 `json:"rate" binding:"omitempty,gte=0"`
		Reason string   `json:"note" binding:"max=1000"`
		Groups []int64  `json:"group_ids"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Action == "approve" && in.Rate == nil || in.Action == "reject" && strings.TrimSpace(in.Reason) == "" {
		c.AbortWithStatus(400)
		return
	}
	ctx := c.Request.Context()
	id := supplierPathID(c)
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	approved := in.Action == "approve"
	if !approved {
		in.Rate = nil
		in.Groups = nil
	} else {
		in.Reason = ""
	}
	if err := h.admin.ValidateAccountGroupBindings(ctx, in.Groups); err != nil {
		c.AbortWithStatus(422)
		return
	}
	tx, err := h.client.Tx(ctx)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	ctx = ent.NewTxContext(ctx, tx)
	var settings service.SupplierBindingSettings
	if approved {
		settings, err = service.LoadSupplierBindings(ctx, tx.Client())
		if err != nil {
			supplierError(c, err)
			return
		}
	}
	result, err := tx.Client().ExecContext(ctx, `UPDATE accounts a SET supplier_review_status=CASE WHEN $2 THEN 'approved' ELSE 'rejected' END,supplier_reviewed_by=$3,supplier_reviewed_at=NOW(),supplier_review_note=$4,rate_multiplier=COALESCE($5,rate_multiplier),supplier_rate_override=$2,schedulable=$2 AND NOT supplier_paused,updated_at=NOW()
 WHERE a.id=$1 AND a.deleted_at IS NULL AND a.supplier_review_status='pending' AND EXISTS(SELECT 1 FROM suppliers s WHERE s.id=a.supplier_id AND s.status='active' AND s.deleted_at IS NULL)`, id, approved, subject.UserID, in.Reason, in.Rate)
	if err != nil {
		supplierError(c, err)
		return
	}
	if count, _ := result.RowsAffected(); count != 1 {
		c.AbortWithStatus(404)
		return
	}
	if len(in.Groups) > 0 {
		if err = h.accounts.BindGroups(ctx, id, in.Groups); err != nil {
			c.AbortWithStatus(422)
			return
		}
	}
	if approved {
		if err = settings.ApplySupplierAutoBind(ctx, tx.Client(), id); err != nil {
			supplierError(c, err)
			return
		}
	}
	if _, err = tx.Client().ExecContext(ctx, `INSERT INTO scheduler_outbox(event_type,account_id) VALUES('account_changed',$1)`, id); err != nil {
		supplierError(c, err)
		return
	}
	if err = tx.Commit(); err != nil {
		supplierError(c, err)
		return
	}
	c.Status(204)
}

func (h *SupplierHandler) AdminGroups(c *gin.Context) {
	h.list(c, `SELECT id,name,platform,supply_distillation,supply_coding_annotation FROM groups WHERE deleted_at IS NULL ORDER BY id`)
}

func (h *SupplierHandler) AdminGroup(c *gin.Context) {
	var in struct {
		Distillation *bool `json:"supply_distillation" binding:"required"`
		Coding       *bool `json:"supply_coding_annotation" binding:"required"`
	}
	if c.ShouldBindJSON(&in) != nil {
		c.AbortWithStatus(400)
		return
	}
	ctx := c.Request.Context()
	id := supplierPathID(c)
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	err = tx.QueryRowContext(ctx, `UPDATE groups SET supply_distillation=$2,supply_coding_annotation=$3,updated_at=NOW() WHERE id=$1 AND deleted_at IS NULL RETURNING id`, id, in.Distillation, in.Coding).Scan(&id)
	if err != nil {
		supplierError(c, err)
		return
	}
	if _, err = tx.ExecContext(ctx, `SELECT supplier_unbind(NULL,$1)`, id); err != nil {
		supplierError(c, err)
		return
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO scheduler_outbox(event_type,group_id) VALUES('group_changed',$1)`, id); err != nil {
		supplierError(c, err)
		return
	}
	if err = tx.Commit(); err != nil {
		supplierError(c, err)
		return
	}
	c.Status(204)
}
