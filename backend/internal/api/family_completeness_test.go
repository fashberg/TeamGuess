package api

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/family"
	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// "Sind das alle Kinder?": person page block, PUT/DELETE …/complete, 409 changed, authorization, points once, the
// complete_children to-do and stale marks.
func TestFamilyCompleteChildren(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, anna := e.famPlayer(tn, "anna-cc@fam.test")
	_, bob := e.famPlayer(tn, "bob-cc@fam.test")
	_, carl := e.famPlayer(tn, "carl-cc@fam.test")

	annaID := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Voll", "gender": "f",
		"birthDate": "1960-01-02"}, anna), "person")
	child := func(given, birth string) string {
		r := e.do("POST", "/api/family/persons", map[string]any{"givenName": given, "surname": "Voll", "gender": "m", "birthDate": birth,
			"relation": map[string]any{"kind": "child", "otherId": annaID}}, anna)
		if r.code != 201 {
			t.Fatalf("child %s: %d %v", given, r.code, r.body)
		}
		return famID(t, r, "person")
	}
	carla := child("Carla", "1988-03-04")
	ben := child("Ben", "1985-05-06")
	get := func(id string) map[string]any {
		t.Helper()
		r := e.do("GET", "/api/family/persons/"+id, nil, anna)
		if r.code != 200 {
			t.Fatalf("person: %d %v", r.code, r.body)
		}
		c, ok := r.body["completeness"].(map[string]any)
		if !ok {
			return nil
		}
		return c["children"].(map[string]any)
	}
	st := get(annaID)
	if st["complete"] != false || st["stale"] != false || st["implicit"] != false || st["canSet"] != true || st["canUndo"] != false ||
		len(st["childIds"].([]any)) != 2 || st["by"] != nil || st["at"] != nil {
		t.Fatalf("initial status: %v", st)
	}

	// to-do for Anna herself: "Sind das alle deine Kinder: Ben, Carla?" (oldest first)
	td := famTodo(t, e, anna, "complete_children", annaID)
	if td == nil {
		t.Fatal("complete_children to-do missing")
	}
	pre := td["preset"].(map[string]any)
	if td["text"] != "Sind das alle deine Kinder: Ben, Carla?" || td["textEn"] != "Are these all your children: Ben, Carla?" ||
		td["action"] != "confirm_complete" || td["points"] != float64(25) || td["pinned"] == true || pre["viewer"] != "self" ||
		pre["stale"] != false || pre["childless"] != false || pre["parentGender"] != "f" || len(pre["children"].([]any)) != 2 {
		t.Fatalf("to-do: %v", td)
	}
	if fmt.Sprint(pre["childIds"]) != fmt.Sprint([]any{ben, carla}) {
		t.Errorf("childIds order: %v", pre["childIds"])
	}

	// validation and 409 changed
	if r := e.do("PUT", "/api/family/persons/"+annaID+"/complete", map[string]any{"aspect": "bogus", "childIds": []string{ben, carla}}, bob); r.code != 400 {
		t.Errorf("bogus aspect: %d", r.code)
	}
	if r := e.do("PUT", "/api/family/persons/"+annaID+"/complete", map[string]any{"aspect": "children", "childIds": []string{ben}}, bob); r.code != 409 || r.body["error"] != "changed" {
		t.Errorf("changed: %d %v", r.code, r.body)
	}
	// guests may not confirm
	guest := e.user(tn, "guest-cc@guest.invalid", store.RolePlayer)
	_, _ = e.s.DB.Sys.Exec(context.Background(), `UPDATE users SET guest=true WHERE id=$1`, guest)
	gc := e.sessionFor(tn, guest, store.RolePlayer).cookies
	if r := e.do("PUT", "/api/family/persons/"+annaID+"/complete", map[string]any{"aspect": "children", "childIds": []string{ben, carla}}, gc...); r.code != 403 {
		t.Errorf("guest: %d %v", r.code, r.body)
	}
	if r := e.do("GET", "/api/family/todos", nil, gc...); r.code == 200 && r.body["items"] != nil && len(r.body["items"].([]any)) != 0 {
		t.Errorf("guest to-dos: %v", r.body["items"])
	}

	// Bob confirms (order doesn't matter) → +25
	r := e.do("PUT", "/api/family/persons/"+annaID+"/complete", map[string]any{"aspect": "children", "childIds": []string{carla, ben}}, bob)
	if r.code != 200 || r.body["points"] != float64(25) {
		t.Fatalf("confirm: %d %v", r.code, r.body)
	}
	st = get(annaID)
	if st["complete"] != true || st["stale"] != false || st["canSet"] != false || st["by"] == nil || st["at"] == nil || st["canUndo"] != true {
		t.Fatalf("after confirm (Anna = the person may undo): %v", st)
	}
	if famTodo(t, e, anna, "complete_children", annaID) != nil {
		t.Error("to-do still shown after the confirmation")
	}
	// Carl may not undo (not admin, the person, a guardian or the setter)
	if r := e.do("DELETE", "/api/family/persons/"+annaID+"/complete?aspect=children", nil, carl); r.code != 403 {
		t.Errorf("carl undo: %d %v", r.code, r.body)
	}
	if r := e.do("DELETE", "/api/family/persons/"+annaID+"/complete", nil, bob); r.code != 400 {
		t.Errorf("undo without aspect: %d", r.code)
	}
	// the setter undoes; confirming again pays nothing (once per person)
	if r := e.do("DELETE", "/api/family/persons/"+annaID+"/complete?aspect=children", nil, bob); r.code != 204 {
		t.Fatalf("undo: %d %v", r.code, r.body)
	}
	if r := e.do("DELETE", "/api/family/persons/"+annaID+"/complete?aspect=children", nil, bob); r.code != 404 {
		t.Errorf("undo twice: %d", r.code)
	}
	if get(annaID)["complete"] != false {
		t.Error("still complete after undo")
	}
	r = e.do("PUT", "/api/family/persons/"+annaID+"/complete", map[string]any{"aspect": "children", "childIds": []string{carla, ben}}, carl)
	if r.code != 200 || r.body["points"] != float64(0) || r.body["reason"] != "already_rewarded" {
		t.Fatalf("second confirmation: %d %v", r.code, r.body)
	}

	// a new child makes the mark stale → the to-do is back as "Sind es jetzt alle …?"
	dora := child("Dora", "1990-07-08")
	st = get(annaID)
	if st["complete"] != false || st["stale"] != true || st["canSet"] != true || len(st["childIds"].([]any)) != 3 {
		t.Fatalf("stale: %v", st)
	}
	td = famTodo(t, e, anna, "complete_children", annaID)
	if td == nil || td["text"] != "Sind es jetzt alle deine Kinder: Ben, Carla, Dora?" || td["preset"].(map[string]any)["stale"] != true {
		t.Fatalf("stale to-do: %v", td)
	}
	if r := e.do("PUT", "/api/family/persons/"+annaID+"/complete", map[string]any{"aspect": "children", "childIds": []string{carla, ben, dora}}, anna); r.code != 200 {
		t.Fatalf("re-confirm: %d %v", r.code, r.body)
	}
	if get(annaID)["complete"] != true {
		t.Error("not complete after re-confirmation")
	}

	// the children (adults, no own children recorded) – no completeness to-do for Carl (not related) …
	if td := famTodo(t, e, carl, "complete_children", ""); td != nil {
		t.Errorf("unrelated viewer got a to-do: %v", td)
	}
	// … and pets have no completeness block
	pet := famID(t, e.do("POST", "/api/family/persons", map[string]any{"kind": "pet", "givenName": "Bello", "species": "Hund",
		"relation": map[string]any{"kind": "pet", "otherId": annaID}}, anna), "person")
	if get(pet) != nil {
		t.Error("pet with completeness")
	}
	if r := e.do("PUT", "/api/family/persons/"+pet+"/complete", map[string]any{"aspect": "children", "childIds": []string{}}, anna); r.code != 400 {
		t.Errorf("pet complete: %d", r.code)
	}

	// the mark is stored with the snapshot; deleting a person removes it from snapshots
	var n int
	_ = e.s.DB.Sys.QueryRow(context.Background(), `SELECT cardinality(child_ids) FROM family_completeness WHERE person_id=$1`, annaID).Scan(&n)
	if n != 3 {
		t.Errorf("snapshot size %d", n)
	}
}

// Merging duplicates rewrites the snapshots (array_replace, deduplicated) and moves the duplicate's own mark;
// deleting a person removes its mark and its id from all snapshots.
func TestFamilyCompletenessMergeAndPurge(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	ctx := context.Background()
	err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
		mk := func(given string) uuid.UUID {
			p, err := store.InsertFamilyPerson(ctx, tx, tn.ID, store.FamilyPerson{Kind: family.KindPerson, GivenName: given, Surname: "Merge"})
			if err != nil {
				t.Fatal(err)
			}
			return p.ID
		}
		parent, dup, into, other := mk("Parent"), mk("Dup"), mk("Into"), mk("Other")
		if err := store.SetFamilyMark(ctx, tx, tn.ID, parent, family.AspectChildren, []uuid.UUID{dup, into, other}, nil); err != nil {
			return err
		}
		if err := store.SetFamilyMark(ctx, tx, tn.ID, dup, family.AspectChildren, nil, nil); err != nil {
			return err
		}
		if err := store.RepointFamilyRelations(ctx, tx, dup, into); err != nil {
			return err
		}
		marks, err := store.ListFamilyMarks(ctx, tx)
		if err != nil {
			return err
		}
		got := map[uuid.UUID][]uuid.UUID{}
		for _, m := range marks {
			got[m.PersonID] = m.ChildIDs
		}
		if len(got[parent]) != 2 || !sameIDs(got[parent], []uuid.UUID{into, other}) {
			t.Errorf("snapshot after merge: %v", got[parent])
		}
		if _, ok := got[into]; !ok || len(marks) != 2 {
			t.Errorf("duplicate's mark not moved: %v", got)
		}
		if _, err := store.DeleteFamilyPerson(ctx, tx, other); err != nil {
			return err
		}
		if _, err := store.DeleteFamilyPerson(ctx, tx, into); err != nil {
			return err
		}
		marks, err = store.ListFamilyMarks(ctx, tx)
		if err != nil {
			return err
		}
		if len(marks) != 1 || marks[0].PersonID != parent || len(marks[0].ChildIDs) != 0 {
			t.Errorf("after purge: %+v", marks)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// store.RecentlyActiveUsers: recent app use or a recent game counts, an unused account or a guest doesn't.
func TestRecentlyActiveUsers(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	ctx := context.Background()
	active := e.user(tn, "active-ra@fam.test", store.RolePlayer)
	player := e.user(tn, "player-ra@fam.test", store.RolePlayer)
	stale := e.user(tn, "stale-ra@fam.test", store.RolePlayer)
	unused := e.user(tn, "unused-ra@fam.test", store.RolePlayer)
	guest := e.user(tn, "guest-ra@guest.invalid", store.RolePlayer)
	ex := func(sql string, args ...any) {
		if _, err := e.s.DB.Sys.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	ex(`UPDATE users SET last_active_at=NULL WHERE tenant_id=$1`, tn.ID)
	ex(`UPDATE users SET last_active_at=now() - interval '2 days' WHERE id=$1`, active)
	ex(`UPDATE users SET last_active_at=now() - interval '90 days' WHERE id=$1`, stale)
	ex(`UPDATE users SET guest=true, last_active_at=now() WHERE id=$1`, guest)
	ex(`INSERT INTO player_stats (user_id, tenant_id, last_played_date) VALUES ($1, $2, current_date - 3)
		ON CONFLICT (user_id) DO UPDATE SET last_played_date = EXCLUDED.last_played_date`, player, tn.ID)
	var got map[uuid.UUID]bool
	if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) (err error) {
		got, err = store.RecentlyActiveUsers(ctx, tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !got[active] || !got[player] || got[stale] || got[unused] || got[guest] {
		t.Errorf("active users: %v (active %v player %v stale %v unused %v guest %v)", got, got[active], got[player], got[stale], got[unused], got[guest])
	}
}
