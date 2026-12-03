package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/teamguess/backend/internal/plans"
)

// TestFamilySelfCreateWithInviterRelation: an invitee without own person sees the inviter in /me ("Wer bist du?"
// preselects them) and may create the own person together with a relation – validated like AddPersonDialog,
// no points, no moderation of the own person; also with the visibility filter on (the inviter becomes visible via
// the "invited" anchor).
func TestFamilySelfCreateWithInviterRelation(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	ctx := context.Background()
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE tenants SET settings = settings || '{"familyVisibility":{"enabled":true,"default":5,"max":7}}'::jsonb
		WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	stefan, cs := e.famPlayer(tn, "stefan-inv@fam.test")
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Stefan", "surname": "Hartmann",
		"gender": "m", "birthDate": "1960-05-01"}, cs)
	stefanID := famID(t, r, "person")

	invite := func(email string) (string, func(method, path string, body any) mtResp) {
		uid, c := e.famPlayer(tn, email)
		if _, err := e.s.DB.Sys.Exec(ctx, `INSERT INTO referrals (tenant_id, inviter_id, invitee_id, points) VALUES ($1,$2,$3,0)`,
			tn.ID, stefan, uid); err != nil {
			t.Fatal(err)
		}
		return uid.String(), func(method, path string, body any) mtResp { return e.do(method, path, body, c) }
	}

	// /me: inviter while the own person is missing
	_, lena := invite("lena-inv@fam.test")
	fam := lena("GET", "/api/me", nil).body["family"].(map[string]any)
	inv, ok := fam["inviter"].(map[string]any)
	if !ok || inv["personId"] != stefanID || inv["name"] != "Stefan Hartmann" || inv["gender"] != "m" {
		t.Fatalf("/me inviter: %v", fam)
	}
	// the person picker lists the inviter before the own person exists
	if r := lena("GET", "/api/family/persons", nil); !strings.Contains(fmt.Sprint(r.body["persons"]), stefanID) {
		t.Fatalf("persons before the own person: %d %v", r.code, r.body)
	}
	// invalid relation (a mother born after her child): 409 like AddPersonDialog, nothing created
	r = lena("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Lena", "surname": "Hartmann",
		"gender": "f", "birthDate": "1990-01-01", "relation": map[string]any{"kind": "mother", "otherId": stefanID}})
	if r.code != 409 || r.body["error"] != "parent_too_young" {
		t.Fatalf("invalid relation: %d %v", r.code, r.body)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE tenant_id=$1`, tn.ID); n != 1 {
		t.Fatalf("persons after the refused create: %d", n)
	}
	// daughter of the inviter: edge created, no points, own person not moderated
	r = lena("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Lena", "surname": "Hartmann",
		"gender": "f", "birthDate": "1990-01-01", "relation": map[string]any{"kind": "daughter", "otherId": stefanID}})
	if r.code != 201 {
		t.Fatalf("self create with relation: %d %v", r.code, r.body)
	}
	lenaID := famID(t, r, "person")
	if r.body["points"] != float64(0) {
		t.Errorf("points for the own person: %v", r.body["points"])
	}
	if n := e.count(`SELECT count(*) FROM family_relations WHERE tenant_id=$1 AND kind='parent' AND a_id=$2 AND b_id=$3`,
		tn.ID, stefanID, lenaID); n != 1 {
		t.Errorf("parent edge Stefan → Lena: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM family_persons WHERE id=$1 AND NOT mod_pending AND user_id IS NOT NULL`, lenaID); n != 1 {
		t.Errorf("own person moderated or unlinked")
	}
	if fam := lena("GET", "/api/me", nil).body["family"].(map[string]any); fam["inviter"] != nil || fam["personId"] != lenaID {
		t.Errorf("/me after create: %v", fam)
	}
	if r := lena("GET", "/api/family/persons/"+stefanID, nil); r.code != 200 {
		t.Errorf("Lena sees Stefan: %d", r.code)
	}

	// skip: no relation – the own person is created alone
	_, max := invite("max-inv@fam.test")
	r = max("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Max", "surname": "Fremd", "gender": "m"})
	maxID := famID(t, r, "person")
	if n := e.count(`SELECT count(*) FROM family_relations WHERE a_id=$1 OR b_id=$1`, maxID); n != 0 {
		t.Errorf("relations without relation: %d", n)
	}

	// without referral: no inviter; a relation to a person outside the view stays 404
	_, cx := e.famPlayer(tn, "otto-inv@fam.test")
	if fam := e.do("GET", "/api/me", nil, cx).body["family"].(map[string]any); fam["inviter"] != nil {
		t.Errorf("inviter without referral: %v", fam)
	}
	r = e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Otto", "surname": "Fremd", "gender": "m",
		"relation": map[string]any{"kind": "son", "otherId": stefanID}}, cx)
	if r.code != 404 {
		t.Errorf("relation to an invisible person: %d %v", r.code, r.body)
	}
}
