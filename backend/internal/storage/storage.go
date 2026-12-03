// Package storage stores photos and question images on the local filesystem (Kubernetes: PersistentVolume).
// Keys always start with the tenant ID so the media proxy can enforce tenant boundaries.
package storage

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // register decoders
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Store is the storage interface (implementation: filesystem, see fs.go).
type Store interface {
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Get(ctx context.Context, key string) (io.ReadCloser, int64, string, error)
	Delete(ctx context.Context, key string) error
}

// Object is a stored entry (for cleanup jobs).
type Object struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// Lister lists keys under a prefix (optional; fsStore implements it).
type Lister interface {
	List(ctx context.Context, prefix string) ([]Object, error)
}

// UploadPrefix: prefix of a tenant's question images (POST /api/uploads).
func UploadPrefix(tenant uuid.UUID) string {
	return tenant.String() + "/uploads/"
}

// PhotoKey / UploadKey build tenant-prefixed keys.
func PhotoKey(tenant, user uuid.UUID) string {
	return fmt.Sprintf("%s/photos/%s.jpg", tenant, user)
}

func UploadKey(tenant uuid.UUID) string {
	return fmt.Sprintf("%s%s.jpg", UploadPrefix(tenant), uuid.New())
}

// Sidecars of an edited question image (image editor): the unedited original and the editor state, so the image can
// be edited again from the original. Never served by the media proxy (only via /api/uploads/original|source).
func UploadOriginalKey(key string) string { return strings.TrimSuffix(key, ".jpg") + ".orig.jpg" }
func UploadEditKey(key string) string     { return strings.TrimSuffix(key, ".jpg") + ".edit.json" }

// UploadBaseKey: the image a sidecar belongs to (the key itself for the image).
func UploadBaseKey(key string) string {
	for _, suf := range []string{".orig.jpg", ".edit.json"} {
		if b, ok := strings.CutSuffix(key, suf); ok {
			return b + ".jpg"
		}
	}
	return key
}

// NormalizeImage decodes JPEG/PNG/WebP, scales to at most maxSide pixels and encodes as JPEG.
// Re-encoding strips EXIF data (GPS etc.).
// The pixel count is checked before decoding (protection against decompression bombs, see maxPixels).
func NormalizeImage(data []byte, maxSide int) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("bild nicht lesbar: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
		return nil, ErrImageTooLarge
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("bild nicht lesbar: %w", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > maxSide || h > maxSide {
		if w >= h {
			h = h * maxSide / w
			w = maxSide
		} else {
			w = w * maxSide / h
			h = maxSide
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// ChatPrefix: prefix of a tenant's chat photos. Never served by the generic media proxy – only member-checked via
// /api/chat/media/{messageId}.
func ChatPrefix(tenant uuid.UUID) string {
	return tenant.String() + "/chat/"
}

// ChatUserPrefix: the chat photos uploaded by one account (a message may only reference the sender's own uploads).
func ChatUserPrefix(tenant, user uuid.UUID) string {
	return ChatPrefix(tenant) + user.String() + "/"
}

// ChatKey: a new key for a chat photo of user.
func ChatKey(tenant, user uuid.UUID) string {
	return ChatUserPrefix(tenant, user) + uuid.NewString() + ".jpg"
}

// ChatGroupPhotoKey: a new (versioned) key for the picture of a group chat – member-only via /api/chat/{id}/group/photo.
func ChatGroupPhotoKey(tenant, conv uuid.UUID) string {
	return ChatPrefix(tenant) + "groups/" + conv.String() + "/" + uuid.NewString() + ".jpg"
}
