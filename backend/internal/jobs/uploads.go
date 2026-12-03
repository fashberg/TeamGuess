package jobs

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// UploadMaxAge: uploaded question images without a reference (question never saved, image replaced, question deleted)
// are deleted after this time. The grace period leaves time to finish a question after uploading.
const UploadMaxAge = 24 * time.Hour

type UploadCleanup struct {
	Files   int // files under <tenant>/uploads/
	Deleted int
	Failed  int
}

// CleanupUploads deletes unreferenced files under <tenant>/uploads/ older than UploadMaxAge.
// Other prefixes (photos/ …) are never touched. Without Lister support in the store: nothing to do.
func CleanupUploads(ctx context.Context, q store.Q, st storage.Store, tenantID uuid.UUID, now time.Time) (UploadCleanup, error) {
	return CleanupUploadsOlderThan(ctx, q, st, tenantID, now, UploadMaxAge)
}

// CleanupUploadsOlderThan: CleanupUploads with another grace period (demo tenants: the guest session length –
// whoever uploaded an image that long ago can't save a question with it any more).
func CleanupUploadsOlderThan(ctx context.Context, q store.Q, st storage.Store, tenantID uuid.UUID, now time.Time, maxAge time.Duration) (UploadCleanup, error) {
	var rep UploadCleanup
	lister, ok := st.(storage.Lister)
	if !ok {
		return rep, nil
	}
	prefix := storage.UploadPrefix(tenantID)
	objs, err := lister.List(ctx, prefix)
	if err != nil {
		return rep, err
	}
	rep.Files = len(objs)
	var old []string
	for _, o := range objs {
		if strings.HasPrefix(o.Key, prefix) && now.Sub(o.ModTime) > maxAge {
			old = append(old, o.Key)
		}
	}
	if len(old) == 0 {
		return rep, nil
	}
	// Check references (editor sidecars count via their image); on DB errors nothing is deleted
	bases := make([]string, len(old))
	for i, k := range old {
		bases[i] = storage.UploadBaseKey(k)
	}
	refs, err := store.ReferencedUploads(ctx, q, tenantID, bases)
	if err != nil {
		return rep, err
	}
	for _, k := range old {
		if refs[storage.UploadBaseKey(k)] {
			continue
		}
		if err := st.Delete(ctx, k); err != nil {
			rep.Failed++
			continue
		}
		rep.Deleted++
	}
	return rep, nil
}

// CleanupChatMedia deletes chat photos under <tenant>/chat/ older than UploadMaxAge that no message references
// (uploaded but never sent, or the message/account was deleted – account deletion cascades to the messages) and that
// are no group picture (also: pictures of deleted groups).
func CleanupChatMedia(ctx context.Context, q store.Q, st storage.Store, tenantID uuid.UUID, now time.Time) (UploadCleanup, error) {
	var rep UploadCleanup
	// groups emptied by account deletions (memberships cascade) are deleted here – their pictures become unreferenced
	// and go below; groups that lost their last moderator that way get one
	if _, err := store.DeleteEmptyChatGroups(ctx, q, tenantID); err != nil {
		return rep, err
	}
	if err := store.EnsureChatModerators(ctx, q, tenantID); err != nil {
		return rep, err
	}
	lister, ok := st.(storage.Lister)
	if !ok {
		return rep, nil
	}
	prefix := storage.ChatPrefix(tenantID)
	objs, err := lister.List(ctx, prefix)
	if err != nil {
		return rep, err
	}
	rep.Files = len(objs)
	var old []string
	for _, o := range objs {
		if strings.HasPrefix(o.Key, prefix) && now.Sub(o.ModTime) > UploadMaxAge {
			old = append(old, o.Key)
		}
	}
	if len(old) == 0 {
		return rep, nil
	}
	refs, err := store.ReferencedChatImages(ctx, q, tenantID, old)
	if err != nil {
		return rep, err
	}
	for _, k := range old {
		if refs[k] {
			continue
		}
		if err := st.Delete(ctx, k); err != nil {
			rep.Failed++
			continue
		}
		rep.Deleted++
	}
	return rep, nil
}
