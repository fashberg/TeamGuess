-- +goose Up
-- Three-level audio setting: all (music + effects) | sfx (effects only) | off
ALTER TABLE user_settings ADD COLUMN audio text NOT NULL DEFAULT 'all';
UPDATE user_settings SET audio = 'off' WHERE NOT sound;
ALTER TABLE user_settings DROP COLUMN sound;

-- +goose Down
ALTER TABLE user_settings ADD COLUMN sound boolean NOT NULL DEFAULT true;
UPDATE user_settings SET sound = (audio <> 'off');
ALTER TABLE user_settings DROP COLUMN audio;
