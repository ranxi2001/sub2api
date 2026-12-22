package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type supportTicketRepository struct{ db *sql.DB }

func NewSupportTicketRepository(db *sql.DB) service.SupportTicketRepository {
	return &supportTicketRepository{db: db}
}

const supportTicketColumns = `t.id, t.user_id, t.category, t.title, t.status, t.message_count, t.last_message_at,
	t.last_message_role, t.user_unread, t.admin_unread, t.closed_at, t.closed_by_role, t.created_at, t.updated_at,
	COALESCE(u.email, ''), COALESCE(u.username, ''), COALESCE(u.status, ''), COALESCE(u.balance, 0)::float8,
	(u.id IS NULL OR u.deleted_at IS NOT NULL), u.created_at, COALESCE(u.support_ticket_banned, FALSE),
	u.support_ticket_temp_banned_until, COALESCE(u.support_ticket_penalty_stage, 0)`

func scanSupportTicket(row interface{ Scan(...any) error }, withUser bool) (*service.SupportTicket, error) {
	var ticket service.SupportTicket
	var user service.SupportTicketUser
	var closedAt sql.NullTime
	var userCreatedAt sql.NullTime
	var tempBannedUntil sql.NullTime
	if err := row.Scan(&ticket.ID, &ticket.UserID, &ticket.Category, &ticket.Title, &ticket.Status, &ticket.MessageCount,
		&ticket.LastMessageAt, &ticket.LastMessageRole, &ticket.UserUnread, &ticket.AdminUnread, &closedAt,
		&ticket.ClosedByRole, &ticket.CreatedAt, &ticket.UpdatedAt,
		&user.Email, &user.Username, &user.Status, &user.Balance, &user.Deleted, &userCreatedAt, &user.SupportTicketBanned,
		&tempBannedUntil, &user.PenaltyStage); err != nil {
		return nil, err
	}
	if closedAt.Valid {
		value := closedAt.Time
		ticket.ClosedAt = &value
	}
	if tempBannedUntil.Valid {
		value := tempBannedUntil.Time
		user.TempBannedUntil = &value
	}
	if withUser {
		user.ID = ticket.UserID
		if userCreatedAt.Valid {
			user.CreatedAt = userCreatedAt.Time
		}
		ticket.User = &user
	}
	return &ticket, nil
}

func (r *supportTicketRepository) CreateTicket(ctx context.Context, in service.SupportTicketCreateInput) (int64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockSupportTicketUser(ctx, tx, in.UserID); err != nil {
		return 0, err
	}
	// Ban and creation thresholds are re-checked inside the transaction so a
	// flag or balance change cannot race past them.
	banned, createdAt, totalRecharged, err := supportTicketUserGate(ctx, tx, in.UserID)
	if err != nil {
		return 0, err
	}
	if banned {
		return 0, service.ErrSupportTicketBanned
	}
	if err := service.SupportTicketThresholdError(createdAt, totalRecharged, in.MinAccountAgeDays, in.MinTotalRecharge, time.Now()); err != nil {
		return 0, err
	}
	if in.Limits.MaxOpen > 0 {
		open, err := countSupportTickets(ctx, tx, `user_id = $1 AND status <> 'closed'`, in.UserID)
		if err != nil {
			return 0, err
		}
		if open >= int64(in.Limits.MaxOpen) {
			return 0, service.ErrSupportTicketTooManyOpen
		}
	}
	if in.Limits.TicketsPerDay > 0 {
		created, err := countSupportTickets(ctx, tx, `user_id = $1 AND created_at > NOW() - INTERVAL '1 day'`, in.UserID)
		if err != nil {
			return 0, err
		}
		if created >= int64(in.Limits.TicketsPerDay) {
			return 0, service.ErrSupportTicketDailyLimit
		}
	}
	if err := checkSupportTicketMessageRate(ctx, tx, in.UserID, in.Limits); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO support_tickets
		(user_id, category, title, status, message_count, last_message_at, last_message_role, user_unread, admin_unread)
		VALUES ($1, $2, $3, 'pending', 1, NOW(), 'user', FALSE, TRUE) RETURNING id`,
		in.UserID, in.Category, in.Title).Scan(&id); err != nil {
		return 0, err
	}
	var messageID int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO support_ticket_messages (ticket_id, author_role, author_user_id, body)
		VALUES ($1, 'user', $2, $3) RETURNING id`, id, in.UserID, in.Body).Scan(&messageID); err != nil {
		return 0, err
	}
	if err := bindSupportTicketAttachments(ctx, tx, id, messageID, in.UserID, in.AttachmentIDs); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func (r *supportTicketRepository) ListTickets(ctx context.Context, filter service.SupportTicketListFilter) ([]service.SupportTicket, int64, error) {
	where := []string{"TRUE"}
	args := []any{}
	arg := func(value any) string {
		args = append(args, value)
		return "$" + strconv.Itoa(len(args))
	}
	if filter.UserID > 0 {
		where = append(where, "t.user_id = "+arg(filter.UserID))
	}
	switch filter.Status {
	case "":
	case service.SupportTicketStatusOpen:
		where = append(where, "t.status <> 'closed'")
	default:
		where = append(where, "t.status = "+arg(filter.Status))
	}
	if filter.Category != "" {
		where = append(where, "t.category = "+arg(filter.Category))
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		pattern := arg("%" + escapeLikeWildcards(keyword) + "%")
		conditions := []string{
			"t.title ILIKE " + pattern + ` ESCAPE '\'`,
			"u.email ILIKE " + pattern + ` ESCAPE '\'`,
			"u.username ILIKE " + pattern + ` ESCAPE '\'`,
		}
		if id, err := strconv.ParseInt(strings.TrimPrefix(keyword, "#"), 10, 64); err == nil && id > 0 {
			conditions = append(conditions, "t.id = "+arg(id))
		}
		where = append(where, "("+strings.Join(conditions, " OR ")+")")
	}
	from := ` FROM support_tickets t LEFT JOIN users u ON u.id = t.user_id WHERE ` + strings.Join(where, " AND ")
	if filter.SortByUrgency {
		// The join is only for ordering; review fields are attached separately.
		from += ` LEFT JOIN support_ticket_ai_reviews ar ON ar.ticket_id = t.id`
	}

	var total int64
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := ` ORDER BY t.last_message_at DESC, t.id DESC`
	if filter.PendingFirst {
		order = ` ORDER BY (t.status = 'pending') DESC, t.last_message_at DESC, t.id DESC`
	}
	if filter.SortByUrgency {
		order = ` ORDER BY (ar.urgency_score IS NULL), ar.urgency_score DESC, t.last_message_at DESC, t.id DESC`
	}
	query := `SELECT ` + supportTicketColumns + from + order +
		` LIMIT ` + arg(filter.PageSize) + ` OFFSET ` + arg((filter.Page-1)*filter.PageSize)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	items := []service.SupportTicket{}
	for rows.Next() {
		ticket, err := scanSupportTicket(rows, filter.UserID == 0)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, *ticket)
	}
	return items, total, rows.Err()
}

func (r *supportTicketRepository) GetTicket(ctx context.Context, id, ownerID int64, withUser bool) (*service.SupportTicket, []service.SupportTicketMessage, error) {
	query := `SELECT ` + supportTicketColumns + ` FROM support_tickets t LEFT JOIN users u ON u.id = t.user_id WHERE t.id = $1`
	args := []any{id}
	if ownerID > 0 {
		query += ` AND t.user_id = $2`
		args = append(args, ownerID)
	}
	ticket, err := scanSupportTicket(r.db.QueryRowContext(ctx, query, args...), withUser)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, service.ErrSupportTicketNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT m.id, m.author_role, COALESCE(NULLIF(a.username, ''), a.email, ''), m.body, m.created_at
		FROM support_ticket_messages m LEFT JOIN users a ON a.id = m.author_user_id
		WHERE m.ticket_id = $1 ORDER BY m.id`, id)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	messages := []service.SupportTicketMessage{}
	for rows.Next() {
		var message service.SupportTicketMessage
		if err := rows.Scan(&message.ID, &message.AuthorRole, &message.AuthorName, &message.Body, &message.CreatedAt); err != nil {
			return nil, nil, err
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if err := r.loadSupportTicketAttachments(ctx, id, messages); err != nil {
		return nil, nil, err
	}
	return ticket, messages, nil
}

// loadSupportTicketAttachments fills every message's Attachments from one
// query; messages without images keep a nil slice and serialize without the field.
func (r *supportTicketRepository) loadSupportTicketAttachments(ctx context.Context, ticketID int64, messages []service.SupportTicketMessage) error {
	rows, err := r.db.QueryContext(ctx, `SELECT id, COALESCE(ticket_id, 0), COALESCE(message_id, 0),
		COALESCE(uploader_user_id, 0), file_name, content_type, size_bytes, storage_path, created_at
		FROM support_ticket_attachments WHERE ticket_id = $1 AND message_id IS NOT NULL ORDER BY id`, ticketID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	byMessage := make(map[int64][]service.SupportTicketAttachment)
	for rows.Next() {
		var att service.SupportTicketAttachment
		if err := rows.Scan(&att.ID, &att.TicketID, &att.MessageID, &att.UploaderUserID,
			&att.FileName, &att.ContentType, &att.SizeBytes, &att.StoragePath, &att.CreatedAt); err != nil {
			return err
		}
		byMessage[att.MessageID] = append(byMessage[att.MessageID], att)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range messages {
		if attachments, ok := byMessage[messages[i].ID]; ok {
			messages[i].Attachments = attachments
		}
	}
	return nil
}

func (r *supportTicketRepository) MarkRead(ctx context.Context, id int64, role string, seenMessages int) error {
	column := "user_unread"
	if role == service.SupportTicketRoleAdmin {
		column = "admin_unread"
	}
	_, err := r.db.ExecContext(ctx, `UPDATE support_tickets SET `+column+` = FALSE
		WHERE id = $1 AND `+column+` AND message_count = $2`, id, seenMessages)
	return err
}

func (r *supportTicketRepository) AddMessage(ctx context.Context, in service.SupportTicketMessageInput) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	isUser := in.AuthorRole == service.SupportTicketRoleUser
	if isUser {
		if err := lockSupportTicketUser(ctx, tx, in.AuthorUserID); err != nil {
			return err
		}
		banned, _, _, err := supportTicketUserGate(ctx, tx, in.AuthorUserID)
		if err != nil {
			return err
		}
		if banned {
			return service.ErrSupportTicketBanned
		}
	}
	status, _, messageCount, err := lockSupportTicketRow(ctx, tx, in.TicketID, in.OwnerID)
	if err != nil {
		return err
	}
	if status == service.SupportTicketStatusClosed {
		return service.ErrSupportTicketClosed
	}
	if isUser {
		// Admins can still answer a full ticket.
		if messageCount >= service.SupportTicketMaxUserMessages {
			return service.ErrSupportTicketFull
		}
		if err := checkSupportTicketMessageRate(ctx, tx, in.AuthorUserID, in.Limits); err != nil {
			return err
		}
		if in.Limits.MaxPendingUserMessages > 0 {
			// Consecutive user messages since the last admin reply; an admin
			// answering resets the run.
			var pending int64
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM support_ticket_messages
				WHERE ticket_id = $1 AND author_role = 'user'
				AND id > COALESCE((SELECT MAX(id) FROM support_ticket_messages WHERE ticket_id = $1 AND author_role = 'admin'), 0)`,
				in.TicketID).Scan(&pending); err != nil {
				return err
			}
			if pending >= int64(in.Limits.MaxPendingUserMessages) {
				return service.ErrSupportTicketTooManyPending
			}
		}
	}
	var authorID any
	if in.AuthorUserID > 0 {
		authorID = in.AuthorUserID
	}
	var messageID int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO support_ticket_messages (ticket_id, author_role, author_user_id, body)
		VALUES ($1, $2, $3, $4) RETURNING id`, in.TicketID, in.AuthorRole, authorID, in.Body).Scan(&messageID); err != nil {
		return err
	}
	if err := bindSupportTicketAttachments(ctx, tx, in.TicketID, messageID, in.AuthorUserID, in.AttachmentIDs); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE support_tickets SET
		status = $2::text, message_count = message_count + 1, last_message_at = NOW(), last_message_role = $3::text,
		user_unread = ($3::text = 'admin'), admin_unread = ($3::text = 'user'),
		closed_at = CASE WHEN $2::text = 'closed' THEN NOW() ELSE NULL END,
		closed_by_role = CASE WHEN $2::text = 'closed' THEN $3::text ELSE '' END,
		updated_at = NOW()
		WHERE id = $1`, in.TicketID, in.NextStatus, in.AuthorRole); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *supportTicketRepository) SetStatus(ctx context.Context, in service.SupportTicketStatusInput) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	reopening := in.Status == service.SupportTicketStatusPending
	if reopening && in.OwnerID > 0 {
		// Same lock as ticket creation, so reopening cannot race past the open limit.
		if err := lockSupportTicketUser(ctx, tx, in.OwnerID); err != nil {
			return err
		}
		// A banned user cannot reactivate a closed ticket either.
		banned, _, _, err := supportTicketUserGate(ctx, tx, in.OwnerID)
		if err != nil {
			return err
		}
		if banned {
			return service.ErrSupportTicketBanned
		}
	}
	status, ownerID, _, err := lockSupportTicketRow(ctx, tx, in.TicketID, in.OwnerID)
	if err != nil {
		return err
	}
	switch in.Status {
	case service.SupportTicketStatusClosed:
		if status == service.SupportTicketStatusClosed {
			return nil
		}
		_, err = tx.ExecContext(ctx, `UPDATE support_tickets SET status = 'closed', closed_at = NOW(), closed_by_role = $2, updated_at = NOW()
			WHERE id = $1`, in.TicketID, in.ActorRole)
	case service.SupportTicketStatusPending:
		if status != service.SupportTicketStatusClosed {
			return service.ErrSupportTicketNotClosed
		}
		if in.Limits.MaxOpen > 0 {
			open, err := countSupportTickets(ctx, tx, `user_id = $1 AND status <> 'closed'`, ownerID)
			if err != nil {
				return err
			}
			if open >= int64(in.Limits.MaxOpen) {
				return service.ErrSupportTicketTooManyOpen
			}
		}
		// A user reopening asks for attention; an admin reopening already has it.
		_, err = tx.ExecContext(ctx, `UPDATE support_tickets SET status = 'pending', closed_at = NULL, closed_by_role = '',
			admin_unread = admin_unread OR $2 = 'user', updated_at = NOW() WHERE id = $1`, in.TicketID, in.ActorRole)
	case service.SupportTicketStatusProcessing:
		if status == service.SupportTicketStatusClosed {
			return service.ErrSupportTicketClosed
		}
		_, err = tx.ExecContext(ctx, `UPDATE support_tickets SET status = 'processing', updated_at = NOW() WHERE id = $1`, in.TicketID)
	default:
		return service.ErrSupportTicketBadStatus
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *supportTicketRepository) DeleteTicket(ctx context.Context, id int64) (bool, error) {
	result, err := r.db.ExecContext(ctx, `DELETE FROM support_tickets WHERE id = $1`, id)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

func (r *supportTicketRepository) CountUnread(ctx context.Context, userID int64) (int64, error) {
	return countSupportTickets(ctx, r.db, `user_id = $1 AND user_unread`, userID)
}

func (r *supportTicketRepository) CountOpen(ctx context.Context, userID int64) (int64, error) {
	return countSupportTickets(ctx, r.db, `user_id = $1 AND status <> 'closed'`, userID)
}

func (r *supportTicketRepository) CountPending(ctx context.Context) (int64, error) {
	return countSupportTickets(ctx, r.db, `status = 'pending'`)
}

func (r *supportTicketRepository) UserTicketWriteState(ctx context.Context, userID int64) (service.SupportTicketWriteState, error) {
	var state service.SupportTicketWriteState
	var tempUntil sql.NullTime
	err := r.db.QueryRowContext(ctx, `SELECT support_ticket_banned, support_ticket_temp_banned_until, support_ticket_penalty_stage
		FROM users WHERE id = $1`, userID).Scan(&state.Banned, &tempUntil, &state.PenaltyStage)
	if errors.Is(err, sql.ErrNoRows) {
		return state, service.ErrSupportTicketUserNotFound
	}
	if tempUntil.Valid {
		value := tempUntil.Time
		state.TempBannedUntil = &value
	}
	return state, err
}

func (r *supportTicketRepository) SetUserTicketBanned(ctx context.Context, userID int64, banned bool) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT support_ticket_banned FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if current != banned {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET support_ticket_banned = $2 WHERE id = $1`, userID, banned); err != nil {
			return false, err
		}
		kind := service.SupportTicketPenaltyEventAdminUnban
		if banned {
			kind = service.SupportTicketPenaltyEventAdminBan
		}
		if err := insertSupportTicketPenaltyEvent(ctx, tx, userID, kind, 0, "", nil); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

func (r *supportTicketRepository) ClearUserTicketTempBan(ctx context.Context, userID int64) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var tempUntil sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT support_ticket_temp_banned_until FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&tempUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if tempUntil.Valid {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET support_ticket_temp_banned_until = NULL WHERE id = $1`, userID); err != nil {
			return false, err
		}
		if err := insertSupportTicketPenaltyEvent(ctx, tx, userID, service.SupportTicketPenaltyEventAdminTempClear, 0, "", nil); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// RecordTicketViolation implements the progressive punishment ladder inside
// one transaction: count the user's blocked writes in the rolling window;
// when the configured limit is reached, consume the counted violations and
// apply the next stage (first trigger: temporary ban; later: permanent ban),
// writing an audit event either way.
func (r *supportTicketRepository) RecordTicketViolation(ctx context.Context, userID int64, kind string, cfg service.SupportTicketViolationConfig) (service.SupportTicketViolationOutcome, error) {
	var outcome service.SupportTicketViolationOutcome
	if cfg.Limit <= 0 {
		return outcome, nil
	}
	windowHours := cfg.WindowHours
	if windowHours <= 0 {
		windowHours = service.SupportTicketDefaultViolationWindowHours
	}
	tempBanHours := cfg.TempBanHours
	if tempBanHours <= 0 {
		tempBanHours = service.SupportTicketDefaultTempBanHours
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return outcome, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockSupportTicketUser(ctx, tx, userID); err != nil {
		return outcome, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO support_ticket_violations (user_id, kind) VALUES ($1, $2)`, userID, kind); err != nil {
		return outcome, err
	}
	var count int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM support_ticket_violations
		WHERE user_id = $1 AND created_at > NOW() - ($2 || ' hours')::interval`, userID, strconv.Itoa(windowHours)).Scan(&count); err != nil {
		return outcome, err
	}
	outcome.Count = int(count)
	if count < int64(cfg.Limit) {
		return outcome, tx.Commit()
	}
	var stage int
	err = tx.QueryRowContext(ctx, `SELECT support_ticket_penalty_stage FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&stage)
	if errors.Is(err, sql.ErrNoRows) {
		return outcome, tx.Commit()
	}
	if err != nil {
		return outcome, err
	}
	stage++
	outcome.Stage = stage
	if _, err := tx.ExecContext(ctx, `DELETE FROM support_ticket_violations WHERE user_id = $1`, userID); err != nil {
		return outcome, err
	}
	if stage == 1 {
		var until time.Time
		if err := tx.QueryRowContext(ctx, `UPDATE users SET support_ticket_penalty_stage = 1,
			support_ticket_temp_banned_until = NOW() + ($2 || ' hours')::interval WHERE id = $1
			RETURNING support_ticket_temp_banned_until`, userID, strconv.Itoa(tempBanHours)).Scan(&until); err != nil {
			return outcome, err
		}
		outcome.TempBannedUntil = &until
		if err := insertSupportTicketPenaltyEvent(ctx, tx, userID, service.SupportTicketPenaltyEventStage1TempBan, 1, kind, &until); err != nil {
			return outcome, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET support_ticket_penalty_stage = $2,
			support_ticket_banned = TRUE, support_ticket_temp_banned_until = NULL WHERE id = $1`, userID, stage); err != nil {
			return outcome, err
		}
		if err := insertSupportTicketPenaltyEvent(ctx, tx, userID, service.SupportTicketPenaltyEventStage2Permanent, stage, kind, nil); err != nil {
			return outcome, err
		}
	}
	return outcome, tx.Commit()
}

func (r *supportTicketRepository) ListUserPenaltyEvents(ctx context.Context, userID int64, limit int) ([]service.SupportTicketPenaltyEvent, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id, user_id, kind, stage, reason, expires_at, created_at
		FROM support_ticket_penalty_events WHERE user_id = $1 ORDER BY id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	events := []service.SupportTicketPenaltyEvent{}
	for rows.Next() {
		var event service.SupportTicketPenaltyEvent
		var expiresAt sql.NullTime
		if err := rows.Scan(&event.ID, &event.UserID, &event.Kind, &event.Stage, &event.Reason, &expiresAt, &event.CreatedAt); err != nil {
			return nil, err
		}
		if expiresAt.Valid {
			value := expiresAt.Time
			event.ExpiresAt = &value
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func insertSupportTicketPenaltyEvent(ctx context.Context, tx *sql.Tx, userID int64, kind string, stage int, reason string, expiresAt *time.Time) error {
	var expires any
	if expiresAt != nil {
		expires = *expiresAt
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO support_ticket_penalty_events (user_id, kind, stage, reason, expires_at)
		VALUES ($1, $2, $3, $4, $5)`, userID, kind, stage, reason, expires)
	return err
}

// supportTicketUserGate reads the write-block state plus the creation-threshold
// inputs (registration time, lifetime recharge total) of one user inside a
// write transaction. "banned" covers the permanent flag and an active
// temporary ban. A missing user row reads as unbanned with zero values; the
// authenticated caller exists by construction on these paths.
func supportTicketUserGate(ctx context.Context, tx *sql.Tx, userID int64) (banned bool, createdAt time.Time, totalRecharged float64, err error) {
	var tempUntil sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT support_ticket_banned, support_ticket_temp_banned_until, created_at, COALESCE(total_recharged, 0)::float8
		FROM users WHERE id = $1`, userID).Scan(&banned, &tempUntil, &createdAt, &totalRecharged)
	if errors.Is(err, sql.ErrNoRows) {
		return false, time.Time{}, 0, nil
	}
	if tempUntil.Valid && tempUntil.Time.After(time.Now()) {
		banned = true
	}
	return banned, createdAt, totalRecharged, err
}

type supportTicketQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func countSupportTickets(ctx context.Context, q supportTicketQuerier, where string, args ...any) (int64, error) {
	var count int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM support_tickets WHERE `+where, args...).Scan(&count)
	return count, err
}

// lockSupportTicketUser serializes one user's ticket writes so the open-ticket
// and flood limits cannot be raced past by parallel requests.
func lockSupportTicketUser(ctx context.Context, tx *sql.Tx, userID int64) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, advisoryLockHash(fmt.Sprintf("support_ticket:user:%d", userID)))
	return err
}

// lockSupportTicketRow locks the ticket for a write. With ownerID set, another
// user's ticket is reported as missing.
func lockSupportTicketRow(ctx context.Context, tx *sql.Tx, id, ownerID int64) (status string, owner int64, messageCount int, err error) {
	query := `SELECT status, user_id, message_count FROM support_tickets WHERE id = $1`
	args := []any{id}
	if ownerID > 0 {
		query += ` AND user_id = $2`
		args = append(args, ownerID)
	}
	err = tx.QueryRowContext(ctx, query+` FOR UPDATE`, args...).Scan(&status, &owner, &messageCount)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, 0, service.ErrSupportTicketNotFound
	}
	return status, owner, messageCount, err
}

// ---- attachments (#1418) ----

const supportTicketAttachmentColumns = `id, COALESCE(ticket_id, 0), COALESCE(message_id, 0),
	COALESCE(uploader_user_id, 0), file_name, content_type, size_bytes, storage_path, created_at`

func scanSupportTicketAttachment(row interface{ Scan(...any) error }) (*service.SupportTicketAttachment, error) {
	var att service.SupportTicketAttachment
	if err := row.Scan(&att.ID, &att.TicketID, &att.MessageID, &att.UploaderUserID,
		&att.FileName, &att.ContentType, &att.SizeBytes, &att.StoragePath, &att.CreatedAt); err != nil {
		return nil, err
	}
	return &att, nil
}

func (r *supportTicketRepository) CreateAttachment(ctx context.Context, att service.SupportTicketAttachment) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx, `INSERT INTO support_ticket_attachments
		(uploader_user_id, file_name, content_type, size_bytes, storage_path)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		att.UploaderUserID, att.FileName, att.ContentType, att.SizeBytes, att.StoragePath).Scan(&id)
	return id, err
}

func (r *supportTicketRepository) GetAttachment(ctx context.Context, id int64) (*service.SupportTicketAttachment, error) {
	att, err := scanSupportTicketAttachment(r.db.QueryRowContext(ctx,
		`SELECT `+supportTicketAttachmentColumns+` FROM support_ticket_attachments WHERE id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrSupportTicketAttachmentNotFound
	}
	if err != nil {
		return nil, err
	}
	if att.TicketID > 0 {
		var ownerID int64
		if err := r.db.QueryRowContext(ctx, `SELECT user_id FROM support_tickets WHERE id = $1`, att.TicketID).Scan(&ownerID); err == nil {
			att.TicketOwnerID = ownerID
		}
	}
	return att, nil
}

func (r *supportTicketRepository) DeleteAttachment(ctx context.Context, id int64) (string, bool, error) {
	var path string
	err := r.db.QueryRowContext(ctx, `DELETE FROM support_ticket_attachments
		WHERE id = $1 AND message_id IS NULL RETURNING storage_path`, id).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return path, true, nil
}

func (r *supportTicketRepository) CountAttachmentsSince(ctx context.Context, userID int64, since time.Time) (int64, error) {
	var count int64
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM support_ticket_attachments
		WHERE uploader_user_id = $1 AND created_at > $2`, userID, since).Scan(&count)
	return count, err
}

func (r *supportTicketRepository) SumAttachmentBytes(ctx context.Context, userID int64) (int64, error) {
	var total int64
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes), 0) FROM support_ticket_attachments
		WHERE uploader_user_id = $1`, userID).Scan(&total)
	return total, err
}

func (r *supportTicketRepository) ListAttachmentPaths(ctx context.Context, ticketID int64) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT storage_path FROM support_ticket_attachments WHERE ticket_id = $1`, ticketID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	paths := []string{}
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, rows.Err()
}

// bindSupportTicketAttachments attaches uploaded files to a freshly inserted
// message inside the same transaction. Every id must exist, belong to the
// author and still be unbound; anything else aborts the whole write so a
// message can never claim another user's (or an already sent) upload.
func bindSupportTicketAttachments(ctx context.Context, tx *sql.Tx, ticketID, messageID, uploaderID int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE support_ticket_attachments
		SET ticket_id = $1, message_id = $2
		WHERE id = ANY($3) AND uploader_user_id = $4 AND message_id IS NULL`,
		ticketID, messageID, pq.Array(ids), uploaderID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != int64(len(ids)) {
		return service.ErrSupportTicketAttachmentInvalid
	}
	return nil
}

func checkSupportTicketMessageRate(ctx context.Context, tx *sql.Tx, userID int64, limits service.SupportTicketLimits) error {
	if limits.MessagesPerMinute <= 0 {
		return nil
	}
	var recent int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM support_ticket_messages
		WHERE author_user_id = $1 AND author_role = 'user' AND created_at > NOW() - INTERVAL '1 minute'`, userID).Scan(&recent); err != nil {
		return err
	}
	if recent >= int64(limits.MessagesPerMinute) {
		return service.ErrSupportTicketTooFast
	}
	return nil
}
