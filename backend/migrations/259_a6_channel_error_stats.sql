-- A6 channel error synchronization and manual model blacklist.
-- Keep only request identifiers and routing/error facts; never store prompts or response bodies.

CREATE TABLE IF NOT EXISTS a6_upstream_log_sync (
    account_id BIGINT PRIMARY KEY REFERENCES a6_account(id) ON DELETE CASCADE,
    last_log_at TIMESTAMPTZ,
    last_sync_at TIMESTAMPTZ,
    last_sync_status TEXT,
    last_sync_message TEXT,
    sync_since_unix BIGINT NOT NULL DEFAULT 0,
    sync_page INTEGER NOT NULL DEFAULT 0,
    sync_max_log_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS a6_upstream_log_attempt (
    account_id BIGINT NOT NULL REFERENCES a6_account(id) ON DELETE CASCADE,
    log_id BIGINT NOT NULL,
    request_id TEXT NOT NULL,
    attempt_index INTEGER NOT NULL DEFAULT 0,
    channel_id BIGINT NOT NULL DEFAULT 0,
    channel_name TEXT NOT NULL DEFAULT '',
    model_name TEXT NOT NULL,
    subscription_id BIGINT NOT NULL DEFAULT 0,
    token_id BIGINT NOT NULL DEFAULT 0,
    log_type INTEGER NOT NULL,
    attempt_success BOOLEAN NOT NULL DEFAULT false,
    request_count BOOLEAN NOT NULL DEFAULT false,
    request_success BOOLEAN NOT NULL DEFAULT false,
    request_failed BOOLEAN NOT NULL DEFAULT false,
    quality_error BOOLEAN NOT NULL DEFAULT false,
    rate_limit_error BOOLEAN NOT NULL DEFAULT false,
    status_code INTEGER NOT NULL DEFAULT 0,
    error_code TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    synced_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (account_id, log_id, attempt_index)
);

CREATE INDEX IF NOT EXISTS idx_a6_upstream_attempt_account_time
    ON a6_upstream_log_attempt (account_id, created_at DESC, model_name, channel_id);
CREATE INDEX IF NOT EXISTS idx_a6_upstream_attempt_request
    ON a6_upstream_log_attempt (request_id) WHERE request_id <> '';

CREATE TABLE IF NOT EXISTS a6_channel_model_blacklist (
    id BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES a6_account(id) ON DELETE CASCADE,
    channel_id BIGINT NOT NULL,
    model_name TEXT NOT NULL,
    channel_name TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_by BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (account_id, channel_id, model_name)
);

CREATE INDEX IF NOT EXISTS idx_a6_channel_blacklist_active
    ON a6_channel_model_blacklist (account_id, model_name, channel_id) WHERE enabled;
