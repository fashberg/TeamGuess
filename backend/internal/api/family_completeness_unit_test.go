package api

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/store"
)

// completeTree: Gerda + Gustav (†) → Martina, Uwe; Martina + Peter → Anna (the viewer, with login), Ben;
// Martina + Jens → Carla; Uwe → Udo; Anna's late partner Tom (no children).
type completeTree struct {
	ids     map[string]uuid.UUID
	persons []family.Person
	rels    []family.Relation
}

func newCompleteTree() *completeTree {
	tr := &completeTree{ids: map[string]uuid.UUID{}}
	add := func(key, given, gender string, birth int, dead bool) {
		id := uuid.New()
		tr.ids[key] = id
		b := time.Date(birth, 3, 1, 0, 0, 0, 0, time.UTC)
		p := family.Person{ID: id, Kind: family.KindPerson, GivenName: given, Surname: "Baum", Gender: gender, Birth: family.PDateOf(&b)}
		if dead {
			d := time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)
			p.Death = family.PDateOf(&d)
		}
		tr.persons = append(tr.persons, p)
	}
	add("gerda", "Gerda", "f", 1935, false)
	add("gustav", "Gustav", "m", 1933, true)
	add("martina", "Martina", "f", 1960, false)
	add("uwe", "Uwe", "m", 1962, false)
	add("peter", "Peter", "m", 1958, false)
	add("jens", "Jens", "m", 1961, false)
	add("anna", "Anna", "f", 1985, false)
	add("ben", "Ben", "m", 1988, false)
	add("carla", "Carla", "f", 1995, false)
	add("udo", "Udo", "m", 1990, false)
	add("tom", "Tom", "m", 1984, true)
	uid := uuid.New()
	tr.persons[6].UserID = &uid // Anna
	parent := func(p string, kids ...string) {
		for _, k := range kids {
			tr.rels = append(tr.rels, family.Relation{ID: uuid.New(), Kind: family.RelParent, A: tr.ids[p], B: tr.ids[k]})
		}
	}
	parent("gerda", "martina", "uwe")
	parent("gustav", "martina", "uwe")
	parent("martina", "anna", "ben", "carla")
	parent("peter", "anna", "ben")
	parent("jens", "carla")
	parent("uwe", "udo")
	tr.rels = append(tr.rels, family.Normalize(family.Relation{ID: uuid.New(), Kind: family.RelPartner, A: tr.ids["anna"], B: tr.ids["tom"],
		Status: family.StatusFormer}))
	return tr
}

func (tr *completeTree) mark(who string, kids ...string) family.Mark {
	m := family.Mark{PersonID: tr.ids[who], Aspect: family.AspectChildren, ChildIDs: []uuid.UUID{}}
	for _, k := range kids {
		m.ChildIDs = append(m.ChildIDs, tr.ids[k])
	}
	return m
}

// ctx: the famCtx of viewer `who` (player, unfiltered view).
func (tr *completeTree) ctx(who string, marks ...family.Mark) *famCtx {
	g := family.NewWithMarks(tr.persons, tr.rels, marks)
	c := &famCtx{g: g, now: time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC), user: store.User{Role: store.RolePlayer},
		userID: uuid.New(), rows: map[uuid.UUID]store.FamilyPerson{}}
	c.user.ID = c.userID
	c.me = g.Person(tr.ids[who])
	return c
}

func (c *famCtx) completeTodosNow() []familyTodo { return c.completeTodos(c.g.DistAll(c.me.ID)) }

func TestCompleteTodosRankingAndTexts(t *testing.T) {
	tr := newCompleteTree()
	// nothing confirmed: the viewer's parents first (closest), at most 2, phrased for a child
	ts := tr.ctx("anna").completeTodosNow()
	if len(ts) != completeTodosMax {
		t.Fatalf("expected %d to-dos, got %d", completeTodosMax, len(ts))
	}
	byID := map[uuid.UUID]familyTodo{}
	for _, td := range ts {
		byID[*td.PersonID] = td
		if td.Kind != "complete_children" || td.Pinned || td.Points != familySuggestionPoints || td.Action != "confirm_complete" {
			t.Errorf("to-do fields: %+v", td)
		}
	}
	m, ok := byID[tr.ids["martina"]]
	if !ok || byID[tr.ids["peter"]].PersonID == nil {
		t.Fatalf("parents expected first: %+v", ts)
	}
	if m.Text != "Ist es korrekt, dass deine Mutter Martina außer dir, Ben und Carla keine weiteren Kinder hat – auch nicht aus anderen Beziehungen?" ||
		m.TextEn != "Is it correct that your mother Martina has no other children besides you, Ben and Carla – not even from other relationships?" {
		t.Errorf("child texts: %q / %q", m.Text, m.TextEn)
	}
	if m.Preset["viewer"] != "child" || m.Preset["parentGender"] != "f" || m.Preset["childless"] != false {
		t.Errorf("preset: %v", m.Preset)
	}
	if ids := m.Preset["childIds"].([]uuid.UUID); len(ids) != 3 || ids[0] != tr.ids["anna"] || ids[2] != tr.ids["carla"] {
		t.Errorf("childIds (oldest first): %v", ids)
	}
	if p := byID[tr.ids["peter"]]; p.Text != "Ist es korrekt, dass dein Vater Peter außer dir und Ben keine weiteren Kinder hat – auch nicht aus anderen Beziehungen?" {
		t.Errorf("father text: %q", p.Text)
	}

	// parents confirmed, Gustav's mark stale (Uwe missing) → stale first, then the grandmother (dist 2, "other")
	ts = tr.ctx("anna", tr.mark("martina", "anna", "ben", "carla"), tr.mark("peter", "anna", "ben"), tr.mark("gustav", "martina")).completeTodosNow()
	if len(ts) != 2 || *ts[0].PersonID != tr.ids["gustav"] || *ts[1].PersonID != tr.ids["gerda"] {
		t.Fatalf("stale first, then Gerda: %+v", ts)
	}
	if ts[0].Text != "Sind es jetzt alle Kinder von Gustav Baum: Martina, Uwe?" || ts[0].Preset["stale"] != true {
		t.Errorf("stale text: %q", ts[0].Text)
	}
	if ts[1].Text != "Ist es korrekt, dass Gerda Baum außer Martina und Uwe keine weiteren Kinder hat – auch nicht aus anderen Beziehungen?" ||
		ts[1].TextEn != "Is it correct that Gerda Baum has no other children besides Martina and Uwe – not even from other relationships?" || ts[1].Preset["viewer"] != "other" {
		t.Errorf("other text: %q / %q", ts[1].Text, ts[1].TextEn)
	}

	// everything close confirmed: uncle Uwe (dist 3) is asked only while nobody within 2 of him has a login
	all := []family.Mark{tr.mark("martina", "anna", "ben", "carla"), tr.mark("peter", "anna", "ben"), tr.mark("gustav", "martina", "uwe"),
		tr.mark("gerda", "martina", "uwe"), tr.mark("jens", "carla")}
	has := func(ts []familyTodo, key string) bool {
		for _, td := range ts {
			if *td.PersonID == tr.ids[key] {
				return true
			}
		}
		return false
	}
	ts = tr.ctx("anna", all...).completeTodosNow()
	if !has(ts, "uwe") {
		t.Errorf("Uwe expected (no login near him): %+v", ts)
	}
	// childless adult at dist 0: "Hast du Kinder?" – the deceased childless partner Tom and Ben (dist 2) are never asked
	if !has(ts, "anna") || has(ts, "tom") || has(ts, "ben") {
		t.Errorf("childless rules: %+v", ts)
	}
	for _, td := range ts {
		if *td.PersonID == tr.ids["anna"] && (td.Text != "Hast du Kinder?" || td.Preset["childless"] != true || td.Preset["viewer"] != "self") {
			t.Errorf("self childless: %+v", td)
		}
	}
	udo := uuid.New()
	for i := range tr.persons {
		if tr.persons[i].ID == tr.ids["udo"] {
			tr.persons[i].UserID = &udo
		}
	}
	// Udo's account alone doesn't count: inactive (no app use or game within store.ActiveDays) → the niece is asked
	if ts := tr.ctx("anna", all...).completeTodosNow(); !has(ts, "uwe") {
		t.Errorf("Uwe not asked although his son's login is inactive: %+v", ts)
	}
	// active close relative → the niece (dist 3) is not asked
	c := tr.ctx("anna", all...)
	c.activeUsers = map[uuid.UUID]bool{udo: true}
	if ts := c.completeTodosNow(); has(ts, "uwe") {
		t.Errorf("Uwe asked although his son actively plays: %+v", ts)
	}
	// a pending claim doesn't count either
	for i := range tr.persons {
		if tr.persons[i].ID == tr.ids["udo"] {
			tr.persons[i].ClaimPending = true
		}
	}
	c = tr.ctx("anna", all...)
	c.activeUsers = map[uuid.UUID]bool{udo: true}
	if ts := c.completeTodosNow(); !has(ts, "uwe") {
		t.Errorf("pending claim counted as an active relative: %+v", ts)
	}
	for i := range tr.persons {
		if tr.persons[i].ID == tr.ids["udo"] {
			tr.persons[i].ClaimPending = false
		}
	}
	// Udo himself (dist 1 to Uwe) is asked about his father
	ts = tr.ctx("udo", all...).completeTodosNow()
	if !has(ts, "uwe") || ts[0].Text != "Ist es korrekt, dass dein Vater Uwe außer dir keine weiteren Kinder hat – auch nicht aus anderen Beziehungen?" {
		t.Errorf("Udo about his father: %+v", ts)
	}

	// guests and viewers without a person get none
	c = tr.ctx("anna")
	c.user.Guest = true
	if ts := c.completeTodosNow(); len(ts) != 0 {
		t.Errorf("guest: %+v", ts)
	}
}
