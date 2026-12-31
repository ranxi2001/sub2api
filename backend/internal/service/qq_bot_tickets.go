package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/qqbot"
)

type qqTickets struct {
	service  *SupportTicketService
	download func(context.Context, string) ([]byte, error)
}

func (q qqTickets) Ticket(ctx context.Context, user, id int64, action, body string, images []qqbot.Attachment) qqbot.TicketResult {
	cfg, err := q.service.config(ctx)
	if err != nil {
		return ticketFailure(err)
	}
	switch action {
	case "check":
		return qqbot.TicketResult{}
	case "list":
		page, err := q.service.ListForUser(ctx, user, "", 1, 5)
		if err != nil {
			return ticketFailure(err)
		}
		statuses := map[string]string{SupportTicketStatusPending: "待处理", SupportTicketStatusProcessing: "处理中", SupportTicketStatusReplied: "已回复", SupportTicketStatusClosed: "已关闭"}
		lines := []string{}
		for _, item := range page.Items {
			lines = append(lines, fmt.Sprintf("#%d %s", item.ID, statuses[item.Status]))
		}
		if len(lines) == 0 {
			return qqbot.TicketResult{Text: "暂无工单"}
		}
		return qqbot.TicketResult{Text: strings.Join(lines, "\n")}
	}
	if id > 0 {
		// Check ownership before transferring files. ReplyAsUser enforces it again inside the write transaction.
		if _, _, err = q.service.repo.GetTicket(ctx, id, user, false); err != nil {
			return ticketFailure(err)
		}
	}
	maxSize, maxCount := supportTicketAttachmentLimits(cfg)
	if len(images) > maxCount {
		return ticketFailure(ErrSupportTicketAttachmentTooMany)
	}
	var ids []int64
	var detail *SupportTicketDetail
	defer func() {
		if detail == nil {
			for _, file := range ids {
				_ = q.service.DeleteAttachment(ctx, file, user, false)
			}
		}
	}()
	for _, image := range images {
		if image.Size > maxSize {
			return ticketFailure(ErrSupportTicketAttachmentTooLarge)
		}
		data, err := q.download(ctx, image.URL)
		if err != nil {
			return qqbot.TicketResult{Text: "图片下载失败，请在网页提交"}
		}
		att, err := q.service.UploadAttachment(ctx, user, "image", data)
		if err != nil {
			return ticketFailure(err)
		}
		ids = append(ids, att.ID)
	}
	if id > 0 {
		detail, err = q.service.ReplyAsUser(ctx, user, id, body, ids)
	} else {
		category := "其他"
		if !slices.Contains(cfg.Categories, category) && len(cfg.Categories) > 0 {
			category = cfg.Categories[0]
		}
		title := []rune(body)
		if pos := strings.IndexAny(body, "。！？!?\n."); pos > 0 {
			title = []rune(body[:pos])
		}
		detail, err = q.service.Create(ctx, user, SupportTicketCreateRequest{Category: category, Title: string(title[:min(len(title), 60)]), Body: body, AttachmentIDs: ids})
	}
	if err != nil {
		return ticketFailure(err)
	}
	result := qqbot.TicketResult{ID: detail.Ticket.ID}
	for i := len(detail.Messages) - 1; i >= 0 && len(result.Recent) < 3; i-- {
		if detail.Messages[i].AuthorRole != SupportTicketRoleUser {
			break
		}
		result.Recent = append(result.Recent, detail.Messages[i].ID)
	}
	return result
}
func ticketFailure(err error) qqbot.TicketResult {
	text := "工单操作失败，请稍后重试"
	switch infraerrors.Reason(err) {
	case ErrSupportTicketDisabled.Reason:
		text = "本站工单未开放"
	case ErrSupportTicketRechargeTooLow.Reason, ErrSupportTicketAccountTooNew.Reason, ErrSupportTicketTempBanned.Reason, ErrSupportTicketBanned.Reason, ErrSupportTicketTooManyPending.Reason:
		text = infraerrors.Message(err)
	case ErrSupportTicketTooManyOpen.Reason:
		text = "未关闭工单已达上限，请先关闭已解决的工单"
	case ErrSupportTicketTooFast.Reason:
		text = "每分钟最多发送 5 条工单消息，请稍后再试"
	case ErrSupportTicketDailyLimit.Reason:
		text = "今日已达 10 个工单上限，请明天再试"
	case ErrSupportTicketNotFound.Reason:
		text = "未找到你的工单，请核对编号"
	case ErrSupportTicketClosed.Reason:
		text = "工单已关闭，请先在网页重新打开"
	case ErrSupportTicketFull.Reason:
		text = "工单消息已满，请新建工单"
	case ErrSupportTicketBodyTooLong.Reason, ErrSupportTicketTitleTooLong.Reason:
		text = "工单内容过长，请精简后提交"
	case ErrSupportTicketAttachmentTooMany.Reason:
		text = "图片数量超过工单上限，请减少后再试"
	case ErrSupportTicketAttachmentTooLarge.Reason:
		text = "图片超过工单大小上限，请压缩后再试"
	case ErrSupportTicketAttachmentType.Reason:
		text = "工单不支持此图片格式"
	case ErrSupportTicketAttachmentQuota.Reason:
		text = "图片上传已达上限，请稍后再试"
	}
	return qqbot.TicketResult{Text: text}
}
