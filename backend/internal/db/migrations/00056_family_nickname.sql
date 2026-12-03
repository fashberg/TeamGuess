-- +goose Up
-- Optional nickname (Spitzname) of a family person, e.g. Wilhelm "Willi" Habelt; '' = none. With show_nickname
-- the display name uses the nickname instead of the given name ("Willi Habelt"); given_name stays the real name.
ALTER TABLE family_persons ADD COLUMN nickname text NOT NULL DEFAULT '';
ALTER TABLE family_persons ADD COLUMN show_nickname boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE family_persons DROP COLUMN show_nickname;
ALTER TABLE family_persons DROP COLUMN nickname;
