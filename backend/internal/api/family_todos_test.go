package api

import (
	"fmt"
	"testing"

	"github.com/teamguess/backend/internal/plans"
)

func todoKeys(items []familyTodo) []string {
	out := make([]string, len(items))
	for i, t := range items {
		out[i] = t.Key
	}
	return out
}

// rotateTodos: pinned stay first in their order, the rest is shuffled per seed (stable for the same seed,
// different across seeds), skipped ones go to the back (longest-skipped first).
func TestRotateTodos(t *testing.T) {
	var pool []familyTodo
	pool = append(pool, familyTodo{Kind: "unconfirmed_fact", Key: "pin1", Pinned: true}, familyTodo{Kind: "self_missing_field", Key: "pin2", Pinned: true})
	for i := range 20 {
		pool = append(pool, familyTodo{Kind: "missing_birthday", Key: fmt.Sprintf("k%02d", i), dist: 2})
	}
	a := rotateTodos(pool, "user|2026-10-25", nil)
	if a[0].Key != "pin1" || a[1].Key != "pin2" || len(a) != len(pool) {
		t.Fatalf("pinned first: %v", todoKeys(a))
	}
	if fmt.Sprint(todoKeys(a)) != fmt.Sprint(todoKeys(rotateTodos(pool, "user|2026-10-25", nil))) {
		t.Error("same seed must give the same order")
	}
	// another day: different order of the first visible items (20 items → practically never identical)
	b := rotateTodos(pool, "user|2026-10-26", nil)
	if fmt.Sprint(todoKeys(a[:7])) == fmt.Sprint(todoKeys(b[:7])) {
		t.Errorf("no rotation across days: %v", todoKeys(a[:7]))
	}
	// input untouched
	if pool[2].Key != "k00" {
		t.Error("input modified")
	}
	// skipping the first two visible ones moves them to the very end, the earlier skip last but one
	first, second := a[2].Key, a[3].Key
	c := rotateTodos(pool, "user|2026-10-25", map[string]float64{first: 200, second: 100, "pin1": 50})
	n := len(c)
	if c[0].Key != "pin1" { // pinned ignore skips
		t.Errorf("pinned skipped: %v", todoKeys(c))
	}
	if c[n-2].Key != second || c[n-1].Key != first {
		t.Errorf("skipped not at the back: %v", todoKeys(c))
	}
	if c[2].Key != a[4].Key { // next in line moves up
		t.Errorf("refill: got %s want %s", c[2].Key, a[4].Key)
	}
	// slight preference for to-dos with points / close relatives: a pointed item at distance 0 beats most others
	wins := 0
	for d := range 30 {
		p := append([]familyTodo{{Kind: "invite", Key: "inv", Points: 50, dist: 0}}, pool[2:]...)
		r := rotateTodos(p, fmt.Sprintf("u|%d", d), nil)
		for i, x := range r {
			if x.Key == "inv" && i < len(r)/2 {
				wins++
			}
		}
	}
	if wins < 20 {
		t.Errorf("bias too weak: %d/30 in the first half", wins)
	}
}

// GET /api/family/todos returns keys and the full count; POST …/todos/skip moves a to-do to the back.
func TestFamilyTodoSkip(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	_, anna := e.famPlayer(tn, "anna-skip@fam.test")
	r := e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Anna", "surname": "Skip", "gender": "f"}, anna)
	if r.code != 201 {
		t.Fatalf("self: %d %v", r.code, r.body)
	}
	annaID := famID(t, r, "person")
	for _, g := range []string{"Ida", "Jan", "Kim", "Lou", "Max"} { // children without birthday → several to-dos each
		r := e.do("POST", "/api/family/persons", map[string]any{"givenName": g, "surname": "Skip", "gender": "x",
			"relation": map[string]any{"kind": "child", "otherId": annaID}}, anna)
		if r.code != 201 {
			t.Fatalf("child %s: %d %v", g, r.code, r.body)
		}
	}
	list := func() (int, []map[string]any) {
		r := e.do("GET", "/api/family/todos", nil, anna)
		if r.code != 200 {
			t.Fatalf("todos: %d %v", r.code, r.body)
		}
		var out []map[string]any
		for _, it := range r.body["items"].([]any) {
			out = append(out, it.(map[string]any))
		}
		return int(r.body["count"].(float64)), out
	}
	count, items := list()
	if count != len(items) || count < 6 {
		t.Fatalf("count %d, items %d", count, len(items))
	}
	var first map[string]any
	for _, it := range items {
		if it["key"] == nil || it["key"] == "" {
			t.Fatalf("missing key: %v", it)
		}
		if first == nil && it["pinned"] != true {
			first = it
		}
	}
	if first == nil {
		t.Fatal("no skippable to-do")
	}
	if r := e.do("POST", "/api/family/todos/skip", map[string]any{"key": first["key"]}, anna); r.code != 200 {
		t.Fatalf("skip: %d %v", r.code, r.body)
	}
	count2, items2 := list()
	if count2 != count || items2[len(items2)-1]["key"] != first["key"] {
		t.Errorf("skipped to-do not last: count %d→%d, last %v", count, count2, items2[len(items2)-1]["key"])
	}
	if r := e.do("POST", "/api/family/todos/skip", map[string]any{"key": ""}, anna); r.code != 400 {
		t.Errorf("empty key: %d", r.code)
	}
}
