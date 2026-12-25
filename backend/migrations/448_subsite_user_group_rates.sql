CREATE TABLE IF NOT EXISTS subsite_user_group_rates (
    subsite_id BIGINT NOT NULL REFERENCES subsites(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    rate_multiplier NUMERIC(12,6) NOT NULL,
    PRIMARY KEY (subsite_id, user_id, group_id)
);
