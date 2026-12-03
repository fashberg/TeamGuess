package api

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Family audit log: field changes are recorded with old/new and actor, a relation lands on both persons, a merge
// moves the history to the kept person, a purge deletes it; the endpoint is for tenant admins only.
func TestFamilyAudit(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	anna, ca := e.famPlayer(tn, "anna-audit@fam.test")
	modID := e.user(tn, "mod-audit@fam.test", store.RoleModerator)
	cm := e.sessionFor(tn, modID, store.RoleModerator).cookies[0]
	adminID := e.user(tn, "admin-audit@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]

	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Audit", "gender": "f"}, ca)
	if r.code != 201 {
		t.Fatalf("anna self: %d %v", r.code, r.body)
	}
	annaP := famID(t, r, "person")
	if r := e.do("PUT", "/api/family/persons/"+annaP, map[string]any{"residence": "Kassel", "birthDate": "1980-05-04"}, ca); r.code != 200 {
		t.Fatalf("update: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/family/persons/"+annaP, map[string]any{"residence": "Berlin"}, cadm); r.code != 200 {
		t.Fatalf("admin update: %d %v", r.code, r.body)
	}

	audit := func(id string) []map[string]any {
		t.Helper()
		r := e.do("GET", "/api/admin/family/persons/"+id+"/audit", nil, cadm)
		if r.code != 200 {
			t.Fatalf("audit: %d %v", r.code, r.body)
		}
		var out []map[string]any
		for _, x := range r.body["entries"].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out
	}
	find := func(list []map[string]any, action, field string) []map[string]any {
		var out []map[string]any
		for _, x := range list {
			if x["action"] == action && (field == "" || x["field"] == field) {
				out = append(out, x)
			}
		}
		return out
	}

	list := audit(annaP)
	if c := find(list, "person_created", ""); len(c) != 1 || c[0]["source"] != "app" ||
		c[0]["actor"].(map[string]any)["userId"] != anna.String() {
		t.Errorf("created: %v", c)
	}
	res := find(list, "field_changed", "residence")
	if len(res) != 2 {
		t.Fatalf("residence entries: %v", list)
	}
	// newest first: the admin's change
	if res[0]["old"] != "Kassel" || res[0]["new"] != "Berlin" || res[0]["source"] != "admin" ||
		res[0]["actor"].(map[string]any)["userId"] != adminID.String() || res[0]["actor"].(map[string]any)["superAdmin"] != false {
		t.Errorf("admin residence: %v", res[0])
	}
	if res[1]["old"] != nil || res[1]["new"] != "Kassel" || res[1]["source"] != "app" || res[1]["actor"].(map[string]any)["name"] == "" {
		t.Errorf("own residence: %v", res[1])
	}
	if b := find(list, "field_changed", "birthDate"); len(b) != 1 || b[0]["old"] != nil || b[0]["new"] != "1980-05-04" {
		t.Errorf("birthDate: %v", b)
	}

	// relation: recorded on both persons with the role of each side
	r = e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Klaus", "surname": "Audit", "gender": "m"}, cadm)
	klausP := famID(t, r, "person")
	if r := e.do("POST", "/api/admin/family/relations", map[string]any{"kind": "father", "personId": klausP, "otherId": annaP}, cadm); r.code != 201 && r.code != 200 {
		t.Fatalf("relation: %d %v", r.code, r.body)
	}
	ra, rk := find(audit(annaP), "relation_added", ""), find(audit(klausP), "relation_added", "")
	if len(ra) != 1 || len(rk) != 1 {
		t.Fatalf("relation_added: anna %v klaus %v", ra, rk)
	}
	if ra[0]["new"] != "child" || ra[0]["otherPerson"].(map[string]any)["id"] != klausP || ra[0]["relationId"] == nil {
		t.Errorf("anna side: %v", ra[0])
	}
	if rk[0]["new"] != "parent" || rk[0]["otherPerson"].(map[string]any)["id"] != annaP || rk[0]["relationId"] != ra[0]["relationId"] {
		t.Errorf("klaus side: %v", rk[0])
	}

	// merge: a duplicate's history moves to the kept person
	r = e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Klaus2", "surname": "Audit", "gender": "m",
		"profession": "Bäcker"}, cadm)
	dupP := famID(t, r, "person")
	if r := e.do("POST", "/api/admin/family/persons/"+dupP+"/merge", map[string]any{"into": klausP}, cadm); r.code != 200 {
		t.Fatalf("merge: %d %v", r.code, r.body)
	}
	kl := audit(klausP)
	if m := find(kl, "person_merged", ""); len(m) != 1 || m[0]["otherPerson"].(map[string]any)["id"] != dupP {
		t.Errorf("merged: %v", kl)
	}
	if len(find(kl, "person_created", "")) != 2 || len(find(kl, "field_changed", "profession")) != 1 {
		t.Errorf("merged history: %v", kl)
	}

	// permissions and pagination
	if r := e.do("GET", "/api/admin/family/persons/"+annaP+"/audit", nil, ca); r.code != 403 {
		t.Errorf("player: %d", r.code)
	}
	if r := e.do("GET", "/api/admin/family/persons/"+annaP+"/audit", nil, cm); r.code != 403 {
		t.Errorf("moderator: %d", r.code)
	}
	if r := e.do("GET", "/api/admin/family/persons/00000000-0000-0000-0000-000000000001/audit", nil, cadm); r.code != 404 {
		t.Errorf("unknown person: %d", r.code)
	}
	r = e.do("GET", "/api/admin/family/persons/"+annaP+"/audit?limit=2", nil, cadm)
	if r.code != 200 || len(r.body["entries"].([]any)) != 2 || r.body["hasMore"] != true {
		t.Fatalf("page 1: %d %v", r.code, r.body)
	}
	last := r.body["entries"].([]any)[1].(map[string]any)["at"].(string)
	r = e.do("GET", "/api/admin/family/persons/"+annaP+"/audit?limit=100&before="+last, nil, cadm)
	if r.code != 200 || len(r.body["entries"].([]any)) != len(audit(annaP))-2 || r.body["hasMore"] != false {
		t.Errorf("page 2: %d %v", r.code, r.body)
	}

	// soft delete keeps the history (readable), purge deletes it
	if r := e.do("DELETE", "/api/admin/family/persons/"+klausP, nil, cadm); r.code != 200 {
		t.Fatalf("delete: %d %v", r.code, r.body)
	}
	if d := find(audit(klausP), "person_deleted", ""); len(d) != 1 {
		t.Errorf("deleted entry: %v", d)
	}
	if err := e.s.DB.InTenant(context.Background(), tn.ID, func(tx pgx.Tx) error {
		_, err := store.PurgeDeletedFamilyPerson(context.Background(), tx, uuid.MustParse(klausP))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM family_audit WHERE person_id=$1`, uuid.MustParse(klausP)); n != 0 {
		t.Errorf("purged history: %d rows", n)
	}
	if n := e.count(`SELECT count(*) FROM family_audit WHERE other_person_id=$1`, uuid.MustParse(klausP)); n != 0 {
		t.Errorf("purged references: %d rows", n)
	}
}
