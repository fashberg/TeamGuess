package api

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// "Verstorben" without a date of death: staff (and descendants/nieces/nephews/cousins, see
// TestFamilyDeathDatePermissions), never for oneself; a date of death implies deceased.
func TestFamilyDeceasedFlag(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, player := e.famPlayer(tn, "ann@dec.test")
	modID := e.user(tn, "mod@dec.test", store.RoleModerator)
	mod := e.sessionFor(tn, modID, store.RoleModerator).cookies[0]
	person := func(r mtResp) map[string]any {
		t.Helper()
		p, ok := r.body["person"].(map[string]any)
		if !ok {
			t.Fatalf("no person: %d %v", r.code, r.body)
		}
		return p
	}
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Ann", "surname": "Dahl", "gender": "f", "deceased": true}, player)
	self := famID(t, r, "person")
	if person(r)["deceased"] != false {
		t.Errorf("self marked deceased: %v", person(r))
	}
	// player: flag ignored on create and update (a sister: not a parent, aunt/uncle or cousin of the player)
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Oma", "surname": "Dahl", "birthDate": "1931-01-01", "deceased": true,
		"relation": map[string]any{"kind": "sister", "otherId": self}}, player)
	oma := famID(t, r, "person")
	if person(r)["deceased"] != false {
		t.Errorf("player set deceased on create: %v", person(r))
	}
	if r := e.do("PUT", "/api/family/persons/"+oma, map[string]any{"deceased": true}, player); r.code != 200 || person(r)["deceased"] != false {
		t.Errorf("player set deceased on update: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/family/persons/"+self, map[string]any{"deceased": true}, player); r.code != 200 || person(r)["deceased"] != false {
		t.Errorf("player marked self deceased: %d %v", r.code, r.body)
	}
	// moderator: flag without date
	r = e.do("PUT", "/api/family/persons/"+oma, map[string]any{"deceased": true}, mod)
	if r.code != 200 || person(r)["deceased"] != true || person(r)["deathDate"] != nil {
		t.Fatalf("moderator deceased: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons", nil, player); r.code == 200 {
		for _, it := range r.body["persons"].([]any) {
			row := it.(map[string]any)
			if row["id"] == oma && (row["deceased"] != true || row["deathYear"] != nil) {
				t.Errorf("list row: %v", row)
			}
		}
	}
	// a player's later edit doesn't clear the flag
	if r := e.do("PUT", "/api/family/persons/"+oma, map[string]any{"deceased": false, "residence": "Kiel"}, player); r.code != 200 || person(r)["deceased"] != true {
		t.Errorf("player cleared deceased: %d %v", r.code, r.body)
	}
	// moderator: flag off, then a date of death → deceased anyway
	if r := e.do("PUT", "/api/family/persons/"+oma, map[string]any{"deceased": false}, mod); person(r)["deceased"] != false {
		t.Errorf("moderator cleared: %v", person(r))
	}
	if r := e.do("PUT", "/api/family/persons/"+oma, map[string]any{"deathDate": "2011-02-03"}, mod); person(r)["deceased"] != true || person(r)["deathDate"] != "2011-02-03" {
		t.Errorf("date implies deceased: %v", person(r))
	}
	// moderator on their own person: ignored
	r = e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Mod", "surname": "Dahl", "deceased": true}, mod)
	modSelf := famID(t, r, "person")
	if person(r)["deceased"] != false {
		t.Errorf("moderator self on create: %v", person(r))
	}
	if r := e.do("PUT", "/api/family/persons/"+modSelf, map[string]any{"deceased": true}, mod); r.code != 200 || person(r)["deceased"] != false {
		t.Errorf("moderator self on update: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE tenant_id=$1 AND deceased`, tn.ID); n != 0 {
		t.Errorf("stored flags: %d", n)
	}
}

// Relations are soft-deleted: gone from the graph, the row stays; re-adding restores it without points;
// an admin/moderator delete of a disputed fact still reverts the creator's points.
func TestFamilyRelationSoftDelete(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	annID, ann := e.famPlayer(tn, "ann@soft.test")
	bobID, bob := e.famPlayer(tn, "bob@soft.test")
	_ = annID
	modID := e.user(tn, "mod@soft.test", store.RoleModerator)
	mod := e.sessionFor(tn, modID, store.RoleModerator).cookies[0]
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Ann", "surname": "Sand", "gender": "f"}, ann)
	annP := famID(t, r, "person")
	r = e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Bob", "surname": "Sand", "gender": "m"}, bob)
	bobP := famID(t, r, "person")
	r = e.do("POST", "/api/family/persons", map[string]any{"givenName": "Uwe", "surname": "Sand", "gender": "m",
		"relation": map[string]any{"kind": "father", "otherId": annP}}, ann)
	uwe := famID(t, r, "person")

	// own relation: delete → gone, re-add → 0 points (same row restored)
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "godfather", "personId": uwe, "otherId": bobP}, ann)
	if r.code != 201 || r.body["points"].(float64) != 50 {
		t.Fatalf("godfather: %d %v", r.code, r.body)
	}
	rel := famID(t, r, "relation")
	if r := e.do("DELETE", "/api/family/relations/"+rel, nil, ann); r.code != 200 {
		t.Fatalf("delete: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_relations WHERE id=$1 AND deleted_at IS NOT NULL AND deleted_by IS NOT NULL`, rel); n != 1 {
		t.Errorf("soft-deleted row: %d", n)
	}
	r = e.do("GET", "/api/family/persons/"+bobP, nil, ann)
	if rels := r.body["relations"].([]any); len(rels) != 0 {
		t.Errorf("deleted relation still listed: %v", rels)
	}
	if gp := r.body["relatives"].(map[string]any)["godparents"].([]any); len(gp) != 0 {
		t.Errorf("deleted relation still in the graph: %v", gp)
	}
	if r := e.do("GET", "/api/family/persons/"+bobP+"/kinship/"+uwe, nil, ann); r.body["label"] == "Pate" {
		t.Errorf("kinship via deleted relation: %v", r.body)
	}
	if r := e.do("DELETE", "/api/family/relations/"+rel, nil, ann); r.code != 404 {
		t.Errorf("delete twice: %d", r.code)
	}
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "godfather", "personId": uwe, "otherId": bobP}, ann)
	if r.code != 201 || r.body["points"].(float64) != 0 || r.body["reason"] != "already_rewarded" {
		t.Errorf("re-add: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_relations WHERE kind='godparent' AND b_id=$1 AND deleted_at IS NULL`, bobP); n != 1 {
		t.Errorf("restored rows: %d", n)
	}
	if r := e.do("POST", "/api/family/relations", map[string]any{"kind": "godfather", "personId": uwe, "otherId": bobP}, ann); r.code != 409 || r.body["error"] != "relation_exists" {
		t.Errorf("duplicate after restore: %d %v", r.code, r.body)
	}

	// disputed fact by Bob about Ann, deleted by a moderator → Bob loses the points, re-add pays nothing
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "partner", "personId": bobP, "otherId": annP}, bob)
	if r.code != 201 || r.body["points"].(float64) != 50 {
		t.Fatalf("bob partner: %d %v", r.code, r.body)
	}
	fact := famID(t, r, "relation")
	before := e.count(`SELECT points FROM player_stats WHERE user_id=$1`, bobID)
	if r := e.do("POST", "/api/family/relations/"+fact+"/dispute", nil, ann); r.code != 200 {
		t.Fatalf("dispute: %d %v", r.code, r.body)
	}
	if r := e.do("DELETE", "/api/family/relations/"+fact, nil, mod); r.code != 200 {
		t.Fatalf("moderator delete: %d %v", r.code, r.body)
	}
	if after := e.count(`SELECT points FROM player_stats WHERE user_id=$1`, bobID); after != before-50 {
		t.Errorf("revert: %d → %d", before, after)
	}
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "partner", "personId": bobP, "otherId": annP}, bob)
	if r.code != 201 || r.body["points"].(float64) != 0 {
		t.Errorf("re-add after revert: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/persons/"+annP, nil, bob); len(r.body["relatives"].(map[string]any)["partners"].([]any)) != 1 {
		t.Errorf("restored partner: %v", r.body["relatives"])
	}

	// person deleted (soft) → its relations stay hidden; the final purge removes them for good
	r = e.do("POST", "/api/family/relations", map[string]any{"kind": "godfather", "personId": uwe, "otherId": annP}, ann)
	rel2 := famID(t, r, "relation")
	_ = e.do("DELETE", "/api/family/relations/"+rel2, nil, ann)
	if r := e.do("DELETE", "/api/family/persons/"+uwe, nil, ann); r.code != 200 {
		t.Fatalf("delete person: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE id=$1 AND deleted_at IS NOT NULL`, uwe); n != 1 {
		t.Errorf("person not soft-deleted: %d", n)
	}
	if _, err := e.s.Engine.PurgeDeletedFamilyPerson(context.Background(), tn.ID, uuid.MustParse(uwe)); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM family_relations WHERE a_id=$1 OR b_id=$1`, uwe); n != 0 {
		t.Errorf("relations of a purged person: %d", n)
	}
}
