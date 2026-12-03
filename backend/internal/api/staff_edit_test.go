package api

import (
	"context"
	"testing"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// Staff edit an own question with the player's editor: GET …/edit resolves the options from the creator's view (names,
// photos) and names the creator; PUT keeps, replaces or removes the question image and keeps the status.
func TestStaffEditOwnQuestionWithImage(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.familyTenant(plans.Basic, false)
	uid, cp := e.famPlayer(tn, "sina-staffedit@fam.test")
	admin := e.user(tn, "admin-staffedit@fam.test", store.RoleTenantAdmin)
	ca := e.sessionFor(tn, admin, store.RoleTenantAdmin).cookies[0]
	self := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Sina", "surname": "Edit", "gender": "f",
		"birthDate": "1992-03-03"}, cp), "person")
	stefan := famID(t, e.do("POST", "/api/family/persons", map[string]any{"givenName": "Stefan", "surname": "Edit", "gender": "m",
		"birthDate": "1960-05-05", "relation": map[string]any{"kind": "father", "otherId": self}}, cp), "person")
	e.s.Engine.InvalidateDirectory(tn.ID)
	if _, err := e.s.DB.Sys.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id, credits) VALUES ($1,$2,5)
		ON CONFLICT (user_id) DO UPDATE SET credits=5`, uid, tn.ID); err != nil {
		t.Fatal(err)
	}
	img := tn.ID.String() + "/uploads/question.jpg"
	r := e.do("POST", "/api/questions", map[string]any{"category": "personal", "target": "person", "lang": "de",
		"text": "Wer ist schon einmal mit dem Fahrrad über die Alpen gefahren?", "imageKey": img,
		"distractors": []map[string]any{{"mode": "pick", "ref": stefan}, {"mode": "random"}, {"mode": "random"}}}, cp)
	if r.code != 201 {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	id := r.body["id"].(string)
	if _, err := e.s.DB.Sys.Exec(ctx, `UPDATE questions SET status='review' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}

	// the editor data: picked person with name, the creator as the correct answer, the image
	r = e.do("GET", "/api/admin/questions/"+id+"/edit", nil, ca)
	if r.code != 200 || r.body["image"] != img {
		t.Fatalf("edit data: %d %v", r.code, r.body)
	}
	opts := r.body["options"].([]any)
	if len(opts) != 4 || opts[1].(map[string]any)["name"] != "Stefan Edit" || opts[1].(map[string]any)["ref"] != stefan {
		t.Fatalf("options: %v", opts)
	}
	if c := r.body["creator"].(map[string]any); c["name"] != "Sina Edit" {
		t.Fatalf("creator: %v", c)
	}
	// players don't reach it
	if r = e.do("GET", "/api/admin/questions/"+id+"/edit", nil, cp); r.code != 403 {
		t.Fatalf("player: %d", r.code)
	}

	put := func(body map[string]any) mtResp {
		body["textDe"], body["textEn"] = "Wer ist mit dem Fahrrad über die Alpen gefahren?", "Who crossed the Alps by bike?"
		return e.do("PUT", "/api/admin/questions/"+id, body, ca)
	}
	image := func() *string {
		var k *string
		if err := e.s.DB.Sys.QueryRow(ctx, `SELECT image_key FROM questions WHERE id=$1`, id).Scan(&k); err != nil {
			t.Fatal(err)
		}
		return k
	}
	// absent: kept
	if r = put(map[string]any{}); r.code != 200 {
		t.Fatalf("put: %d %v", r.code, r.body)
	}
	if k := image(); k == nil || *k != img {
		t.Fatalf("image not kept: %v", k)
	}
	// foreign key: refused
	if r = put(map[string]any{"imageKey": "other/uploads/x.jpg"}); r.code != 400 {
		t.Fatalf("foreign image: %d %v", r.code, r.body)
	}
	// replaced
	img2 := tn.ID.String() + "/uploads/other.jpg"
	if r = put(map[string]any{"imageKey": img2}); r.code != 200 {
		t.Fatalf("replace: %d %v", r.code, r.body)
	}
	if k := image(); k == nil || *k != img2 {
		t.Fatalf("image not replaced: %v", k)
	}
	// null: removed; the status stays
	if r = put(map[string]any{"imageKey": nil}); r.code != 200 {
		t.Fatalf("remove: %d %v", r.code, r.body)
	}
	if k := image(); k != nil {
		t.Fatalf("image not removed: %v", *k)
	}
	if st := e.str(`SELECT status FROM questions WHERE id=$1`, id); st != "review" {
		t.Fatalf("status changed: %s", st)
	}
}
