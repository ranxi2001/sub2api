//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type inviteMailProbe struct {
	host, state, plain string
	sendErr, hostErr   error
}

func (p *inviteMailProbe) InvitationHost(context.Context, int64) (string, error) {
	return p.host, p.hostErr
}
func (p *inviteMailProbe) FinishInvitationDelivery(_ context.Context, _ int64, status string) error {
	p.state = status
	return nil
}
func (p *inviteMailProbe) SendEmailAlternative(_ context.Context, _, _, _, plain string) error {
	p.plain = plain
	return p.sendErr
}

func TestTeamInvitationDelivery(t *testing.T) {
	ctx := context.Background()
	p := &inviteMailProbe{host: "tenant.example.invalid"}
	m := teamInviteJob{id: 42, address: "fixture@example.invalid", token: "tinv_test", frontend: "https://example.invalid", store: p}
	m.run(ctx, p)
	require.Equal(t, "submitted", p.state)
	require.Contains(t, p.plain, "https://tenant.example.invalid/teams/invite/tinv_test")
	p.host = ""
	p.sendErr = errors.New("transport rejected")
	m.run(ctx, p)
	require.Equal(t, "failed", p.state)
	require.Contains(t, p.plain, "https://example.invalid/teams/invite/tinv_test")
	p.plain = ""
	p.hostErr = errors.New("revoked")
	m.run(ctx, p)
	require.Equal(t, "unavailable", p.state)
	require.Empty(t, p.plain)
	for _, bad := range []string{"", "http://example.invalid", "https://user@example.invalid", "https://example.invalid?url=x"} {
		_, err := invitationURL(bad, "", "tinv_test")
		require.Error(t, err)
	}
}
