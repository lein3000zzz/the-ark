-- name: ListWidgets :many
SELECT * FROM dashboard_widgets
ORDER BY position, created_at, id;

-- name: CreateWidget :one
INSERT INTO dashboard_widgets (id, kind, title, config, col_span, position)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: UpdateWidget :one
UPDATE dashboard_widgets
SET title = $2, config = $3, col_span = $4, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: PlaceWidget :execrows
UPDATE dashboard_widgets
SET col_span = $2, position = $3
WHERE id = $1;

-- name: DeleteWidget :execrows
DELETE FROM dashboard_widgets
WHERE id = $1;
