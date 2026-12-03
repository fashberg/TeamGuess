package seed

import (
	"context"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/avatar"
	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// The fixtures are consistent: unique keys, known managers, valid family relations (checked again on insert).
func TestDemoDatasetFixtures(t *testing.T) {
	keys := map[string]bool{}
	for _, p := range paperPeople {
		if keys[p.key] {
			t.Fatalf("paper: duplicate key %s", p.key)
		}
		keys[p.key] = true
	}
	for _, p := range paperPeople {
		if p.manager != "" && !keys[p.manager] {
			t.Errorf("paper %s: unknown manager %s", p.key, p.manager)
		}
	}
	for _, q := range paperOwnQuestions {
		if !keys[q.creator] {
			t.Errorf("paper question: unknown creator %s", q.creator)
		}
	}
	for _, q := range paperCompanyQuestions {
		if q.person == "" && (len(q.answersDe) != 4 || len(q.answersEn) != 4) {
			t.Errorf("paper company question %q: 4 answers needed", q.de)
		} else if q.person != "" && !keys[q.person] {
			t.Errorf("paper company question %q: unknown person", q.de)
		}
	}
	if len(paperPeople) < 20 {
		t.Errorf("paper: only %d people", len(paperPeople))
	}
	sk := map[string]bool{}
	social := 0
	for _, p := range toonPersons {
		if sk[p.key] {
			t.Fatalf("toon: duplicate key %s", p.key)
		}
		sk[p.key] = true
	}
	for _, r := range toonRelations {
		if !sk[r.a] || !sk[r.b] {
			t.Errorf("toon relation %s %s-%s: unknown person", r.kind, r.a, r.b)
		}
		if family.IsSocial(r.kind) {
			social++
		}
	}
	if social < 20 {
		t.Errorf("toon: only %d social relations", social)
	}
}

// AVATAR_SHEET_DIR=<dir>: contact sheets of all demo-dataset avatars (avatars-paper.png, avatars-toon.png).
func TestDemoDatasetAvatarSheets(t *testing.T) {
	dir := os.Getenv("AVATAR_SHEET_DIR")
	if dir == "" {
		t.Skip("AVATAR_SHEET_DIR not set")
	}
	sheet := func(name string, specs []avatar.Spec) {
		const cell, cols = 200, 8
		rows := (len(specs) + cols - 1) / cols
		img := image.NewRGBA(image.Rect(0, 0, cols*cell, rows*cell))
		draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		for i, s := range specs {
			a := avatar.Render(s, cell)
			draw.Draw(img, image.Rect((i%cols)*cell, (i/cols)*cell, (i%cols+1)*cell, (i/cols+1)*cell), a, image.Point{}, draw.Src)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	var paper, toons []avatar.Spec
	for _, p := range paperPeople {
		paper = append(paper, p.look)
	}
	for _, p := range toonPersons {
		if p.look != nil {
			toons = append(toons, *p.look)
		}
	}
	sheet("avatars-paper.png", paper)
	sheet("avatars-toon.png", toons)
}

// Both illustrated demo datasets are created via DEMO_TENANTS datasets with people, relations, questions and avatars; a second
// run changes nothing.
func TestEnsureDatasetDemoTenants(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := storage.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sfx := uuid.NewString()[:6]
	specs := ParseDemoTenants("to-" + sfx + ":company:paper,ts-" + sfx + ":family:toon")
	if len(specs) != 2 {
		t.Fatalf("%+v", specs)
	}
	t.Cleanup(func() {
		for _, sp := range specs {
			if _, err := d.Sys.Exec(ctx, `DELETE FROM tenants WHERE slug=$1`, sp.Slug); err != nil {
				t.Errorf("cleanup %s: %v", sp.Slug, err)
			}
		}
	})
	type counts struct{ people, photos, depts, managers, ownQ, companyQ, persons, rels, social, famPhotos, logins int }
	get := func() counts {
		var c counts
		to, err := store.GetTenantBySlug(ctx, d.Sys, specs[0].Slug)
		if err != nil {
			t.Fatal(err)
		}
		if to.Name != "Hillcrest Paper Co. (Demo)" || !to.Settings.Demo || to.Edition != store.EditionCompany {
			t.Fatalf("paper tenant: %+v", to)
		}
		if err := d.InTenant(ctx, to.ID, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*), count(photo_key), count(DISTINCT department_id), count(manager_id),
				(SELECT count(*) FROM questions WHERE category='personal' AND status='active'),
				(SELECT count(*) FROM questions WHERE category='company' AND status='active')
				FROM users WHERE NOT guest AND entra_oid LIKE 'demo-paper-%'`).
				Scan(&c.people, &c.photos, &c.depts, &c.managers, &c.ownQ, &c.companyQ)
		}); err != nil {
			t.Fatal(err)
		}
		ts, err := store.GetTenantBySlug(ctx, d.Sys, specs[1].Slug)
		if err != nil {
			t.Fatal(err)
		}
		if ts.Name != "Familie Pickleton aus Puddington (Demo)" || !ts.Settings.Demo || ts.Edition != store.EditionFamily {
			t.Fatalf("toon tenant: %+v", ts)
		}
		if err := d.InTenant(ctx, ts.ID, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*), count(photo_key), count(user_id),
				(SELECT count(*) FROM family_relations WHERE deleted_at IS NULL),
				(SELECT count(*) FROM family_relations WHERE deleted_at IS NULL AND kind IN ('friend','colleague','neighbor','boss'))
				FROM family_persons`).Scan(&c.persons, &c.famPhotos, &c.logins, &c.rels, &c.social)
		}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if err := EnsureDemoTenants(ctx, d, st, specs); err != nil {
		t.Fatal(err)
	}
	first := get()
	t.Logf("demo datasets: %+v", first)
	if first.people != PaperDemoSize || first.photos != PaperDemoSize || first.depts != len(paperDepartments) ||
		first.managers != PaperDemoSize-1 || first.ownQ != len(paperOwnQuestions) || first.companyQ != len(paperCompanyQuestions) {
		t.Fatalf("paper data: %+v", first)
	}
	people := 0
	for _, p := range toonPersons {
		if p.look != nil {
			people++
		}
	}
	if first.persons != ToonDemoSize || first.rels != ToonDemoRelations || first.social < 20 || first.famPhotos != people || first.logins != 3 {
		t.Fatalf("toon data: %+v", first)
	}
	// avatars are stored as decodable JPEGs
	ts, _ := store.GetTenantBySlug(ctx, d.Sys, specs[1].Slug)
	var key string
	_ = d.InTenant(ctx, ts.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT photo_key FROM family_persons WHERE given_name='Rupert'`).Scan(&key)
	})
	rc, _, _, err := st.Get(ctx, key)
	if err != nil {
		t.Fatalf("avatar %s: %v", key, err)
	}
	img, _, err := image.Decode(rc)
	rc.Close()
	if err != nil || img.Bounds().Dx() != avatarSize {
		t.Fatalf("avatar decode: %v", err)
	}
	if err := EnsureDemoTenants(ctx, d, st, specs); err != nil {
		t.Fatal(err)
	}
	if again := get(); again != first {
		t.Fatalf("second run changed data: %+v → %+v", first, again)
	}
}
