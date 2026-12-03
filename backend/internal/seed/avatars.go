package seed

import (
	"context"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/avatar"
	"github.com/teamguess/backend/internal/storage"
)

// avatarSize: side length of the generated illustrated avatars (same as normalized uploads).
const avatarSize = 400

// putAvatar renders an illustrated avatar (no real photos – fan demos) and stores it under the person's photo
// key; returns the key.
func putAvatar(ctx context.Context, st storage.Store, tenantID, id uuid.UUID, spec avatar.Spec) (string, error) {
	data, err := avatar.JPEG(spec, avatarSize)
	if err != nil {
		return "", err
	}
	key := storage.PhotoKey(tenantID, id)
	if err := st.Put(ctx, key, data, "image/jpeg"); err != nil {
		return "", err
	}
	return key, nil
}
