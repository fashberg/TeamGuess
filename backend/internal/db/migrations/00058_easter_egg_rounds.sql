-- +goose Up
-- Hidden org chart bonus: any number of wins per day, points only for the first EggRewardedWins.
-- wins = solves of that tenant-local day, people = selection size of the latest solve, points = points credited that day.
ALTER TABLE easter_egg_wins ADD COLUMN wins int NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE easter_egg_wins DROP COLUMN wins;
