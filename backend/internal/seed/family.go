package seed

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// Demo family (familydemo.teamguess.app): a deterministic fixture of the families Brandt / Weber / Hoffmann
// over 4 generations – 32 persons + 3 pets = 35 family_persons rows (design §7). Three adults get a login
// (users with @example.com addresses) so admin screens and invite flows have something to show.

// demoFamilyPerson: one row of the fixture (birth/death as "YYYY-MM-DD", "" = unknown/alive).
type demoFamilyPerson struct {
	key, given, surname, maiden, gender, birth, death, profession, residence, species string
	gen                                                                               int  // 1–4 (pets: 0)
	login                                                                             bool // gets a users row
}

var demoFamilyPersons = []demoFamilyPerson{
	// generation 1 (deceased great-grandparents)
	{key: "helga", given: "Helga", surname: "Brandt", maiden: "Krüger", gender: "f", birth: "1931-02-17", death: "2015-11-03", profession: "Hausfrau", residence: "Kassel", gen: 1},
	{key: "werner", given: "Werner", surname: "Brandt", gender: "m", birth: "1928-09-05", death: "2009-04-21", profession: "Schlosser", residence: "Kassel", gen: 1},
	{key: "irmgard", given: "Irmgard", surname: "Weber", maiden: "Lange", gender: "f", birth: "1935-06-30", death: "2021-01-12", profession: "Schneiderin", residence: "Eschwege", gen: 1},
	{key: "otto", given: "Otto", surname: "Weber", gender: "m", birth: "1933-12-08", death: "1998-08-19", profession: "Landwirt", residence: "Eschwege", gen: 1},
	// generation 2
	{key: "monika", given: "Monika", surname: "Hoffmann", maiden: "Brandt", gender: "f", birth: "1955-03-14", profession: "Buchhalterin", residence: "Kassel", gen: 2},
	{key: "klaus", given: "Klaus", surname: "Hoffmann", gender: "m", birth: "1953-10-02", profession: "Elektromeister", residence: "Kassel", gen: 2},
	{key: "juergen", given: "Jürgen", surname: "Vogt", gender: "m", birth: "1952-07-23", profession: "Lkw-Fahrer", residence: "Fulda", gen: 2},
	{key: "bernd", given: "Bernd", surname: "Brandt", gender: "m", birth: "1958-01-29", profession: "Lehrer", residence: "Göttingen", gen: 2},
	{key: "ute", given: "Ute", surname: "Brandt", maiden: "Sommer", gender: "f", birth: "1960-05-11", profession: "Apothekerin", residence: "Göttingen", gen: 2},
	{key: "renate", given: "Renate", surname: "Krause", maiden: "Brandt", gender: "f", birth: "1961-08-06", profession: "Krankenschwester", residence: "Kassel", gen: 2},
	{key: "dieter", given: "Dieter", surname: "Krause", gender: "m", birth: "1959-04-18", profession: "Polizist", residence: "Kassel", gen: 2},
	{key: "heinz", given: "Heinz", surname: "Weber", gender: "m", birth: "1957-11-25", profession: "Landwirt", residence: "Eschwege", gen: 2},
	{key: "gisela", given: "Gisela", surname: "Weber", maiden: "Roth", gender: "f", birth: "1959-02-09", profession: "Floristin", residence: "Eschwege", gen: 2},
	// generation 3
	{key: "daniel", given: "Daniel", surname: "Vogt", gender: "m", birth: "1975-09-30", profession: "Koch", residence: "Hamburg", gen: 3},
	{key: "nadine", given: "Nadine", surname: "Vogt", maiden: "Berg", gender: "f", birth: "1979-12-04", profession: "Erzieherin", residence: "Hamburg", gen: 3},
	{key: "sabine", given: "Sabine", surname: "Weber", maiden: "Hoffmann", gender: "f", birth: "1980-04-22", profession: "Architektin", residence: "Kassel", gen: 3, login: true},
	{key: "markus", given: "Markus", surname: "Weber", gender: "m", birth: "1978-07-15", profession: "Softwareentwickler", residence: "Kassel", gen: 3, login: true},
	{key: "thomas", given: "Thomas", surname: "Hoffmann", gender: "m", birth: "1983-02-03", profession: "Physiotherapeut", residence: "Frankfurt", gen: 3, login: true},
	{key: "julia", given: "Julia", surname: "Hoffmann", maiden: "Peters", gender: "f", birth: "1985-10-19", profession: "Grafikerin", residence: "Frankfurt", gen: 3},
	{key: "anja", given: "Anja", surname: "Brandt", gender: "f", birth: "1986-06-08", profession: "Ärztin", residence: "Göttingen", gen: 3},
	{key: "felix", given: "Felix", surname: "Neumann", gender: "m", birth: "1984-03-27", profession: "Journalist", residence: "Göttingen", gen: 3},
	{key: "katrin", given: "Katrin", surname: "Krause", gender: "f", birth: "1988-01-16", profession: "Lehrerin", residence: "Marburg", gen: 3},
	{key: "patrick", given: "Patrick", surname: "Krause", gender: "m", birth: "1991-09-09", profession: "Mechatroniker", residence: "Kassel", gen: 3},
	{key: "stefan", given: "Stefan", surname: "Weber", gender: "m", birth: "1982-05-02", profession: "Zimmermann", residence: "Eschwege", gen: 3},
	{key: "carola", given: "Carola", surname: "Weber", gender: "f", birth: "1984-11-28", profession: "Tierärztin", residence: "Eschwege", gen: 3},
	// generation 4
	{key: "emma", given: "Emma", surname: "Vogt", gender: "f", birth: "2005-08-12", profession: "Studentin", residence: "Hamburg", gen: 4},
	{key: "lena", given: "Lena", surname: "Weber", gender: "f", birth: "2008-03-14", residence: "Kassel", gen: 4},
	{key: "jonas", given: "Jonas", surname: "Vogt", gender: "m", birth: "2009-11-01", residence: "Hamburg", gen: 4},
	{key: "finn", given: "Finn", surname: "Weber", gender: "m", birth: "2011-06-25", residence: "Kassel", gen: 4},
	{key: "mia", given: "Mia", surname: "Hoffmann", gender: "f", birth: "2014-02-20", residence: "Frankfurt", gen: 4},
	{key: "paul", given: "Paul", surname: "Brandt", gender: "m", birth: "2016-09-17", residence: "Göttingen", gen: 4},
	{key: "leonie", given: "Leonie", surname: "Krause", gender: "f", birth: "2019-04-05", residence: "Marburg", gen: 4},
	// pets
	{key: "bello", given: "Bello", species: "Hund", birth: "2018-05-01"},
	{key: "minka", given: "Minka", species: "Katze", birth: "2015-08-15"},
	{key: "rocky", given: "Rocky", species: "Hund"},
}

// demoFamilyRelation: kind + a/b keys (+ partner details).
type demoFamilyRelation struct {
	kind, a, b    string
	former        bool
	married       bool
	civil, church string
}

func demoParents(child string, parents ...string) []demoFamilyRelation {
	var out []demoFamilyRelation
	for _, p := range parents {
		out = append(out, demoFamilyRelation{kind: family.RelParent, a: p, b: child})
	}
	return out
}

var demoFamilyRelations = func() []demoFamilyRelation {
	m := func(a, b, civil, church string) demoFamilyRelation {
		return demoFamilyRelation{kind: family.RelPartner, a: a, b: b, married: true, civil: civil, church: church}
	}
	rels := []demoFamilyRelation{
		m("helga", "werner", "1953-05-09", "1953-05-16"),
		m("irmgard", "otto", "1955-10-01", ""),
		m("monika", "klaus", "1978-05-12", "1978-05-20"),
		{kind: family.RelPartner, a: "monika", b: "juergen", married: true, former: true, civil: "1974-06-08"},
		m("bernd", "ute", "1984-09-01", ""),
		m("renate", "dieter", "1983-07-15", "1984-05-19"),
		m("heinz", "gisela", "1980-04-26", ""),
		m("daniel", "nadine", "2003-08-16", ""),
		m("sabine", "markus", "2006-06-10", "2006-06-17"),
		m("thomas", "julia", "2012-09-22", ""),
		{kind: family.RelPartner, a: "anja", b: "felix"}, // unmarried
		{kind: family.RelGodparent, a: "ute", b: "sabine"},
		{kind: family.RelGodparent, a: "renate", b: "thomas"},
		{kind: family.RelGodparent, a: "sabine", b: "mia"},
		{kind: family.RelGodparent, a: "stefan", b: "finn"},
		{kind: family.RelGodparent, a: "daniel", b: "lena"},
		{kind: family.RelOwner, a: "finn", b: "bello"},
		{kind: family.RelOwner, a: "monika", b: "minka"},
		{kind: family.RelOwner, a: "klaus", b: "minka"},
		{kind: family.RelOwner, a: "stefan", b: "rocky"},
	}
	for _, p := range [][]string{
		{"monika", "helga", "werner"}, {"bernd", "helga", "werner"}, {"renate", "helga", "werner"},
		{"heinz", "irmgard", "otto"},
		{"daniel", "monika", "juergen"}, {"sabine", "monika", "klaus"}, {"thomas", "monika", "klaus"},
		{"anja", "bernd", "ute"}, {"katrin", "renate", "dieter"}, {"patrick", "renate", "dieter"},
		{"markus", "heinz", "gisela"}, {"stefan", "heinz", "gisela"}, {"carola", "heinz", "gisela"},
		{"emma", "daniel", "nadine"}, {"jonas", "daniel", "nadine"}, {"lena", "sabine", "markus"},
		{"finn", "sabine", "markus"}, {"mia", "thomas", "julia"}, {"paul", "anja", "felix"},
		{"leonie", "katrin"}, // single parent
	} {
		rels = append(rels, demoParents(p[0], p[1:]...)...)
	}
	return rels
}()

// DemoFamilySize: number of family_persons rows of the demo family.
var DemoFamilySize = len(demoFamilyPersons)

// demoPDate: a person date of the demo data ("YYYY-MM-DD", "--MM-DD" or "YYYY"; "" or invalid → nil).
func demoPDate(s string) *family.PDate {
	d, err := family.ParsePDate(s)
	if err != nil {
		return nil
	}
	return d
}

func demoDate(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil
	}
	return &t
}

// GenerateDemoFamily replaces the demo family of a (family edition) demo tenant: deletes the persons with
// source 'demo' (relations cascade, photos, subject knowledge) and creates the fixture again. Guests and
// other accounts stay untouched; the three demo logins are reused. Re-runnable. Returns the number of rows.
func GenerateDemoFamily(ctx context.Context, d *db.DB, st storage.Store, t store.Tenant) (int, error) {
	ctx = store.WithoutAudit(ctx) // demo data: no audit log entries
	if !t.IsFamily() {
		return 0, errors.New("not a family tenant")
	}
	var oldPhotos []string
	ids := map[string]uuid.UUID{}
	err := d.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		persons, err := store.ListFamilyPersons(ctx, tx)
		if err != nil {
			return err
		}
		for _, p := range persons {
			if p.Source == store.FamilySourceDemo {
				if err := store.PurgeFamilyPerson(ctx, tx, p.ID); err != nil {
					return err
				}
			}
		}
		if oldPhotos, err = store.DeleteDemoFamily(ctx, tx); err != nil {
			return err
		}
		// plan: persons without login are objects (the 3 logins count as users)
		budget, err := plans.NewObjectBudget(ctx, tx, t)
		if err != nil {
			return err
		}
		for _, p := range demoFamilyPersons {
			kind := family.KindPerson
			gender := p.gender
			if p.species != "" {
				kind, gender = family.KindPet, family.GenderNeutral
			}
			row := store.FamilyPerson{Kind: kind, GivenName: p.given, Surname: p.surname, MaidenName: p.maiden,
				Gender: gender, Residence: p.residence, Birth: demoPDate(p.birth), Death: demoPDate(p.death),
				Profession: p.profession, Species: p.species, Source: store.FamilySourceDemo}
			now := time.Now()
			row.ConfirmedAt = &now
			if p.login {
				email := fmt.Sprintf("%s.%s@%s", asciiFold(lower(p.given)), asciiFold(lower(p.surname)), demoEmailDomain)
				u, err := store.GetUserByEmail(ctx, tx, t.ID, email)
				var uid uuid.UUID
				if errors.Is(err, store.ErrNotFound) {
					if !budget.Take() {
						return plans.LimitError{Limit: plans.LimitObjects, Max: *plans.Effective(t).Objects}
					}
					if uid, err = store.CreateUser(ctx, tx, t.ID, nil, email, p.given+" "+p.surname, store.RolePlayer); err != nil {
						return err
					}
				} else if err != nil {
					return err
				} else {
					uid = u.ID
				}
				row.UserID = &uid
			} else if !budget.Take() {
				return plans.LimitError{Limit: plans.LimitObjects, Max: *plans.Effective(t).Objects}
			}
			created, err := store.InsertFamilyPerson(ctx, tx, t.ID, row)
			if err != nil {
				return fmt.Errorf("demo person %s: %w", p.key, err)
			}
			ids[p.key] = created.ID
		}
		now := time.Now()
		for _, r := range demoFamilyRelations {
			n := family.Normalize(family.Relation{Kind: r.kind, A: ids[r.a], B: ids[r.b], Married: r.married,
				CivilDate: demoDate(r.civil), ChurchDate: demoDate(r.church)})
			if r.former {
				n.Status = family.StatusFormer
			}
			if _, err := store.InsertFamilyRelation(ctx, tx, t.ID, store.FamilyRelation{Kind: n.Kind, AID: n.A, BID: n.B,
				Status: n.Status, Married: n.Married, CivilDate: n.CivilDate, ChurchDate: n.ChurchDate, ConfirmedAt: &now}); err != nil {
				return fmt.Errorf("demo relation %s %s-%s: %w", r.kind, r.a, r.b, err)
			}
		}
		return store.MarkDemoChildrenComplete(ctx, tx, t.ID) // complete by construction: count questions right away
	})
	if err != nil {
		return 0, err
	}
	for _, key := range oldPhotos {
		_ = storage.DeletePhoto(ctx, st, key) // incl. original + crop sidecar
	}
	loadFamilyPhotos(ctx, d, st, t.ID, ids)
	slog.Info("demo family generated", "tenant", t.Slug, "persons", len(ids), "oldPhotosDeleted", len(oldPhotos))
	return len(ids), nil
}

func lower(s string) string {
	out := []rune(s)
	for i, r := range out {
		if r >= 'A' && r <= 'Z' {
			out[i] = r + 32
		}
	}
	return string(out)
}

// loadFamilyPhotos: adults (generations 2–3) get embedded portraits (unique per gender, apparent age close to the
// person's age), the deceased generation 1 sepia-toned portraits of older faces, children and pets silhouette
// placeholders (no children's faces).
func loadFamilyPhotos(ctx context.Context, d *db.DB, st storage.Store, tenantID uuid.UUID, ids map[string]uuid.UUID) {
	pp := newPortraitPicker(rand.New(rand.NewPCG(7, 1931)))
	now := time.Now()
	for _, p := range demoFamilyPersons {
		id := ids[p.key]
		var data []byte
		if p.gen >= 1 && p.gen <= 3 {
			age := 0
			if b := demoDate(p.birth); b != nil {
				until := now
				if dd := demoDate(p.death); dd != nil {
					until = *dd
				}
				age = until.Year() - b.Year()
			}
			data, _ = pp.pick(p.gender == "f", age)
		}
		if data == nil {
			data = placeholder(id)
		}
		img, err := storage.NormalizeImage(data, 400)
		if err != nil {
			continue
		}
		if p.gen == 1 {
			if s, err := storage.Sepia(img); err == nil {
				img = s
			}
		}
		key := storage.PhotoKey(tenantID, id)
		if err := st.Put(ctx, key, img, "image/jpeg"); err != nil {
			slog.Warn("demo family photo", "err", err)
			continue
		}
		_ = d.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.SetFamilyPersonPhoto(ctx, tx, id, &key) })
	}
}
