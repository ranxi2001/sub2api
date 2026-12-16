package repository

import (
	"context"
	"database/sql"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Restrictions narrow the caller's normal routing permission. Resolving the
// user's actual site/group eligibility remains the API key service's job.
func validateTeamGroupList(ctx context.Context, tx *sql.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE id=ANY($1::bigint[])
		AND deleted_at IS NULL AND status='active' AND subscription_type<>$2`, pq.Array(ids), service.SubscriptionTypeSubscription).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return service.ErrTeamInvalidInput
	}
	return nil
}

// Validate all bindings when admitting a request, even if a restriction was
// tightened between authentication and reservation. Held jobs can still settle.
const teamAllowedKeySQL = ` AND (cardinality(m.allowed_group_ids)=0 OR
	(k.group_id=ANY(m.allowed_group_ids) AND NOT EXISTS(
	 SELECT 1 FROM api_key_groups b WHERE b.api_key_id=k.id AND NOT (b.group_id=ANY(m.allowed_group_ids))
	))) `
