package handler

// BindWebChatRevocation connects the local bridge to account-wide logout.
func (h *AuthHandler) BindWebChatRevocation(revoke func(int64)) {
	if h != nil && h.authService != nil && revoke != nil {
		h.authService.SetWebChatRevoker(revoke)
	}
}
