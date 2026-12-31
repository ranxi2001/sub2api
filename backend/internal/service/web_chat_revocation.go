package service

// SetWebChatRevoker wires the optional in-process workspace at router startup.
func (s *AuthService) SetWebChatRevoker(revoke func(int64)) {
	s.revokeWebChat = revoke
}
