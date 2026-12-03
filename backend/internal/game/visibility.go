package game

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/auth"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/famview"
	"github.com/teamguess/backend/internal/store"
)

// ---- Family visibility filter (docs/multifamily.md) in the game ----
//
// With tenants.settings.familyVisibility enabled, players and moderators only see the persons within their radius
// (famview.For; admins see everyone). The game applies it with one hook: the viewer's directory. A filtered viewer
// gets a copy of the tenant's family directory in which every invisible person is treated like an excluded one –
// never a subject, an answer, a distractor, a name in a prompt or on a reveal card (the templates only use
// d.visible/d.Users/d.entries for that) – while all facts are still computed on the full kinship graph (kinship
// between two visible persons may run through invisible ones). Distractor value pools (residences, professions,
// names …) are built from the visible persons only.

// ErrFamilyViewTooSmall: the visibility filter leaves no possible question for the player (→ 409
// family_view_too_small).
var ErrFamilyViewTooSmall = errors.New("family_view_too_small")

// viewDirMax: bound of the per-viewer directory cache (dropped entirely when full – family tenants are small).
const viewDirMax = 2000

type viewDirEntry struct {
	base *Directory
	view *family.View
	dir  *Directory
	at   time.Time
}

// viewerRole: the role of userID – from the request's principal if it is that user (also covers super admins
// acting in another tenant), otherwise from the users table ("" if unknown → treated like a player).
func viewerRole(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (string, error) {
	if p, ok := auth.FromContext(ctx); ok && p.UserID == userID {
		return p.Role, nil
	}
	role, err := store.UserRole(ctx, tx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return role, err
}

// View: the visibility view of userID on the tenant's directory (nil = sees everyone: company tenant, filter off,
// admin).
func (e *Engine) View(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, userID uuid.UUID) (*family.View, error) {
	if !tenant.FamilyVisibilityOn() || !dir.IsFamily() {
		return nil, nil
	}
	role, err := viewerRole(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	return famview.For(ctx, tx, tenant, dir.Family(), userID, role)
}

// ViewerDirectory: the directory as userID may see it (the shared tenant directory when nothing is filtered) and
// the view (nil = everyone).
func (e *Engine) ViewerDirectory(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (*Directory, *family.View, error) {
	dir, err := e.Directory(ctx, tx, tenant.ID)
	if err != nil {
		return nil, nil, err
	}
	return e.viewerDir(ctx, tx, tenant, dir, userID)
}

// viewerDirByID: ViewerDirectory for callers that only have the tenant id (the tenant row is loaded only for family
// tenants).
func (e *Engine) viewerDirByID(ctx context.Context, tx pgx.Tx, tenantID, userID uuid.UUID) (*Directory, error) {
	if fam, err := e.isFamily(ctx, tenantID); err != nil || !fam {
		if err != nil {
			return nil, err
		}
		return e.Directory(ctx, tx, tenantID)
	}
	tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return nil, err
	}
	dir, _, err := e.ViewerDirectory(ctx, tx, tenant, userID)
	return dir, err
}

// requestDir: the directory as the request's principal (auth context) may see it – the tenant directory without a
// principal (jobs) or without a filter. Used by editor/admin paths that only get the tenant id.
func (e *Engine) requestDir(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) (*Directory, error) {
	if p, ok := auth.FromContext(ctx); ok && p.UserID != uuid.Nil {
		return e.viewerDirByID(ctx, tx, tenantID, p.UserID)
	}
	return e.Directory(ctx, tx, tenantID)
}

// viewerDir cuts dir to userID's view (cached per user while directory and view are unchanged).
func (e *Engine) viewerDir(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, userID uuid.UUID) (*Directory, *family.View, error) {
	view, err := e.View(ctx, tx, tenant, dir, userID)
	if err != nil || view == nil {
		return dir, nil, err
	}
	k := [2]uuid.UUID{tenant.ID, userID}
	e.dirMu.Lock()
	c, ok := e.viewDirs[k]
	e.dirMu.Unlock()
	if ok && c.base == dir && c.view == view {
		return c.dir, view, nil
	}
	vd := dir.forView(view)
	e.dirMu.Lock()
	if e.viewDirs == nil || len(e.viewDirs) >= viewDirMax {
		e.viewDirs = map[[2]uuid.UUID]viewDirEntry{}
	}
	e.viewDirs[k] = viewDirEntry{base: dir, view: view, dir: vd, at: time.Now()}
	e.dirMu.Unlock()
	return vd, view, nil
}

// forView: copy of a family directory with every person outside the view treated as excluded (see package doc
// above). Photo traits, colours and activity are taken over from d.
func (d *Directory) forView(v *family.View) *Directory {
	if v == nil || !d.IsFamily() {
		return d
	}
	nd := newFamilyDirectoryAt(d.fam.g, d.fam.now, func(id uuid.UUID) bool { return !v.Sees(id) })
	for id, e := range nd.all {
		if b := d.all[id]; b != nil {
			e.Traits, e.Colors, e.Activity = b.Traits, b.Colors, b.Activity
		}
	}
	nd.view = v
	return nd
}

// hiddenByView: id (person id, or a login's user id) exists but is outside the directory's view. Users without a
// person node are invisible to filtered viewers.
func (d *Directory) hiddenByView(id uuid.UUID) bool {
	return d != nil && d.view != nil && !d.view.Sees(d.PlayerID(id))
}

// payloadVisible: every person behind a served question is visible in dir – subject, answer options and the
// revealed person (personalized questions: the creator too).
func payloadVisible(dir *Directory, subject *uuid.UUID, creator *uuid.UUID, p store.StoredPayload) bool {
	if dir.view == nil {
		return true
	}
	ids := append([]uuid.UUID(nil), p.OptionRefs...)
	for _, o := range p.Options {
		if o.Ref != nil {
			ids = append(ids, *o.Ref)
		}
	}
	for _, x := range []*uuid.UUID{subject, creator} {
		if x != nil {
			ids = append(ids, *x)
		}
	}
	if p.Reveal != nil {
		for _, x := range []*uuid.UUID{p.Reveal.PersonID, p.Reveal.UserID, p.Reveal.ManagerID} {
			if x != nil {
				ids = append(ids, *x)
			}
		}
	}
	for _, id := range ids {
		if id != uuid.Nil && dir.hiddenByView(id) {
			return false
		}
	}
	return true
}

// instanceVisible: a served instance (incl. its question's creator) shows only persons the viewer may see now.
func instanceVisible(ctx context.Context, tx pgx.Tx, dir *Directory, inst store.Instance, p store.StoredPayload) (bool, error) {
	if dir.view == nil {
		return true, nil
	}
	var creator *uuid.UUID
	if inst.QuestionID != nil {
		q, err := store.GetQuestion(ctx, tx, *inst.QuestionID)
		if err == nil && q.CreatorID != uuid.Nil {
			creator = &q.CreatorID
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
	}
	return payloadVisible(dir, inst.SubjectID, creator, p), nil
}

// UserFilter: which logins userID may see (leaderboards, report lists, people lists) – nil = everyone. A login is
// visible iff its linked person is; the viewer always sees themselves.
func (e *Engine) UserFilter(ctx context.Context, tenant store.Tenant, userID uuid.UUID) (func(uuid.UUID) bool, error) {
	if !tenant.FamilyVisibilityOn() {
		return nil, nil
	}
	var keep func(uuid.UUID) bool
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		keep, err = e.userFilterTx(ctx, tx, tenant, userID)
		return err
	})
	return keep, err
}

func (e *Engine) userFilterTx(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (func(uuid.UUID) bool, error) {
	if !tenant.FamilyVisibilityOn() {
		return nil, nil
	}
	dir, err := e.Directory(ctx, tx, tenant.ID)
	if err != nil {
		return nil, err
	}
	view, err := e.View(ctx, tx, tenant, dir, userID)
	if err != nil || view == nil {
		return nil, err
	}
	g := dir.Family()
	return func(id uuid.UUID) bool {
		if id == userID {
			return true
		}
		p := g.PersonByUser(id)
		return p != nil && view.Sees(p.ID)
	}, nil
}

// PersonFilter: which persons (family_persons ids) userID may see – nil = everyone.
func (e *Engine) PersonFilter(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (*family.View, error) {
	if !tenant.FamilyVisibilityOn() {
		return nil, nil
	}
	dir, err := e.Directory(ctx, tx, tenant.ID)
	if err != nil {
		return nil, err
	}
	return e.View(ctx, tx, tenant, dir, userID)
}

// ReportGroupVisible: a question report group may be shown to the viewer whose directory dir is (moderators under
// the visibility filter) – every person behind the reported question is visible: the subject, the question's
// creator and fixed person answers, and the persons of the served instances that were reported.
func ReportGroupVisible(ctx context.Context, tx pgx.Tx, dir *Directory, g store.ReportGroup) (bool, error) {
	if dir.view == nil {
		return true, nil
	}
	if g.Kind == store.ReportAuto && g.SubjectID != nil && dir.hiddenByView(*g.SubjectID) {
		return false, nil
	}
	if g.QuestionID != nil {
		q, err := store.GetQuestion(ctx, tx, *g.QuestionID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
		if err == nil {
			if q.CreatorID != uuid.Nil && dir.hiddenByView(q.CreatorID) {
				return false, nil
			}
			for _, o := range q.Options {
				if ref, ok := o.PersonRef(); ok && dir.hiddenByView(ref) {
					return false, nil
				}
			}
		}
	}
	insts, err := store.ReportedInstances(ctx, tx, g.Key)
	if err != nil {
		return false, err
	}
	for _, in := range insts {
		var p store.StoredPayload
		if json.Unmarshal(in.Payload, &p) != nil {
			continue
		}
		subject := in.SubjectID
		if g.Kind == store.ReportSpecial {
			subject = nil // special questions: the subject is the template
		}
		if !payloadVisible(dir, subject, nil, p) {
			return false, nil
		}
	}
	return true, nil
}

// FilterReportGroups: the report groups the viewer may see; reporters outside the view are anonymized.
// Unfiltered viewers get groups unchanged.
func (e *Engine) FilterReportGroups(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID, groups []store.ReportGroup) ([]store.ReportGroup, error) {
	if !tenant.FamilyVisibilityOn() {
		return groups, nil
	}
	dir, view, err := e.ViewerDirectory(ctx, tx, tenant, userID)
	if err != nil || view == nil {
		return groups, err
	}
	out := groups[:0:0]
	for _, g := range groups {
		ok, err := ReportGroupVisible(ctx, tx, dir, g)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		for i, r := range g.Reports {
			if r.ReporterID != nil && *r.ReporterID != userID && dir.hiddenByView(*r.ReporterID) {
				g.Reports[i].ReporterID, g.Reports[i].ReporterName = nil, nil
			}
		}
		out = append(out, g)
	}
	return out, nil
}

// UserFilterTx: UserFilter inside the caller's transaction (nil = everyone).
func (e *Engine) UserFilterTx(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (func(uuid.UUID) bool, error) {
	return e.userFilterTx(ctx, tx, tenant, userID)
}

// MutuallyVisible: a and b may see each other (family visibility filter; always true otherwise) – the rule of the
// duel waiting list, also used for chats.
func (e *Engine) MutuallyVisible(ctx context.Context, tx pgx.Tx, tenant store.Tenant, a, b uuid.UUID) (bool, error) {
	return e.duelVisible(ctx, tx, tenant, a, b)
}
