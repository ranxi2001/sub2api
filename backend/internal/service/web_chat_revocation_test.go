//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRevokeAllUserTokensIncludesWebChat(t *testing.T) {
	auth := &AuthService{userRepo: &mcpOAuthUserRepo{user: &User{ID: 7, Status: StatusActive}}}
	var revoked []int64
	auth.SetWebChatRevoker(func(id int64) { revoked = append(revoked, id) })
	// An independent failure must not leave the in-process grant alive.
	mcp := &mcpGrantRevokerStub{err: errors.New("unavailable")}
	auth.SetMCPGrantRevoker(mcp)
	require.ErrorIs(t, auth.RevokeAllUserTokens(context.Background(), 7), mcp.err)
	require.Equal(t, []int64{7}, revoked)
	require.Equal(t, []int64{7}, mcp.userIDs)
}
