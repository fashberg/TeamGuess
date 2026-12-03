-- +goose Up
-- Hidden org chart "board meeting" bonus: own daily counter, independent of the team solves (wins).
-- board_wins = board solves of that tenant-local day, board_points = board points credited that day.
-- A row created by a board solve alone has wins = 0, people = 0, points = 0.
ALTER TABLE easter_egg_wins ADD COLUMN board_wins int NOT NULL DEFAULT 0;
ALTER TABLE easter_egg_wins ADD COLUMN board_points int NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE easter_egg_wins DROP COLUMN board_points;
ALTER TABLE easter_egg_wins DROP COLUMN board_wins;
