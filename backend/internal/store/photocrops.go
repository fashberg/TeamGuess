package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/storage"
)

// ---- photo crop state per photo version (migration 00045) ----

// crop states (photo_crops.state; NULL/no row = not processed)
const (
	CropAuto   = "auto"
	CropNoFace = "noface"
	CropManual = "manual"
)

// PhotoCropInfo: state + source hash of a photo key (zero values = no row).
type PhotoCropInfo struct {
	State      *string `db:"state"`
	SourceHash *string `db:"source_hash"`
}

// GetPhotoCrop reads the row of a photo key (RLS); no row → zero value.
func GetPhotoCrop(ctx context.Context, q Q, key string) (PhotoCropInfo, error) {
	rows, _ := q.Query(ctx, `SELECT state, source_hash FROM photo_crops WHERE photo_key=$1`, key)
	r, err := pgx.CollectRows(rows, pgx.RowToStructByName[PhotoCropInfo])
	if err != nil || len(r) == 0 {
		return PhotoCropInfo{}, err
	}
	return r[0], nil
}

// SetPhotoCrop upserts the state of a photo key (state "" = not processed); sourceHash nil keeps the stored one.
func SetPhotoCrop(ctx context.Context, q Q, tenantID uuid.UUID, key, state string, sourceHash *string) error {
	_, err := q.Exec(ctx, `INSERT INTO photo_crops (tenant_id, photo_key, state, source_hash) VALUES ($1,$2,nullif($3,''),$4)
		ON CONFLICT (tenant_id, photo_key) DO UPDATE SET state=EXCLUDED.state,
			source_hash=coalesce(EXCLUDED.source_hash, photo_crops.source_hash), updated_at=now()`, tenantID, key, state, sourceHash)
	return err
}

// CropSubject: a person whose current photo was not processed yet.
type CropSubject struct {
	ID         uuid.UUID `db:"id"`
	PhotoKey   string    `db:"photo_key"`
	SourceHash *string   `db:"source_hash"`
}

// cropSource: photos the auto crop handles – company: the users' own/synced photos (not an admin override photo),
// family: persons (no pets); deleted people are skipped.
func cropSource(family bool) string {
	if family {
		return `SELECT p.id, p.photo_key FROM family_persons p WHERE p.photo_key IS NOT NULL AND p.kind = 'person' AND p.deleted_at IS NULL`
	}
	return `SELECT u.id, u.photo_key FROM users u WHERE u.photo_key IS NOT NULL AND u.deleted_at IS NULL AND NOT (u.overrides ? 'photoKey')`
}

// CropSubjects: people of the tenant (RLS) whose photo has no crop state yet, at most limit.
func CropSubjects(ctx context.Context, q Q, family bool, limit int) ([]CropSubject, error) {
	rows, _ := q.Query(ctx, `SELECT s.id, s.photo_key, c.source_hash FROM (`+cropSource(family)+`) s
		LEFT JOIN photo_crops c ON c.photo_key = s.photo_key WHERE c.state IS NULL ORDER BY s.id LIMIT $1`, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByName[CropSubject])
}

// AutoCropSubjects: people whose photo was auto-cropped before `before` (recalculation after a change of the auto
// crop geometry, game.RecropAuto), at most limit.
func AutoCropSubjects(ctx context.Context, q Q, family bool, before time.Time, limit int) ([]CropSubject, error) {
	rows, _ := q.Query(ctx, `SELECT s.id, s.photo_key, c.source_hash FROM (`+cropSource(family)+`) s
		JOIN photo_crops c ON c.photo_key = s.photo_key WHERE c.state = 'auto' AND c.updated_at < $1 ORDER BY s.id LIMIT $2`,
		before, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByName[CropSubject])
}

// TouchPhotoCrop marks a crop row as checked (updated_at = now) without changing it.
func TouchPhotoCrop(ctx context.Context, q Q, key string) error {
	_, err := q.Exec(ctx, `UPDATE photo_crops SET updated_at=now() WHERE photo_key=$1`, key)
	return err
}

// DeleteStaleCrops removes rows of photo keys nobody references any more (RLS).
func DeleteStaleCrops(ctx context.Context, q Q) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM photo_crops c WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.photo_key = c.photo_key
		OR u.imported->>'photoKey' = c.photo_key OR u.overrides->>'photoKey' = c.photo_key)
		AND NOT EXISTS (SELECT 1 FROM family_persons p WHERE p.photo_key = c.photo_key)`)
	return tag.RowsAffected(), err
}

// ---- face cache (photo_crops.face, migration 00066) ----

// PhotoFace: cached face detection of a photo's original – main face in pixels of the width×height original,
// Face nil = no face found.
type PhotoFace struct {
	Width  int              `json:"width"`
	Height int              `json:"height"`
	Face   *storage.FaceBox `json:"face"`
}

// GetPhotoFace reads the cached detection of a photo key (RLS); nil = not detected yet.
func GetPhotoFace(ctx context.Context, q Q, key string) (*PhotoFace, error) {
	var f *PhotoFace
	err := q.QueryRow(ctx, `SELECT face FROM photo_crops WHERE photo_key=$1`, key).Scan(&f)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil || f == nil || f.Width <= 0 || f.Height <= 0 {
		return nil, err
	}
	return f, nil
}

// SetPhotoFace stores the detection of a photo key (a missing row is created without crop state).
func SetPhotoFace(ctx context.Context, q Q, tenantID uuid.UUID, key string, f PhotoFace) error {
	_, err := q.Exec(ctx, `INSERT INTO photo_crops (tenant_id, photo_key, face) VALUES ($1,$2,$3)
		ON CONFLICT (tenant_id, photo_key) DO UPDATE SET face=EXCLUDED.face`, tenantID, key, f)
	return err
}

// CopyPhotoFace carries the detection of from over to the row of to (re-crop: same original under a new key);
// a detection already stored for to is kept.
func CopyPhotoFace(ctx context.Context, q Q, from, to string) error {
	_, err := q.Exec(ctx, `UPDATE photo_crops t SET face=f.face FROM photo_crops f
		WHERE f.photo_key=$1 AND t.photo_key=$2 AND t.face IS NULL AND f.face IS NOT NULL`, from, to)
	return err
}

// CropPhoto: a photo the auto crop handles (see cropSource) with its crop state; Name only for company users
// (family persons get their display name from FamilyPerson.DisplayName).
type CropPhoto struct {
	ID       uuid.UUID `db:"id"`
	PhotoKey string    `db:"photo_key"`
	State    *string   `db:"state"`
	Name     string    `db:"name"`
}

// CropPhotos: all photos of the tenant (RLS) the auto crop handles, with crop state (admin page "Auto-Zuschnitt").
func CropPhotos(ctx context.Context, q Q, family bool) ([]CropPhoto, error) {
	name := `(SELECT u.display_name FROM users u WHERE u.id = s.id)`
	if family {
		name = `''`
	}
	rows, _ := q.Query(ctx, `SELECT s.id, s.photo_key, c.state, coalesce(`+name+`, '') AS name FROM (`+cropSource(family)+`) s
		LEFT JOIN photo_crops c ON c.photo_key = s.photo_key`)
	return pgx.CollectRows(rows, pgx.RowToStructByName[CropPhoto])
}
