package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func videoReadCredentialsChangedSQL(next string) string {
	return "credentials -> 'api_key' IS DISTINCT FROM " + next + " -> 'api_key' OR credentials -> 'base_url' IS DISTINCT FROM " + next + " -> 'base_url'"
}

// The scheduled test leader fetches only due IDs, never the entire key pool.
func (r *accountRepository) ListDueVideoReadProbes(ctx context.Context, now time.Time) ([]int64, error) {
	rows, err := r.sql.QueryContext(ctx, `
		SELECT id FROM accounts
		WHERE deleted_at IS NULL AND parent_account_id IS NULL AND status = 'active'
		  AND platform = 'openai' AND type = 'apikey'
		  AND extra @> '{"codex_video_read_bridge":"auto"}'
		  AND COALESCE(extra #> '{codex_video_read_probe,next_at}', '0'::jsonb) <= to_jsonb($1::bigint)
		ORDER BY extra #> '{codex_video_read_probe,next_at}' NULLS FIRST, id LIMIT 16`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *accountRepository) SaveVideoReadProbe(ctx context.Context, account *service.Account, result map[string]any) error {
	return r.updateExtra(ctx, account.ID, map[string]any{service.CodexVideoReadProbeKey: result}, account)
}
