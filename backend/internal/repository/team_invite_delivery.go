package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.TeamInvitationDeliveryStore = (*teamRepository)(nil)

// A subsite link must use this tenant's active, verified host. Never trust
// Host, Origin or a URL supplied by a user creating a new invitation.
func (r *teamRepository) InvitationHost(ctx context.Context, id int64) (string, error) {
	var host string
	err := r.db.QueryRowContext(ctx, `SELECT CASE WHEN t.subsite_id IS NULL THEN '' ELSE (
		SELECT d.domain FROM subsite_domains d JOIN subsites s ON s.id=d.subsite_id
		WHERE s.id=t.subsite_id AND s.status='active' AND d.status='active' AND d.verified_at IS NOT NULL
		ORDER BY d.id LIMIT 1) END
		FROM team_invitations i JOIN teams t ON t.id=i.team_id AND t.status='active' AND t.deleted_at IS NULL
		WHERE i.id=$1 AND i.status='pending' AND i.delivery_status='queued' AND i.expires_at>now()
		  AND i.invite_type='direct' AND i.invitee_email<>''`, id).Scan(&host)
	return host, err
}

func (r *teamRepository) FinishInvitationDelivery(ctx context.Context, id int64, status string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE team_invitations SET delivery_status=$2,updated_at=now() WHERE id=$1 AND delivery_status='queued'`, id, status)
	return err
}
