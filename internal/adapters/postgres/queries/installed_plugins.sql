-- name: ListInstalledPlugins :many
SELECT * FROM installed_plugins
ORDER BY installed_at, id;

-- name: GetInstalledPlugin :one
SELECT * FROM installed_plugins
WHERE id = $1;

-- name: CreateInstalledPlugin :exec
INSERT INTO installed_plugins (
    id, name, version, description, category, binary_path, sha256, signature, manifest, requested_permissions,
    approved_permissions, enabled, allow_unsandboxed, status, last_error, last_started_at, installed_at, updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18);

-- name: UpdateInstalledPlugin :execrows
UPDATE installed_plugins
SET name = $2,
    version = $3,
    description = $4,
    category = $5,
    binary_path = $6,
    sha256 = $7,
    signature = $8,
    manifest = $9,
    requested_permissions = $10,
    approved_permissions = $11,
    enabled = $12,
    allow_unsandboxed = $13,
    status = $14,
    last_error = $15,
    last_started_at = $16,
    updated_at = $17
WHERE id = $1;

-- name: SetInstalledPluginStatus :execrows
UPDATE installed_plugins
SET status = $2,
    last_error = $3,
    last_started_at = coalesce(sqlc.narg('started_at')::timestamptz, last_started_at)
WHERE id = $1;

-- name: DeleteInstalledPlugin :execrows
DELETE FROM installed_plugins
WHERE id = $1;
