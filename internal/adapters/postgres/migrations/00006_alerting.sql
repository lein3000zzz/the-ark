-- +goose Up
-- Everything here is new or has a default, so the version before this one goes on without it.
ALTER TABLE bookmarks
    ADD COLUMN probe_assertions JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE TABLE alert_channels (
    id            UUID PRIMARY KEY,
    -- The ID of the plugin that sends.
    kind          TEXT NOT NULL,
    name          TEXT NOT NULL,
    enabled       BOOLEAN NOT NULL DEFAULT true,
    config        JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- Credentials, encrypted by the vault, or empty.
    sealed_secret TEXT NOT NULL DEFAULT '',
    last_error    TEXT NOT NULL DEFAULT '',
    last_sent_at  TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL,
    updated_at    TIMESTAMPTZ NOT NULL
);

CREATE TABLE alert_rules (
    id                   UUID PRIMARY KEY,
    name                 TEXT NOT NULL,
    enabled              BOOLEAN NOT NULL DEFAULT true,
    severity             TEXT NOT NULL,
    rule_type            TEXT NOT NULL,
    target_scope         TEXT NOT NULL,
    source_kind          TEXT NOT NULL,
    connector_kind       TEXT NOT NULL DEFAULT '',
    source_id            UUID,
    signal_key           TEXT NOT NULL DEFAULT '',
    entity_pattern       TEXT NOT NULL DEFAULT '',
    config               JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- Empty stands for every channel that is turned on.
    channel_ids          UUID[] NOT NULL DEFAULT '{}',
    starter_key          TEXT NOT NULL DEFAULT '',
    muted_until          TIMESTAMPTZ,
    mute_until_recovered BOOLEAN NOT NULL DEFAULT false,
    created_at           TIMESTAMPTZ NOT NULL,
    updated_at           TIMESTAMPTZ NOT NULL
);

CREATE INDEX alert_rules_enabled_idx ON alert_rules (enabled);
CREATE UNIQUE INDEX alert_rules_starter_key_idx ON alert_rules (starter_key) WHERE starter_key <> '';

-- How each thing that a rule looks at is doing. The Ark itself has the source ID of zeros.
CREATE TABLE alert_states (
    rule_id              UUID NOT NULL REFERENCES alert_rules (id) ON DELETE CASCADE,
    source_kind          TEXT NOT NULL,
    source_id            UUID NOT NULL,
    entity               TEXT NOT NULL,
    state                TEXT NOT NULL,
    first_bad_at         TIMESTAMPTZ,
    last_eval_at         TIMESTAMPTZ NOT NULL,
    bad_samples          INT NOT NULL DEFAULT 0,
    last_value           DOUBLE PRECISION,
    last_label           TEXT NOT NULL DEFAULT '',
    last_reason          TEXT NOT NULL DEFAULT '',
    active_incident_id   UUID,
    muted_until          TIMESTAMPTZ,
    mute_until_recovered BOOLEAN NOT NULL DEFAULT false,
    last_notified_at     TIMESTAMPTZ,
    last_expiry_bucket   INT NOT NULL DEFAULT 0,
    PRIMARY KEY (rule_id, source_kind, source_id, entity)
);

CREATE INDEX alert_states_source_idx ON alert_states (source_kind, source_id);

CREATE TABLE alert_incidents (
    id            UUID PRIMARY KEY,
    rule_id       UUID REFERENCES alert_rules (id) ON DELETE SET NULL,
    rule_name     TEXT NOT NULL,
    severity      TEXT NOT NULL,
    source_kind   TEXT NOT NULL,
    source_id     UUID,
    source_name   TEXT NOT NULL,
    entity        TEXT NOT NULL DEFAULT '',
    entity_label  TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL,
    summary       TEXT NOT NULL,
    detail        TEXT NOT NULL DEFAULT '',
    started_at    TIMESTAMPTZ NOT NULL,
    resolved_at   TIMESTAMPTZ,
    -- What the channels said about their messages, by the ID of the channel.
    external_refs JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX alert_incidents_status_idx ON alert_incidents (status, started_at DESC);
CREATE INDEX alert_incidents_rule_idx ON alert_incidents (rule_id);

-- What is to be sent. It is written along with what it is about, and outlives a restart.
CREATE TABLE alert_deliveries (
    id              UUID PRIMARY KEY,
    incident_id     UUID REFERENCES alert_incidents (id) ON DELETE SET NULL,
    channel_id      UUID NOT NULL REFERENCES alert_channels (id) ON DELETE CASCADE,
    event_type      TEXT NOT NULL,
    severity        TEXT NOT NULL DEFAULT 'warning',
    group_key       TEXT NOT NULL DEFAULT '',
    payload         JSONB NOT NULL,
    status          TEXT NOT NULL DEFAULT 'pending',
    attempts        INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL,
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL,
    sent_at         TIMESTAMPTZ
);

CREATE INDEX alert_deliveries_due_idx ON alert_deliveries (status, next_attempt_at);
CREATE INDEX alert_deliveries_incident_idx ON alert_deliveries (incident_id);
CREATE INDEX alert_deliveries_channel_idx ON alert_deliveries (channel_id);

CREATE TABLE alert_mutes (
    id          UUID PRIMARY KEY,
    scope       TEXT NOT NULL,
    source_kind TEXT NOT NULL DEFAULT '',
    source_id   UUID,
    until_at    TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL
);

-- Codes that link a chat to a channel, once each. Only their hashes are kept.
CREATE TABLE telegram_link_tokens (
    token_hash TEXT PRIMARY KEY,
    channel_id UUID NOT NULL REFERENCES alert_channels (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ
);

CREATE INDEX telegram_link_tokens_channel_idx ON telegram_link_tokens (channel_id);

-- How each source was doing, day by day in UTC. It outlives the snapshots and the hours.
CREATE TABLE uptime_daily (
    source_kind      TEXT NOT NULL,
    source_id        UUID NOT NULL,
    day              DATE NOT NULL,
    samples_total    INT NOT NULL DEFAULT 0,
    samples_ok       INT NOT NULL DEFAULT 0,
    samples_degraded INT NOT NULL DEFAULT 0,
    samples_error    INT NOT NULL DEFAULT 0,
    latency_sum_ms   DOUBLE PRECISION NOT NULL DEFAULT 0,
    latency_count    INT NOT NULL DEFAULT 0,
    PRIMARY KEY (source_kind, source_id, day)
);

-- +goose Down
DROP TABLE uptime_daily;
DROP TABLE telegram_link_tokens;
DROP TABLE alert_mutes;
DROP TABLE alert_deliveries;
DROP TABLE alert_incidents;
DROP TABLE alert_states;
DROP TABLE alert_rules;
DROP TABLE alert_channels;
ALTER TABLE bookmarks DROP COLUMN probe_assertions;
