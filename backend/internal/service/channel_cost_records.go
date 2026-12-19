package service

import (
	"context"
	"regexp"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

var ErrChannelCostValidation = infraerrors.BadRequest("CHANNEL_COST_VALIDATION", "请选择现有渠道、人民币或美元，并填写大于零且最多两位小数的充值金额和有效时间")
var ErrChannelCostConflict = infraerrors.Conflict("CHANNEL_COST_CONFLICT", "该提交已保存为另一笔记录，请刷新后重新添加")
var channelCostAmount = regexp.MustCompile(`^(0|[1-9][0-9]{0,11})(\.[0-9]{1,2})?$`)

type ChannelCostOption struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Accounts int    `json:"accounts"`
}

type ChannelCostDraft struct {
	RequestID   string    `json:"request_id"`
	ChannelKey  string    `json:"channel_key"`
	Amount      string    `json:"amount"`
	Currency    string    `json:"currency"`
	RechargedAt time.Time `json:"recharged_at"`
}

type ChannelCostRecord struct {
	ID          int64     `json:"id"`
	ChannelKey  string    `json:"channel_key"`
	ChannelName string    `json:"channel_name"`
	Amount      string    `json:"amount"`
	Currency    string    `json:"currency"`
	RechargedAt time.Time `json:"recharged_at"`
	CreatedAt   time.Time `json:"created_at"`
}

type ChannelCostPage struct {
	Items    []ChannelCostRecord `json:"items"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
}

type ChannelCostRepository interface {
	ListChannelCostOptions(context.Context) ([]ChannelCostOption, error)
	ListChannelCostRecords(context.Context, int, int) (*ChannelCostPage, error)
	CreateChannelCostRecord(context.Context, ChannelCostDraft, int64) (*ChannelCostRecord, error)
}

func NormalizeChannelCostDraft(d *ChannelCostDraft) error {
	id, err := uuid.Parse(d.RequestID)
	if err != nil || id == uuid.Nil || len(d.ChannelKey) == 0 || len(d.ChannelKey) > 2048 ||
		!channelCostAmount.MatchString(d.Amount) || strings.Trim(d.Amount, "0.") == "" ||
		(d.Currency != "CNY" && d.Currency != "USD") ||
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
