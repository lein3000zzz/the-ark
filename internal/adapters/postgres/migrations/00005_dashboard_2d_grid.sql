-- +goose Up
-- The version before this one goes on with position and col_span, and leaves the rest to the
-- defaults, so both stay as they are.
ALTER TABLE dashboard_widgets
    ADD COLUMN board_id TEXT NOT NULL DEFAULT 'default',
    ADD COLUMN grid_x   INT NOT NULL DEFAULT 0,
    ADD COLUMN grid_y   INT NOT NULL DEFAULT 0,
    ADD COLUMN grid_w   INT NOT NULL DEFAULT 6,
    ADD COLUMN grid_h   INT NOT NULL DEFAULT 4;

-- Lays the widgets out as the four columns had them: row by row, in their order. Each goes right
-- below whatever is in its columns.
-- +goose StatementBegin
DO $$
DECLARE
    widget  RECORD;
    columns INT[] := array_fill(0, ARRAY[12]);
    x       INT := 0;
    y       INT;
    w       INT;
    h       INT;
BEGIN
    FOR widget IN SELECT id, kind, col_span FROM dashboard_widgets ORDER BY position, created_at, id LOOP
        w := widget.col_span * 3;
        h := CASE widget.kind WHEN 'system_health' THEN 3 ELSE 4 END;

        IF x + w > 12 THEN
            x := 0;
        END IF;

        SELECT max(taken) INTO y FROM unnest(columns[x + 1 : x + w]) AS taken;

        FOR i IN x + 1 .. x + w LOOP
            columns[i] := y + h;
        END LOOP;

        UPDATE dashboard_widgets SET grid_x = x, grid_y = y, grid_w = w, grid_h = h WHERE id = widget.id;

        x := x + w;
    END LOOP;
END
$$;
-- +goose StatementEnd

ALTER TABLE dashboard_widgets
    ADD CONSTRAINT dashboard_widgets_grid_x_check CHECK (grid_x >= 0 AND grid_x < 12),
    ADD CONSTRAINT dashboard_widgets_grid_y_check CHECK (grid_y >= 0),
    ADD CONSTRAINT dashboard_widgets_grid_w_check CHECK (grid_w BETWEEN 2 AND 12),
    ADD CONSTRAINT dashboard_widgets_grid_h_check CHECK (grid_h BETWEEN 2 AND 12),
    ADD CONSTRAINT dashboard_widgets_grid_right_check CHECK (grid_x + grid_w <= 12);

-- +goose Down
ALTER TABLE dashboard_widgets
    DROP COLUMN board_id,
    DROP COLUMN grid_x,
    DROP COLUMN grid_y,
    DROP COLUMN grid_w,
    DROP COLUMN grid_h;
