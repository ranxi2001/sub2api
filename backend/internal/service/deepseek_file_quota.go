package service

import (
	"context"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrDeepseekFileQuota = infraerrors.New(http.StatusRequestEntityTooLarge, "file_quota_exceeded", "User file storage quota exceeded")

// Pending uploads are durable holds, not expiring leases: a lost response or
// process crash cannot prove that the provider did not retain the file.
// Successful commit atomically replaces the hold with the existing file record.
type DeepseekFileUploadStore interface {
	DeepseekFileStore
	ReserveDeepseekFileUpload(context.Context, int64, int64, int, int64) (string, error)
	ReleaseDeepseekFileUpload(context.Context, int64, string) error
	CommitDeepseekFileUpload(context.Context, int64, DeepseekFile, string) error
}

func (s *OpenAIGatewayService) deepseekUploadQuota(ctx context.Context, userID, size int64) (DeepseekFileUploadStore, string, error) {
	var gateway config.GatewayConfig
	if s.cfg != nil {
		gateway = s.cfg.Gateway
	}
	count, total, err := gateway.DeepseekFileQuota()
	if err != nil {
		return nil, "", errDeepseekFileStore.WithCause(err)
	}
	store, ok := s.cache.(DeepseekFileUploadStore)
	if !ok {
		return nil, "", errDeepseekFileStore
	}
	token, err := store.ReserveDeepseekFileUpload(ctx, userID, size, count, total)
	if err != nil {
		if infraerrors.Code(err) == http.StatusRequestEntityTooLarge {
			return nil, "", err
		}
		return nil, "", errDeepseekFileStore.WithCause(err)
	}
	return store, token, nil
}
