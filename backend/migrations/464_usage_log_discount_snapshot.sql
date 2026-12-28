-- Snapshot the rate before an active usage discount was applied. NULL preserves legacy rows.
ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS discount_original_rate numeric;
