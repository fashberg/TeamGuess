package game

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// TestFamilyTenantPlaysFamilyQuestions: a family tenant (persons + relations in the DB) is served family
// questions about persons, never about the player's own person; the reveal carries the kinship to the player
// and a wrong person answer gets the "Deine Wahl" explanation.
func TestFamilyTenantPlaysFamilyQuestions(t *testing.T) {
	if os.Getenv("SKIP_DB_TESTS") != "" {
		t.Skip("SKIP_DB_TESTS set")
	}
	cfg := config.Load()
	ctx := context.Background()
	d, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabaseApp)
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(d.Close)
	opt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Skipf("redis url: %v", err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("no Redis: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(d, realtime.NewHub(rdb, nil), leaderboard.New(rdb, d), nil, nil)

	slug := "fam-t-" + uuid.NewString()[:8]
	off := 0
	tn, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug, Edition: store.EditionFamily,
		Status: "invite", Settings: store.TenantSettings{DailyQuestionLimit: &off}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tn.ID) })

	f := newFamFix()
	ids := map[uuid.UUID]uuid.UUID{} // fixture id → db id
	var userID uuid.UUID
	err = d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		userID, err = store.UpsertDirectoryUser(ctx, tx, tn.ID, store.DirectoryUser{EntraOID: "fam-" + slug,
			Email: slug + "@family.test", UPN: slug + "@family.test", DisplayName: "Sabine Weber", GivenName: "Sabine",
			Surname: "Weber", Enabled: true})
		if err != nil {
			return err
		}
		for key, p := range f.persons {
			fp := store.FamilyPerson{Kind: p.Kind, GivenName: p.GivenName, Surname: p.Surname, MaidenName: p.MaidenName,
				Gender: p.Gender, Residence: p.Residence, Birth: p.Birth, Death: p.Death,
				Profession: p.Profession, Species: p.Species, Source: store.FamilySourceDemo}
			if p.PhotoKey != "" {
				k := p.PhotoKey
				fp.PhotoKey = &k
			}
			if key == "sabine" {
				fp.UserID = &userID
			}
			out, err := store.InsertFamilyPerson(ctx, tx, tn.ID, fp)
			if err != nil {
				return err
			}
			ids[p.ID] = out.ID
		}
		for _, r := range f.rels {
			if _, err := store.InsertFamilyRelation(ctx, tx, tn.ID, store.FamilyRelation{Kind: r.Kind, AID: ids[r.A],
				BID: ids[r.B], Status: r.Status, Married: r.Married, CivilDate: r.CivilDate, ChurchDate: r.ChurchDate}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sabine := ids[f.id("sabine")]

	var dir *Directory
	if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		dir, err = eng.Directory(ctx, tx, tn.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !dir.IsFamily() || len(dir.Users) != 32 || dir.PlayerID(userID) != sabine {
		t.Fatalf("family directory: family=%v people=%d", dir.IsFamily(), len(dir.Users))
	}

	explained := false
	for i := 0; i < 40; i++ {
		v, err := eng.Next(ctx, tn, userID)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(v.Template, familyPrefix) && v.Kind == "auto" {
			t.Fatalf("company template %s in a family tenant", v.Template)
		}
		var inst store.Instance
		if err := d.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			inst, err = store.GetInstance(ctx, tx, v.ID, userID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if inst.SubjectID != nil && *inst.SubjectID == sabine {
			t.Fatal("player's own person as subject")
		}
		// answer wrong where possible (a person option) to see the explanation
		choice := (inst.CorrectIndex + 1) % len(v.Options)
		res, err := eng.Answer(ctx, tn, userID, v.ID, &choice)
		if err != nil {
			t.Fatal(err)
		}
		if res.Reveal == nil || res.Reveal.PersonID == nil {
			t.Fatalf("%s: family reveal missing", v.Template)
		}
		// the question's subject comes with the reveal (report dialog: "is someone missing?")
		if inst.SubjectID != nil && dir.visible(dir.PlayerID(*inst.SubjectID)) &&
			(res.Reveal.SubjectID == nil || *res.Reveal.SubjectID != dir.PlayerID(*inst.SubjectID) || res.Reveal.SubjectName == "") {
			t.Fatalf("%s: reveal without the question's subject: %+v", v.Template, res.Reveal)
		}
		if res.Chosen != nil {
			if res.Chosen.PersonID == nil || res.Chosen.ExplainDe == "" || res.Chosen.ExplainEn == "" {
				t.Fatalf("%s: chosen card without explanation: %+v", v.Template, res.Chosen)
			}
			explained = true
		}
		if *res.Reveal.PersonID != sabine && res.Reveal.Kinship == "" && dir.Family().LabelOf(sabine, *res.Reveal.PersonID, "de") != "" {
			t.Fatalf("%s: kinship to the player missing", v.Template)
		}
	}
	if !explained {
		t.Fatal("no wrong person answer with explanation in 40 questions")
	}
}
