-- name: ListEmbeds :many
SELECT * FROM embeds
ORDER BY created_at, id;

-- name: GetEmbed :one
SELECT * FROM embeds
WHERE id = $1;

-- name: GetEmbedByToken :one
SELECT * FROM embeds
WHERE token = $1;

-- name: CreateEmbed :one
-- Several can be made in one transaction, whose now() is the same for all of them.
INSERT INTO embeds (id, token, title, kind, source_id, config, allowed_origins, enabled, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, clock_timestamp(), clock_timestamp())
RETURNING *;

-- name: UpdateEmbed :one
UPDATE embeds
SET title = $2,
    source_id = $3,
    config = $4,
    allowed_origins = $5,
    enabled = $6,
    updated_at = clock_timestamp()
WHERE id = $1
RETURNING *;

-- name: SetEmbedToken :one
UPDATE embeds
SET token = $2, updated_at = clock_timestamp()
WHERE id = $1
RETURNING *;

-- name: DeleteEmbed :execrows
DELETE FROM embeds
WHERE id = $1;
