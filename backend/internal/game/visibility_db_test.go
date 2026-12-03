package game

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/config"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// visFix: a family tenant with the visibility filter on (radius 5) and two families (Albrecht, Brenner) linked by one
// marriage (Aaron Albers ⚭ Bianca Brenner – Alma's cousin, so Bianca's family stays out of Alma's radius). Players:
// Alma Albrecht (Aaron's cousin), Benno Brenner (Bianca's brother), Arnold
// Albrecht (Alma's father), Cora Clausen (a person without any relation) and an admin without a person.
type visFix struct {
	d      *db.DB
	eng    *Engine
	tn     store.Tenant
	person map[string]uuid.UUID // given name → person id
	user   map[string]uuid.UUID // given name / "admin" → user id
	names  map[string]string    // given name → display name
}

func newVisFix(t *testing.T) *visFix {
	t.Helper()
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
	f := &visFix{d: d, eng: NewEngine(d, realtime.NewHub(rdb, nil), leaderboard.New(rdb, d), nil, nil),
		person: map[string]uuid.UUID{}, user: map[string]uuid.UUID{}, names: map[string]string{}}
	slug := "famvis-" + uuid.NewString()[:8]
	off := 0
	f.tn, err = store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: slug, Slug: slug, Edition: store.EditionFamily,
		Status: "invite", Settings: store.TenantSettings{DailyQuestionLimit: &off,
			FamilyVisibility: &store.FamilyVisibility{Enabled: true, Default: 5, Max: 5}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Sys.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, f.tn.ID) })
	if !f.tn.FamilyVisibilityOn() {
		t.Fatal("visibility filter not on")
	}
	// given, surname, maiden, gender, birth, residence, profession
	rows := [][7]string{
		{"Anton", "Albrecht", "", "m", "1940-01-10", "Aachen", "Bäcker"},
		{"Agathe", "Albrecht", "Arndt", "f", "1942-02-11", "Aachen", "Näherin"},
		{"Arnold", "Albrecht", "", "m", "1965-03-12", "Augsburg", "Architekt"},
		{"Annegret", "Albrecht", "Ahrens", "f", "1966-04-13", "Augsburg", "Apothekerin"},
		{"Adele", "Albers", "Albrecht", "f", "1968-05-14", "Ansbach", "Anwältin"},
		{"Ansgar", "Albers", "", "m", "1966-06-15", "Ansbach", "Akustiker"},
		{"Alma", "Albrecht", "", "f", "1992-07-16", "Augsburg", "Ärztin"},
		{"Axel", "Albrecht", "", "m", "1995-08-17", "Augsburg", "Autor"},
		{"Aaron", "Albers", "", "m", "1994-09-18", "Ansbach", "Agrarwirt"},
		{"Amelie", "Albers", "", "f", "1997-10-19", "Ansbach", "Akrobatin"},
		{"Bruno", "Brenner", "", "m", "1938-01-20", "Bremen", "Bauer"},
		{"Berta", "Brenner", "Bach", "f", "1941-02-21", "Bremen", "Bibliothekarin"},
		{"Bernhard", "Brenner", "", "m", "1964-03-22", "Bonn", "Bankier"},
		{"Birgit", "Brenner", "Busch", "f", "1965-04-23", "Bonn", "Biologin"},
		{"Bettina", "Brandl", "Brenner", "f", "1967-05-24", "Bochum", "Bildhauerin"},
		{"Boris", "Brandl", "", "m", "1963-06-25", "Bochum", "Bergmann"},
		{"Benno", "Brenner", "", "m", "1993-07-26", "Bonn", "Bootsbauer"},
		{"Bianca", "Albrecht", "Brenner", "f", "1996-08-27", "Augsburg", "Bloggerin"},
		{"Bastian", "Brandl", "", "m", "1990-09-28", "Bochum", "Brauer"},
		{"Cora", "Clausen", "", "f", "1980-10-29", "Celle", "Chemikerin"},
	}
	ctx2 := context.Background()
	err = d.InTenant(ctx2, f.tn.ID, func(tx pgx.Tx) error {
		for _, given := range []string{"Alma", "Benno", "Arnold", "Cora", "admin"} {
			id, err := store.UpsertDirectoryUser(ctx2, tx, f.tn.ID, store.DirectoryUser{EntraOID: slug + "-" + given,
				Email: given + "@" + slug + ".test", UPN: given + "@" + slug + ".test", DisplayName: given, GivenName: given, Enabled: true})
			if err != nil {
				return err
			}
			f.user[given] = id
		}
		if _, err := tx.Exec(ctx2, `UPDATE users SET role='tenant_admin' WHERE id=$1`, f.user["admin"]); err != nil {
			return err
		}
		for i, r := range rows {
			bd, _ := time.Parse("2006-01-02", r[4])
			p := store.FamilyPerson{Kind: family.KindPerson, GivenName: r[0], Surname: r[1], MaidenName: r[2], Gender: r[3],
				Birth: family.PDateOf(&bd), Residence: r[5], Profession: r[6], Source: store.FamilySourceDemo}
			if i%3 != 2 {
				k := f.tn.ID.String() + "/photos/" + strings.ToLower(r[0]) + ".jpg"
				p.PhotoKey = &k
			}
			if u, ok := f.user[r[0]]; ok {
				p.UserID = &u
			}
			out, err := store.InsertFamilyPerson(ctx2, tx, f.tn.ID, p)
			if err != nil {
				return err
			}
			f.person[r[0]], f.names[r[0]] = out.ID, r[0]+" "+r[1]
		}
		parent := func(p string, kids ...string) error {
			for _, k := range kids {
				if _, err := store.InsertFamilyRelation(ctx2, tx, f.tn.ID, store.FamilyRelation{Kind: family.RelParent,
					AID: f.person[p], BID: f.person[k], Status: family.StatusCurrent}); err != nil {
					return err
				}
			}
			return nil
		}
		marry := func(a, b string) error {
			_, err := store.InsertFamilyRelation(ctx2, tx, f.tn.ID, store.FamilyRelation{Kind: family.RelPartner,
				AID: f.person[a], BID: f.person[b], Status: family.StatusCurrent, Married: true})
			return err
		}
		for _, err := range []error{
			marry("Anton", "Agathe"), parent("Anton", "Arnold", "Adele"), parent("Agathe", "Arnold", "Adele"),
			marry("Arnold", "Annegret"), parent("Arnold", "Alma", "Axel"), parent("Annegret", "Alma", "Axel"),
			marry("Adele", "Ansgar"), parent("Adele", "Aaron", "Amelie"), parent("Ansgar", "Aaron", "Amelie"),
			marry("Bruno", "Berta"), parent("Bruno", "Bernhard", "Bettina"), parent("Berta", "Bernhard", "Bettina"),
			marry("Bernhard", "Birgit"), parent("Bernhard", "Benno", "Bianca"), parent("Birgit", "Benno", "Bianca"),
			marry("Bettina", "Boris"), parent("Bettina", "Bastian"), parent("Boris", "Bastian"),
			marry("Aaron", "Bianca"), // the one link between the two families
		} {
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// viewDir: the directory and view of a player.
func (f *visFix) viewDir(t *testing.T, tn store.Tenant, user string) (*Directory, *family.View) {
	t.Helper()
	var dir *Directory
	var view *family.View
	if err := f.d.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		var err error
		dir, view, err = f.eng.ViewerDirectory(context.Background(), tx, tn, f.user[user])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return dir, view
}

// leaks: the invisible persons' display names found in v (JSON of a question/result).
func (f *visFix) leaks(view *family.View, v any) []string {
	b, _ := json.Marshal(v)
	var out []string
	for given, id := range f.person {
		if !view.Sees(id) && strings.Contains(string(b), f.names[given]) {
			out = append(out, f.names[given])
		}
	}
	return out
}

// TestFamilyVisibilityQuestions: with the filter on, a player of family A never gets a question naming or showing
// a person of family B outside the radius (subject, prompt, answers, reveal, "your pick"); the result of a served
// question is hidden once its persons left the view; a player without visible relatives gets ErrFamilyViewTooSmall.
func TestFamilyVisibilityQuestions(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	dir, view := f.viewDir(t, f.tn, "Alma")
	if view == nil {
		t.Fatal("player without view")
	}
	for _, b := range []string{"Bruno", "Berta", "Bernhard", "Birgit", "Benno", "Bettina", "Boris", "Bastian"} {
		if view.Sees(f.person[b]) || dir.Get(f.person[b]) != nil {
			t.Fatalf("Alma sees %s", b)
		}
	}
	for _, a := range []string{"Alma", "Arnold", "Annegret", "Axel", "Anton", "Agathe"} {
		if !view.Sees(f.person[a]) || (a != "Alma" && dir.Get(f.person[a]) == nil) {
			t.Fatalf("Alma doesn't see %s", a)
		}
	}
	// the residences/professions of family B are no distractor values
	for _, r := range dir.fam.residences {
		if r == "Bremen" || r == "Bonn" || r == "Bochum" {
			t.Fatalf("invisible residence %s in the value pool", r)
		}
	}

	alma := f.user["Alma"]
	var total time.Duration
	n := 40
	for i := 0; i < n; i++ {
		start := time.Now()
		v, err := f.eng.Next(ctx, f.tn, alma)
		total += time.Since(start)
		if err != nil {
			t.Fatalf("question %d: %v", i, err)
		}
		if l := f.leaks(view, v); len(l) > 0 {
			t.Fatalf("%s: invisible persons in the question: %v (%s / %s)", v.Template, l, v.TextDe, v.TextEn)
		}
		var inst store.Instance
		var p store.StoredPayload
		if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
			var err error
			inst, err = store.GetInstance(ctx, tx, v.ID, alma)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal(inst.Payload, &p)
		if !payloadVisible(dir, inst.SubjectID, nil, p) || f.leaks(view, p) != nil {
			t.Fatalf("%s: invisible person behind the question: %+v", v.Template, p)
		}
		choice := (inst.CorrectIndex + 1) % len(v.Options) // wrong on purpose: "your pick" card
		res, err := f.eng.Answer(ctx, f.tn, alma, v.ID, &choice)
		if err != nil {
			t.Fatal(err)
		}
		if l := f.leaks(view, res); len(l) > 0 {
			t.Fatalf("%s: invisible persons in the result: %v", v.Template, l)
		}
	}
	t.Logf("filtered /game/next: %d questions, avg %v", n, total/time.Duration(n))

	// a player without any visible relative: no question possible
	if _, err := f.eng.Next(ctx, f.tn, f.user["Cora"]); !errors.Is(err, ErrFamilyViewTooSmall) {
		t.Fatalf("lonely player: %v, want ErrFamilyViewTooSmall", err)
	}

	// an answered question whose subject is no longer visible (Alma's own relations removed: she sees nobody) → not found
	var last store.Instance
	if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, subject_id FROM question_instances WHERE user_id=$1 AND subject_id IS NOT NULL
			AND subject_id <> ALL($2) ORDER BY issued_at DESC LIMIT 1`, alma,
			[]uuid.UUID{f.person["Arnold"], f.person["Annegret"]}).Scan(&last.ID, &last.SubjectID)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.InstanceResult(ctx, f.tn, alma, last.ID); err != nil {
		t.Fatalf("visible result: %v", err)
	}
	if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE family_relations SET deleted_at=now() WHERE b_id=$1`, f.person["Alma"])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.eng.InvalidateDirectory(f.tn.ID)
	if _, err := f.eng.InstanceResult(ctx, f.tn, alma, last.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("result about a now invisible person: %v, want not found", err)
	}

	// filter off / admin (admin mode – the role passed is the effective one): everybody visible, as before
	plain := f.tn
	plain.Settings.FamilyVisibility = nil
	if d, v := f.viewDir(t, plain, "Alma"); v != nil || d.Get(f.person["Bruno"]) == nil {
		t.Fatal("filter off: Alma should see everyone")
	}
	if d, v := f.viewDir(t, f.tn, "admin"); v != nil || d.Get(f.person["Bruno"]) == nil {
		t.Fatal("admin should see everyone")
	}
}

// TestFamilyVisibilityLeaderboardAndQotD: the leaderboard of a filtered player lists only visible players with
// recomputed ranks; the question of the day is personal (stable within the day, per player, within the view).
func TestFamilyVisibilityLeaderboardAndQotD(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
		for user, pts := range map[string]int{"Benno": 900, "Arnold": 500, "Alma": 100, "Cora": 50} {
			if err := store.AddPoints(ctx, tx, f.tn.ID, f.user[user], pts, "answer"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.eng.Board.Reset(ctx, f.tn.ID)
	keep, err := f.eng.UserFilter(ctx, f.tn, f.user["Alma"])
	if err != nil || keep == nil {
		t.Fatalf("user filter: %v", err)
	}
	res, err := f.eng.Board.TopFiltered(ctx, f.tn, leaderboard.PeriodWeek, 50, f.user["Alma"], keep)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 || res.Rows[0].UserID != f.user["Arnold"] || res.Rows[0].Rank != 1 ||
		res.Rows[1].UserID != f.user["Alma"] || res.Rows[1].Rank != 2 {
		t.Fatalf("filtered leaderboard: %+v", res.Rows)
	}
	if res.Me == nil || res.Me.Rank != 2 {
		t.Fatalf("me: %+v", res.Me)
	}
	if all, err := f.eng.Board.Top(ctx, f.tn, leaderboard.PeriodWeek, 50, f.user["Alma"]); err != nil || len(all.Rows) != 4 || all.Me.Rank != 3 {
		t.Fatalf("unfiltered leaderboard: %+v %v", all, err)
	}

	// personal question of the day
	day := func() time.Time { _, d := dayStart(f.tn, time.Now()); return d }()
	frozen := func(user string) store.QotD {
		var x store.QotD
		if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
			var err error
			x, err = store.GetPersonalQotD(ctx, tx, f.user[user], day)
			return err
		}); err != nil {
			t.Fatalf("%s: personal qotd: %v", user, err)
		}
		return x
	}
	for _, user := range []string{"Alma", "Benno"} {
		st, err := f.eng.QotD(ctx, f.tn, f.user[user], false)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Personal || !st.Available {
			t.Fatalf("%s: qotd %+v", user, st)
		}
		a := frozen(user)
		if _, err := f.eng.QotD(ctx, f.tn, f.user[user], false); err != nil {
			t.Fatal(err)
		}
		if b := frozen(user); string(a.Payload) != string(b.Payload) {
			t.Fatalf("%s: personal qotd not stable within the day", user)
		}
		dir, view := f.viewDir(t, f.tn, user)
		var p store.StoredPayload
		_ = json.Unmarshal(a.Payload, &p)
		if !payloadVisible(dir, a.SubjectID, nil, p) || f.leaks(view, p) != nil {
			t.Fatalf("%s: personal qotd outside the view: %+v", user, p)
		}
		st, err = f.eng.QotD(ctx, f.tn, f.user[user], true)
		if err != nil || st.Question == nil || !st.Personal {
			t.Fatalf("%s: qotd start: %+v %v", user, st, err)
		}
	}
	if string(frozen("Alma").Payload) == string(frozen("Benno").Payload) {
		t.Fatal("Alma and Benno got the same personal question of the day")
	}
	// filter off: tenant-wide question of the day as before
	plain := f.tn
	plain.Settings.FamilyVisibility = nil
	if st, err := f.eng.QotD(ctx, plain, f.user["Cora"], false); err != nil || st.Personal {
		t.Fatalf("filter off: %+v %v", st, err)
	}
}

// A frozen question of the day follows photo replacements (auto crop/sync/upload store a new version and delete the
// old file): stale keys are pointed at the owner's current photo.
func TestFreshPhotoKeys(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	id := f.person["Benno"]
	old := f.tn.ID.String() + "/photos/" + id.String() + ".jpg"
	cur := f.tn.ID.String() + "/photos/" + id.String() + "-abc123.jpg"
	other := "ffffffff-ffff-ffff-ffff-ffffffffffff/photos/" + id.String() + ".jpg" // another tenant: untouched
	if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE family_persons SET photo_key=$2 WHERE id=$1`, id, cur); err != nil {
			return err
		}
		payload := []byte(`{"image":"` + old + `","options":[{"image":"` + old + `"},{"image":"` + other + `"}]}`)
		out, changed, err := freshPhotoKeys(ctx, tx, f.tn.ID, payload)
		if err != nil {
			return err
		}
		want := `{"image":"` + cur + `","options":[{"image":"` + cur + `"},{"image":"` + other + `"}]}`
		if !changed || string(out) != want {
			t.Errorf("fresh keys: %v %s", changed, out)
		}
		if _, changed, _ := freshPhotoKeys(ctx, tx, f.tn.ID, out); changed {
			t.Error("current keys must stay")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestQotDReplacementForExcluded: the creator of today's personalized tenant-wide question of the day gets a personal
// replacement question (stable within the day, never their own question) instead of none; others keep the tenant one.
func TestQotDReplacementForExcluded(t *testing.T) {
	f := newVisFix(t)
	ctx := context.Background()
	plain := f.tn // filter off: tenant-wide question of the day
	plain.Settings.FamilyVisibility = nil
	var qid uuid.UUID
	if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
		text := "Wohin fahre ich am liebsten in den Urlaub?"
		opts := []store.Option{{Kind: "text", De: "Italien"}, {Kind: "text", De: "Norwegen"}, {Kind: "text", De: "Spanien"}, {Kind: "text", De: "Polen"}}
		var err error
		if qid, err = store.CreateQuestion(ctx, tx, store.NewQuestion{TenantID: f.tn.ID, CreatorID: f.user["Alma"],
			Category: "personal", Target: "freetext", SourceLang: "de", TextDe: &text, Options: opts}); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE questions SET status='active', plays=10, correct=2 WHERE id=$1`, qid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	day := func() time.Time { _, d := dayStart(plain, time.Now()); return d }()
	var tenantQ store.QotD
	if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
		var err error
		tenantQ, err = f.eng.EnsureQotD(ctx, tx, plain, day)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if tenantQ.QuestionID == nil || *tenantQ.QuestionID != qid {
		t.Fatalf("tenant qotd is not Alma's question: %+v", tenantQ)
	}

	st, err := f.eng.QotD(ctx, plain, f.user["Alma"], false)
	if err != nil || !st.Available || !st.Personal || st.Played {
		t.Fatalf("creator: %+v %v", st, err)
	}
	personal := func() store.QotD {
		var x store.QotD
		if err := f.d.InTenant(ctx, f.tn.ID, func(tx pgx.Tx) error {
			var err error
			x, err = store.GetPersonalQotD(ctx, tx, f.user["Alma"], day)
			return err
		}); err != nil {
			t.Fatalf("replacement qotd: %v", err)
		}
		return x
	}
	a := personal()
	if (a.QuestionID != nil && *a.QuestionID == qid) || excludedFromQotD(a, f.user["Alma"]) ||
		excludedFromQotD(a, f.person["Alma"]) || a.CorrectIndex == nil {
		t.Fatalf("replacement is about/by Alma: %+v", a)
	}
	st, err = f.eng.QotD(ctx, plain, f.user["Alma"], true)
	if err != nil || st.Question == nil || !st.Personal {
		t.Fatalf("creator start: %+v %v", st, err)
	}
	if b := personal(); string(a.Payload) != string(b.Payload) {
		t.Fatal("replacement not stable within the day")
	}
	// one question of the day per player and day: the issued ticket is returned again
	again, err := f.eng.QotD(ctx, plain, f.user["Alma"], true)
	if err != nil || again.Question == nil || again.Question.ID != st.Question.ID || !again.Personal {
		t.Fatalf("second start: %+v %v", again, err)
	}
	// everyone else: the tenant-wide question
	if st, err := f.eng.QotD(ctx, plain, f.user["Benno"], false); err != nil || !st.Available || st.Personal {
		t.Fatalf("other player: %+v %v", st, err)
	}
}
