//go:build unit

package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var (
	supportTicketTestPNG  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	supportTicketTestJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0x10, 'J', 'F', 'I', 'F', 0}
	supportTicketTestGIF  = []byte{'G', 'I', 'F', '8', '9', 'a', 1, 0, 1, 0}
	supportTicketTestWebP = []byte{'R', 'I', 'F', 'F', 0x10, 0, 0, 0, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '}
)

func TestDetectSupportTicketImageType(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"png", supportTicketTestPNG, "image/png"},
		{"jpeg", supportTicketTestJPEG, "image/jpeg"},
		{"gif", supportTicketTestGIF, "image/gif"},
		{"gif87", []byte{'G', 'I', 'F', '8', '7', 'a', 1, 0}, "image/gif"},
		{"webp", supportTicketTestWebP, "image/webp"},
		{"text", []byte("just a text file renamed to .png"), ""},
		{"svg is active content", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), ""},
		{"riff but not webp", []byte{'R', 'I', 'F', 'F', 0x10, 0, 0, 0, 'A', 'V', 'I', ' '}, ""},
		{"empty", nil, ""},
		{"truncated png", []byte{0x89, 'P', 'N'}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, ok := DetectSupportTicketImageType(tc.data)
			if tc.want == "" {
				if ok {
					t.Fatalf("DetectSupportTicketImageType = %q, want rejection", got)
				}
				return
			}
			if !ok || got != tc.want {
				t.Fatalf("DetectSupportTicketImageType = %q (ok=%v), want %q", got, ok, tc.want)
			}
		})
	}
}

func newSupportTicketAttachmentService(t *testing.T, cfg SupportTicketConfig) (*SupportTicketService, *supportTicketRepoFake, *SupportTicketAttachmentStore) {
	t.Helper()
	repo := &supportTicketRepoFake{
		ticket: &SupportTicket{ID: 7, UserID: 42, Status: SupportTicketStatusPending},
	}
	if cfg.Categories == nil {
		cfg.Categories = []string{"API 使用问题", "其他"}
	}
	if cfg.MaxOpenPerUser == 0 {
		cfg.MaxOpenPerUser = 3
	}
	if cfg.AttachmentMaxSizeMB == 0 {
		cfg.AttachmentMaxSizeMB = SupportTicketDefaultAttachmentMaxSizeMB
	}
	if cfg.AttachmentMaxPerMessage == 0 {
		cfg.AttachmentMaxPerMessage = SupportTicketDefaultAttachmentMaxPerMessage
	}
	svc := &SupportTicketService{repo: repo, settings: supportTicketSettingsFake{runtime: SupportTicketRuntime{
		Enabled: true, Config: cfg,
	}}}
	store := NewSupportTicketAttachmentStore(t.TempDir())
	svc.SetAttachmentStore(store)
	return svc, repo, store
}

func TestSupportTicketUploadAttachment(t *testing.T) {
	ctx := context.Background()
	svc, repo, store := newSupportTicketAttachmentService(t, SupportTicketConfig{})

	att, err := svc.UploadAttachment(ctx, 42, "screen shot.png", supportTicketTestPNG)
	if err != nil {
		t.Fatalf("upload png: %v", err)
	}
	if att.ID == 0 || att.ContentType != "image/png" || att.SizeBytes != int64(len(supportTicketTestPNG)) {
		t.Fatalf("unexpected attachment metadata: %+v", att)
	}
	stored, ok := repo.attachments[att.ID]
	if !ok || stored.StoragePath == "" {
		t.Fatalf("attachment row not recorded: %+v", repo.attachments)
	}
	if _, err := os.Stat(filepath.Join(store.root, filepath.FromSlash(stored.StoragePath))); err != nil {
		t.Fatalf("stored file missing: %v", err)
	}
	// The client-provided name is display metadata only; the stored name is random.
	if filepath.Base(stored.StoragePath) == "screen shot.png" {
		t.Fatalf("stored path must not reuse the client file name: %q", stored.StoragePath)
	}
}

func TestSupportTicketPDFAttachment(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newSupportTicketAttachmentService(t, SupportTicketConfig{AttachmentMaxSizeMB: 1, AttachmentMaxPerMessage: 1})
	pdf, err := svc.UploadAttachment(ctx, 42, "report.png", []byte("%PDF-1.7\n"))
	if err != nil {
		t.Fatal(err)
	}
	if row := repo.attachments[pdf.ID]; row == nil || row.ContentType != "application/pdf" || filepath.Ext(row.StoragePath) != ".pdf" {
		t.Fatalf("unexpected PDF metadata: %+v", row)
	}
	image, err := svc.UploadAttachment(ctx, 42, "shot.png", supportTicketTestPNG)
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Create(ctx, 42, SupportTicketCreateRequest{
		Category: "其他", Title: "help", Body: "mixed", AttachmentIDs: []int64{pdf.ID, image.ID},
	})
	if !errors.Is(err, ErrSupportTicketAttachmentTooMany) {
		t.Fatalf("mixed attachments: %v", err)
	}
	large := make([]byte, (1<<20)+1)
	copy(large, "%PDF-2.0")
	if _, err := svc.UploadAttachment(ctx, 42, "large.pdf", large); !errors.Is(err, ErrSupportTicketAttachmentTooLarge) {
		t.Fatalf("oversize PDF: %v", err)
	}
	for _, body := range []string{"<html>fake</html>", "plain text", " %PDF-1.7", "%PDF-", "%PDF-x.y"} {
		if _, err := svc.UploadAttachment(ctx, 42, "fake.pdf", []byte(body)); !errors.Is(err, ErrSupportTicketAttachmentType) {
			t.Errorf("upload %q: %v", body, err)
		}
	}
}

func TestSupportTicketUploadAttachmentRejections(t *testing.T) {
	ctx := context.Background()

	t.Run("non-image content is refused even with an image name", func(t *testing.T) {
		svc, _, _ := newSupportTicketAttachmentService(t, SupportTicketConfig{})
		if _, err := svc.UploadAttachment(ctx, 42, "evil.png", []byte("<html>not an image</html>")); !errors.Is(err, ErrSupportTicketAttachmentType) {
			t.Fatalf("err = %v, want %v", err, ErrSupportTicketAttachmentType)
		}
	})

	t.Run("oversize is refused before sniffing", func(t *testing.T) {
		svc, _, _ := newSupportTicketAttachmentService(t, SupportTicketConfig{AttachmentMaxSizeMB: 1})
		data := make([]byte, (1<<20)+1)
		copy(data, supportTicketTestPNG)
		if _, err := svc.UploadAttachment(ctx, 42, "big.png", data); !errors.Is(err, ErrSupportTicketAttachmentTooLarge) {
			t.Fatalf("err = %v, want %v", err, ErrSupportTicketAttachmentTooLarge)
		}
	})

	t.Run("per-minute rate limit", func(t *testing.T) {
		svc, repo, _ := newSupportTicketAttachmentService(t, SupportTicketConfig{})
		for i := 0; i < SupportTicketAttachmentUploadsPerMinute; i++ {
			if _, err := svc.UploadAttachment(ctx, 42, "a.png", supportTicketTestPNG); err != nil {
				t.Fatalf("upload %d: %v", i, err)
			}
		}
		_ = repo
		if _, err := svc.UploadAttachment(ctx, 42, "a.png", supportTicketTestPNG); !errors.Is(err, ErrSupportTicketAttachmentQuota) {
			t.Fatalf("err = %v, want %v", err, ErrSupportTicketAttachmentQuota)
		}
	})

	t.Run("per-user byte quota", func(t *testing.T) {
		svc, repo, _ := newSupportTicketAttachmentService(t, SupportTicketConfig{})
		repo.attachments = map[int64]*SupportTicketAttachment{
			99: {ID: 99, UploaderUserID: 42, SizeBytes: SupportTicketAttachmentMaxBytesPerUser, CreatedAt: time.Now().Add(-time.Hour)},
		}
		repo.nextAttachmentID = 99
		if _, err := svc.UploadAttachment(ctx, 42, "a.png", supportTicketTestPNG); !errors.Is(err, ErrSupportTicketAttachmentQuota) {
			t.Fatalf("err = %v, want %v", err, ErrSupportTicketAttachmentQuota)
		}
	})

	t.Run("feature off refuses uploads", func(t *testing.T) {
		repo := &supportTicketRepoFake{}
		svc := &SupportTicketService{repo: repo, settings: supportTicketSettingsFake{runtime: SupportTicketRuntime{Enabled: false}}}
		svc.SetAttachmentStore(NewSupportTicketAttachmentStore(t.TempDir()))
		if _, err := svc.UploadAttachment(ctx, 42, "a.png", supportTicketTestPNG); !errors.Is(err, ErrSupportTicketDisabled) {
			t.Fatalf("err = %v, want %v", err, ErrSupportTicketDisabled)
		}
	})
}

func TestSupportTicketAttachmentContentAuthorization(t *testing.T) {
	ctx := context.Background()
	svc, repo, store := newSupportTicketAttachmentService(t, SupportTicketConfig{})
	path, err := store.Save(supportTicketTestPNG, ".png", time.Now())
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	repo.attachments = map[int64]*SupportTicketAttachment{
		5: {ID: 5, TicketID: 7, MessageID: 70, UploaderUserID: 42, TicketOwnerID: 42,
			FileName: "shot.png", ContentType: "image/png", SizeBytes: int64(len(supportTicketTestPNG)), StoragePath: path},
		6: {ID: 6, UploaderUserID: 42, FileName: "draft.png", ContentType: "image/png",
			SizeBytes: int64(len(supportTicketTestPNG)), StoragePath: path},
	}

	if _, file, err := svc.AttachmentContent(ctx, 5, 42, false); err != nil {
		t.Fatalf("ticket author must read: %v", err)
	} else {
		_ = file.Close()
	}
	if _, file, err := svc.AttachmentContent(ctx, 5, 1, true); err != nil {
		t.Fatalf("admin must read: %v", err)
	} else {
		_ = file.Close()
	}
	if _, _, err := svc.AttachmentContent(ctx, 5, 7, false); !errors.Is(err, ErrSupportTicketAttachmentNotFound) {
		t.Fatalf("stranger err = %v, want not found (existence must not leak)", err)
	}
	if _, file, err := svc.AttachmentContent(ctx, 6, 42, false); err != nil {
		t.Fatalf("uploader reads own unbound upload: %v", err)
	} else {
		_ = file.Close()
	}
	if _, _, err := svc.AttachmentContent(ctx, 6, 7, false); !errors.Is(err, ErrSupportTicketAttachmentNotFound) {
		t.Fatalf("unbound stranger err = %v, want not found", err)
	}
	if _, _, err := svc.AttachmentContent(ctx, 404, 42, false); !errors.Is(err, ErrSupportTicketAttachmentNotFound) {
		t.Fatalf("missing err = %v, want not found", err)
	}
}

func TestSupportTicketDeleteAttachment(t *testing.T) {
	ctx := context.Background()
	svc, repo, store := newSupportTicketAttachmentService(t, SupportTicketConfig{})
	att, err := svc.UploadAttachment(ctx, 42, "draft.png", supportTicketTestPNG)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	storedPath := repo.attachments[att.ID].StoragePath

	if err := svc.DeleteAttachment(ctx, att.ID, 7, false); !errors.Is(err, ErrSupportTicketAttachmentNotFound) {
		t.Fatalf("other user delete err = %v, want not found", err)
	}
	if err := svc.DeleteAttachment(ctx, att.ID, 42, false); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.root, filepath.FromSlash(storedPath))); !os.IsNotExist(err) {
		t.Fatalf("file must be removed with the row, stat err = %v", err)
	}

	bound, err := svc.UploadAttachment(ctx, 42, "sent.png", supportTicketTestPNG)
	if err != nil {
		t.Fatalf("upload bound: %v", err)
	}
	repo.attachments[bound.ID].MessageID = 70
	repo.attachments[bound.ID].TicketID = 7
	if err := svc.DeleteAttachment(ctx, bound.ID, 42, false); !errors.Is(err, ErrSupportTicketAttachmentBound) {
		t.Fatalf("bound delete err = %v, want %v", err, ErrSupportTicketAttachmentBound)
	}
}

func TestSupportTicketDeleteRemovesAttachmentFiles(t *testing.T) {
	ctx := context.Background()
	svc, repo, store := newSupportTicketAttachmentService(t, SupportTicketConfig{})
	repo.deleted = true
	path, err := store.Save(supportTicketTestPNG, ".png", time.Now())
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	repo.attachments = map[int64]*SupportTicketAttachment{
		5: {ID: 5, TicketID: 7, MessageID: 70, UploaderUserID: 42, StoragePath: path},
	}
	if err := svc.Delete(ctx, 7); err != nil {
		t.Fatalf("delete ticket: %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.root, filepath.FromSlash(path))); !os.IsNotExist(err) {
		t.Fatalf("attachment file must be deleted with its ticket, stat err = %v", err)
	}
}

func TestNormalizeSupportTicketAttachmentIDs(t *testing.T) {
	ids, err := normalizeSupportTicketAttachmentIDs([]int64{3, 1, 3, 2}, 4)
	if err != nil || len(ids) != 3 || ids[0] != 3 || ids[1] != 1 || ids[2] != 2 {
		t.Fatalf("dedupe: ids=%v err=%v", ids, err)
	}
	if _, err := normalizeSupportTicketAttachmentIDs([]int64{1, 2, 3, 4, 5}, 4); !errors.Is(err, ErrSupportTicketAttachmentTooMany) {
		t.Fatalf("too many err = %v", err)
	}
	if _, err := normalizeSupportTicketAttachmentIDs([]int64{0}, 4); !errors.Is(err, ErrSupportTicketAttachmentInvalid) {
		t.Fatalf("zero id err = %v", err)
	}
	if ids, err := normalizeSupportTicketAttachmentIDs(nil, 4); err != nil || ids != nil {
		t.Fatalf("nil ids: %v %v", ids, err)
	}
}

func TestSupportTicketCreatePassesAttachmentIDs(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newSupportTicketAttachmentService(t, SupportTicketConfig{})
	if _, err := svc.Create(ctx, 42, SupportTicketCreateRequest{
		Category: "其他", Title: "help", Body: "see screenshot", AttachmentIDs: []int64{11, 12},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(repo.created) != 1 || len(repo.created[0].AttachmentIDs) != 2 {
		t.Fatalf("attachment ids not threaded into create: %+v", repo.created)
	}
	if _, err := svc.Create(ctx, 42, SupportTicketCreateRequest{
		Category: "其他", Title: "help", Body: "too many", AttachmentIDs: []int64{1, 2, 3, 4, 5},
	}); !errors.Is(err, ErrSupportTicketAttachmentTooMany) {
		t.Fatalf("create with 5 ids err = %v, want too many", err)
	}
}
