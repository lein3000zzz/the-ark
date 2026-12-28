-- name: ListWidgets :many
SELECT * FROM dashboard_widgets
ORDER BY position, created_at, id;

-- name: CreateWidget :one
INSERT INTO dashboard_widgets (
    id, kind, title, config, col_span, position, board_id, grid_x, grid_y, grid_w, grid_h
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING *;

-- name: UpdateWidget :one
UPDATE dashboard_widgets
SET title = $2, config = $3, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: PlaceWidget :execrows
UPDATE dashboard_widgets
SET col_span = $2, position = $3, grid_x = $4, grid_y = $5, grid_w = $6, grid_h = $7
WHERE id = $1;

-- name: DeleteWidget :execrows
DELETE FROM dashboard_widgets
WHERE id = $1;
