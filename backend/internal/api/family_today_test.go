package api

import (
	"context"
	"testing"
	"time"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// TestFamilyToday: birthdays, weddings and days of death on the tenant's current date – own events first, no
// divorced couples, no deceased birthdays, no private birth dates and nobody outside the visibility radius.
func TestFamilyToday(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-today@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	_, cp := e.famPlayer(tn, "pia-today@fam.test")
	now := time.Now().In(tn.Location())
	ago := func(years int) string { return now.AddDate(-years, 0, 0).Format("2006-01-02") } // multiples of 4: Feb 29 safe
	pia := famID(t, e.do("POST", "/api/family/persons", map[string]any{"self": true, "givenName": "Pia", "surname": "Heute",
		"gender": "f", "birthDate": ago(36)}, cp), "person")
	add := func(body map[string]any) string {
		t.Helper()
		if body["surname"] == nil {
			body["surname"] = "Heute"
		}
		return famID(t, e.do("POST", "/api/admin/family/persons", body, cadm), "person")
	}
	rel := func(kind, other string, extra map[string]any) map[string]any {
		m := map[string]any{"kind": kind, "otherId": other}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	// husband: wedding today 8 years ago (self)
	add(map[string]any{"givenName": "Max", "gender": "m", "relation": rel("married", pia, map[string]any{"civilDate": ago(8)})})
	// mother: died today 12 years ago, born today (deceased: no birthday)
	mom := add(map[string]any{"givenName": "Hilde", "gender": "f", "birthDate": ago(80), "deathDate": ago(12),
		"relation": rel("mother", pia, nil)})
	// father: civil and church wedding with Hilde today 40 years ago → one wedding event; birthday today (64)
	add(map[string]any{"givenName": "Guenter", "gender": "m", "birthDate": ago(64), "relation": rel("father", pia, nil)})
	dad := ""
	for _, p := range e.do("GET", "/api/family/persons", nil, cp).body["persons"].([]any) {
		if p.(map[string]any)["givenName"] == "Guenter" {
			dad = p.(map[string]any)["id"].(string)
		}
	}
	if r := e.do("POST", "/api/admin/family/relations", map[string]any{"kind": "married", "personId": mom, "otherId": dad,
		"civilDate": ago(40), "churchDate": ago(40)}, cadm); r.code != 201 {
		t.Fatalf("parents' marriage: %d %v", r.code, r.body)
	}
	// brother divorced from Eva: their wedding day must not appear
	tom := add(map[string]any{"givenName": "Tom", "gender": "m", "relation": rel("brother", pia, nil)})
	add(map[string]any{"givenName": "Eva", "surname": "Ex", "gender": "f", "relation": rel("ex_spouse", tom, map[string]any{"civilDate": ago(4)})})
	// aunt with a private birth date today
	add(map[string]any{"givenName": "Clara", "gender": "f", "birthDate": ago(60), "privateFields": []string{"birth_date"},
		"relation": rel("sister", mom, nil)})
	// stranger with a birthday today, hidden by the visibility filter
	add(map[string]any{"givenName": "Fremd", "surname": "Weit", "gender": "m", "birthDate": ago(24)})
	if _, err := e.s.DB.Sys.Exec(context.Background(), `UPDATE tenants SET settings = settings || '{"familyVisibility":{"enabled":true,"default":5,"max":7}}'::jsonb
		WHERE id=$1`, tn.ID); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateTenant(tn.ID)

	r := e.do("GET", "/api/family/today", nil, cp)
	if r.code != 200 || r.body["date"] != now.Format("2006-01-02") {
		t.Fatalf("today: %d %v", r.code, r.body)
	}
	type ev struct {
		kind, names string
		years       float64
		self        bool
	}
	var got []ev
	for _, x := range r.body["events"].([]any) {
		m := x.(map[string]any)
		names := ""
		for i, p := range m["persons"].([]any) {
			if i > 0 {
				names += "+"
			}
			names += p.(map[string]any)["name"].(string)
		}
		got = append(got, ev{m["kind"].(string), names, m["years"].(float64), m["self"].(bool)})
	}
	want := []ev{
		{"birthday", "Pia Heute", 36, true},
		{"wedding", "Max Heute+Pia Heute", 8, true},
		{"birthday", "Guenter Heute", 64, false},
		{"wedding", "Guenter Heute+Hilde Heute", 40, false},
		{"death", "Hilde Heute", 12, false},
	}
	if len(got) != len(want) {
		t.Fatalf("events: %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d: %v, want %v", i, got[i], want[i])
		}
	}

	// day of death: age at death and the age she would be today, plus her gender for "sie wäre …"
	death := r.body["events"].([]any)[4].(map[string]any)
	if death["ageAtDeath"] != 68.0 || death["ageToday"] != 80.0 || death["persons"].([]any)[0].(map[string]any)["gender"] != "f" {
		t.Errorf("death event: %v", death)
	}

	// the admin (no own person, unfiltered) sees the private birthday and the stranger too
	r = e.do("GET", "/api/family/today", nil, cadm)
	n := 0
	for _, x := range r.body["events"].([]any) {
		if x.(map[string]any)["kind"] == "birthday" {
			n++
		}
	}
	if n != 4 {
		t.Errorf("admin birthdays: %d, want 4 (%v)", n, r.body["events"])
	}
}
