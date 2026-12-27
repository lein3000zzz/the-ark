-- name: LockSetup :exec
-- Servers and requests that would create the first account take turns until the
-- transaction ends.
SELECT pg_advisory_xact_lock(@lock_id::bigint);

-- name: HasUsers :one
SELECT EXISTS (SELECT 1 FROM users);

-- name: CreateUser :one
INSERT INTO users (
    id, email, display_name, password_hash, role,
    email_2fa_enabled, tailnet_fast_path_enabled, trusted_device_days
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: GetUser :one
SELECT * FROM users
WHERE id = $1;

-- name: LockUser :one
SELECT * FROM users
WHERE id = $1
FOR UPDATE;

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE email = $1;

-- name: ListAdmins :many
SELECT * FROM users
WHERE role = 'admin'
ORDER BY created_at, id;

-- name: UpdateUserPassword :execrows
UPDATE users
SET password_hash = $2, updated_at = now()
WHERE id = $1;

-- name: UpdateUserSecurity :execrows
UPDATE users
SET email_2fa_enabled = $2,
    tailnet_fast_path_enabled = $3,
    trusted_device_days = $4,
    updated_at = now()
WHERE id = $1;
