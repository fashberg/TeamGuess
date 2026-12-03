-- +goose Up
-- photo_crops.face: cached face detection of the photo's kept original, so the admin page "Auto-Zuschnitt" (and the
-- auto crop paths) don't run the detector again for the same photo key:
--   {"width": W, "height": H, "face": {"x","y","w","h","eyeX","eyeY"}}  – main face in pixels of the original
--   {"width": W, "height": H, "face": null}                             – detector found no face
--   NULL                                                               – not detected yet
-- Copied to the new key on every re-crop (the original is carried over). Only face geometry, no personal traits.
-- Backward compatible: a new nullable column; the previous API version ignores it.

ALTER TABLE photo_crops ADD COLUMN IF NOT EXISTS face jsonb;

-- +goose Down
ALTER TABLE photo_crops DROP COLUMN IF EXISTS face;
