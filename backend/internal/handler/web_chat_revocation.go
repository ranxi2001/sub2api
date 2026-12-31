package handler

import "github.com/Wei-Shaw/sub2api/internal/service"

// BindWebChatRevocation connects the local bridge to account-wide logout.
func (h *AuthHandler) BindWebChatRevocation(revoke func(int64)) {
	if h != nil && h.authService != nil && revoke != nil {
		h.authService.SetWebChatRevoker(revoke)
	}
}

// WebChatFamilies supplies the existing single-device session operations.
func (h *AuthHandler) WebChatFamilies() *service.AuthService {
	if h == nil {
		return nil
	}
	return h.authService
}
