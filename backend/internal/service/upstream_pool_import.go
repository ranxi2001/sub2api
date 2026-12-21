package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"strings"
)

type poolSQLReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Compare only local fingerprints. Never send plaintext keys as SQL query
// arguments, include them in errors, or return fingerprints to clients.
func poolLocalKeys(ctx context.Context, db poolSQLReader, base string) (map[[32]byte]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,sha256(convert_to(btrim(credentials->>'api_key'), 'UTF8'))
        FROM accounts WHERE deleted_at IS NULL AND
        rtrim(credentials->>'base_url','/')=$1 AND COALESCE(credentials->>'api_key','') <> ''`, strings.TrimRight(base, "/"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[[32]byte]int64)
	for rows.Next() {
		var id int64
		var digest []byte
		if err := rows.Scan(&id, &digest); err != nil {
			return nil, err
		}
		if len(digest) != sha256.Size {
			return nil, ErrUpstreamPoolConflict
		}
		out[[32]byte(digest)] = id
	}
	return out, rows.Err()
}
func (p *UpstreamPool) hasNewLines() bool {
	for _, l := range p.Lines {
		if l.AccountID == 0 {
			return true
		}
	}
	return false
}
func existingPoolKey(index map[[32]byte]int64, key string) int64 {
	return index[sha256.Sum256([]byte(strings.TrimSpace(key)))]
}
