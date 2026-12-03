package seed

// Paper demo ("hillcrest:company:paper" in DEMO_TENANTS): Hillcrest Paper Co., a small regional paper wholesaler
// founded by the Hillcrest family, with its branch in the fictional town of Millbrook, the regional office in
// Harbor City and the rival sister branch in Ashford. All people, places, gags and texts are invented for TeamGuess; portraits are original
// illustrated avatars (internal/avatar).

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/avatar"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// paperOIDPrefix: entra_oid prefix of the Hillcrest people (inside the demo-directory prefix, so the admin's
// "generate demo data" and the demo purge treat them like other fictional colleagues).
const paperOIDPrefix = store.DemoDirectoryOIDPrefix + "paper-"

const paperEmailDomain = "hillcrest-paper.example.com" // RFC 2606: never reaches anybody

// Hillcrest departments
const (
	hpManagement = "Management"
	hpSales      = "Sales"
	hpAccounting = "Accounting"
	hpHR         = "Human Resources"
	hpReception  = "Reception"
	hpCustomer   = "Customer Service"
	hpIT         = "IT"
	hpFacilities = "Facilities"
	hpWarehouse  = "Warehouse"
	hpRegional   = "Regional Office"
)

var paperDepartments = []string{hpManagement, hpSales, hpAccounting, hpHR, hpReception, hpCustomer, hpIT, hpFacilities, hpWarehouse, hpRegional}

// paperPerson: one Hillcrest employee (manager = key of the boss, hire = "YYYY-MM").
type paperPerson struct {
	key, given, surname, dept, title, manager, location, hire string
	look                                                      avatar.Spec
}

// skin tones / hair colours used by the illustrated looks (shared with the toon demo)
const (
	skinFair   = "#f3cfb3"
	skinLight  = "#eec1a0"
	skinMedium = "#d9a27c"
	skinTan    = "#c68b62"
	skinBrown  = "#9a6440"
	skinDeep   = "#6e4429"
	hairBlack  = "#1d1714"
	hairDark   = "#3a2719"
	hairBrown  = "#5e4028"
	hairLight  = "#8a6a45"
	hairBlonde = "#d9b56e"
	hairAuburn = "#8a4526"
	hairRed    = "#b5552b"
	hairGrey   = "#9b9a98"
	hairWhite  = "#dcdad6"
)

func flat(s avatar.Spec) avatar.Spec {
	s.Style = avatar.StyleFlat
	return s
}

const (
	millbrook  = "Millbrook"
	harborCity = "Harbor City"
	ashford    = "Ashford"
)

var paperPeople = []paperPerson{
	// regional office (Harbor City)
	{key: "eleanor", given: "Eleanor", surname: "Hillcrest", dept: hpRegional, title: "Chair of the Board", location: harborCity, hire: "1979-04",
		look: flat(avatar.Spec{Seed: "eleanor", Face: "long", Skin: skinFair, Hair: "bob", HairC: hairWhite, Age: 74, Glasses: "round", GlassC: "#8a6a3a", Top: "suit", TopC: "#3a2f4a", ShirtC: "#f4f1ea", Necklace: "#f4f1e8", Mouth: "smile"})},
	{key: "margaret", given: "Margaret", surname: "Okafor", dept: hpRegional, title: "Managing Director", manager: "eleanor", location: harborCity, hire: "1994-02",
		look: flat(avatar.Spec{Seed: "margaret", Face: "oval", Skin: skinDeep, Hair: "updo", HairC: hairGrey, Age: 61, Glasses: "cateye", Top: "suit", TopC: "#2d3a4f", ShirtC: "#f1e9dc", Earrings: "#e3b341", Mouth: "smile"})},
	{key: "victor", given: "Victor", surname: "Lindqvist", dept: hpRegional, title: "Regional Director", manager: "margaret", location: harborCity, hire: "2003-06",
		look: flat(avatar.Spec{Seed: "victor", Face: "long", Skin: skinFair, Hair: "slick", HairC: hairBlonde, Top: "suit", TopC: "#1f2b38", Tie: "#3c6e71", Mouth: "flat"})},
	{key: "denise", given: "Denise", surname: "Arbuthnot", dept: hpHR, title: "HR Manager", manager: "victor", location: harborCity, hire: "2011-05",
		look: flat(avatar.Spec{Seed: "denise", Face: "round", Skin: skinLight, Hair: "bob", HairC: hairAuburn, Top: "cardigan", TopC: "#7b9e89", ShirtC: "#f4f1ea", Necklace: "#f4f1e8", Mouth: "smile"})},
	// Millbrook: management
	{key: "gordon", given: "Gordon", surname: "Pettibone", dept: hpManagement, title: "Branch Manager", manager: "victor", location: millbrook, hire: "1999-09",
		look: flat(avatar.Spec{Seed: "gordon", Face: "round", Skin: skinLight, Hair: "combover", HairC: hairBrown, Top: "suit", TopC: "#5a4632", Tie: "#e0a030", Mouth: "grin", Brows: "raised"})},
	// Millbrook: sales
	{key: "rosie", given: "Rosie", surname: "Delacroix", dept: hpSales, title: "Sales Representative", manager: "gordon", location: millbrook, hire: "2012-04",
		look: flat(avatar.Spec{Seed: "rosie", Face: "heart", Skin: skinFair, Hair: "curly", HairC: hairRed, Top: "blouse", TopC: "#2f7d6d", Mouth: "smirk", Freck: true, Brows: "raised"})},
	{key: "neil", given: "Neil", surname: "Barraclough", dept: hpSales, title: "Senior Sales Representative", manager: "gordon", location: millbrook, hire: "2001-03",
		look: flat(avatar.Spec{Seed: "neil", Face: "square", Skin: skinLight, Hair: "receding", HairC: hairLight, Beard: "full", BeardC: "#7a5c3c", Top: "sweater", TopC: "#556b2f", ShirtC: "#e8e4d8", Mouth: "flat"})},
	{key: "priya", given: "Priya", surname: "Raman", dept: hpSales, title: "Sales Representative", manager: "gordon", location: millbrook, hire: "2016-08",
		look: flat(avatar.Spec{Seed: "priya", Face: "oval", Skin: skinBrown, Hair: "long", HairC: hairBlack, Top: "blouse", TopC: "#c2445a", Earrings: "#e3b341", Mouth: "grin"})},
	{key: "otis", given: "Otis", surname: "Fairweather", dept: hpSales, title: "Sales Representative", manager: "gordon", location: millbrook, hire: "1988-05",
		look: flat(avatar.Spec{Seed: "otis", Face: "long", Skin: skinDeep, Hair: "bald_sides", HairC: hairWhite, Beard: "mustache", BeardC: hairWhite, Age: 66, Glasses: "round", Top: "cardigan", TopC: "#8a6d4a", ShirtC: "#efe6d2", Tie: "#3a4a6a", Mouth: "smile"})},
	{key: "jules", given: "Jules", surname: "Mbeki", dept: hpSales, title: "Junior Sales Associate", manager: "neil", location: millbrook, hire: "2023-09",
		look: flat(avatar.Spec{Seed: "jules", Face: "oval", Skin: skinBrown, Hair: "afro", HairC: hairBlack, Top: "polo", TopC: "#e9a23b", Mouth: "grin"})},
	// Millbrook: reception, accounting, customer service, IT, facilities
	{key: "beatrix", given: "Beatrix", surname: "Hollis", dept: hpReception, title: "Receptionist", manager: "gordon", location: millbrook, hire: "2014-01",
		look: flat(avatar.Spec{Seed: "beatrix", Face: "long", Skin: skinFair, Hair: "bangs", HairC: hairBlack, Top: "turtleneck", TopC: "#2b2b30", Lips: "#8a2a3a", Mouth: "flat", Eyes: "sleepy"})},
	{key: "harriet", given: "Harriet", surname: "Quill", dept: hpAccounting, title: "Head of Accounting", manager: "gordon", location: millbrook, hire: "2005-11",
		look: flat(avatar.Spec{Seed: "harriet", Face: "heart", Skin: skinLight, Hair: "bun", HairC: hairBrown, Glasses: "rect", Top: "blouse", TopC: "#d8c3a5", Necklace: "#f4f1e8", Mouth: "smile"})},
	{key: "tomasz", given: "Tomasz", surname: "Wójcik", dept: hpAccounting, title: "Accountant", manager: "harriet", location: millbrook, hire: "2010-07",
		look: flat(avatar.Spec{Seed: "tomasz", Face: "square", Skin: skinFair, Hair: "buzz", HairC: hairLight, Beard: "stubble", Top: "shirt", TopC: "#b8c8d8", Tie: "#2a3a5a", Mouth: "flat"})},
	{key: "lou", given: "Lou", surname: "Brannigan", dept: hpAccounting, title: "Accounts Payable Clerk", manager: "harriet", location: millbrook, hire: "2008-02",
		look: flat(avatar.Spec{Seed: "lou", Face: "round", Skin: skinMedium, Hair: "curly_short", HairC: hairGrey, Age: 57, Top: "sweater", TopC: "#a0522d", ShirtC: "#f2efe6", Mouth: "smile", Blush: true})},
	{key: "kofi", given: "Kofi", surname: "Asante", dept: hpCustomer, title: "Customer Service Lead", manager: "gordon", location: millbrook, hire: "2013-03",
		look: flat(avatar.Spec{Seed: "kofi", Face: "oval", Skin: skinDeep, Hair: "buzz", HairC: hairBlack, Beard: "chin", BeardC: hairBlack, Top: "shirt", TopC: "#f2f2f2", Tie: "#7a2a5a", Mouth: "grin"})},
	{key: "mabel", given: "Mabel", surname: "Ortiz", dept: hpCustomer, title: "Customer Service Representative", manager: "kofi", location: millbrook, hire: "2019-10",
		look: flat(avatar.Spec{Seed: "mabel", Face: "round", Skin: skinTan, Hair: "ponytail", HairC: hairDark, Top: "cardigan", TopC: "#e7b7c8", ShirtC: "#f6f2ea", Mouth: "smile", Blush: true})},
	{key: "ingrid", given: "Ingrid", surname: "Solberg", dept: hpIT, title: "IT Administrator", manager: "gordon", location: millbrook, hire: "2017-01",
		look: flat(avatar.Spec{Seed: "ingrid", Face: "oval", Skin: skinFair, Hair: "pixie", HairC: hairBlonde, Glasses: "thick", Top: "tshirt", TopC: "#3a4f7a", Mouth: "smirk"})},
	{key: "percy", given: "Percy", surname: "Wainwright", dept: hpFacilities, title: "Facilities & Safety Officer", manager: "gordon", location: millbrook, hire: "1997-12",
		look: flat(avatar.Spec{Seed: "percy", Face: "long", Skin: skinLight, Hair: "flattop", HairC: hairGrey, Age: 59, Beard: "mustache", BeardC: hairGrey, Top: "vest", TopC: "#f0c020", Hat: "hardhat", HatC: "#f2f2f2", Mouth: "flat", Brows: "thick"})},
	// Millbrook: warehouse
	{key: "frank", given: "Frank", surname: "Odhiambo", dept: hpWarehouse, title: "Warehouse Supervisor", manager: "gordon", location: millbrook, hire: "2004-08",
		look: flat(avatar.Spec{Seed: "frank", Face: "square", Skin: skinDeep, Hair: "bald", Beard: "goatee", BeardC: hairBlack, Top: "shirt", TopC: "#4a6a8a", Mouth: "smile"})},
	{key: "duncan", given: "Duncan", surname: "McAllister", dept: hpWarehouse, title: "Forklift Operator", manager: "frank", location: millbrook, hire: "2009-04",
		look: flat(avatar.Spec{Seed: "duncan", Face: "round", Skin: skinFair, Hair: "messy", HairC: hairRed, Beard: "full", BeardC: hairRed, Top: "vest", TopC: "#f07a20", Mouth: "grin"})},
	{key: "gwen", given: "Gwen", surname: "Pryce", dept: hpWarehouse, title: "Warehouse Clerk", manager: "frank", location: millbrook, hire: "2015-06",
		look: flat(avatar.Spec{Seed: "gwen", Face: "oval", Skin: skinLight, Hair: "long_straight", HairC: hairBrown, Top: "vest", TopC: "#f0c020", Hat: "beanie", HatC: "#3a5a3a", Mouth: "smile"})},
	{key: "eddie", given: "Eddie", surname: "Santangelo", dept: hpWarehouse, title: "Delivery Driver", manager: "frank", location: millbrook, hire: "2007-10",
		look: flat(avatar.Spec{Seed: "eddie", Face: "oval", Skin: skinMedium, Hair: "short", HairC: hairDark, Beard: "stubble", Top: "polo", TopC: "#2a5a8a", Hat: "cap", HatC: "#c03a2a", Mouth: "grin"})},
	{key: "yuki", given: "Yuki", surname: "Tanabe", dept: hpWarehouse, title: "Warehouse Associate", manager: "frank", location: millbrook, hire: "2021-02",
		look: flat(avatar.Spec{Seed: "yuki", Face: "oval", Skin: "#e8c39e", Hair: "medium", HairC: hairBlack, Top: "vest", TopC: "#f07a20", Mouth: "flat"})},
	// Ashford (rival sister branch)
	{key: "cassandra", given: "Cassandra", surname: "Vale", dept: hpManagement, title: "Branch Manager", manager: "victor", location: ashford, hire: "2006-04",
		look: flat(avatar.Spec{Seed: "cassandra", Face: "heart", Skin: skinFair, Hair: "wavy", HairC: hairBlonde, Top: "suit", TopC: "#6a1f3a", ShirtC: "#f2e6e9", Lips: "#b0303a", Mouth: "smirk", Brows: "angry"})},
	{key: "milo", given: "Milo", surname: "Chen", dept: hpSales, title: "Sales Representative", manager: "cassandra", location: ashford, hire: "2018-05",
		look: flat(avatar.Spec{Seed: "milo", Face: "oval", Skin: "#e8c39e", Hair: "spiky", HairC: hairBlack, Top: "shirt", TopC: "#d8e4ef", Tie: "#6a1f3a", Mouth: "smile"})},
	{key: "agatha", given: "Agatha", surname: "Brightwater", dept: hpReception, title: "Office Administrator", manager: "cassandra", location: ashford, hire: "2002-09",
		look: flat(avatar.Spec{Seed: "agatha", Face: "round", Skin: skinLight, Hair: "curly_short", HairC: hairWhite, Age: 68, Glasses: "round", Top: "cardigan", TopC: "#8a6aa8", ShirtC: "#f4f0f6", Necklace: "#f4f1e8", Mouth: "smile"})},
}

// paperOwnQuestion: a "personal" question created by one person (the answer is that person).
type paperOwnQuestion struct{ creator, de, en string }

var paperOwnQuestions = []paperOwnQuestion{
	{"gordon", "Wer hat für die Filiale eine eigene Motivationshymne komponiert – mit Kazoo-Solo?", "Who composed a motivational anthem for the branch – with a kazoo solo?"},
	{"rosie", "Wer hat schon einmal den kompletten Schreibtisch eines Kollegen in Geschenkpapier eingewickelt?", "Who once gift-wrapped a colleague's entire desk?"},
	{"beatrix", "Wer hat ein Hörbuch über Zimmerpflanzen eingesprochen?", "Who narrated an audiobook about houseplants?"},
	{"neil", "Wer hat schon über 300 Vogelarten gesichtet und in einem Notizbuch festgehalten?", "Who has spotted and logged more than 300 bird species in a notebook?"},
	{"otis", "Wer hat zu Hause noch ein funktionierendes Faxgerät – und benutzt es?", "Who still has a working fax machine at home – and uses it?"},
	{"harriet", "Wer pflegt einen Sauerteig-Ansatz namens Gerald?", "Who looks after a sourdough starter called Gerald?"},
	{"tomasz", "Wer hat einen Pokal der Kreismeisterschaft im Schach im Regal stehen?", "Who has a county chess championship trophy on the shelf?"},
	{"lou", "Wer sammelt Kaffeetassen mit Wortwitzen – mehr als 200 Stück?", "Who collects pun coffee mugs – more than 200 of them?"},
	{"kofi", "Wer singt sonntags im Gospelchor?", "Who sings in a gospel choir on Sundays?"},
	{"ingrid", "Wer ist mit dem Kajak schon einmal um eine ganze Insel gepaddelt?", "Who once kayaked all the way around an island?"},
	{"frank", "Wer züchtet preisgekrönte Riesenkürbisse?", "Who grows prize-winning giant pumpkins?"},
	{"duncan", "Wer hat einen Geschicklichkeitswettbewerb im Gabelstaplerfahren gewonnen?", "Who won a forklift skills competition?"},
	{"percy", "Wer hat eine Feueralarmübung auf den eigenen Geburtstag gelegt?", "Who scheduled a fire drill on their own birthday?"},
	{"priya", "Wer ist in der Freizeit schon mit einem Stand-up-Comedy-Programm aufgetreten?", "Who has performed a stand-up comedy set in their spare time?"},
	{"jules", "Wer kam zum Vorstellungsgespräch mit dem Tretroller?", "Who arrived at their job interview on a kick scooter?"},
	{"mabel", "Wer kennt alle Postleitzahlen von Millbrook auswendig?", "Who knows every Millbrook postcode by heart?"},
}

// paperCompanyQuestion: a company question. person != "": the answer is that person (3 random distractors);
// otherwise answers[0] is correct.
type paperCompanyQuestion struct {
	de, en               string
	person               string
	answersDe, answersEn []string
}

var paperCompanyQuestions = []paperCompanyQuestion{
	{de: "Was verkauft Hillcrest Paper Co. in erster Linie?", en: "What does Hillcrest Paper Co. mainly sell?",
		answersDe: []string{"Papier", "Bürostühle", "Drucker", "Kaffeemaschinen"}, answersEn: []string{"Paper", "Office chairs", "Printers", "Coffee machines"}},
	{de: "In welcher Stadt liegt unsere Filiale?", en: "Which town is our branch in?",
		answersDe: []string{"Millbrook", "Ashford", "Harbor City", "Greenvale"}, answersEn: []string{"Millbrook", "Ashford", "Harbor City", "Greenvale"}},
	{de: "Wo sitzt die Regionalverwaltung?", en: "Where is the regional office?",
		answersDe: []string{"Harbor City", "Millbrook", "Ashford", "Kingsbury"}, answersEn: []string{"Harbor City", "Millbrook", "Ashford", "Kingsbury"}},
	{de: "Welchen Preis verleiht der Filialleiter jeden Freitag?", en: "Which award does the branch manager hand out every Friday?",
		answersDe: []string{"Die Goldene Büroklammer", "Den Silbernen Locher", "Die Papierkrone", "Den Tacker des Monats"},
		answersEn: []string{"The Golden Paperclip", "The Silver Hole Punch", "The Paper Crown", "The Stapler of the Month"}},
	{de: "Wie heißt der Sauerteig-Ansatz in der Buchhaltung?", en: "What is the accounting team's sourdough starter called?",
		answersDe: []string{"Gerald", "Herbert", "Doris", "Norbert"}, answersEn: []string{"Gerald", "Herbert", "Doris", "Norbert"}},
	{de: "Wie heißt die Katze, die im Lager wohnt?", en: "What is the name of the cat that lives in the warehouse?",
		answersDe: []string{"Toner", "Klammer", "Ries", "Tinte"}, answersEn: []string{"Toner", "Clip", "Ream", "Inky"}},
	{de: "Welche Filiale gilt bei uns als größter Rivale?", en: "Which branch do we consider our biggest rival?",
		answersDe: []string{"Ashford", "Harbor City", "Greenvale", "Kingsbury"}, answersEn: []string{"Ashford", "Harbor City", "Greenvale", "Kingsbury"}},
	{de: "Wohin ging der letzte Betriebsausflug?", en: "Where did the last team outing go?",
		answersDe: []string{"Zum Tretbootrennen auf dem Millbrook-See", "Ins Escape-Room-Café", "Zum Minigolf", "In die Bowlinghalle"},
		answersEn: []string{"To the pedalo race on Millbrook Lake", "To the escape room café", "Mini golf", "The bowling alley"}},
	{de: "Was passiert, wenn jemand im Pausenraum die letzte Tasse Kaffee nimmt, ohne neuen zu kochen?", en: "What happens if someone takes the last cup of coffee in the break room without brewing more?",
		answersDe: []string{"Die Kaffeeglocke läutet", "Ein Zettel landet am Kühlschrank", "Nichts", "Der Filialleiter hält eine Rede"},
		answersEn: []string{"The coffee bell rings", "A note goes up on the fridge", "Nothing", "The branch manager gives a speech"}},
	{de: "Wer leitet die Filiale in Millbrook?", en: "Who runs the Millbrook branch?", person: "gordon"},
	{de: "Wer ist der Chef im Lager?", en: "Who is the boss of the warehouse?", person: "frank"},
	{de: "Wer leitet die Konkurrenzfiliale in Ashford?", en: "Who runs the rival branch in Ashford?", person: "cassandra"},
	{de: "Wer sitzt am Empfang in Millbrook?", en: "Who sits at the reception desk in Millbrook?", person: "beatrix"},
	{de: "Wer kümmert sich um die Computer der Filiale?", en: "Who looks after the branch's computers?", person: "ingrid"},
}

// PaperDemoSize: number of Hillcrest people.
var PaperDemoSize = len(paperPeople)

// GeneratePaperDemo replaces the fictional colleagues of a (company edition) demo tenant with the Hillcrest Paper
// Co. staff: departments, titles, managers, locations, hire dates, illustrated avatars, own questions and company
// questions. Like GenerateDemoDirectory it first deletes previously generated people (entra_oid "demo-…") –
// re-runnable. Returns the number of people.
func GeneratePaperDemo(ctx context.Context, d *db.DB, st storage.Store, t store.Tenant) (int, error) {
	if t.IsFamily() {
		return 0, fmt.Errorf("not a company tenant")
	}
	var oldPhotos []string
	ids := map[string]uuid.UUID{}
	err := d.InTenant(ctx, t.ID, func(tx pgx.Tx) error {
		old, ph, err := store.DemoDirectoryUsers(ctx, tx)
		if err != nil {
			return err
		}
		oldPhotos = ph
		for _, id := range old {
			if _, err := store.PurgeGameData(ctx, tx, id); err != nil {
				return err
			}
		}
		if _, err := store.DeleteUsers(ctx, tx, old); err != nil {
			return err
		}
		// generated company questions are replaced as well (admin-made ones have a created_by)
		if _, err := tx.Exec(ctx, `DELETE FROM questions WHERE category='company' AND created_by IS NULL`); err != nil {
			return err
		}
		deptIDs := map[string]uuid.UUID{}
		for _, name := range paperDepartments {
			id, err := store.UpsertDepartment(ctx, tx, t.ID, name)
			if err != nil {
				return err
			}
			deptIDs[name] = id
		}
		for _, p := range paperPeople {
			local := strings.ToLower(asciiFold(p.given) + "." + asciiFold(p.surname))
			local = strings.ReplaceAll(local, "ó", "o")
			dept := deptIDs[p.dept]
			hire, err := time.Parse("2006-01", p.hire)
			if err != nil {
				return fmt.Errorf("paper %s: hire date: %w", p.key, err)
			}
			id, err := store.UpsertDirectoryUser(ctx, tx, t.ID, store.DirectoryUser{EntraOID: paperOIDPrefix + p.key,
				Email: local + "@" + paperEmailDomain, UPN: local + "@" + paperEmailDomain, DisplayName: p.given + " " + p.surname,
				GivenName: p.given, Surname: p.surname, DepartmentID: &dept, JobTitle: p.title, Enabled: true,
				Location: p.location, Groups: []string{"All-Staff", "Team-" + strings.ReplaceAll(p.dept, " ", ""), "Branch-" + strings.ReplaceAll(p.location, " ", "")},
				HireDate: &hire})
			if err != nil {
				return fmt.Errorf("paper %s: %w", p.key, err)
			}
			ids[p.key] = id
		}
		for _, p := range paperPeople {
			if p.manager == "" {
				continue
			}
			m, ok := ids[p.manager]
			if !ok {
				return fmt.Errorf("paper %s: unknown manager %s", p.key, p.manager)
			}
			if err := store.SetManager(ctx, tx, ids[p.key], &m); err != nil {
				return err
			}
		}
		return seedPaperQuestions(ctx, tx, t, ids)
	})
	if err != nil {
		return 0, err
	}
	for _, key := range oldPhotos {
		_ = storage.DeletePhoto(ctx, st, key)
	}
	photos := 0
	for _, p := range paperPeople {
		key, err := putAvatar(ctx, st, t.ID, ids[p.key], p.look)
		if err != nil {
			slog.Warn("paper demo avatar", "person", p.key, "err", err)
			continue
		}
		if err := d.InTenant(ctx, t.ID, func(tx pgx.Tx) error { return store.SetPhotoKey(ctx, tx, ids[p.key], &key) }); err != nil {
			return len(ids), err
		}
		photos++
	}
	slog.Info("paper demo generated", "tenant", t.Slug, "people", len(ids), "photos", photos)
	return len(ids), nil
}

// seedPaperQuestions: own questions of the people (answer: the creator) and company questions.
func seedPaperQuestions(ctx context.Context, tx pgx.Tx, t store.Tenant, ids map[string]uuid.UUID) error {
	activate := func(id uuid.UUID, plays int) error {
		if err := store.SetQuestionStatus(ctx, tx, id, "active", nil); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE questions SET plays=$2, correct=$3, rank_score=1.5 WHERE id=$1`, id, plays, plays/2)
		return err
	}
	for i, q := range paperOwnQuestions {
		creator, ok := ids[q.creator]
		if !ok {
			return fmt.Errorf("paper question: unknown creator %s", q.creator)
		}
		de, en := q.de, q.en
		id, err := store.CreateQuestion(ctx, tx, store.NewQuestion{TenantID: t.ID, CreatorID: creator, Category: "personal",
			Target: "person", SourceLang: "de", TextDe: &de, TextEn: &en,
			Options: []store.Option{{Kind: "self"}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}})
		if err != nil {
			return err
		}
		if err := activate(id, i%7); err != nil {
			return err
		}
	}
	for i, q := range paperCompanyQuestions {
		de, en := q.de, q.en
		var opts []store.Option
		target, answerType := "freetext", "text"
		if q.person != "" {
			ref, ok := ids[q.person]
			if !ok {
				return fmt.Errorf("paper company question: unknown person %s", q.person)
			}
			target, answerType = "person", "person_name"
			opts = []store.Option{{Kind: "user", Ref: &ref}, {Kind: "random"}, {Kind: "random"}, {Kind: "random"}}
		} else {
			for j := range q.answersDe {
				opts = append(opts, store.Option{Kind: "text", De: q.answersDe[j], En: q.answersEn[j]})
			}
		}
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO questions (tenant_id, category, target, source_lang, text_de, text_en, options, answer_type)
			VALUES ($1,'company',$2,'de',$3,$4,$5,$6) RETURNING id`, t.ID, target, de, en, opts, answerType).Scan(&id); err != nil {
			return err
		}
		if err := activate(id, i%5); err != nil {
			return err
		}
	}
	return nil
}
