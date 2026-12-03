-- +goose Up
-- The auto crop may now pad tight portraits a little (storage.AutoCropMaxPad) instead of cutting the head off:
-- recalculate the auto-cropped photos of all family tenants once (job recrop_auto, batches of 150; manually chosen
-- crops are never touched). Backward compatible: only job rows; a previous API version that picks one up fails it
-- as unknown and the queue retries it later.
INSERT INTO jobs (kind, payload, dedupe_key)
SELECT 'recrop_auto', jsonb_build_object('tenantId', id, 'before', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')),
       'recropauto:' || id || ':00052'
FROM tenants WHERE edition = 'family'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM jobs WHERE kind = 'recrop_auto' AND done_at IS NULL;
