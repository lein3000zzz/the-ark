-- +goose Up
-- Plugins that did not come with The Ark. The table is new, so the queries of the version before this
-- one go on without it.
CREATE TABLE installed_plugins (
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL,
    version               TEXT NOT NULL,
    description           TEXT NOT NULL DEFAULT '',
    category              TEXT NOT NULL,
    -- Below the directory for plugins, such as http-json/ark-plugin-http-json.
    binary_path           TEXT NOT NULL,
    -- That of the program, in hex. It is looked at before every start.
    sha256                TEXT NOT NULL,
    signature             TEXT NOT NULL DEFAULT '',
    -- The ark-plugin.json that it was installed with.
    manifest              JSONB NOT NULL DEFAULT '{}'::jsonb,
    requested_permissions JSONB NOT NULL DEFAULT '[]'::jsonb,
    -- It runs only if everything it asks for is in here.
    approved_permissions  JSONB NOT NULL DEFAULT '[]'::jsonb,
    enabled               BOOLEAN NOT NULL DEFAULT false,
    allow_unsandboxed     BOOLEAN NOT NULL DEFAULT false,
    status                TEXT NOT NULL DEFAULT 'pending_approval',
    last_error            TEXT NOT NULL DEFAULT '',
    last_started_at       TIMESTAMPTZ,
    installed_at          TIMESTAMPTZ NOT NULL,
    updated_at            TIMESTAMPTZ NOT NULL
);

-- +goose Down
DROP TABLE installed_plugins;
