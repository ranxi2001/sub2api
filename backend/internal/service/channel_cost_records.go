package service

import (
	"context"
	"regexp"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

var ErrChannelCostValidation = infraerrors.BadRequest("CHANNEL_COST_VALIDATION", "请填写有效渠道、正数金额（最多两位小数）、币种、充值方式和时间")
var ErrChannelCostConflict = infraerrors.Conflict("CHANNEL_COST_CONFLICT", "该提交已保存为另一笔记录，请核对渠道成本表")
var channelCostAmount = regexp.MustCompile(`^(0|[1-9][0-9]{0,11})(\.[0-9]{1,2})?$`)

type ChannelCostDraft struct {
	RequestID     string    `json:"request_id"`
	ChannelID     string    `json:"-"`
	Amount        string    `json:"amount"`
	Currency      string    `json:"currency"`
	PaymentMethod string    `json:"payment_method"`
	RechargedAt   time.Time `json:"recharged_at"`
}
type ChannelCostRecord struct {
	ID            int64     `json:"id"`
	ChannelID     string    `json:"channel_id"`
	ChannelName   string    `json:"channel_name"`
	Amount        string    `json:"amount"`
	Currency      string    `json:"currency"`
	PaymentMethod string    `json:"payment_method"`
	RechargedAt   time.Time `json:"recharged_at"`
	CreatedAt     time.Time `json:"created_at"`
}
type ChannelCostChannel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type ChannelCostFilter struct {
	ChannelID      string
	PaymentMethod  string
	Page, PageSize int
}
type ChannelCostPage struct {
	Items    []ChannelCostRecord  `json:"items"`
	Channels []ChannelCostChannel `json:"channels"`
	Total    int64                `json:"total"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
}
type ChannelRechargeTarget struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	PlatformURL string `json:"platform_url"`
}
type ChannelCostRepository interface {
	ListChannelRechargeTargets(context.Context) ([]ChannelRechargeTarget, error)
	ListChannelCostRecords(context.Context, ChannelCostFilter) (*ChannelCostPage, error)
	CreateChannelCostRecord(context.Context, ChannelCostDraft, int64) (*ChannelCostRecord, error)
}

func ValidChannelPaymentMethod(method string) bool {
	switch method {
	case "wechat", "alipay", "binance", "okx":
		return true
	}
	return false
}
func ValidateChannelCostFilter(f ChannelCostFilter) error {
	if (f.ChannelID != "" && !opsGroupID.MatchString(f.ChannelID)) || f.Page < 1 || f.Page > 1000000 || f.PageSize < 1 || f.PageSize > 100 || (f.PaymentMethod != "" && !ValidChannelPaymentMethod(f.PaymentMethod)) {
		return ErrChannelCostValidation
	}
	return nil
}
func NormalizeChannelCostDraft(d *ChannelCostDraft) error {
	id, err := uuid.Parse(d.RequestID)
	if err != nil || id == uuid.Nil || !opsGroupID.MatchString(d.ChannelID) ||
		!channelCostAmount.MatchString(d.Amount) || strings.Trim(d.Amount, "0.") == "" ||
		(d.Currency != "CNY" && d.Currency != "USD") || !ValidChannelPaymentMethod(d.PaymentMethod) ||
		d.RechargedAt.Year() < 2000 || d.RechargedAt.Year() > 9998 || d.RechargedAt.After(time.Now().Add(5*time.Minute)) {
		return ErrChannelCostValidation
	}
	d.RequestID = id.String()
	parts := strings.SplitN(d.Amount, ".", 2)
	fraction := "00"
	if len(parts) == 2 {
		fraction = (parts[1] + "0")[:2]
	}
	d.Amount = parts[0] + "." + fraction
	d.RechargedAt = d.RechargedAt.UTC().Truncate(time.Microsecond)
	return nil
}
