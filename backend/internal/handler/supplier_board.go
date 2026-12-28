package handler

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SupplierHandler) AdminSettings(c *gin.Context) {
	settings, err := service.LoadSupplierBindings(c.Request.Context(), h.db)
	if err != nil {
		supplierError(c, err)
		return
	}
	c.JSON(200, settings)
}

func (h *SupplierHandler) AdminSaveSettings(c *gin.Context) {
	var settings service.SupplierBindingSettings
	if c.ShouldBindJSON(&settings) != nil {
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
	if err := settings.Save(ctx, tx); err != nil {
		supplierError(c, err)
		return
	}
	if err := tx.Commit(); err != nil {
		supplierError(c, err)
		return
	}
	c.Status(204)
}

type supplierBoardAccount struct {
	AccountID      int64    `json:"account_id"`
	AccountName    string   `json:"account_name"`
	SupplierID     int64    `json:"supplier_id"`
	SupplierName   string   `json:"supplier_name"`
	Platform       string   `json:"platform"`
	Status         string   `json:"status"`
	Schedulable    bool     `json:"schedulable"`
	SupplierPaused bool     `json:"supplier_paused"`
	EffectiveRate  *float64 `json:"effective_rate"`
	RateSource     string   `json:"rate_source"`
	PricingStatus  string   `json:"pricing_status"`
	RateAccepted   bool     `json:"rate_accepted"`
	ProductID      *int64   `json:"product_id"`
	Reason         string   `json:"reason,omitempty"`
}

type supplierBoardGroup struct {
	GroupID   int64                  `json:"group_id"`
	GroupName string                 `json:"group_name"`
	Accounts  []supplierBoardAccount `json:"accounts"`
}

func (h *SupplierHandler) AdminBoard(c *gin.Context) {
	rows, err := h.db.QueryContext(c.Request.Context(), `SELECT g.id,g.name,a.id,a.name,s.id,s.name,a.platform,a.status,a.schedulable,a.supplier_paused,
 CASE WHEN a.supplier_rate_source<>'none' THEN a.rate_multiplier END,a.supplier_rate_source,
 CASE WHEN a.supplier_review_status='rejected' THEN 'rejected' WHEN a.supplier_rate_accepted THEN 'accepted' WHEN a.supplier_rate_source='none' THEN 'unpriced' ELSE 'awaiting_acceptance' END,
 a.supplier_rate_accepted,a.supplier_product_id,a.extra->'supplier_auto_bind'->'skipped'
 FROM accounts a JOIN suppliers s ON s.id=a.supplier_id AND s.deleted_at IS NULL
 LEFT JOIN (account_groups ag JOIN groups g ON g.id=ag.group_id AND g.deleted_at IS NULL) ON ag.account_id=a.id
	 WHERE a.deleted_at IS NULL ORDER BY g.id,a.id`)
	if err != nil {
		supplierError(c, err)
		return
	}
	defer func() { _ = rows.Close() }()
	groups := []supplierBoardGroup{}
	unbound := []supplierBoardAccount{}
	for rows.Next() {
		var groupID *int64
		var groupName *string
		var account supplierBoardAccount
		var skipped []byte
		if err = rows.Scan(&groupID, &groupName, &account.AccountID, &account.AccountName, &account.SupplierID, &account.SupplierName,
			&account.Platform, &account.Status, &account.Schedulable, &account.SupplierPaused, &account.EffectiveRate, &account.RateSource, &account.PricingStatus, &account.RateAccepted, &account.ProductID, &skipped); err != nil {
			supplierError(c, err)
			return
		}
		if groupID == nil {
			account.Reason = supplierUnboundReason(account.EffectiveRate, skipped)
			unbound = append(unbound, account)
			continue
		}
		if len(groups) == 0 || groups[len(groups)-1].GroupID != *groupID {
			groups = append(groups, supplierBoardGroup{GroupID: *groupID, GroupName: *groupName})
		}
		group := &groups[len(groups)-1]
		group.Accounts = append(group.Accounts, account)
	}
	if err := rows.Err(); err != nil {
		supplierError(c, err)
		return
	}
	c.JSON(200, gin.H{"groups": groups, "unbound": unbound})
}

func supplierUnboundReason(rate *float64, data []byte) string {
	if rate == nil {
		return "pending_rate"
	}
	var skipped []service.SupplierBindingSkip
	if json.Unmarshal(data, &skipped) != nil || len(skipped) == 0 {
		return "no_rule_matched"
	}
	reasons := make([]string, 0, len(skipped))
	for _, skip := range skipped {
		reasons = append(reasons, fmt.Sprintf("%d: %s", skip.GroupID, skip.Reason))
	}
	return strings.Join(reasons, "; ")
}
