package seed

// Toon demo ("pickleton:family:toon" in DEMO_TENANTS): the Pickletons of Puddington, a cartoon-style extended
// family over three generations plus the Brambles, Fernsbys and Wobbles, connected to neighbours, friends,
// colleagues and bosses of their village by the social relation kinds (friend, colleague, neighbor, boss).
// All people, places, gags and texts are invented for TeamGuess; portraits (people and pets) are original
// illustrated avatars (internal/avatar).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/avatar"
	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

// toonPerson: one row of the Puddington fixture (birth/death "YYYY-MM-DD", "" = unknown/alive).
type toonPerson struct {
	key, given, middle, surname, maiden, nickname, gender, birth, death, profession, residence, species string
	showMiddle, showNickname, deceased, login                                                           bool
	look                                                                                                *avatar.Spec
}

const (
	puddington    = "Puddington"
	pickletonHome = "Gurkengasse 3, Puddington"
	snodgrassHome = "Gurkengasse 5, Puddington"
)

// toon: cartoon-style look.
func toon(s avatar.Spec) *avatar.Spec {
	s.Style = avatar.StyleCartoon
	if s.Skin == "" {
		s.Skin = skinFair
	}
	return &s
}

var toonPersons = []toonPerson{
	// generation 1
	{key: "barnaby", given: "Barnaby", surname: "Pickleton", nickname: "Opa Barn", gender: "m", birth: "1946-03-02", profession: "Leuchtturmwärter im Ruhestand", residence: "Am Leuchtturm 1, Puddington",
		look: toon(avatar.Spec{Seed: "barnaby", Face: "long", Hair: "bald_sides", HairC: hairWhite, Beard: "full", BeardC: hairWhite, Age: 80, Top: "sweater", TopC: "#2f4f7f", ShirtC: "#e8e4d8", Hat: "beanie", HatC: "#2f4f7f", Mouth: "grin"})},
	{key: "winifred", given: "Winifred", surname: "Pickleton", maiden: "Crumb", gender: "f", birth: "1948-07-19", death: "2021-10-05", profession: "Hutmacherin", residence: "Am Leuchtturm 1, Puddington",
		look: toon(avatar.Spec{Seed: "winifred", Face: "round", Hair: "bun", HairC: hairGrey, Age: 73, Glasses: "round", Top: "dress", TopC: "#9a4a6a", Necklace: "#f4f1e8", Mouth: "smile"})},
	{key: "hilda", given: "Hilda", surname: "Bramble", gender: "f", birth: "1950-01-11", profession: "Imkerin", residence: "Honigweg 9, Puddington",
		look: toon(avatar.Spec{Seed: "hilda", Face: "round", Skin: skinMedium, Hair: "curly_short", HairC: hairWhite, Age: 76, Top: "cardigan", TopC: "#e0a830", ShirtC: "#f4efe0", Mouth: "smile", Blush: true})},
	{key: "cyril", given: "Cyril", surname: "Bramble", gender: "m", birth: "1947-05-30", deceased: true, profession: "Uhrmacher", residence: "Honigweg 9, Puddington",
		look: toon(avatar.Spec{Seed: "cyril", Face: "oval", Skin: skinMedium, Hair: "receding", HairC: hairGrey, Beard: "mustache", BeardC: hairGrey, Glasses: "rect", Age: 70, Top: "suit", TopC: "#5a4a3a", Bow: true, Tie: "#8a2a2a", Mouth: "flat"})},
	// generation 2
	{key: "rupert", given: "Rupert", surname: "Pickleton", gender: "m", birth: "1974-09-14", profession: "Busfahrer (Linie 7)", residence: pickletonHome, login: true,
		look: toon(avatar.Spec{Seed: "rupert", Face: "round", Hair: "messy", HairC: hairBrown, Beard: "stubble", Top: "uniform", TopC: "#3a6a4a", Hat: "cap", HatC: "#3a6a4a", Mouth: "grin", Nose: "big"})},
	{key: "clementine", given: "Clementine", surname: "Pickleton", maiden: "Bramble", nickname: "Clem", gender: "f", birth: "1977-02-08", profession: "Tierärztin", residence: pickletonHome, login: true,
		look: toon(avatar.Spec{Seed: "clementine", Face: "heart", Skin: skinMedium, Hair: "ponytail", HairC: hairAuburn, Top: "labcoat", TopC: "#ffffff", ShirtC: "#7ab8a8", Mouth: "smile", Freck: true})},
	{key: "mortimer", given: "Mortimer", surname: "Pickleton", nickname: "Morty", gender: "m", birth: "1979-11-30", profession: "Erfinder (verkannt)", residence: "Gartenschuppen hinter der Gurkengasse 3, Puddington",
		look: toon(avatar.Spec{Seed: "mortimer", Face: "long", Hair: "afro", HairC: hairBrown, Glasses: "thick", Top: "labcoat", TopC: "#f2f0e8", ShirtC: "#c86a2a", Mouth: "open", Brows: "raised"})},
	{key: "hattie", given: "Hattie", surname: "Fernsby", maiden: "Pickleton", gender: "f", birth: "1976-05-05", profession: "Bäckerin", residence: "Mühlenstraße 12, Puddington", login: true,
		look: toon(avatar.Spec{Seed: "hattie", Face: "round", Hair: "bun", HairC: hairBrown, Top: "blouse", TopC: "#f2e2c8", Hat: "chef", HatC: "#ffffff", Mouth: "grin", Blush: true})},
	{key: "gustav", given: "Gustav", surname: "Fernsby", gender: "m", birth: "1973-08-12", profession: "Postbote", residence: "Mühlenstraße 12, Puddington",
		look: toon(avatar.Spec{Seed: "gustav", Face: "square", Hair: "short", HairC: hairBlonde, Beard: "mustache", BeardC: hairBlonde, Top: "uniform", TopC: "#e0b030", Hat: "cap", HatC: "#2a3a6a", Mouth: "smile"})},
	{key: "daphne", given: "Daphne", surname: "Bramble", gender: "f", birth: "1980-06-21", profession: "Wetterfee beim Lokalradio", residence: "Puddington (Hausboot)",
		look: toon(avatar.Spec{Seed: "daphne", Face: "oval", Skin: skinMedium, Hair: "wavy", HairC: "#6a3a8a", Top: "blouse", TopC: "#4ab0d0", Earrings: "#f2c230", Lips: "#c0406a", Mouth: "grin"})},
	{key: "ignatius", given: "Ignatius", surname: "Wobble", nickname: "Der große Wobblini", showNickname: true, gender: "m", birth: "1978-04-04", profession: "Zauberkünstler", residence: "Kirmesplatz, Puddington",
		look: toon(avatar.Spec{Seed: "ignatius", Face: "long", Hair: "slick", HairC: hairBlack, Beard: "goatee", BeardC: hairBlack, Top: "suit", TopC: "#5a2a6a", Bow: true, Tie: "#e0b030", Mouth: "smirk", Brows: "raised"})},
	// generation 3
	{key: "olive", given: "Olive", surname: "Pickleton", gender: "f", birth: "2012-04-17", profession: "Schülerin (8. Klasse)", residence: pickletonHome,
		look: toon(avatar.Spec{Seed: "olive", Hair: "bangs", HairC: hairAuburn, Glasses: "round", Top: "sweater", TopC: "#7a9a3a", Mouth: "smirk", Freck: true})},
	{key: "wilbur", given: "Wilbur", surname: "Pickleton", gender: "m", birth: "2015-10-03", profession: "Schüler (5. Klasse)", residence: pickletonHome,
		look: toon(avatar.Spec{Seed: "wilbur", Hair: "spiky", HairC: hairBrown, Top: "tshirt", TopC: "#e05a3a", Mouth: "open", Eyes: "big"})},
	{key: "pip", given: "Pip", surname: "Pickleton", gender: "f", birth: "2023-12-24", residence: pickletonHome,
		look: toon(avatar.Spec{Seed: "pip", Face: "round", Hair: "curly_short", HairC: hairAuburn, Top: "tshirt", TopC: "#f2c0d0", Eyes: "big", Baby: true, PacC: "#4a9ad0"})},
	{key: "juniper", given: "Juniper", surname: "Wobble", gender: "f", birth: "2016-03-01", profession: "Schülerin (4. Klasse)", residence: "Puddington (Hausboot)",
		look: toon(avatar.Spec{Seed: "juniper", Skin: skinMedium, Hair: "long", HairC: "#6a3a8a", Top: "dress", TopC: "#f0a030", Mouth: "grin"})},
	{key: "archie", given: "Archie", surname: "Fernsby", gender: "m", birth: "2005-07-08", profession: "Azubi zum Konditor", residence: "Mühlenstraße 12, Puddington",
		look: toon(avatar.Spec{Seed: "archie", Hair: "medium", HairC: hairBlonde, Top: "polo", TopC: "#5a7ab8", Mouth: "smile"})},
	{key: "lottie", given: "Lottie", surname: "Fernsby", gender: "f", birth: "2009-09-09", profession: "Schülerin (11. Klasse)", residence: "Mühlenstraße 12, Puddington",
		look: toon(avatar.Spec{Seed: "lottie", Hair: "long_straight", HairC: hairBlonde, Top: "cardigan", TopC: "#c87aa8", ShirtC: "#f6f2ea", Mouth: "smile"})},
	// village
	{key: "prudence", given: "Prudence", surname: "Prendergast", gender: "f", birth: "1952-12-01", profession: "Inhaberin des Dorfladens „Krümel & Co.“", residence: "Marktplatz 1, Puddington",
		look: toon(avatar.Spec{Seed: "prudence", Face: "heart", Hair: "updo", HairC: hairGrey, Age: 73, Glasses: "cateye", Top: "cardigan", TopC: "#3a7a6a", ShirtC: "#f2efe6", Necklace: "#f4f1e8", Mouth: "smirk"})},
	{key: "ferdinand", given: "Ferdinand", surname: "Gloop", gender: "m", birth: "1969-03-15", profession: "Bürgermeister", residence: "Rathausgasse 2, Puddington",
		look: toon(avatar.Spec{Seed: "ferdinand", Face: "round", Hair: "combover", HairC: hairDark, Top: "suit", TopC: "#2a2a3a", Tie: "#c03030", Necklace: "#e3b341", Mouth: "grin"})},
	{key: "nigel", given: "Nigel", surname: "Snodgrass", gender: "m", birth: "1975-01-20", profession: "Versicherungsvertreter", residence: snodgrassHome,
		look: toon(avatar.Spec{Seed: "nigel", Face: "long", Hair: "side_part", HairC: hairLight, Top: "sweater", TopC: "#c8b46a", ShirtC: "#f2f2f2", Tie: "#3a5a8a", Mouth: "flat", Brows: "angry"})},
	{key: "maureen", given: "Maureen", surname: "Snodgrass", gender: "f", birth: "1976-10-10", profession: "Friseurin", residence: snodgrassHome,
		look: toon(avatar.Spec{Seed: "maureen", Face: "oval", Hair: "poodle", HairC: "#d86a8a", Top: "blouse", TopC: "#6a4aa0", Earrings: "#f2c230", Lips: "#d0406a", Mouth: "grin"})},
	{key: "cedric", given: "Cedric", surname: "Snodgrass", gender: "m", birth: "2012-06-06", profession: "Schüler (8. Klasse)", residence: snodgrassHome,
		look: toon(avatar.Spec{Seed: "cedric", Hair: "side_part", HairC: hairLight, Glasses: "thick", Top: "shirt", TopC: "#e8e8e8", Bow: true, Tie: "#c03030", Mouth: "flat"})},
	{key: "esme", given: "Esmeralda", surname: "Quigley", nickname: "Esme", gender: "f", birth: "1981-08-08", profession: "Lehrerin an der Grundschule Puddington", residence: "Schulweg 4, Puddington",
		look: toon(avatar.Spec{Seed: "esme", Face: "oval", Skin: skinDeep, Hair: "afro", HairC: hairBlack, Glasses: "cateye", Top: "turtleneck", TopC: "#d06a3a", Mouth: "smile"})},
	{key: "bertram", given: "Bertram", surname: "Hobbs", gender: "m", birth: "1960-02-02", profession: "Leiter des Busdepots", residence: puddington,
		look: toon(avatar.Spec{Seed: "bertram", Face: "square", Hair: "flattop", HairC: hairGrey, Age: 66, Beard: "mustache", BeardC: hairGrey, Top: "shirt", TopC: "#d8d0b8", Tie: "#3a6a4a", Mouth: "frown", Brows: "thick"})},
	{key: "doris", given: "Doris", surname: "Twill", gender: "f", birth: "1965-04-04", profession: "Leiterin der Tierklinik Puddington", residence: puddington,
		look: toon(avatar.Spec{Seed: "doris", Face: "round", Hair: "bob", HairC: hairDark, Glasses: "rect", Top: "labcoat", TopC: "#ffffff", ShirtC: "#a8c8e0", Mouth: "smile"})},
	{key: "sammy", given: "Samuel", surname: "Okonjo", nickname: "Sammy", gender: "m", birth: "1974-12-12", profession: "Busfahrer (Linie 3)", residence: puddington,
		look: toon(avatar.Spec{Seed: "sammy", Face: "oval", Skin: skinDeep, Hair: "buzz", HairC: hairBlack, Beard: "chin", BeardC: hairBlack, Top: "uniform", TopC: "#3a6a4a", Mouth: "grin"})},
	// pets (drawn portraits; the tortoise has none)
	{key: "custard", given: "Pudding", species: "Hund", birth: "2019-06-01",
		look: toon(avatar.Spec{Seed: "custard", Animal: "dog", Fur: "#e8c878", FurB: "#a8783a"})},
	{key: "marmalade", given: "Marmelade", species: "Katze", birth: "2017-02-14",
		look: toon(avatar.Spec{Seed: "marmalade", Animal: "cat", Fur: "#e08a3a", FurB: "#f4e2c8"})},
	{key: "reginald", given: "Sir Reginald", species: "Katze", birth: "2004-05-05", deceased: true,
		look: toon(avatar.Spec{Seed: "reginald", Animal: "cat", Fur: "#4a4a50", FurB: "#f2f0ea"})},
	{key: "biscuit", given: "Keks", species: "Hund", birth: "2020-09-20",
		look: toon(avatar.Spec{Seed: "biscuit", Animal: "dog", Fur: "#f4efe4", FurB: "#6a4a2a"})},
	{key: "hector", given: "Hektor", species: "Schildkröte", birth: "1990-01-01"},
}

var toonRelations = func() []demoFamilyRelation {
	m := func(a, b, civil string) demoFamilyRelation {
		return demoFamilyRelation{kind: family.RelPartner, a: a, b: b, married: true, civil: civil}
	}
	rels := []demoFamilyRelation{
		m("barnaby", "winifred", "1971-06-12"),
		m("hilda", "cyril", "1972-09-02"),
		m("rupert", "clementine", "2010-05-22"),
		m("hattie", "gustav", "2003-04-26"),
		{kind: family.RelPartner, a: "daphne", b: "ignatius", married: true, former: true, civil: "2014-07-07"},
		m("nigel", "maureen", "2009-08-15"),
		{kind: family.RelPartner, a: "mortimer", b: "esme"}, // together, unmarried
		{kind: family.RelGodparent, a: "mortimer", b: "wilbur"},
		{kind: family.RelGodparent, a: "daphne", b: "olive"},
		{kind: family.RelOwner, a: "olive", b: "custard"},
		{kind: family.RelOwner, a: "wilbur", b: "custard"},
		{kind: family.RelOwner, a: "clementine", b: "marmalade"},
		{kind: family.RelOwner, a: "barnaby", b: "reginald"},
		{kind: family.RelOwner, a: "mortimer", b: "hector"},
		{kind: family.RelOwner, a: "nigel", b: "biscuit"},
		{kind: family.RelOwner, a: "cedric", b: "biscuit"},
	}
	for _, p := range [][]string{
		{"rupert", "barnaby", "winifred"}, {"hattie", "barnaby", "winifred"}, {"mortimer", "barnaby", "winifred"},
		{"clementine", "hilda", "cyril"}, {"daphne", "hilda", "cyril"},
		{"olive", "rupert", "clementine"}, {"wilbur", "rupert", "clementine"}, {"pip", "rupert", "clementine"},
		{"juniper", "daphne", "ignatius"},
		{"archie", "hattie", "gustav"}, {"lottie", "hattie", "gustav"},
		{"cedric", "nigel", "maureen"},
	} {
		rels = append(rels, demoParents(p[0], p[1:]...)...)
	}
	// social relations: no kinship, only direct edges
	for _, r := range [][3]string{
		// bosses
		{family.RelBoss, "bertram", "rupert"}, {family.RelBoss, "bertram", "sammy"}, {family.RelBoss, "doris", "clementine"},
		{family.RelBoss, "prudence", "lottie"}, {family.RelBoss, "ferdinand", "esme"},
		// colleagues
		{family.RelColleague, "rupert", "sammy"}, {family.RelColleague, "gustav", "prudence"},
		// friends
		{family.RelFriend, "rupert", "sammy"}, {family.RelFriend, "clementine", "maureen"}, {family.RelFriend, "olive", "cedric"},
		{family.RelFriend, "barnaby", "prudence"}, {family.RelFriend, "hilda", "prudence"}, {family.RelFriend, "esme", "daphne"},
		{family.RelFriend, "ignatius", "sammy"}, {family.RelFriend, "mortimer", "ferdinand"}, {family.RelFriend, "wilbur", "juniper"},
		{family.RelFriend, "archie", "lottie"}, {family.RelFriend, "barnaby", "hilda"},
		// neighbours (the hedge feud of the Gurkengasse)
		{family.RelNeighbor, "rupert", "nigel"}, {family.RelNeighbor, "clementine", "maureen"}, {family.RelNeighbor, "olive", "cedric"},
		{family.RelNeighbor, "mortimer", "nigel"},
	} {
		rels = append(rels, demoFamilyRelation{kind: r[0], a: r[1], b: r[2]})
	}
	return rels
}()

// ToonDemoSize: number of family_persons rows of the toon demo.
var ToonDemoSize = len(toonPersons)

// ToonDemoRelations: number of relation rows of the toon demo.
var ToonDemoRelations = len(toonRelations)

// GenerateToonDemo replaces the demo persons of a (family edition) demo tenant with the Pickletons of Puddington:
// deletes the persons with source 'demo' and creates the fixture again (logins for Rupert, Clementine and Hattie
// are reused). Re-runnable. Returns the number of persons.
func GenerateToonDemo(ctx context.Context, d *db.DB, st storage.Store, t store.Tenant) (int, error) {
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
		budget, err := plans.NewObjectBudget(ctx, tx, t)
		if err != nil {
			return err
		}
		now := time.Now()
		for _, p := range toonPersons {
			kind, gender := family.KindPerson, p.gender
			if p.species != "" {
				kind, gender = family.KindPet, family.GenderNeutral
			}
			row := store.FamilyPerson{Kind: kind, GivenName: p.given, MiddleName: p.middle, ShowMiddle: p.showMiddle,
				Nickname: p.nickname, ShowNickname: p.showNickname, Surname: p.surname, MaidenName: p.maiden, Gender: gender, Residence: p.residence,
				Birth: demoPDate(p.birth), Death: demoPDate(p.death), Deceased: p.deceased, Profession: p.profession,
				Species: p.species, Source: store.FamilySourceDemo, ConfirmedAt: &now}
			if p.login {
				email := fmt.Sprintf("%s.%s@%s", lower(asciiFold(p.given)), lower(asciiFold(p.surname)), demoEmailDomain)
				u, err := store.GetUserByEmail(ctx, tx, t.ID, email)
				var uid uuid.UUID
				switch {
				case errors.Is(err, store.ErrNotFound):
					if !budget.Take() {
						return plans.LimitError{Limit: plans.LimitObjects, Max: *plans.Effective(t).Objects}
					}
					if uid, err = store.CreateUser(ctx, tx, t.ID, nil, email, p.given+" "+p.surname, store.RolePlayer); err != nil {
						return err
					}
				case err != nil:
					return err
				default:
					uid = u.ID
				}
				row.UserID = &uid
			} else if !budget.Take() {
				return plans.LimitError{Limit: plans.LimitObjects, Max: *plans.Effective(t).Objects}
			}
			created, err := store.InsertFamilyPerson(ctx, tx, t.ID, row)
			if err != nil {
				return fmt.Errorf("toon person %s: %w", p.key, err)
			}
			ids[p.key] = created.ID
		}
		// validate the fixture against the family rules (parent ages, parent counts, duplicates, pets …)
		var fps []family.Person
		var frs []family.Relation
		for _, p := range toonPersons {
			fps = append(fps, family.Person{ID: ids[p.key], Kind: map[bool]string{true: family.KindPet, false: family.KindPerson}[p.species != ""],
				GivenName: p.given, Gender: p.gender, Birth: demoPDate(p.birth), Death: demoPDate(p.death)})
		}
		for _, r := range toonRelations {
			a, okA := ids[r.a]
			b, okB := ids[r.b]
			if !okA || !okB {
				return fmt.Errorf("toon relation %s %s-%s: unknown person", r.kind, r.a, r.b)
			}
			n := family.Normalize(family.Relation{ID: uuid.New(), Kind: r.kind, A: a, B: b, Married: r.married, CivilDate: demoDate(r.civil)})
			if r.former {
				n.Status = family.StatusFormer
			}
			if _, err := family.New(fps, frs).Validate(n, family.ValidateOpts{}); err != nil {
				return fmt.Errorf("toon relation %s %s-%s: %w", r.kind, r.a, r.b, err)
			}
			frs = append(frs, n)
			if _, err := store.InsertFamilyRelation(ctx, tx, t.ID, store.FamilyRelation{Kind: n.Kind, AID: n.A, BID: n.B,
				Status: n.Status, Married: n.Married, CivilDate: n.CivilDate, ConfirmedAt: &now}); err != nil {
				return fmt.Errorf("toon relation %s %s-%s: %w", r.kind, r.a, r.b, err)
			}
		}
		return store.MarkDemoChildrenComplete(ctx, tx, t.ID) // complete by construction: count questions right away
	})
	if err != nil {
		return 0, err
	}
	for _, key := range oldPhotos {
		_ = storage.DeletePhoto(ctx, st, key)
	}
	photos := 0
	for _, p := range toonPersons {
		if p.look == nil {
			continue
		}
		key, err := putAvatar(ctx, st, t.ID, ids[p.key], *p.look)
		if err != nil {
			slog.Warn("toon demo avatar", "person", p.key, "err", err)
			continue
		}
		if err := d.InTenant(ctx, t.ID, func(tx pgx.Tx) error { return store.SetFamilyPersonPhoto(ctx, tx, ids[p.key], &key) }); err != nil {
			return len(ids), err
		}
		photos++
	}
	slog.Info("toon demo generated", "tenant", t.Slug, "persons", len(ids), "relations", len(toonRelations), "photos", photos)
	return len(ids), nil
}
