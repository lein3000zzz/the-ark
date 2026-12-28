-- name: ListBookmarks :many
SELECT * FROM bookmarks
ORDER BY position, created_at, id;

-- name: GetBookmark :one
SELECT * FROM bookmarks
WHERE id = $1;

-- name: LockBookmark :one
SELECT * FROM bookmarks
WHERE id = $1
FOR UPDATE;

-- name: CreateBookmark :one
INSERT INTO bookmarks (
    id, group_name, title, url, description, icon,
    probe_type, probe_target, probe_interval_sec, probe_tls_skip_verify, position, probe_assertions
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING *;

-- name: UpdateBookmark :one
UPDATE bookmarks
SET group_name = $2,
    title = $3,
    url = $4,
    description = $5,
    icon = $6,
    probe_type = $7,
    probe_target = $8,
    probe_interval_sec = $9,
    probe_tls_skip_verify = $10,
    probe_assertions = $11,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: PlaceBookmark :execrows
UPDATE bookmarks
SET group_name = $2, position = $3
WHERE id = $1;

-- name: DeleteBookmark :execrows
DELETE FROM bookmarks
WHERE id = $1;
