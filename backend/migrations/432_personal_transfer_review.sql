-- Additive. No release, backfill or monetary changes on upgrade. Correlation
-- fields are diagnostic only. A request can have multiple distinct charge IDs.
ALTER TABLE personal_transfer_leases
    ADD COLUMN origin_api_key_id BIGINT,
    ADD COLUMN origin_client_request_id UUID,
    ADD COLUMN origin_turn INTEGER;

-- A reviewed lease remains intact. A late billing event, a changed lease or a
-- revocation always takes priority over the operator's previous finding.
-- No cascading FK to leases: normal settlement can retire the original row.
CREATE TABLE personal_transfer_reviews (
    id BIGSERIAL PRIMARY KEY,
    batch_id UUID NOT NULL,
    user_id BIGINT NOT NULL,
    lease_id TEXT NOT NULL,
    lease_created_at TIMESTAMPTZ NOT NULL,
    reviewed_by BIGINT NOT NULL,
    reviewed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    reason TEXT NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 240),
    revoked_by BIGINT,
    revoked_at TIMESTAMPTZ,
    revoke_reason TEXT,
    CONSTRAINT personal_transfer_reviews_revocation CHECK (
      (revoked_at IS NULL AND revoked_by IS NULL AND revoke_reason IS NULL) OR
      (revoked_at IS NOT NULL AND revoked_by IS NOT NULL AND revoke_reason IS NOT NULL
       AND length(btrim(revoke_reason)) BETWEEN 1 AND 240)
    )
);

CREATE UNIQUE INDEX personal_transfer_review_current
    ON personal_transfer_reviews(user_id,lease_id,lease_created_at) WHERE revoked_at IS NULL;
CREATE INDEX personal_transfer_review_history ON personal_transfer_reviews(user_id,id DESC);
CREATE INDEX personal_transfer_review_batch ON personal_transfer_reviews(user_id,batch_id);
