-- +goose Up
-- Widgets for other pages. Whoever knows the token sees one, so a new token ends the old address.
CREATE TABLE embeds (
    id              UUID PRIMARY KEY,
    token           TEXT UNIQUE NOT NULL,
    title           TEXT NOT NULL,
    kind            TEXT NOT NULL,
    -- A bookmark or a connector, depending on the kind, so it cannot be a foreign key.
    source_id       UUID,
    config          JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- The sites that may frame it. None in the list means any.
    allowed_origins TEXT[] NOT NULL DEFAULT '{}',
    enabled         BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE embeds;
