-- Substation center (分站中心) self-service opening: platform domains, an
-- independent subsite admin password and a configurable opening fee.
-- Existing subsites keep default values and are not charged retroactively.
ALTER TABLE subsites ADD COLUMN IF NOT EXISTS admin_password_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE subsites ADD COLUMN IF NOT EXISTS opening_fee_amount NUMERIC(12,2) NOT NULL DEFAULT 0;
ALTER TABLE subsites ADD COLUMN IF NOT EXISTS opening_fee_status TEXT NOT NULL DEFAULT 'none'
    CHECK (opening_fee_status IN ('none','charged','refunded'));
ALTER TABLE subsites ADD COLUMN IF NOT EXISTS opening_fee_charged_at TIMESTAMPTZ;
ALTER TABLE subsites ADD COLUMN IF NOT EXISTS opening_fee_refunded_at TIMESTAMPTZ;

-- Platform domains are assigned by the platform (prefix + configured suffix)
-- and need no DNS ownership proof; custom domains keep the TXT flow.
ALTER TABLE subsite_domains ADD COLUMN IF NOT EXISTS domain_kind TEXT NOT NULL DEFAULT 'custom'
    CHECK (domain_kind IN ('custom','platform'));

INSERT INTO settings(key,value) VALUES ('subsite_opening_fee','0') ON CONFLICT(key) DO NOTHING;
INSERT INTO settings(key,value) VALUES ('subsite_platform_domain_suffixes','[]') ON CONFLICT(key) DO NOTHING;
