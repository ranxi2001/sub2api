//go:build unit

package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

// supportTicketRepoFake records what the service asks for and serves one
// stored ticket; the SQL behaviour is covered by the integration test.
type supportTicketRepoFake struct {
	ticket   *SupportTicket
	messages []SupportTicketMessage
	items    []SupportTicket
	total    int64
	deleted  bool
	err      error

	created  []SupportTicketCreateInput
	added    []SupportTicketMessageInput
	statuses []SupportTicketStatusInput
	filters  []SupportTicketListFilter
	reads    []string
	seen     []int    // message counts passed to MarkRead
	counts   [3]int64 // unread, open, pending

	bannedUsers     map[int64]bool
	tempBans        map[int64]*time.Time
	penaltyStages   map[int64]int
	violationCounts map[int64]int
	penaltyEvents   []SupportTicketPenaltyEvent
	knownUsers      map[int64]bool

	attachments      map[int64]*SupportTicketAttachment
	nextAttachmentID int64
}

func (r *supportTicketRepoFake) CreateTicket(_ context.Context, in SupportTicketCreateInput) (int64, error) {
	r.created = append(r.created, in)
	return 7, r.err
}
func (r *supportTicketRepoFake) ListTickets(_ context.Context, filter SupportTicketListFilter) ([]SupportTicket, int64, error) {
	r.filters = append(r.filters, filter)
	return r.items, r.total, r.err
}
func (r *supportTicketRepoFake) GetTicket(_ context.Context, id, ownerID int64, withUser bool) (*SupportTicket, []SupportTicketMessage, error) {
	if r.ticket == nil || r.ticket.ID != id || (ownerID > 0 && r.ticket.UserID != ownerID) {
		return nil, nil, ErrSupportTicketNotFound
	}
	ticket := *r.ticket
	if withUser {
		ticket.User = &SupportTicketUser{ID: ticket.UserID, Email: "user@example.com"}
	}
	return &ticket, append([]SupportTicketMessage(nil), r.messages...), nil
}
func (r *supportTicketRepoFake) MarkRead(_ context.Context, _ int64, role string, seenMessages int) error {
	r.reads = append(r.reads, role)
	r.seen = append(r.seen, seenMessages)
	return nil
}
func (r *supportTicketRepoFake) AddMessage(_ context.Context, in SupportTicketMessageInput) error {
	r.added = append(r.added, in)
	return r.err
}
func (r *supportTicketRepoFake) SetStatus(_ context.Context, in SupportTicketStatusInput) error {
	r.statuses = append(r.statuses, in)
	return r.err
}
func (r *supportTicketRepoFake) DeleteTicket(context.Context, int64) (bool, error) {
	return r.deleted, r.err
}

// Attachment storage for the fake: rows live in a map, "files" are not touched.
func (r *supportTicketRepoFake) CreateAttachment(_ context.Context, att SupportTicketAttachment) (int64, error) {
	if r.attachments == nil {
		r.attachments = map[int64]*SupportTicketAttachment{}
	}
	r.nextAttachmentID++
	stored := att
	stored.ID = r.nextAttachmentID
	if stored.CreatedAt.IsZero() {
		stored.CreatedAt = time.Now()
	}
	r.attachments[stored.ID] = &stored
	return stored.ID, r.err
}
func (r *supportTicketRepoFake) GetAttachment(_ context.Context, id int64) (*SupportTicketAttachment, error) {
	att, ok := r.attachments[id]
	if !ok {
		return nil, ErrSupportTicketAttachmentNotFound
	}
	copied := *att
	return &copied, nil
}
func (r *supportTicketRepoFake) DeleteAttachment(_ context.Context, id int64) (string, bool, error) {
	att, ok := r.attachments[id]
	if !ok || att.MessageID != 0 {
		return "", false, r.err
	}
	delete(r.attachments, id)
	return att.StoragePath, true, r.err
}
func (r *supportTicketRepoFake) CountAttachmentsSince(_ context.Context, userID int64, since time.Time) (int64, error) {
	var count int64
	for _, att := range r.attachments {
		if att.UploaderUserID == userID && att.CreatedAt.After(since) {
			count++
		}
	}
	return count, r.err
}
func (r *supportTicketRepoFake) SumAttachmentBytes(_ context.Context, userID int64) (int64, error) {
	var total int64
	for _, att := range r.attachments {
		if att.UploaderUserID == userID {
			total += att.SizeBytes
		}
	}
	return total, r.err
}
func (r *supportTicketRepoFake) ListAttachmentPaths(_ context.Context, ticketID int64) ([]string, error) {
	paths := []string{}
	for _, att := range r.attachments {
		if att.TicketID == ticketID {
			paths = append(paths, att.StoragePath)
		}
	}
	return paths, r.err
}
func (r *supportTicketRepoFake) CountUnread(context.Context, int64) (int64, error) {
	return r.counts[0], nil
}
func (r *supportTicketRepoFake) CountOpen(context.Context, int64) (int64, error) {
	return r.counts[1], nil
}
func (r *supportTicketRepoFake) CountPending(context.Context) (int64, error) { return r.counts[2], nil }
func (r *supportTicketRepoFake) known(userID int64) bool {
	return r.knownUsers == nil || r.knownUsers[userID]
}
func (r *supportTicketRepoFake) UserTicketWriteState(_ context.Context, userID int64) (SupportTicketWriteState, error) {
	if !r.known(userID) {
		return SupportTicketWriteState{}, ErrSupportTicketUserNotFound
	}
	return SupportTicketWriteState{
		Banned: r.bannedUsers[userID], TempBannedUntil: r.tempBans[userID], PenaltyStage: r.penaltyStages[userID],
	}, nil
}
func (r *supportTicketRepoFake) SetUserTicketBanned(_ context.Context, userID int64, banned bool) (bool, error) {
	if !r.known(userID) {
		return false, nil
	}
	if r.bannedUsers == nil {
		r.bannedUsers = map[int64]bool{}
	}
	if r.bannedUsers[userID] != banned {
		r.bannedUsers[userID] = banned
		kind := SupportTicketPenaltyEventAdminUnban
		if banned {
			kind = SupportTicketPenaltyEventAdminBan
		}
		r.penaltyEvents = append(r.penaltyEvents, SupportTicketPenaltyEvent{UserID: userID, Kind: kind})
	}
	return true, nil
}
func (r *supportTicketRepoFake) ClearUserTicketTempBan(_ context.Context, userID int64) (bool, error) {
	if !r.known(userID) {
		return false, nil
	}
	if r.tempBans[userID] != nil {
		delete(r.tempBans, userID)
		r.penaltyEvents = append(r.penaltyEvents, SupportTicketPenaltyEvent{UserID: userID, Kind: SupportTicketPenaltyEventAdminTempClear})
	}
	return true, nil
}

// RecordTicketViolation mirrors the repository ladder in memory: count blocks
// since the last trigger; at the limit, consume them and apply the next stage.
func (r *supportTicketRepoFake) RecordTicketViolation(_ context.Context, userID int64, kind string, cfg SupportTicketViolationConfig) (SupportTicketViolationOutcome, error) {
	if cfg.Limit <= 0 {
		return SupportTicketViolationOutcome{}, nil
	}
	if r.violationCounts == nil {
		r.violationCounts = map[int64]int{}
	}
	r.violationCounts[userID]++
	count := r.violationCounts[userID]
	if count < cfg.Limit {
		return SupportTicketViolationOutcome{Count: count}, nil
	}
	r.violationCounts[userID] = 0
	if r.penaltyStages == nil {
		r.penaltyStages = map[int64]int{}
	}
	stage := r.penaltyStages[userID] + 1
	r.penaltyStages[userID] = stage
	if stage == 1 {
		until := time.Now().Add(time.Duration(cfg.TempBanHours) * time.Hour)
		if r.tempBans == nil {
			r.tempBans = map[int64]*time.Time{}
		}
		r.tempBans[userID] = &until
		r.penaltyEvents = append(r.penaltyEvents, SupportTicketPenaltyEvent{UserID: userID, Kind: SupportTicketPenaltyEventStage1TempBan, Stage: 1, Reason: kind, ExpiresAt: &until})
		return SupportTicketViolationOutcome{Count: count, Stage: 1, TempBannedUntil: &until}, nil
	}
	if r.bannedUsers == nil {
		r.bannedUsers = map[int64]bool{}
	}
	r.bannedUsers[userID] = true
	delete(r.tempBans, userID)
	r.penaltyEvents = append(r.penaltyEvents, SupportTicketPenaltyEvent{UserID: userID, Kind: SupportTicketPenaltyEventStage2Permanent, Stage: stage, Reason: kind})
	return SupportTicketViolationOutcome{Count: count, Stage: stage}, nil
}
func (r *supportTicketRepoFake) ListUserPenaltyEvents(_ context.Context, userID int64, limit int) ([]SupportTicketPenaltyEvent, error) {
	var out []SupportTicketPenaltyEvent
	for i := len(r.penaltyEvents) - 1; i >= 0 && len(out) < limit; i-- {
		if r.penaltyEvents[i].UserID == userID {
			out = append(out, r.penaltyEvents[i])
		}
	}
	return out, nil
}

type supportTicketSettingsFake struct {
	runtime SupportTicketRuntime
	err     error
}

func (f supportTicketSettingsFake) GetSupportTicketRuntime(context.Context) (SupportTicketRuntime, error) {
	return f.runtime, f.err
}

func newSupportTicketTestService(repo *supportTicketRepoFake) *SupportTicketService {
	return &SupportTicketService{repo: repo, settings: supportTicketSettingsFake{runtime: SupportTicketRuntime{
		Enabled: true, Config: SupportTicketConfig{Categories: []string{"API 使用问题", "其他"}, MaxOpenPerUser: 3, Notice: "9–21 点回复"},
	}}}
}

func supportTicketFixture() *supportTicketRepoFake {
	return &supportTicketRepoFake{
		knownUsers: map[int64]bool{42: true},
		ticket: &SupportTicket{ID: 7, UserID: 42, Title: "报错", Status: SupportTicketStatusReplied, UserUnread: true, AdminUnread: true,
			LastMessageAt: time.Unix(1_790_000_000, 0)},
		messages: []SupportTicketMessage{
			{ID: 1, AuthorRole: SupportTicketRoleUser, AuthorName: "alice", Body: "help"},
			{ID: 2, AuthorRole: SupportTicketRoleAdmin, AuthorName: "root-admin", Body: "on it"},
		},
	}
}

func TestSupportTicketDisabledEverywhere(t *testing.T) {
	repo := supportTicketFixture()
	ctx := context.Background()
	for name, settings := range map[string]supportTicketSettingsFake{
		"off":        {runtime: SupportTicketRuntime{Enabled: false}},
		"unreadable": {err: errors.New("db down")},
	} {
		s := &SupportTicketService{repo: repo, settings: settings}
		require.False(t, s.Enabled(ctx), name)
		calls := map[string]func() error{
			"summary": func() error { _, err := s.UserSummary(ctx, 42); return err },
			"list":    func() error { _, err := s.ListForUser(ctx, 42, "", 1, 20); return err },
			"create": func() error {
				_, err := s.Create(ctx, 42, SupportTicketCreateRequest{Title: "t", Body: "b", Category: "其他"})
				return err
			},
			"get":          func() error { _, err := s.GetForUser(ctx, 42, 7); return err },
			"reply":        func() error { _, err := s.ReplyAsUser(ctx, 42, 7, "hi", nil); return err },
			"close":        func() error { _, err := s.CloseAsUser(ctx, 42, 7); return err },
			"reopen":       func() error { _, err := s.ReopenAsUser(ctx, 42, 7); return err },
			"adminSummary": func() error { _, err := s.AdminSummary(ctx); return err },
			"adminList":    func() error { _, err := s.ListForAdmin(ctx, SupportTicketListFilter{}); return err },
			"adminGet":     func() error { _, err := s.GetForAdmin(ctx, 7); return err },
			"adminBanGet":  func() error { _, err := s.GetUserBanAsAdmin(ctx, 42); return err },
			"adminBanSet":  func() error { _, err := s.SetUserBanAsAdmin(ctx, 42, true); return err },
			"adminTempClear": func() error {
				_, err := s.ClearUserTempBanAsAdmin(ctx, 42)
				return err
			},
			"adminReply":  func() error { _, err := s.ReplyAsAdmin(ctx, 1, 7, "hi", "", nil); return err },
			"adminStatus": func() error { _, err := s.SetStatusAsAdmin(ctx, 7, SupportTicketStatusClosed); return err },
			"delete":      func() error { return s.Delete(ctx, 7) },
		}
		for call, run := range calls {
			err := run()
			require.Error(t, err, "%s/%s", name, call)
			if name == "off" {
				require.ErrorIs(t, err, ErrSupportTicketDisabled, call)
			}
		}
	}
	require.Empty(t, repo.created, "nothing reaches storage while disabled")
	require.Empty(t, repo.added)
	require.Empty(t, repo.statuses)
	require.Empty(t, repo.reads)
}

func TestSupportTicketCreateValidatesAndCleans(t *testing.T) {
	repo := supportTicketFixture()
	repo.ticket.ID = 7
	s := newSupportTicketTestService(repo)
	// A shared 100-rune cap stands in for max_message_chars so the too-long
	// cases stay small; the ladder is off (ViolationLimit unset).
	s.settings = supportTicketSettingsFake{runtime: SupportTicketRuntime{
		Enabled: true, Config: SupportTicketConfig{Categories: []string{"API 使用问题", "其他"}, MaxOpenPerUser: 3, Notice: "9–21 点回复", MaxMessageChars: 100},
	}}
	ctx := context.Background()

	detail, err := s.Create(ctx, 42, SupportTicketCreateRequest{
		Category: " api 使用问题 ", Title: "  401\n报错\t了  ", Body: "line one\r\nline\x00 two\x07\n",
	})
	require.NoError(t, err)
	require.Len(t, repo.created, 1)
	in := repo.created[0]
	require.Equal(t, int64(42), in.UserID)
	require.Equal(t, "API 使用问题", in.Category, "the configured spelling is stored")
	require.Equal(t, "401 报错 了", in.Title, "titles are one line")
	require.Equal(t, "line one\nline two", in.Body, "control characters are dropped, line breaks kept")
	require.Equal(t, SupportTicketLimits{MaxOpen: 3, MessagesPerMinute: SupportTicketMessagesPerMinute, TicketsPerDay: SupportTicketTicketsPerDay}, in.Limits)
	require.Nil(t, detail.Ticket.User, "users never get the admin view of themselves")
	require.Empty(t, detail.Messages[1].AuthorName, "admin names stay private")

	for name, tc := range map[string]struct {
		req SupportTicketCreateRequest
		err error
	}{
		"no title":     {SupportTicketCreateRequest{Title: " \n ", Body: "b", Category: "其他"}, ErrSupportTicketTitleRequired},
		"long title":   {SupportTicketCreateRequest{Title: strings.Repeat("长", 101), Body: "b", Category: "其他"}, ErrSupportTicketTitleTooLong},
		"no body":      {SupportTicketCreateRequest{Title: "t", Body: "\x00\t ", Category: "其他"}, ErrSupportTicketBodyRequired},
		"long body":    {SupportTicketCreateRequest{Title: "t", Body: strings.Repeat("字", 5001), Category: "其他"}, ErrSupportTicketBodyTooLong},
		"bad category": {SupportTicketCreateRequest{Title: "t", Body: "b", Category: "退款"}, ErrSupportTicketBadCategory},
		"no category":  {SupportTicketCreateRequest{Title: "t", Body: "b"}, ErrSupportTicketBadCategory},
	} {
		_, err := s.Create(ctx, 42, tc.req)
		require.ErrorIs(t, err, tc.err, name)
	}
	require.Len(t, repo.created, 1, "invalid tickets are not stored")
	_, err = s.Create(ctx, 42, SupportTicketCreateRequest{Title: strings.Repeat("长", 100), Body: strings.Repeat("字", 100), Category: "其他"})
	require.NoError(t, err, "limits are counted in characters, not bytes")

	s.settings = supportTicketSettingsFake{runtime: SupportTicketRuntime{Enabled: true, Config: SupportTicketConfig{MaxOpenPerUser: 3}}}
	_, err = s.Create(ctx, 42, SupportTicketCreateRequest{Title: "t", Body: "b", Category: "anything"})
	require.NoError(t, err)
	require.Empty(t, repo.created[len(repo.created)-1].Category, "without configured categories the field is ignored")
}

func TestSupportTicketLimitErrorsCarryTheLimit(t *testing.T) {
	ctx := context.Background()
	for err, max := range map[*infraerrors.ApplicationError]string{
		ErrSupportTicketTooManyOpen: "3",
		ErrSupportTicketTooFast:     "5",
		ErrSupportTicketDailyLimit:  "10",
		ErrSupportTicketFull:        "200",
	} {
		repo := supportTicketFixture()
		repo.err = err
		s := newSupportTicketTestService(repo)
		_, got := s.Create(ctx, 42, SupportTicketCreateRequest{Title: "t", Body: "b", Category: "其他"})
		if err == ErrSupportTicketFull {
			_, got = s.ReplyAsUser(ctx, 42, 7, "b", nil)
		}
		require.ErrorIs(t, got, err)
		var appErr *infraerrors.ApplicationError
		require.True(t, errors.As(got, &appErr))
		require.Equal(t, max, appErr.Metadata["max"], appErr.Reason)
	}
}

func TestSupportTicketOpeningClearsOnlyTheReadersMark(t *testing.T) {
	repo := supportTicketFixture()
	s := newSupportTicketTestService(repo)
	ctx := context.Background()

	_, err := s.GetForUser(ctx, 99, 7)
	require.ErrorIs(t, err, ErrSupportTicketNotFound, "someone else's ticket does not exist for you")

	detail, err := s.GetForUser(ctx, 42, 7)
	require.NoError(t, err)
	require.Equal(t, []string{SupportTicketRoleUser}, repo.reads)
	require.Equal(t, []int{len(detail.Messages)}, repo.seen, "only the messages the reader got count as read")
	require.False(t, detail.Ticket.UserUnread)
	require.True(t, detail.Ticket.AdminUnread, "the user reading does not touch the admin side")
	require.Nil(t, detail.Ticket.User)
	require.Empty(t, detail.Messages[1].AuthorName)

	repo.ticket.UserUnread = false
	_, err = s.GetForUser(ctx, 42, 7)
	require.NoError(t, err)
	require.Len(t, repo.reads, 1, "an already read ticket is not written again")

	detail, err = s.GetForAdmin(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, []string{SupportTicketRoleUser, SupportTicketRoleAdmin}, repo.reads)
	require.False(t, detail.Ticket.AdminUnread)
	require.Equal(t, "user@example.com", detail.Ticket.User.Email, "admins see the author")
	require.Equal(t, "root-admin", detail.Messages[1].AuthorName, "admins see who answered")
}

func TestSupportTicketReplies(t *testing.T) {
	repo := supportTicketFixture()
	s := newSupportTicketTestService(repo)
	ctx := context.Background()

	_, err := s.ReplyAsUser(ctx, 42, 7, "  more info  ", nil)
	require.NoError(t, err)
	require.Equal(t, SupportTicketMessageInput{
		TicketID: 7, OwnerID: 42, AuthorRole: SupportTicketRoleUser, AuthorUserID: 42, Body: "more info",
		NextStatus: SupportTicketStatusPending, Limits: SupportTicketLimits{MaxOpen: 3, MessagesPerMinute: 5, TicketsPerDay: 10},
	}, repo.added[0])

	for status, want := range map[string]string{
		"":                            SupportTicketStatusReplied,
		SupportTicketStatusProcessing: SupportTicketStatusProcessing,
		SupportTicketStatusClosed:     SupportTicketStatusClosed,
	} {
		_, err = s.ReplyAsAdmin(ctx, 1, 7, "fixed", status, nil)
		require.NoError(t, err)
		last := repo.added[len(repo.added)-1]
		require.Equal(t, want, last.NextStatus)
		require.Equal(t, SupportTicketRoleAdmin, last.AuthorRole)
		require.Zero(t, last.OwnerID, "admins answer any ticket")
		require.Equal(t, SupportTicketLimits{}, last.Limits, "admins are not rate limited")
	}
	added := len(repo.added)
	_, err = s.ReplyAsAdmin(ctx, 1, 7, "fixed", SupportTicketStatusPending, nil)
	require.ErrorIs(t, err, ErrSupportTicketBadStatus)
	_, err = s.ReplyAsUser(ctx, 42, 7, " ", nil)
	require.ErrorIs(t, err, ErrSupportTicketBodyRequired)
	require.Len(t, repo.added, added)
}

func TestSupportTicketStatusChanges(t *testing.T) {
	repo := supportTicketFixture()
	s := newSupportTicketTestService(repo)
	ctx := context.Background()

	_, err := s.CloseAsUser(ctx, 42, 7)
	require.NoError(t, err)
	_, err = s.ReopenAsUser(ctx, 42, 7)
	require.NoError(t, err)
	require.Equal(t, SupportTicketStatusInput{TicketID: 7, OwnerID: 42, ActorRole: SupportTicketRoleUser, Status: SupportTicketStatusClosed,
		Limits: SupportTicketLimits{MaxOpen: 3, MessagesPerMinute: 5, TicketsPerDay: 10}}, repo.statuses[0])
	require.Equal(t, SupportTicketStatusPending, repo.statuses[1].Status)
	require.Equal(t, 3, repo.statuses[1].Limits.MaxOpen, "reopening counts against the open limit")

	for _, status := range []string{SupportTicketStatusProcessing, SupportTicketStatusClosed, SupportTicketStatusPending} {
		_, err = s.SetStatusAsAdmin(ctx, 7, status)
		require.NoError(t, err)
		last := repo.statuses[len(repo.statuses)-1]
		require.Equal(t, SupportTicketRoleAdmin, last.ActorRole)
		require.Zero(t, last.Limits.MaxOpen, "admins reopen regardless of the user's limit")
	}
	_, err = s.SetStatusAsAdmin(ctx, 7, SupportTicketStatusReplied)
	require.ErrorIs(t, err, ErrSupportTicketBadStatus, "replied only follows a message")

	require.ErrorIs(t, s.Delete(ctx, 7), ErrSupportTicketNotFound)
	repo.deleted = true
	require.NoError(t, s.Delete(ctx, 7))
}

func TestSupportTicketListing(t *testing.T) {
	repo := supportTicketFixture()
	s := newSupportTicketTestService(repo)
	ctx := context.Background()

	page, err := s.ListForUser(ctx, 42, "", 0, 500)
	require.NoError(t, err)
	require.Equal(t, SupportTicketListFilter{UserID: 42, Page: 1, PageSize: 100}, repo.filters[0])
	require.NotNil(t, page.Items, "an empty page is a list, not null")
	_, err = s.ListForUser(ctx, 42, "", 2, 0)
	require.NoError(t, err)
	require.Equal(t, 20, repo.filters[1].PageSize)
	_, err = s.ListForUser(ctx, 42, "deleted", 1, 20)
	require.ErrorIs(t, err, ErrSupportTicketBadStatus)

	_, err = s.ListForAdmin(ctx, SupportTicketListFilter{UserID: 42, Keyword: " #12\n" + strings.Repeat("k", 200), Category: " 其他 "})
	require.NoError(t, err)
	last := repo.filters[len(repo.filters)-1]
	require.Zero(t, last.UserID, "admins list every user's tickets")
	require.Equal(t, "其他", last.Category)
	require.Equal(t, SupportTicketKeywordMaxRunes, len([]rune(last.Keyword)))
	require.True(t, strings.HasPrefix(last.Keyword, "#12 k"))
	require.True(t, last.PendingFirst)
	for status, pendingFirst := range map[string]bool{SupportTicketStatusOpen: true, SupportTicketStatusClosed: false, SupportTicketStatusPending: false} {
		_, err = s.ListForAdmin(ctx, SupportTicketListFilter{Status: status})
		require.NoError(t, err)
		require.Equal(t, pendingFirst, repo.filters[len(repo.filters)-1].PendingFirst, status)
	}
}

func TestSupportTicketSummaries(t *testing.T) {
	repo := supportTicketFixture()
	repo.counts = [3]int64{2, 3, 9}
	s := newSupportTicketTestService(repo)
	ctx := context.Background()

	summary, err := s.UserSummary(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, &SupportTicketUserSummary{UnreadCount: 2, OpenCount: 3, MaxOpen: 3, Categories: []string{"API 使用问题", "其他"}, Notice: "9–21 点回复", MaxMessageChars: SupportTicketDefaultMaxMessageChars}, summary)
	admin, err := s.AdminSummary(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(9), admin.PendingCount)
	require.Equal(t, []string{"API 使用问题", "其他"}, admin.Categories)
}

func TestSupportTicketBannedUserWritesRejected(t *testing.T) {
	repo := supportTicketFixture()
	repo.bannedUsers = map[int64]bool{42: true}
	s := newSupportTicketTestService(repo)
	ctx := context.Background()

	_, err := s.Create(ctx, 42, SupportTicketCreateRequest{Title: "t", Body: "b", Category: "其他"})
	require.ErrorIs(t, err, ErrSupportTicketBanned)
	require.Empty(t, repo.created, "a banned user's ticket never reaches storage")

	_, err = s.ReplyAsUser(ctx, 42, 7, "more", nil)
	require.ErrorIs(t, err, ErrSupportTicketBanned)
	require.Empty(t, repo.added)

	_, err = s.ReopenAsUser(ctx, 42, 7)
	require.ErrorIs(t, err, ErrSupportTicketBanned)
	require.Empty(t, repo.statuses)

	// Reads and closing stay available to the banned user.
	_, err = s.GetForUser(ctx, 42, 7)
	require.NoError(t, err)
	_, err = s.ListForUser(ctx, 42, "", 1, 20)
	require.NoError(t, err)
	_, err = s.CloseAsUser(ctx, 42, 7)
	require.NoError(t, err)
	summary, err := s.UserSummary(ctx, 42)
	require.NoError(t, err)
	require.True(t, summary.Banned)

	// Admins are never affected by the flag.
	_, err = s.ReplyAsAdmin(ctx, 1, 7, "answer", "", nil)
	require.NoError(t, err)
	_, err = s.SetStatusAsAdmin(ctx, 7, SupportTicketStatusProcessing)
	require.NoError(t, err)

	// Lifting the ban restores writes immediately.
	_, err = s.SetUserBanAsAdmin(ctx, 42, false)
	require.NoError(t, err)
	_, err = s.Create(ctx, 42, SupportTicketCreateRequest{Title: "t", Body: "b", Category: "其他"})
	require.NoError(t, err)
	_, err = s.ReplyAsUser(ctx, 42, 7, "more", nil)
	require.NoError(t, err)
}

func TestSupportTicketAdminBanToggle(t *testing.T) {
	repo := supportTicketFixture()
	s := newSupportTicketTestService(repo)
	ctx := context.Background()

	state, err := s.GetUserBanAsAdmin(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, int64(42), state.UserID)
	require.False(t, state.Banned)
	require.Empty(t, state.Events)

	state, err = s.SetUserBanAsAdmin(ctx, 42, true)
	require.NoError(t, err)
	require.True(t, state.Banned)
	require.Len(t, state.Events, 1, "the admin ban is audited")
	require.Equal(t, SupportTicketPenaltyEventAdminBan, state.Events[0].Kind)
	state, err = s.GetUserBanAsAdmin(ctx, 42)
	require.NoError(t, err)
	require.True(t, state.Banned)

	_, err = s.GetUserBanAsAdmin(ctx, 999)
	require.ErrorIs(t, err, ErrSupportTicketUserNotFound)
	_, err = s.SetUserBanAsAdmin(ctx, 999, true)
	require.ErrorIs(t, err, ErrSupportTicketUserNotFound)

	// Other users are untouched by someone else's ban.
	summary, err := s.UserSummary(ctx, 42)
	require.NoError(t, err)
	require.True(t, summary.Banned)
}

func TestSupportTicketThresholdError(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	registered := func(daysAgo int) time.Time { return now.AddDate(0, 0, -daysAgo) }

	// Account age: 6 days is too new for a 7-day threshold, exactly 7 passes.
	err := SupportTicketThresholdError(registered(6), 10_000, 7, 500, now)
	require.ErrorIs(t, err, ErrSupportTicketAccountTooNew)
	var appErr *infraerrors.ApplicationError
	require.True(t, errors.As(err, &appErr))
	require.Equal(t, "7", appErr.Metadata["min_account_age_days"])
	require.Equal(t, "账号注册满 7 天后可提交工单", appErr.Message)
	require.NoError(t, SupportTicketThresholdError(registered(7), 10_000, 7, 500, now))
	require.NoError(t, SupportTicketThresholdError(registered(30), 10_000, 7, 500, now))

	// Recharge: 499 is below a 500 threshold, exactly 500 passes.
	err = SupportTicketThresholdError(registered(30), 499, 7, 500, now)
	require.ErrorIs(t, err, ErrSupportTicketRechargeTooLow)
	require.True(t, errors.As(err, &appErr))
	require.Equal(t, "500", appErr.Metadata["min_total_recharge"])
	require.Equal(t, "499", appErr.Metadata["total_recharged"])
	require.Equal(t, "累计充值满 500 元后可提交工单，当前累计 499 元", appErr.Message)
	require.NoError(t, SupportTicketThresholdError(registered(30), 500, 7, 500, now))

	// Zero disables a threshold: with both off anyone passes; with one off the
	// other still applies on its own.
	require.NoError(t, SupportTicketThresholdError(now, 0, 0, 0, now))
	require.ErrorIs(t, SupportTicketThresholdError(registered(1), 0, 0, 500, now), ErrSupportTicketRechargeTooLow)
	require.ErrorIs(t, SupportTicketThresholdError(registered(1), 600, 7, 0, now), ErrSupportTicketAccountTooNew)
	require.NoError(t, SupportTicketThresholdError(registered(30), 0, 7, 0, now))
	require.NoError(t, SupportTicketThresholdError(registered(1), 600, 0, 500, now))

	// Threshold errors are distinct from the ban error.
	require.False(t, errors.Is(SupportTicketThresholdError(registered(1), 0, 7, 500, now), ErrSupportTicketBanned))
}

func TestSupportTicketConfigThresholds(t *testing.T) {
	defaults := DefaultSupportTicketConfig()
	require.Equal(t, SupportTicketDefaultMinAccountAgeDays, defaults.MinAccountAgeDays)
	require.Equal(t, SupportTicketDefaultMinTotalRecharge, defaults.MinTotalRecharge)

	// A stored config predating the fields takes the defaults.
	cfg, err := parseSupportTicketConfig(`{"categories":[],"max_open_per_user":2}`)
	require.NoError(t, err)
	require.Equal(t, 7, cfg.MinAccountAgeDays)
	require.Equal(t, 500.0, cfg.MinTotalRecharge)

	// An explicit 0 stays disabled.
	cfg, err = parseSupportTicketConfig(`{"categories":[],"min_account_age_days":0,"min_total_recharge":0}`)
	require.NoError(t, err)
	require.Zero(t, cfg.MinAccountAgeDays)
	require.Zero(t, cfg.MinTotalRecharge)

	cfg, err = parseSupportTicketConfig(`{"categories":[],"min_account_age_days":3,"min_total_recharge":88.5}`)
	require.NoError(t, err)
	require.Equal(t, 3, cfg.MinAccountAgeDays)
	require.Equal(t, 88.5, cfg.MinTotalRecharge)

	for name, bad := range map[string]SupportTicketConfig{
		"negative age":       {MinAccountAgeDays: -1},
		"age too large":      {MinAccountAgeDays: SupportTicketMaxMinAccountAgeDays + 1},
		"negative recharge":  {MinTotalRecharge: -0.01},
		"recharge too large": {MinTotalRecharge: SupportTicketMaxMinTotalRecharge + 1},
	} {
		_, err := NormalizeSupportTicketConfig(bad)
		require.Error(t, err, name)
	}
}

func newSupportTicketLadderService(repo *supportTicketRepoFake) *SupportTicketService {
	return &SupportTicketService{repo: repo, settings: supportTicketSettingsFake{runtime: SupportTicketRuntime{
		Enabled: true, Config: SupportTicketConfig{
			Categories: []string{"其他"}, MaxOpenPerUser: 3,
			MaxMessageChars: 10, MaxPendingUserMessages: 5,
			ViolationLimit: 3, ViolationWindowHours: 24, TempBanHours: 24,
		},
	}}}
}

func TestSupportTicketPunishmentLadder(t *testing.T) {
	repo := supportTicketFixture()
	s := newSupportTicketLadderService(repo)
	ctx := context.Background()
	overlong := SupportTicketCreateRequest{Title: "t", Body: strings.Repeat("字", 11), Category: "其他"}
	normal := SupportTicketCreateRequest{Title: "t", Body: "b", Category: "其他"}

	// Two blocked writes only count; the third triggers stage 1 (temp ban).
	for i := 0; i < 2; i++ {
		_, err := s.Create(ctx, 42, overlong)
		require.ErrorIs(t, err, ErrSupportTicketBodyTooLong, "block %d", i+1)
	}
	_, err := s.Create(ctx, 42, overlong)
	require.ErrorIs(t, err, ErrSupportTicketTempBanned, "the third block triggers stage 1")

	// During the temp ban every write is refused, reads still work.
	_, err = s.Create(ctx, 42, normal)
	require.ErrorIs(t, err, ErrSupportTicketTempBanned)
	_, err = s.ReplyAsUser(ctx, 42, 7, "hi", nil)
	require.ErrorIs(t, err, ErrSupportTicketTempBanned)
	_, err = s.GetForUser(ctx, 42, 7)
	require.NoError(t, err)
	summary, err := s.UserSummary(ctx, 42)
	require.NoError(t, err)
	require.NotNil(t, summary.TempBannedUntil)
	require.False(t, summary.Banned)

	state, err := s.GetUserBanAsAdmin(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, 1, state.PenaltyStage)
	require.Len(t, state.Events, 1)
	require.Equal(t, SupportTicketPenaltyEventStage1TempBan, state.Events[0].Kind)
	require.Equal(t, SupportTicketViolationMessageTooLong, state.Events[0].Reason)

	// An admin lifting the temp ban early restores writes; the stage stays.
	_, err = s.ClearUserTempBanAsAdmin(ctx, 42)
	require.NoError(t, err)
	_, err = s.Create(ctx, 42, normal)
	require.NoError(t, err)

	// Three fresh blocks escalate to stage 2: the permanent ban flag.
	for i := 0; i < 2; i++ {
		_, err := s.Create(ctx, 42, overlong)
		require.ErrorIs(t, err, ErrSupportTicketBodyTooLong, "block %d", i+1)
	}
	_, err = s.Create(ctx, 42, overlong)
	require.ErrorIs(t, err, ErrSupportTicketBanned, "a second trigger goes permanent")
	_, err = s.Create(ctx, 42, normal)
	require.ErrorIs(t, err, ErrSupportTicketBanned)

	state, err = s.GetUserBanAsAdmin(ctx, 42)
	require.NoError(t, err)
	require.True(t, state.Banned)
	require.Equal(t, 2, state.PenaltyStage)

	// Only an admin unban restores the user.
	_, err = s.SetUserBanAsAdmin(ctx, 42, false)
	require.NoError(t, err)
	_, err = s.Create(ctx, 42, normal)
	require.NoError(t, err)
}

func TestSupportTicketTempBanExpiryLetsWritesThrough(t *testing.T) {
	repo := supportTicketFixture()
	past := time.Now().Add(-time.Hour)
	repo.tempBans = map[int64]*time.Time{42: &past}
	repo.penaltyStages = map[int64]int{42: 1}
	s := newSupportTicketLadderService(repo)
	ctx := context.Background()

	_, err := s.Create(ctx, 42, SupportTicketCreateRequest{Title: "t", Body: "b", Category: "其他"})
	require.NoError(t, err, "an expired temporary ban no longer blocks")
	summary, err := s.UserSummary(ctx, 42)
	require.NoError(t, err)
	require.Nil(t, summary.TempBannedUntil, "expired bans are not reported as active")
}

func TestSupportTicketPendingCapCountsAsViolation(t *testing.T) {
	repo := supportTicketFixture()
	repo.err = ErrSupportTicketTooManyPending
	s := newSupportTicketLadderService(repo)
	ctx := context.Background()

	// The repository enforces the pending cap; the service maps the error and
	// counts the block. The third blocked reply triggers stage 1.
	for i := 0; i < 2; i++ {
		_, err := s.ReplyAsUser(ctx, 42, 7, "more", nil)
		require.ErrorIs(t, err, ErrSupportTicketTooManyPending, "block %d", i+1)
		var appErr *infraerrors.ApplicationError
		require.True(t, errors.As(err, &appErr))
		require.Equal(t, "5", appErr.Metadata["max"])
	}
	_, err := s.ReplyAsUser(ctx, 42, 7, "more", nil)
	require.ErrorIs(t, err, ErrSupportTicketTempBanned)

	// Admin replies are never capped and never counted.
	repo.err = nil
	_, err = s.ReplyAsAdmin(ctx, 1, 7, "answer", "", nil)
	require.NoError(t, err)
}

func TestSupportTicketConfigWriteLimits(t *testing.T) {
	defaults := DefaultSupportTicketConfig()
	require.Equal(t, SupportTicketDefaultMaxMessageChars, defaults.MaxMessageChars)
	require.Equal(t, SupportTicketDefaultMaxPendingUserMessages, defaults.MaxPendingUserMessages)
	require.Equal(t, SupportTicketDefaultViolationLimit, defaults.ViolationLimit)
	require.Equal(t, SupportTicketDefaultViolationWindowHours, defaults.ViolationWindowHours)
	require.Equal(t, SupportTicketDefaultTempBanHours, defaults.TempBanHours)

	// A stored config predating the fields takes the defaults.
	cfg, err := parseSupportTicketConfig(`{"categories":[]}`)
	require.NoError(t, err)
	require.Equal(t, defaults.MaxMessageChars, cfg.MaxMessageChars)
	require.Equal(t, defaults.MaxPendingUserMessages, cfg.MaxPendingUserMessages)
	require.Equal(t, defaults.ViolationLimit, cfg.ViolationLimit)
	require.Equal(t, defaults.ViolationWindowHours, cfg.ViolationWindowHours)
	require.Equal(t, defaults.TempBanHours, cfg.TempBanHours)

	// Explicit zeros keep the pending cap and the ladder disabled, while the
	// length cap and durations fall back to their defaults.
	cfg, err = parseSupportTicketConfig(`{"categories":[],"max_pending_user_messages":0,"violation_limit":0,"max_message_chars":0,"violation_window_hours":0,"temp_ban_hours":0}`)
	require.NoError(t, err)
	require.Zero(t, cfg.MaxPendingUserMessages)
	require.Zero(t, cfg.ViolationLimit)
	require.Equal(t, defaults.MaxMessageChars, cfg.MaxMessageChars)
	require.Equal(t, defaults.ViolationWindowHours, cfg.ViolationWindowHours)
	require.Equal(t, defaults.TempBanHours, cfg.TempBanHours)

	for name, bad := range map[string]SupportTicketConfig{
		"negative chars":     {MaxMessageChars: -1},
		"chars too large":    {MaxMessageChars: SupportTicketMaxMessageCharsCeiling + 1},
		"negative pending":   {MaxPendingUserMessages: -1},
		"pending too large":  {MaxPendingUserMessages: SupportTicketMaxPendingUserMessagesCeiling + 1},
		"negative limit":     {ViolationLimit: -1},
		"limit too large":    {ViolationLimit: SupportTicketMaxViolationLimit + 1},
		"window too large":   {ViolationWindowHours: SupportTicketMaxViolationWindowHours + 1},
		"temp ban too large": {TempBanHours: SupportTicketMaxTempBanHours + 1},
	} {
		_, err := NormalizeSupportTicketConfig(bad)
		require.Error(t, err, name)
	}
}

func TestSupportTicketConfigNormalization(t *testing.T) {
	cfg, err := NormalizeSupportTicketConfig(SupportTicketConfig{
		Categories: []string{" 充值 ", "", "充值", "Billing", "billing", "API\n报错"},
		Notice:     "  工作时间\r\n9–21 点\x00  ",
	})
	require.NoError(t, err)
	require.Equal(t, []string{"充值", "Billing", "API 报错"}, cfg.Categories, "trimmed, deduplicated ignoring case, one line")
	require.Equal(t, SupportTicketDefaultMaxOpen, cfg.MaxOpenPerUser, "zero takes the default")
	require.Equal(t, "工作时间\n9–21 点", cfg.Notice)

	tooMany := make([]string, SupportTicketMaxCategories+1)
	for i := range tooMany {
		tooMany[i] = strings.Repeat("c", i+1)
	}
	for name, bad := range map[string]SupportTicketConfig{
		"too many categories": {Categories: tooMany},
		"long category":       {Categories: []string{strings.Repeat("类", SupportTicketCategoryMaxRunes+1)}},
		"open limit":          {MaxOpenPerUser: SupportTicketMaxOpenLimit + 1},
		"negative limit":      {MaxOpenPerUser: -1},
		"long notice":         {Notice: strings.Repeat("字", SupportTicketNoticeMaxRunes+1)},
	} {
		_, err := NormalizeSupportTicketConfig(bad)
		require.Error(t, err, name)
	}

	defaults, err := parseSupportTicketConfig("")
	require.NoError(t, err)
	require.Equal(t, DefaultSupportTicketConfig(), defaults)
	require.Len(t, defaults.Categories, 5)
	empty, err := parseSupportTicketConfig(`{"categories":[],"max_open_per_user":0}`)
	require.NoError(t, err)
	require.Empty(t, empty.Categories, "an admin can remove every category")
	require.NotNil(t, empty.Categories, "it is stored as an empty list")
	require.Equal(t, SupportTicketDefaultMaxOpen, empty.MaxOpenPerUser)
	_, err = parseSupportTicketConfig(`{"categories":`)
	require.Error(t, err, "corrupt JSON fails closed")
}

func TestSupportTicketRuntimeReadsSwitchAndConfig(t *testing.T) {
	repo := &settingRepoValuesFake{values: map[string]string{
		SettingKeySupportTicketEnabled: "true",
		SettingKeySupportTicketConfig:  `{"categories":["其他"],"max_open_per_user":2,"notice":"n"}`,
	}}
	s := &SettingService{settingRepo: repo}
	runtime, err := s.GetSupportTicketRuntime(context.Background())
	require.NoError(t, err)
	// Fields absent from the stored JSON take their defaults.
	require.Equal(t, SupportTicketRuntime{Enabled: true, Config: SupportTicketConfig{Categories: []string{"其他"}, MaxOpenPerUser: 2, Notice: "n",
		MinAccountAgeDays: SupportTicketDefaultMinAccountAgeDays, MinTotalRecharge: SupportTicketDefaultMinTotalRecharge,
		MaxMessageChars: SupportTicketDefaultMaxMessageChars, MaxPendingUserMessages: SupportTicketDefaultMaxPendingUserMessages,
		ViolationLimit: SupportTicketDefaultViolationLimit, ViolationWindowHours: SupportTicketDefaultViolationWindowHours,
		TempBanHours:            SupportTicketDefaultTempBanHours,
		AttachmentMaxSizeMB:     SupportTicketDefaultAttachmentMaxSizeMB, AttachmentMaxPerMessage: SupportTicketDefaultAttachmentMaxPerMessage}}, runtime)

	// An explicit 0 stays 0 for the fields where 0 disables the mechanism,
	// while the duration/length fields restore their defaults.
	repo.values[SettingKeySupportTicketConfig] = `{"categories":["其他"],"max_open_per_user":2,"notice":"n","min_account_age_days":0,"min_total_recharge":0,"max_pending_user_messages":0,"violation_limit":0,"max_message_chars":0,"violation_window_hours":0,"temp_ban_hours":0}`
	runtime, err = s.GetSupportTicketRuntime(context.Background())
	require.NoError(t, err)
	require.Zero(t, runtime.Config.MinAccountAgeDays, "explicit 0 disables the age threshold")
	require.Zero(t, runtime.Config.MinTotalRecharge, "explicit 0 disables the recharge threshold")
	require.Zero(t, runtime.Config.MaxPendingUserMessages, "explicit 0 disables the pending cap")
	require.Zero(t, runtime.Config.ViolationLimit, "explicit 0 disables the punishment ladder")
	require.Equal(t, SupportTicketDefaultMaxMessageChars, runtime.Config.MaxMessageChars)
	require.Equal(t, SupportTicketDefaultViolationWindowHours, runtime.Config.ViolationWindowHours)
	require.Equal(t, SupportTicketDefaultTempBanHours, runtime.Config.TempBanHours)

	repo.values[SettingKeySupportTicketEnabled] = "1"
	runtime, err = s.GetSupportTicketRuntime(context.Background())
	require.NoError(t, err)
	require.False(t, runtime.Enabled, "only the literal true enables it")

	repo.values[SettingKeySupportTicketConfig] = "{"
	_, err = s.GetSupportTicketRuntime(context.Background())
	require.Error(t, err)
	_, err = (*SettingService)(nil).GetSupportTicketRuntime(context.Background())
	require.Error(t, err)
}

// settingRepoValuesFake serves settings from a map.
type settingRepoValuesFake struct {
	SettingRepository
	values map[string]string
}

func (r *settingRepoValuesFake) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, ok := r.values[key]; ok {
			out[key] = value
		}
	}
	return out, nil
}
