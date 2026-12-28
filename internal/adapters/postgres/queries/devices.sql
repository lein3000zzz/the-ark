-- name: CreateDevice :exec
INSERT INTO trusted_devices (id, user_id, token_hash, label, ip_address, expires_at, last_used_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $7);

-- name: UseDevice :one
UPDATE trusted_devices
SET last_used_at = @now::timestamptz, ip_address = @ip_address
WHERE token_hash = @token_hash
  AND user_id = @user_id
  AND expires_at > @now::timestamptz
RETURNING *;

-- name: ListDevices :many
SELECT * FROM trusted_devices
WHERE user_id = @user_id AND expires_at > @now::timestamptz
ORDER BY last_used_at DESC, id;

-- name: DeleteDevice :execrows
DELETE FROM trusted_devices
WHERE id = $1 AND user_id = $2;

-- name: DeleteExpiredDevices :exec
DELETE FROM trusted_devices
WHERE expires_at <= @now::timestamptz;
