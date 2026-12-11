//go:build unit

package handler

import (
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBatchImageOwnerPreservesFundingScope(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	owner, ok := batchImageOwnerFromContext(c)
	require.False(t, ok)
	require.Zero(t, owner)
	c.Set(string(middleware.ContextKeyAPIKey), (*service.APIKey)(nil))
	require.NotPanics(t, func() { _, ok = batchImageOwnerFromContext(c) })
	require.False(t, ok)
	team, group := int64(7), int64(9)
	terms := &service.AgentBillingSnapshot{GroupID: group, SellMultiplier: 1.2}
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 3, UserID: 5, TeamID: &team, GroupID: &group, AgentPricing: terms})
	owner, ok = batchImageOwnerFromContext(c)
	require.True(t, ok)
	require.Equal(t, int64(3), owner.APIKeyID)
	require.Equal(t, int64(5), owner.UserID)
	require.Equal(t, &team, owner.TeamID)
	require.Equal(t, &group, owner.GroupID)
	require.Same(t, terms, owner.AgentPricing)
}
