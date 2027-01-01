package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Support ticket attachments (#1418). Files are stored on local disk
// under a configured root; the database keeps metadata and the binding to a
// message. Uploads are validated by sniffing the real file header, never by
// trusting the client-provided name or Content-Type.

const (
	// SupportTicketAttachmentHardCapBytes bounds one multipart upload read no
	// matter what the admin configured, so a hostile client cannot exhaust
	// memory before the configured limit is checked.
	SupportTicketAttachmentHardCapBytes = 32 << 20

	// Per-user anti-abuse limits for uploads; admins are counted too, their
	// screenshots are subject to the same storage budget.
	SupportTicketAttachmentUploadsPerMinute = 10
	SupportTicketAttachmentMaxFilesPerUser  = 500
	SupportTicketAttachmentMaxBytesPerUser  = 200 << 20

	supportTicketAttachmentURLUser  = "/api/v1/support-tickets/attachments/%d"
	supportTicketAttachmentURLAdmin = "/api/v1/admin/support-tickets/attachments/%d"
)

var (
	ErrSupportTicketAttachmentNotFound    = infraerrors.NotFound("SUPPORT_TICKET_ATTACHMENT_NOT_FOUND", "attachment not found")
	ErrSupportTicketAttachmentType        = infraerrors.BadRequest("SUPPORT_TICKET_ATTACHMENT_TYPE_INVALID", "only PNG, JPEG, GIF, WebP or PDF files are allowed")
	ErrSupportTicketAttachmentTooLarge    = infraerrors.BadRequest("SUPPORT_TICKET_ATTACHMENT_TOO_LARGE", "the file is too large")
	ErrSupportTicketAttachmentTooMany     = infraerrors.BadRequest("SUPPORT_TICKET_ATTACHMENT_TOO_MANY", "too many attachments on one message")
	ErrSupportTicketAttachmentInvalid     = infraerrors.BadRequest("SUPPORT_TICKET_ATTACHMENT_INVALID", "an attachment is missing, already used or belongs to someone else")
	ErrSupportTicketAttachmentBound       = infraerrors.Conflict("SUPPORT_TICKET_ATTACHMENT_BOUND", "a sent attachment cannot be removed")
	ErrSupportTicketAttachmentQuota       = infraerrors.TooManyRequests("SUPPORT_TICKET_ATTACHMENT_QUOTA", "attachment upload limit reached")
	ErrSupportTicketAttachmentUnavailable = infraerrors.ServiceUnavailable("SUPPORT_TICKET_ATTACHMENT_UNAVAILABLE", "attachments are unavailable on this server")
)

// SupportTicketAttachment is one uploaded file. TicketID and MessageID are 0
// while the upload is still unbound (uploaded, not yet sent with a message).
// URL is the authenticated content address for the viewing side; it is filled
// by the service when a detail or upload response is built.
type SupportTicketAttachment struct {
	ID          int64     `json:"id"`
	TicketID    int64     `json:"ticket_id,omitempty"`
	MessageID   int64     `json:"message_id,omitempty"`
	FileName    string    `json:"file_name"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	URL         string    `json:"url"`
	CreatedAt   time.Time `json:"created_at"`

	// Internal bookkeeping, never serialized: who uploaded the file, who owns
	// the ticket it is bound to, and where it lives on disk.
	UploaderUserID int64  `json:"-"`
	TicketOwnerID  int64  `json:"-"`
	StoragePath    string `json:"-"`
}

func detectSupportTicketAttachmentType(data []byte) (contentType, extension string, ok bool) {
	// Require a version at byte five, without skipping any leading data.
	if len(data) >= 8 && bytes.HasPrefix(data, []byte("%PDF-")) &&
		data[5] >= '0' && data[5] <= '9' && data[6] == '.' && data[7] >= '0' && data[7] <= '9' {
		return "application/pdf", ".pdf", true
	}
	return DetectSupportTicketImageType(data)
}

// DetectSupportTicketImageType sniffs the magic bytes of the common web image
// formats. SVG is deliberately rejected: it is XML and can carry scripts.
func DetectSupportTicketImageType(data []byte) (contentType, extension string, ok bool) {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "image/png", ".png", true
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg", ".jpg", true
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif", ".gif", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", ".webp", true
	}
	return "", "", false
}

// SupportTicketAttachmentStore writes attachment files under one root
// directory. Stored names are random; the client file name is metadata only.
type SupportTicketAttachmentStore struct {
	root string
}

func NewSupportTicketAttachmentStore(root string) *SupportTicketAttachmentStore {
	return &SupportTicketAttachmentStore{root: root}
}

// ResolveSupportTicketAttachmentsDir picks the storage root: the explicit
// support_ticket.attachments_dir config, else <DATA_DIR>/support-ticket-
// attachments, else ./data/support-ticket-attachments (the pricing data dir
// convention).
func ResolveSupportTicketAttachmentsDir(cfg *config.Config) string {
	if cfg != nil && strings.TrimSpace(cfg.SupportTicket.AttachmentsDir) != "" {
		return strings.TrimSpace(cfg.SupportTicket.AttachmentsDir)
	}
	base := strings.TrimSpace(os.Getenv("DATA_DIR"))
	if base == "" {
		base = "./data"
	}
	return filepath.Join(base, "support-ticket-attachments")
}

// Save writes data under a random name in a year/month shard and returns the
// path relative to the root.
func (s *SupportTicketAttachmentStore) Save(data []byte, extension string, now time.Time) (string, error) {
	if s == nil || s.root == "" {
		return "", ErrSupportTicketAttachmentUnavailable
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	rel := filepath.Join(fmt.Sprintf("%04d", now.Year()), fmt.Sprintf("%02d", int(now.Month())), hex.EncodeToString(random[:])+extension)
	abs := filepath.Join(s.root, rel)
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".upload-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return rel, nil
}

// resolve maps a stored relative path back to an absolute path, rejecting
// anything that would escape the root.
func (s *SupportTicketAttachmentStore) resolve(rel string) (string, error) {
	if s == nil || s.root == "" {
		return "", ErrSupportTicketAttachmentUnavailable
	}
	clean := filepath.Clean(rel)
	if clean == "." || filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == ".." {
		return "", ErrSupportTicketAttachmentNotFound
	}
	return filepath.Join(s.root, clean), nil
}

// Open opens a stored file for reading.
func (s *SupportTicketAttachmentStore) Open(rel string) (*os.File, error) {
	abs, err := s.resolve(rel)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(abs)
	if os.IsNotExist(err) {
		return nil, ErrSupportTicketAttachmentNotFound
	}
	return file, err
}

// Delete removes a stored file; a missing file is not an error.
func (s *SupportTicketAttachmentStore) Delete(rel string) error {
	abs, err := s.resolve(rel)
	if err != nil {
		return err
	}
	if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// AttachmentURL is the authenticated content address of one attachment for
// the viewing side. There is no public URL: the endpoint checks the caller.
func (s *SupportTicketService) AttachmentURL(id int64, admin bool) string {
	if admin {
		return fmt.Sprintf(supportTicketAttachmentURLAdmin, id)
	}
	return fmt.Sprintf(supportTicketAttachmentURLUser, id)
}

func supportTicketAttachmentLimits(cfg SupportTicketConfig) (maxBytes int64, maxPerMessage int) {
	return int64(cfg.AttachmentMaxSizeMB) << 20, cfg.AttachmentMaxPerMessage
}

// UploadAttachment validates and stores one file for a later message. The
// returned attachment is unbound; it becomes visible in a ticket once a
// create/reply call binds it.
func (s *SupportTicketService) UploadAttachment(ctx context.Context, uploaderID int64, fileName string, data []byte) (*SupportTicketAttachment, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	if s.attachments == nil {
		return nil, ErrSupportTicketAttachmentUnavailable
	}
	maxBytes, _ := supportTicketAttachmentLimits(cfg)
	if len(data) == 0 {
		return nil, ErrSupportTicketAttachmentType
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrSupportTicketAttachmentTooLarge.WithMetadata(map[string]string{
			"max_mb": fmt.Sprintf("%d", cfg.AttachmentMaxSizeMB),
		})
	}
	contentType, extension, ok := detectSupportTicketAttachmentType(data)
	if !ok {
		return nil, ErrSupportTicketAttachmentType
	}
	recent, err := s.repo.CountAttachmentsSince(ctx, uploaderID, time.Now().Add(-time.Minute))
	if err != nil {
		return nil, err
	}
	if recent >= SupportTicketAttachmentUploadsPerMinute {
		return nil, ErrSupportTicketAttachmentQuota
	}
	total, err := s.repo.CountAttachmentsSince(ctx, uploaderID, time.Time{})
	if err != nil {
		return nil, err
	}
	if total >= SupportTicketAttachmentMaxFilesPerUser {
		return nil, ErrSupportTicketAttachmentQuota
	}
	used, err := s.repo.SumAttachmentBytes(ctx, uploaderID)
	if err != nil {
		return nil, err
	}
	if used+int64(len(data)) > SupportTicketAttachmentMaxBytesPerUser {
		return nil, ErrSupportTicketAttachmentQuota
	}
	rel, err := s.attachments.Save(data, extension, time.Now())
	if err != nil {
		return nil, err
	}
	attachment := SupportTicketAttachment{
		UploaderUserID: uploaderID,
		FileName:       cleanSupportTicketAttachmentName(fileName),
		ContentType:    contentType,
		SizeBytes:      int64(len(data)),
		StoragePath:    rel,
	}
	id, err := s.repo.CreateAttachment(ctx, attachment)
	if err != nil {
		_ = s.attachments.Delete(rel)
		return nil, err
	}
	attachment.ID = id
	attachment.CreatedAt = time.Now()
	return &attachment, nil
}

// AttachmentContent authorizes and opens one attachment for reading. A user
// may read attachments they uploaded or that sit on their own tickets;
// admins may read all. Anyone else gets "not found" so existence is not leaked.
func (s *SupportTicketService) AttachmentContent(ctx context.Context, id, userID int64, admin bool) (*SupportTicketAttachment, *os.File, error) {
	if _, err := s.config(ctx); err != nil {
		return nil, nil, err
	}
	if s.attachments == nil {
		return nil, nil, ErrSupportTicketAttachmentUnavailable
	}
	attachment, err := s.repo.GetAttachment(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if !admin && attachment.UploaderUserID != userID && attachment.TicketOwnerID != userID {
		return nil, nil, ErrSupportTicketAttachmentNotFound
	}
	file, err := s.attachments.Open(attachment.StoragePath)
	if err != nil {
		return nil, nil, err
	}
	return attachment, file, nil
}

// DeleteAttachment removes one unbound upload (the composer "remove" action).
// Bound attachments stay with their message and go away with the ticket.
func (s *SupportTicketService) DeleteAttachment(ctx context.Context, id, userID int64, admin bool) error {
	if _, err := s.config(ctx); err != nil {
		return err
	}
	attachment, err := s.repo.GetAttachment(ctx, id)
	if err != nil {
		return err
	}
	if !admin && attachment.UploaderUserID != userID {
		return ErrSupportTicketAttachmentNotFound
	}
	path, deleted, err := s.repo.DeleteAttachment(ctx, id)
	if err != nil {
		return err
	}
	if !deleted {
		return ErrSupportTicketAttachmentBound
	}
	if s.attachments != nil {
		_ = s.attachments.Delete(path)
	}
	return nil
}

// cleanSupportTicketAttachmentName keeps a short, single-line display name.
func cleanSupportTicketAttachmentName(raw string) string {
	name := cleanSupportTicketLine(raw)
	if runes := []rune(name); len(runes) > 200 {
		name = string(runes[:200])
	}
	return name
}

// normalizeSupportTicketAttachmentIDs dedupes the ids a create/reply carries
// and enforces the per-message cap before the repository binds them.
func normalizeSupportTicketAttachmentIDs(ids []int64, maxPerMessage int) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	seen := make(map[int64]struct{}, len(ids))
	unique := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, ErrSupportTicketAttachmentInvalid
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if maxPerMessage > 0 && len(unique) > maxPerMessage {
		return nil, ErrSupportTicketAttachmentTooMany.WithMetadata(map[string]string{
			"max": fmt.Sprintf("%d", maxPerMessage),
		})
	}
	return unique, nil
}
