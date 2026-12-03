// Package seed creates demo tenants with a realistic organization so the app
// can be fully tried out without a real Entra ID connection.
package seed

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"log/slog"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

type dept struct {
	name   string
	head   string
	lead   string // team lead titles for large departments
	titles []string
	weight int
}

var deptsDE = []dept{
	{"Vertrieb", "Head of Sales", "Teamleiter Vertrieb", []string{"Key Account Manager", "Sales Manager", "Inside Sales Representative", "Sales Development Representative"}, 14},
	{"Marketing", "Head of Marketing", "", []string{"Content Manager", "Performance Marketing Manager", "Brand Manager", "Social Media Manager", "Grafikdesigner"}, 8},
	{"Entwicklung", "Head of Engineering", "Team Lead Engineering", []string{"Senior Software Engineer", "Software Engineer", "Frontend Developer", "Backend Developer", "DevOps Engineer", "QA Engineer"}, 22},
	{"Produktmanagement", "Head of Product", "", []string{"Product Owner", "Product Manager", "UX Designer", "UX Researcher"}, 7},
	{"Personal", "Head of People", "", []string{"HR Business Partner", "Recruiter", "Payroll Specialist", "People Operations Manager"}, 5},
	{"Finanzen", "CFO", "", []string{"Controller", "Buchhalter", "Financial Analyst", "Treasury Manager"}, 6},
	{"Kundenservice", "Head of Customer Success", "Teamleiter Support", []string{"Customer Success Manager", "Support Agent", "Technical Support Specialist", "Onboarding Manager"}, 14},
	{"IT", "Head of IT", "", []string{"Systemadministrator", "IT Support Specialist", "Security Engineer", "Cloud Architect"}, 6},
	{"Einkauf & Logistik", "Head of Operations", "", []string{"Einkäufer", "Logistikkoordinator", "Lagerleiter", "Supply Chain Analyst"}, 7},
	{"Recht & Compliance", "General Counsel", "", []string{"Legal Counsel", "Compliance Officer", "Datenschutzbeauftragter"}, 3},
	{"Data & Analytics", "Head of Data", "", []string{"Data Scientist", "Data Engineer", "BI Analyst"}, 5},
}

var deptsEN = []dept{
	{"Sales", "VP Sales", "", []string{"Account Executive", "Sales Engineer", "Sales Representative"}, 4},
	{"Engineering", "VP Engineering", "", []string{"Software Engineer", "Site Reliability Engineer", "QA Analyst"}, 5},
	{"Operations", "COO", "", []string{"Operations Analyst", "Project Manager", "Office Manager"}, 3},
	{"Finance", "CFO", "", []string{"Accountant", "Financial Controller"}, 2},
	{"People", "Chief People Officer", "", []string{"Recruiter", "HR Generalist"}, 2},
}

var maleNames = []string{"Lukas", "Leon", "Finn", "Jonas", "Paul", "Felix", "Elias", "Noah", "Ben", "Maximilian", "Julian", "Tim",
	"Moritz", "David", "Niklas", "Jan", "Tobias", "Simon", "Florian", "Sebastian", "Daniel", "Alexander", "Matthias", "Stefan",
	"Thomas", "Michael", "Andreas", "Markus", "Christian", "Philipp", "Kevin", "Marco", "Emre", "Luca", "Mehmet", "Oliver", "Erik", "Henrik", "Samuel", "Fabian"}
var femaleNames = []string{"Anna", "Lena", "Laura", "Julia", "Sophie", "Marie", "Lea", "Hannah", "Emma", "Mia", "Lisa", "Sarah",
	"Katharina", "Johanna", "Clara", "Paula", "Nina", "Jana", "Miriam", "Sandra", "Stefanie", "Christina", "Melanie", "Nicole",
	"Sabine", "Carina", "Elif", "Aylin", "Theresa", "Franziska", "Vanessa", "Isabel", "Greta", "Ida", "Frieda", "Leonie", "Selin", "Maja", "Amelie", "Charlotte"}
var surnames = []string{"Müller", "Schmidt", "Schneider", "Fischer", "Weber", "Meyer", "Wagner", "Becker", "Schulz", "Hoffmann",
	"Schäfer", "Koch", "Bauer", "Richter", "Klein", "Wolf", "Schröder", "Neumann", "Schwarz", "Zimmermann", "Braun", "Krüger",
	"Hofmann", "Hartmann", "Lange", "Schmitt", "Werner", "Schmitz", "Krause", "Meier", "Lehmann", "Schmid", "Schulze", "Maier",
	"Köhler", "Herrmann", "König", "Walter", "Mayer", "Huber", "Kaiser", "Fuchs", "Peters", "Lang", "Scholz", "Möller", "Weiß",
	"Jung", "Hahn", "Schubert", "Vogel", "Friedrich", "Keller", "Günther", "Frank", "Berger", "Winkler", "Roth", "Beck", "Lorenz",
	"Baumann", "Franke", "Albrecht", "Yilmaz", "Kaya", "Demir", "Nowak", "Kowalski", "Rossi", "Ferrari", "Novak", "Horvat"}

type person struct {
	id        uuid.UUID
	given     string
	surname   string
	female    bool
	dept      int
	title     string
	managerOf int // index of the person this one reports to (-1 = none)
	role      string
	photo     []byte // portrait JPEG (nil = no photo)
	location  string
	groups    []string
	hire      time.Time
}

// DevAdminPassword: local password of the seed admins (TOTP is set up on first login).
const DevAdminPassword = "TeamGuess-Admin-2026"

var locationsDE = []string{"München", "München", "München", "Zürich", "Zürich", "Berlin", "Hamburg", "Remote"}
var locationsEN = []string{"London", "London", "Manchester", "Remote"}

// Run creates the demo tenants if they don't exist yet.
func Run(ctx context.Context, d *db.DB, st storage.Store) error {
	if _, err := store.GetTenantBySlug(ctx, d.Sys, "demo"); err == nil {
		slog.Info("seed: Demo-Mandant existiert bereits")
		return nil
	}
	slog.Info("seed: erzeuge Demo-Daten …")
	rng := rand.New(rand.NewPCG(42, 7))

	// Fake AI as default so custom questions go through immediately locally.
	aiDefault := ai.DefaultSettings()
	aiDefault.Enabled, aiDefault.Provider, aiDefault.Model = true, "fake", "fake"
	raw, _ := json.Marshal(aiDefault)
	if err := store.SetPlatformSetting(ctx, d.Sys, "ai", raw); err != nil {
		return err
	}

	demo, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: "Demo GmbH", Slug: "demo",
		EmailDomains: []string{"demo.teamguess.local"}, Settings: store.TenantSettings{Timezone: "Europe/Berlin"}}, nil)
	if err != nil {
		return err
	}
	people, err := createOrg(ctx, d, st, demo, deptsDE, locationsDE, 250, "demo.teamguess.local", rng, orgOpts{photos: true})
	if err != nil {
		return err
	}
	if err := seedQuestions(ctx, d, demo, people, rng); err != nil {
		return err
	}
	if err := seedResources(ctx, d, demo); err != nil {
		return err
	}

	acme, err := store.CreateTenant(ctx, d.Sys, store.TenantInput{Name: "Acme Corp", Slug: "acme",
		EmailDomains: []string{"acme.teamguess.local"},
		Settings:     store.TenantSettings{Timezone: "Europe/London", ProfileEditURL: "https://acme.personio.de/my-desk"}}, nil)
	if err != nil {
		return err
	}
	if _, err := createOrg(ctx, d, st, acme, deptsEN, locationsEN, 40, "acme.teamguess.local", rng, orgOpts{}); err != nil {
		return err
	}
	if err := seedAdminPasswords(ctx, d); err != nil {
		return err
	}
	slog.Info("seed: fertig", "demo_users", len(people))
	return nil
}

// orgOpts: photos = load portraits; oidPrefix = entra_oid prefix (default "seed-"); demoDirectory = fictional
// colleagues of a demo tenant (no admin accounts, nobody gets a role).
type orgOpts struct {
	photos        bool
	oidPrefix     string
	demoDirectory bool
	maxPeople     int // > 0: create at most this many people (plan's object limit); managers come first, so cutting the tail is safe
}

func createOrg(ctx context.Context, d *db.DB, st storage.Store, t store.Tenant, depts []dept, locations []string, total int,
	domain string, rng *rand.Rand, o orgOpts) ([]person, error) {
	photos := o.photos
	if o.oidPrefix == "" {
		o.oidPrefix = "seed-"
	}
	var people []person
	add := func(p person) int {
		p.id = uuid.New()
		people = append(people, p)
		return len(people) - 1
	}
	pick := func(female bool) (string, string) {
		if female {
			return femaleNames[rng.IntN(len(femaleNames))], surnames[rng.IntN(len(surnames))]
		}
		return maleNames[rng.IntN(len(maleNames))], surnames[rng.IntN(len(surnames))]
	}

	// Management
	g, s := pick(false)
	ceo := add(person{given: g, surname: s, dept: -1, title: "CEO", managerOf: -1})

	weightSum := 0
	for _, dp := range depts {
		weightSum += dp.weight
	}
	for di, dp := range depts {
		size := total * dp.weight / weightSum
		if size < 2 {
			size = 2
		}
		f := rng.IntN(2) == 0
		g, s := pick(f)
		head := add(person{given: g, surname: s, female: f, dept: di, title: dp.head, managerOf: ceo})
		if dp.name == "Personal" || dp.name == "People" {
			people[head].role = "tenant_admin"
		}
		leads := []int{head}
		if dp.lead != "" && size > 15 {
			leads = nil
			for l := 0; l < size/12; l++ {
				f := rng.IntN(2) == 0
				g, s := pick(f)
				leads = append(leads, add(person{given: g, surname: s, female: f, dept: di, title: dp.lead, managerOf: head}))
			}
		}
		for m := 0; m < size-1-len(leads); m++ {
			f := rng.IntN(2) == 0
			g, s := pick(f)
			add(person{given: g, surname: s, female: f, dept: di, title: dp.titles[rng.IntN(len(dp.titles))],
				managerOf: leads[rng.IntN(len(leads))]})
		}
	}
	// Platform admin for local testing
	adminDept := 0
	for i, dp := range depts {
		if dp.name == "IT" || dp.name == "Engineering" {
			adminDept = i
		}
	}
	// Platform admin only in the first tenant; further tenants get an org admin.
	adminRole := "tenant_admin"
	if t.Slug == "demo" {
		adminRole = "super_admin"
	}
	if !o.demoDirectory {
		add(person{given: "Sam", surname: "Admin", dept: adminDept, title: "Platform Administrator", managerOf: ceo, role: adminRole})
	} else {
		for i := range people {
			people[i].role = "" // fictional colleagues never sign in
		}
	}

	// Location, groups (for import rules) and hire date
	for i := range people {
		p := &people[i]
		p.location = locations[rng.IntN(len(locations))]
		p.groups = []string{"All-Staff"}
		if p.dept >= 0 {
			p.groups = append(p.groups, "Team-"+asciiFold(depts[p.dept].name))
		}
		if rng.Float64() < 0.06 {
			p.groups = append(p.groups, "EXT-Contractors")
		}
		if rng.Float64() < 0.3 {
			p.groups = append(p.groups, "TeamGuess-Pilot")
		}
		p.hire = time.Date(2008+rng.IntN(18), time.Month(1+rng.IntN(12)), 1, 0, 0, 0, 0, time.UTC)
	}

	if o.maxPeople > 0 && len(people) > o.maxPeople {
		people = people[:o.maxPeople]
	}
	// Assign the embedded portraits uniquely per gender; the apparent age roughly follows the seniority (hire date)
	if photos {
		pp := newPortraitPicker(rng)
		for _, i := range rng.Perm(len(people)) { // random order: the faces left over at the end aren't all in one department
			if rng.Float64() < 0.12 { // a few colleagues without a photo – just like real life
				continue
			}
			age := time.Now().Year() - people[i].hire.Year() + 23 + rng.IntN(14)
			if people[i].dept < 0 || people[i].title == depts[max(people[i].dept, 0)].head {
				age += 6 // management tends to be a bit older
			}
			people[i].photo, _ = pp.pick(people[i].female, min(age, 66))
		}
	}

	ids := make([]uuid.UUID, len(people))
	err := d.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		deptIDs := make([]uuid.UUID, len(depts))
		for i, dp := range depts {
			id, err := store.UpsertDepartment(ctx, tx, t.ID, dp.name)
			if err != nil {
				return err
			}
			deptIDs[i] = id
		}
		used := map[string]int{}
		for i, p := range people {
			local := strings.ToLower(asciiFold(p.given) + "." + asciiFold(p.surname))
			if p.surname == "Admin" && p.given == "Sam" {
				local = "admin"
			}
			used[local]++
			if used[local] > 1 {
				local = fmt.Sprintf("%s%d", local, used[local])
			}
			var deptID *uuid.UUID
			if p.dept >= 0 {
				deptID = &deptIDs[p.dept]
			}
			hire := p.hire
			id, err := store.UpsertDirectoryUser(ctx, tx, t.ID, store.DirectoryUser{EntraOID: o.oidPrefix + p.id.String(),
				Email: local + "@" + domain, UPN: local + "@" + domain, DisplayName: p.given + " " + p.surname,
				GivenName: p.given, Surname: p.surname, DepartmentID: deptID, JobTitle: p.title, Enabled: true,
				Location: p.location, Groups: p.groups, HireDate: &hire})
			if err != nil {
				return err
			}
			ids[i] = id
			if p.role != "" {
				if err := store.SetUserRole(ctx, tx, id, p.role); err != nil {
					return err
				}
			}
		}
		for i, p := range people {
			if p.managerOf >= 0 {
				if err := store.SetManager(ctx, tx, ids[i], &ids[p.managerOf]); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range people {
		people[i].id = ids[i]
	}
	if photos {
		loadPhotos(ctx, d, st, t.ID, people)
	}
	return people, nil
}

// loadPhotos stores the assigned portraits and sets the photo keys.
func loadPhotos(ctx context.Context, d *db.DB, st storage.Store, tenantID uuid.UUID, people []person) {
	for _, p := range people {
		if p.photo == nil {
			continue
		}
		key := storage.PhotoKey(tenantID, p.id)
		if err := st.Put(ctx, key, p.photo, "image/jpeg"); err != nil {
			slog.Warn("seed photo", "err", err)
			continue
		}
		_ = d.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.SetPhotoKey(ctx, tx, p.id, &key) })
	}
}

// seedResources creates typical non-person accounts (rooms, Wi-Fi, shared accounts) – disabled
// so they don't show up in the game; the import wizard shows why they are filtered out.
func seedResources(ctx context.Context, d *db.DB, t store.Tenant) error {
	return d.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		for _, r := range []struct{ oid, email, name string }{
			{"seed-res-room509", "room509@demo.teamguess.local", "Meeting Room | 509"},
			{"seed-res-room-aqua", "aquarium@demo.teamguess.local", "Besprechungsraum Aquarium"},
			{"seed-res-wlan", "wlan-guest@demo.teamguess.local", "WLAN Gäste"},
			{"seed-res-shared", "buchhaltung@demo.teamguess.local", "Buchhaltung (Shared)"},
		} {
			if _, err := store.UpsertDirectoryUser(ctx, tx, t.ID, store.DirectoryUser{EntraOID: r.oid, Email: r.email,
				UPN: r.email, DisplayName: r.name, Enabled: false}); err != nil {
				return err
			}
		}
		return nil
	})
}

// seedAdminPasswords gives all seed admins a local password (TOTP setup on first login).
func seedAdminPasswords(ctx context.Context, d *db.DB) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(DevAdminPassword), 12)
	if err != nil {
		return err
	}
	rows, err := d.Sys.Query(ctx, `SELECT u.id, u.email FROM users u WHERE u.role IN ('tenant_admin','super_admin')`)
	if err != nil {
		return err
	}
	type acc struct {
		id    uuid.UUID
		email string
	}
	var list []acc
	for rows.Next() {
		var a acc
		if err := rows.Scan(&a.id, &a.email); err != nil {
			rows.Close()
			return err
		}
		list = append(list, a)
	}
	rows.Close()
	for _, a := range list {
		if err := store.SetPassword(ctx, d.Sys, a.id, string(hash), ""); err != nil {
			return err
		}
		slog.Info("seed: Admin-Login", "email", a.email, "password", DevAdminPassword)
	}
	return nil
}

func placeholder(id uuid.UUID) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 200, 200))
	c := color.RGBA{id[0], id[1], id[2], 255}
	c2 := color.RGBA{255 - id[0]/2, 255 - id[1]/2, 255 - id[2]/2, 255}
	for x := 0; x < 200; x++ {
		for y := 0; y < 200; y++ {
			dx, dy := x-100, y-80
			if dx*dx+dy*dy < 40*40 || (y > 130 && dx*dx < (y-100)*(y-100)) {
				img.Set(x, y, c2)
			} else {
				img.Set(x, y, c)
			}
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, nil)
	return buf.Bytes()
}

func asciiFold(s string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue", " ", "")
	return r.Replace(s)
}

type seedQ struct {
	category, target string
	de, en           string
	answersDe        []string
	answersEn        []string
}

var seedQuestionsList = []seedQ{
	{category: "personal", target: "person", de: "Wer von uns ist schon mit dem Fahrrad über die Alpen gefahren?", en: "Who of us has cycled across the Alps?"},
	{category: "personal", target: "person", de: "Wer hat früher als DJ in Clubs aufgelegt?", en: "Who used to DJ in clubs?"},
	{category: "personal", target: "person", de: "Wer hält drei Hühner im eigenen Garten?", en: "Who keeps three chickens in their own garden?"},
	{category: "personal", target: "person", de: "Wer hat einen Halbmarathon in Tokio gelaufen?", en: "Who ran a half marathon in Tokyo?"},
	{category: "personal", target: "department", de: "In welcher Abteilung arbeitet die Person, die fünf Sprachen spricht?", en: "Which department does the person who speaks five languages work in?"},
	{category: "personal", target: "person", de: "Wer war schon einmal Statist in einem Tatort?", en: "Who has been an extra in a crime TV series?"},
	{category: "personal", target: "department", de: "Welche Abteilung hat die Kollegin, die einen Pilotenschein hat?", en: "Which department is the colleague with a pilot's licence in?"},
	{category: "personal", target: "person", de: "Wer backt jeden Freitag Kuchen für das Team?", en: "Who bakes cake for the team every Friday?"},
	{category: "general", target: "freetext", de: "Wo fand die Weihnachtsfeier 2025 statt?", en: "Where did the 2025 Christmas party take place?",
		answersDe: []string{"Im Alten Schlachthof", "Auf einem Rheinschiff", "Im Büro-Atrium", "In der Kletterhalle"},
		answersEn: []string{"At the old slaughterhouse", "On a Rhine boat", "In the office atrium", "At the climbing gym"}},
	{category: "general", target: "freetext", de: "Wie heißt unser Bürohund?", en: "What is our office dog's name?",
		answersDe: []string{"Bruno", "Luna", "Keks", "Balu"}, answersEn: []string{"Bruno", "Luna", "Cookie", "Balu"}},
}

func seedQuestions(ctx context.Context, d *db.DB, t store.Tenant, people []person, rng *rand.Rand) error {
	return d.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		creators := rng.Perm(len(people) - 1)
		for i, sq := range seedQuestionsList {
			creator := people[creators[i]+1] // not the CEO
			if sq.target == "department" && creator.dept < 0 {
				continue
			}
			opts := []store.Option{{Kind: "self"}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}
			if sq.target == "freetext" {
				opts = make([]store.Option, 4)
				for j := range opts {
					opts[j] = store.Option{Kind: "text", De: sq.answersDe[j], En: sq.answersEn[j]}
				}
			}
			de, en := sq.de, sq.en
			id, err := store.CreateQuestion(ctx, tx, store.NewQuestion{TenantID: t.ID, CreatorID: creator.id,
				Category: sq.category, Target: sq.target, SourceLang: "de", TextDe: &de, TextEn: &en, Options: opts})
			if err != nil {
				return err
			}
			if err := store.SetQuestionStatus(ctx, tx, id, "active", nil); err != nil {
				return err
			}
			// A few initial values so stats and ranking are visible
			plays := rng.IntN(8)
			if _, err := tx.Exec(ctx, `UPDATE questions SET plays=$2, correct=$3, rank_score=1.5 WHERE id=$1`,
				id, plays, plays/2); err != nil {
				return err
			}
		}
		return nil
	})
}
