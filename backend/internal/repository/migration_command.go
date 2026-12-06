package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/lib/pq"
)

// RunConfiguredMigrations opens only PostgreSQL and either applies or validates
// migrations. It deliberately avoids application wiring, Redis, workers, and
// startup seeders so deployment jobs have one auditable responsibility.
func RunConfiguredMigrations(ctx context.Context, cfg *config.Config, validateOnly bool) (result error) {
	if cfg == nil {
		return errors.New("nil config")
	}
	defer func() {
		if result != nil && cfg.Database.Password != "" {
			result = errors.New(strings.ReplaceAll(result.Error(), cfg.Database.Password, "[REDACTED]"))
		}
	}()
	d := cfg.Database
	u := url.URL{Scheme: "postgres", Host: net.JoinHostPort(d.Host, strconv.Itoa(d.Port)), Path: "/" + d.DBName, User: url.UserPassword(d.User, d.Password)}
	q := url.Values{"sslmode": {d.SSLMode}, "TimeZone": {cfg.Timezone}}
	u.RawQuery = q.Encode()
	connector, err := pq.NewConnector(u.String())
	if err != nil {
		return fmt.Errorf("create database connector: %w", err)
	}
	db := sql.OpenDB(connector)
	defer func() { _ = db.Close() }()
	applyDBPoolSettings(db, cfg)

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	if validateOnly {
		return CheckMigrations(ctx, db)
	}
	return ApplyMigrations(ctx, db)
}
