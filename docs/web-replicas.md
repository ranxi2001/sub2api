# Shared-database web replicas

For a private application replica connected to the same PostgreSQL and Redis:

```yaml
runtime:
  role: gateway
  serve_web: true
  scheduler_snapshot_mode: reader
```

`RUNTIME_SERVE_WEB=true` also enables the option. The default is false.
The option adds the embedded frontend and the ordinary authenticated HTTP route
registry. It does not turn on global maintenance, scheduler publication, payment
scans, or other jobs gated by `RunsBackgroundJobs`. Existing gateway-only nodes
keep returning 404 for panel routes.

Use the same application version, JWT/TOTP and credential encryption material,
shared writable PostgreSQL, shared Redis, and trusted proxy addresses. A database
backup/replica is not a writable application database. Regional/serverless workers
cannot enable this option.

Enable `serve_web` on the full node too when both peers serve HTML: injected
public settings expire after five seconds, and CSP frame origins refresh on
requests every five seconds. Existing callback-only caching stays unchanged when
the option is off.

The option alone is not a certification that every handler is stateless. Route
host-local administration (upgrades, diagnostics, backups, capture/export jobs,
credential workers), built-in payment engines, bot callbacks and file downloads
to their owner. Ordinary pages, login/session APIs and shared-database user
queries can be load balanced. Keep one full node and avoid making a second full
node merely to serve the frontend.

Before moving traffic, validate HTML/assets, public settings, authentication and
authenticated user reads on each replica, retain rollback files, and verify that
the full node remains the only publisher and global-job owner. This does not
provide database failover or eliminate the primary dependency.
