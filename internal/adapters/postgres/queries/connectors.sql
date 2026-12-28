-- name: ListConnectors :many
SELECT * FROM connectors
ORDER BY created_at, id;

-- name: GetConnector :one
SELECT * FROM connectors
WHERE id = $1;

-- name: LockConnector :one
SELECT * FROM connectors
WHERE id = $1
FOR UPDATE;

-- name: CreateConnector :one
-- Several can be made in one transaction, whose now() is the same for all of them.
INSERT INTO connectors (id, kind, name, enabled, config, secret_ciphertext, poll_interval_sec, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, clock_timestamp(), clock_timestamp())
RETURNING *;

-- name: UpdateConnector :one
UPDATE connectors
SET name = $2,
    enabled = $3,
    config = $4,
    secret_ciphertext = $5,
    poll_interval_sec = $6,
    updated_at = clock_timestamp()
WHERE id = $1
RETURNING *;

-- name: SetConnectorStatus :execrows
UPDATE connectors
SET last_status = $2, last_error = $3, last_polled_at = @polled_at::timestamptz
WHERE id = $1;

-- name: DeleteConnector :execrows
DELETE FROM connectors
WHERE id = $1;
