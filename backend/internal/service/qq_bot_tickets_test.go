//go:build unit

package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/qqbot"
	"github.com/stretchr/testify/require"
)

func TestQQTicketFailures(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		err  error
		want string
	}{
		{ErrSupportTicketDisabled, "未开放"},
		{SupportTicketThresholdError(now, 500, 7, 500, now), "7 天"},
		{SupportTicketThresholdError(now.AddDate(0, 0, -8), 12, 7, 500, now), "当前累计 12 元"},
		{ErrSupportTicketBanned, "停用"},
		{supportTicketTempBannedError(now), "自动恢复"},
		{ErrSupportTicketTooManyPending, "等待管理员"},
		{ErrSupportTicketTooManyOpen, "未关闭"},
		{ErrSupportTicketDailyLimit, "10 个"},
		{ErrSupportTicketTooFast, "5 条"},
	} {
		require.Contains(t, ticketFailure(tc.err).Text, tc.want)
	}
	q := qqTickets{service: &SupportTicketService{settings: supportTicketSettingsFake{}}}
	for _, action := range []string{"list", "check", "write"} {
		require.Contains(t, q.Ticket(context.Background(), 42, 0, action, "内容", nil).Text, "未开放")
	}
}

func TestQQTicketService(t *testing.T) {
	ctx := context.Background()
	repo := supportTicketFixture()
	q := qqTickets{service: newSupportTicketTestService(repo)}
	body := "首句。后句"
	require.EqualValues(t, 7, q.Ticket(ctx, 42, 0, "write", body, nil).ID)
	require.Equal(t, "其他", repo.created[0].Category)
	require.Equal(t, "首句", repo.created[0].Title)
	require.Equal(t, body, repo.created[0].Body)
	require.Contains(t, q.Ticket(ctx, 43, 7, "write", body, nil).Text, "未找到")
	require.Empty(t, repo.added)
	require.EqualValues(t, 7, q.Ticket(ctx, 42, 7, "write", body, nil).ID)
	require.EqualValues(t, 42, repo.added[0].OwnerID)
	repo.items = []SupportTicket{*repo.ticket}
	require.Equal(t, "#7 已回复", q.Ticket(ctx, 42, 0, "list", "", nil).Text)
}

func TestQQTicketAttachments(t *testing.T) {
	svc, repo, _ := newSupportTicketAttachmentService(t, SupportTicketConfig{Categories: []string{"首项", "第二项"}})
	downloads := 0
	q := qqTickets{svc, func(context.Context, string) ([]byte, error) { downloads++; return supportTicketTestPNG, nil }}
	write := func(images ...qqbot.Attachment) qqbot.TicketResult {
		return q.Ticket(context.Background(), 42, 0, "write", strings.Repeat("字", 80), images)
	}
	require.Contains(t, write(make([]qqbot.Attachment, 5)...).Text, "数量")
	require.Contains(t, write(qqbot.Attachment{Size: 6 << 20}).Text, "大小")
	require.Zero(t, downloads)
	require.Empty(t, repo.created)
	result := write(make([]qqbot.Attachment, 4)...)
	require.EqualValues(t, 7, result.ID, result.Text)
	require.Len(t, repo.created[0].AttachmentIDs, 4)
	require.Equal(t, "首项", repo.created[0].Category)
	require.Len(t, []rune(repo.created[0].Title), 60)
}
