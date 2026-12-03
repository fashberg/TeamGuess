package game

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// ---- Family persons as answers of stored questions ----
//
// Family tenants store every fixed person answer of an own question (wrong answers; the correct one is "self") and
// of a family question as {kind: "person", ref: family_persons.id} – persons without login (children, deceased,
// not-yet-invited relatives) included; the editors only offer persons (SearchPersons) and the API refuses user ids
// there. Company tenants keep {kind: "user", ref: users.id}. Reading accepts both kinds everywhere (Directory.Get
// maps a login's user id to its person), so legacy family rows keep working until ConvertFamilyPersonOptions has
// rewritten them.

// personOptionKind: the option kind of fixed person answers in the directory's edition.
func personOptionKind(dir *Directory) string {
	if dir.IsFamily() {
		return store.OptionPerson
	}
	return store.OptionUser
}

// familyAnswerPerson: the visible, non-pet person with this family_persons id (a login's user id is no person id
// and gives nil – family editors send person ids only).
func (d *Directory) familyAnswerPerson(id uuid.UUID) *store.DirEntry {
	e := d.byID[id]
	if e == nil {
		return nil
	}
	if fp := d.fp(id); fp == nil || fp.p.IsPet() {
		return nil
	}
	return e
}

// PersonOption: a family person offered as an answer in the own-question editor (visible to the viewer).
type PersonOption struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Photo *string   `json:"photo"`
	// Relation: the person's kinship to the viewer in both languages ("Cousine" / "cousin"; "" if unrelated)
	Relation   string `json:"relation,omitempty"`
	RelationEn string `json:"relationEn,omitempty"`
	BirthYear  int    `json:"birthYear,omitempty"` // public birth date only
	Deceased   bool   `json:"deceased,omitempty"`
	HasLogin   bool   `json:"hasLogin"`
}

// personOption builds the editor row of a person for the viewer (me = the viewer's person id, may be Nil).
func (d *Directory) personOption(e *store.DirEntry, me uuid.UUID) PersonOption {
	o := PersonOption{ID: e.ID, Name: e.Name, Photo: e.PhotoKey}
	fp := d.fp(e.ID)
	if fp == nil {
		return o
	}
	o.Deceased, o.HasLogin = fp.deceased(), fp.p.UserID != nil
	if fp.bdate != nil && fp.bdate.HasYear() {
		o.BirthYear = fp.bdate.Year
	}
	if me != uuid.Nil && me != e.ID {
		g := d.fam.g
		if k, ok := g.Kinship(me, e.ID); ok {
			o.Relation, o.RelationEn = g.Label(k, "de", fp.p), g.Label(k, "en", fp.p)
		} else if soc := g.SocialKinship(me, e.ID); len(soc) > 0 {
			o.Relation, o.RelationEn = g.Label(soc[0], "de", fp.p), g.Label(soc[0], "en", fp.p)
		}
	}
	return o
}

// familyEditorDir: the viewer's directory of a family tenant (ErrNotFamily for company tenants).
func (e *Engine) familyEditorDir(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) (*Directory, error) {
	if !tenant.IsFamily() {
		return nil, ErrNotFamily
	}
	dir, _, err := e.ViewerDirectory(ctx, tx, tenant, userID)
	if err != nil {
		return nil, err
	}
	if !dir.IsFamily() {
		return nil, ErrNotFamily
	}
	return dir, nil
}

// ErrNotFamily: a family-only call in a company tenant (→ 403 edition).
var ErrNotFamily = errors.New("edition")

// SearchPersons: persons (no pets, no opted-out logins) the viewer sees whose name contains q (accent-/case-insensitive;
// also maiden and nick names), without the viewer's own person – at most limit rows, sorted by kinship closeness.
func (e *Engine) SearchPersons(ctx context.Context, tenant store.Tenant, userID uuid.UUID, q string, limit int) ([]PersonOption, error) {
	out := []PersonOption{}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		dir, err := e.familyEditorDir(ctx, tx, tenant, userID)
		if err != nil {
			return err
		}
		optedOut, err := store.OptedOutUserIDs(ctx, tx) // opted-out logins are never offered (no questions about them)
		if err != nil {
			return err
		}
		me := dir.PlayerID(userID)
		dist := dir.ComputeDistances(userID)
		needle := foldName(strings.TrimSpace(q))
		type hit struct {
			e *store.DirEntry
			d float64
		}
		var hits []hit
		for _, u := range dir.Users {
			if u.ID == me {
				continue
			}
			fp := dir.fp(u.ID)
			if fp == nil || fp.p.IsPet() || (fp.p.UserID != nil && optedOut[*fp.p.UserID]) {
				continue
			}
			hay := foldName(u.Name + " " + fp.p.GivenName + " " + fp.p.Surname + " " + fp.p.MaidenName + " " + fp.p.Nickname)
			if needle != "" && !strings.Contains(hay, needle) {
				continue
			}
			d, ok := dist.Of(u.ID)
			if !ok {
				d = 1e9
			}
			hits = append(hits, hit{u, d})
		}
		sort.SliceStable(hits, func(i, j int) bool {
			a, b := hits[i], hits[j]
			return a.d < b.d || (a.d == b.d && a.e.Name < b.e.Name)
		})
		for _, h := range hits {
			if len(out) >= limit {
				break
			}
			out = append(out, dir.personOption(h.e, me))
		}
		return nil
	})
	return out, err
}

// RandomPersons: n random persons the viewer sees (no pets, not the viewer, not exclude) – sample names for the
// "random" answers in the editor preview.
func (e *Engine) RandomPersons(ctx context.Context, tenant store.Tenant, userID uuid.UUID, n int, exclude []uuid.UUID) ([]PersonOption, error) {
	out := []PersonOption{}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		dir, err := e.familyEditorDir(ctx, tx, tenant, userID)
		if err != nil {
			return err
		}
		optedOut, err := store.OptedOutUserIDs(ctx, tx)
		if err != nil {
			return err
		}
		me := dir.PlayerID(userID)
		skip := map[uuid.UUID]bool{me: true}
		for _, id := range exclude {
			skip[dir.PlayerID(id)] = true
		}
		for _, i := range rand.Perm(len(dir.Users)) {
			u := dir.Users[i]
			if len(out) >= n {
				break
			}
			if fp := dir.fp(u.ID); skip[u.ID] || dir.familyAnswerPerson(u.ID) == nil || (fp.p.UserID != nil && optedOut[*fp.p.UserID]) {
				continue
			}
			out = append(out, dir.personOption(u, me))
		}
		return nil
	})
	return out, err
}

// ---- Conversion of legacy family options ----
//
// Rollout safety (zero-downtime rollouts let the previous pod serve against the new data for a few seconds): the
// previous code only knows kind "user". It treats an unknown kind "person" as a random answer – harmless for wrong
// answers of own questions, but a family question whose correct answer had kind "person" would be served with a
// random person marked as correct. A SQL/goose migration runs before the old pod is gone, so the conversion is not a
// migration: the new code reads both kinds, and the rewrite runs from the new code only, ConversionDelay after the
// worker started (RunPersonOptionConversion) – long after every old pod has been replaced. It is idempotent (only
// rows still holding kind "user" are touched) and runs on every start; a later release may turn it into a plain
// migration once no old code is around any more.

// ConversionDelay: wait after the worker start before converting (rollouts replace the old pods within seconds).
const ConversionDelay = 10 * time.Minute

// PersonConversion: result of ConvertFamilyPersonOptions (summed over tenants).
type PersonConversion struct {
	Tenants   int // family tenants with questions to convert
	Questions int // questions rewritten
	Options   int // options now kind "person"
	// options without a person (a login without family record, or a ref that is neither): wrong answers become
	// random (what serving did with them anyway); a correct answer is left as is (the question stays unplayable)
	Randomized int
	Unresolved int
}

// RunPersonOptionConversion converts after delay (ctx cancelled → nothing happens).
func (e *Engine) RunPersonOptionConversion(ctx context.Context, delay time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(delay):
	}
	if _, err := e.ConvertFamilyPersonOptions(ctx); err != nil {
		slog.Warn("family person options conversion", "err", err)
	}
}

// ConvertFamilyPersonOptions rewrites every {kind: "user"} option of all family tenants' questions to
// {kind: "person", ref: family_persons.id} (see above) and logs a summary.
func (e *Engine) ConvertFamilyPersonOptions(ctx context.Context) (PersonConversion, error) {
	var sum PersonConversion
	tenants, err := store.ListTenants(ctx, e.DB.Sys)
	if err != nil {
		return sum, err
	}
	for _, t := range tenants {
		if !t.IsFamily() {
			continue
		}
		var c PersonConversion
		if err := e.DB.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
			var err error
			c, err = convertPersonOptions(ctx, tx)
			return err
		}); err != nil {
			return sum, err
		}
		if c.Questions == 0 && c.Unresolved == 0 {
			continue
		}
		slog.InfoContext(ctx, "family person options converted", "tenant", t.Slug, "questions", c.Questions,
			"options", c.Options, "randomized", c.Randomized, "unresolved", c.Unresolved)
		sum.Tenants++
		sum.Questions += c.Questions
		sum.Options += c.Options
		sum.Randomized += c.Randomized
		sum.Unresolved += c.Unresolved
		e.InvalidateDirectory(t.ID)
	}
	if sum.Tenants > 0 {
		slog.InfoContext(ctx, "family person options conversion done", "tenant", "", "tenants", sum.Tenants,
			"questions", sum.Questions, "options", sum.Options, "randomized", sum.Randomized, "unresolved", sum.Unresolved)
	}
	return sum, nil
}

// convertPersonOptions: one family tenant (in its transaction; the rows are locked until the commit).
func convertPersonOptions(ctx context.Context, tx pgx.Tx) (PersonConversion, error) {
	var c PersonConversion
	list, err := store.QuestionsWithOptionKind(ctx, tx, store.OptionUser)
	if err != nil || len(list) == 0 {
		return c, err
	}
	persons, byUser, err := store.FamilyPersonIDs(ctx, tx)
	if err != nil {
		return c, err
	}
	for _, row := range list {
		opts := make([]store.Option, len(row.Options))
		copy(opts, row.Options)
		changed := false
		for i, o := range opts {
			if o.Kind != store.OptionUser {
				continue
			}
			var person uuid.UUID
			if o.Ref != nil {
				if persons[*o.Ref] {
					person = *o.Ref // family questions already stored person ids under kind "user"
				} else if p, ok := byUser[*o.Ref]; ok {
					person = p
				}
			}
			switch {
			case person != uuid.Nil:
				opts[i] = store.Option{Kind: store.OptionPerson, Ref: &person}
				c.Options++
			case i > 0:
				opts[i] = store.Option{Kind: store.OptionRandom}
				c.Randomized++
			default:
				c.Unresolved++
				continue
			}
			changed = true
		}
		if !changed {
			continue
		}
		if err := store.SetQuestionOptions(ctx, tx, row.ID, opts); err != nil {
			return c, err
		}
		c.Questions++
	}
	return c, nil
}
