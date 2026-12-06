-- Only explicit client-boundary evidence, never request/response content.
-- Legacy stream rows remain NULL: their wire HTTP status cannot be inferred
-- from status_code, which may contain an intended/normalized error status.
ALTER TABLE ops_error_logs ADD COLUMN IF NOT EXISTS report_metadata JSONB;
COMMENT ON COLUMN ops_error_logs.report_metadata IS
  'Allowlisted report evidence: wire_status, stream_error, code. NULL for legacy observations; no backfill from attempts.';
