-- name: GetSetting :one
SELECT key, value, updated_at
FROM system_settings
WHERE key = $1;

-- name: ListSettings :many
SELECT key, value, updated_at
FROM system_settings
ORDER BY key;

-- name: UpsertSetting :one
INSERT INTO system_settings (key, value)
VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE
SET value = EXCLUDED.value, updated_at = now()
RETURNING key, value, updated_at;

-- name: DeleteSetting :execrows
DELETE FROM system_settings
WHERE key = $1;

-- name: LockSetting :one
SELECT key, value, updated_at
FROM system_settings
WHERE key = $1
FOR UPDATE;
