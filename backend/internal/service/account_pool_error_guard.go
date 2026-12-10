package service

import (
	"net/http"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/poolguard"
)

func ValidatePoolErrorGuard(credentials map[string]any) error {
	if _, err := poolguard.Parse(credentials[poolguard.CredentialKey]); err != nil {
		return infraerrors.Newf(http.StatusBadRequest, "INVALID_POOL_ERROR_GUARD", "%s", err)
	}
	return nil
}
