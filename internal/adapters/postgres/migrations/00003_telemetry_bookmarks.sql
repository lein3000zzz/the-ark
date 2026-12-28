-- +goose Up
CREATE TABLE bookmarks (
    id                    UUID PRIMARY KEY,
    group_name            TEXT NOT NULL DEFAULT 'Services',
    title                 TEXT NOT NULL,
    url                   TEXT NOT NULL,
    description           TEXT NOT NULL DEFAULT '',
    icon                  TEXT NOT NULL DEFAULT '',
    probe_type            TEXT NOT NULL DEFAULT 'none',
    probe_target          TEXT NOT NULL DEFAULT '',
    probe_interval_sec    INT NOT NULL DEFAULT 60,
    probe_tls_skip_verify BOOLEAN NOT NULL DEFAULT false,
    position              INT NOT NULL DEFAULT 0,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE connectors (
    id                UUID PRIMARY KEY,
    kind              TEXT NOT NULL,
    name              TEXT NOT NULL,
    enabled           BOOLEAN NOT NULL DEFAULT true,
    config            JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- Credentials, encrypted by the vault, or empty.
    secret_ciphertext TEXT NOT NULL DEFAULT '',
    poll_interval_sec INT NOT NULL DEFAULT 30,
    last_status       TEXT NOT NULL DEFAULT 'unknown',
    last_error        TEXT NOT NULL DEFAULT '',
    last_polled_at    TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Every measurement, for a week. A source is a bookmark or a connector.
CREATE TABLE telemetry_snapshots (
    id          BIGSERIAL PRIMARY KEY,
    source_kind TEXT NOT NULL,
    source_id   UUID NOT NULL,
    status      TEXT NOT NULL,
    latency_ms  INT,
    payload     JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- The numbers of the payload that charts are drawn from, by name.
    metrics     JSONB NOT NULL DEFAULT '{}'::jsonb,
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX telemetry_snapshots_source_idx ON telemetry_snapshots (source_kind, source_id, recorded_at DESC);
CREATE INDEX telemetry_snapshots_recorded_at_idx ON telemetry_snapshots (recorded_at);

-- The same by the hour, for a month.
CREATE TABLE telemetry_rollups_hourly (
    source_kind  TEXT NOT NULL,
    source_id    UUID NOT NULL,
    metric_key   TEXT NOT NULL,
    bucket       TIMESTAMPTZ NOT NULL,
    avg_val      DOUBLE PRECISION NOT NULL,
    min_val      DOUBLE PRECISION NOT NULL,
    max_val      DOUBLE PRECISION NOT NULL,
    sample_count INT NOT NULL,
    PRIMARY KEY (source_kind, source_id, metric_key, bucket)
);

CREATE INDEX telemetry_rollups_hourly_bucket_idx ON telemetry_rollups_hourly (bucket);

CREATE TABLE dashboard_widgets (
    id         UUID PRIMARY KEY,
    kind       TEXT NOT NULL,
    title      TEXT NOT NULL,
    config     JSONB NOT NULL DEFAULT '{}'::jsonb,
    col_span   INT NOT NULL DEFAULT 1 CHECK (col_span BETWEEN 1 AND 4),
    position   INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE dashboard_widgets;
DROP TABLE telemetry_rollups_hourly;
DROP TABLE telemetry_snapshots;
DROP TABLE connectors;
DROP TABLE bookmarks;
