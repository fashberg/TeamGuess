package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/teamguess/backend/internal/plans"
	"github.com/teamguess/backend/internal/store"
)

// TestFamilyPartialDatesAPI: birth/death dates as "YYYY-MM-DD" | "--MM-DD" | "YYYY" round trip with their precision,
// invalid forms are refused, birthYear/deathYear stay null for day/month dates, "" clears.
func TestFamilyPartialDatesAPI(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-partial@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]

	get := func(id string) map[string]any {
		t.Helper()
		r := e.do("GET", "/api/admin/family/persons/"+id, nil, cadm)
		if r.code != 200 {
			t.Fatalf("get: %d %v", r.code, r.body)
		}
		return r.body["person"].(map[string]any)
	}
	check := func(id, birth, bprec, death, dprec string) {
		t.Helper()
		p := get(id)
		str := func(v any) string {
			if v == nil {
				return ""
			}
			return v.(string)
		}
		if str(p["birthDate"]) != birth || str(p["birthPrecision"]) != bprec || str(p["deathDate"]) != death ||
			str(p["deathPrecision"]) != dprec {
			t.Fatalf("person %s: birth %v (%v), death %v (%v); want %q (%s) %q (%s)", id, p["birthDate"], p["birthPrecision"],
				p["deathDate"], p["deathPrecision"], birth, bprec, death, dprec)
		}
	}
	a := famID(t, e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Anna", "surname": "Teil", "gender": "f",
		"birthDate": "--02-29", "deathDate": "2001"}, cadm), "person")
	check(a, "--02-29", "day_month", "2001", "year")
	if p := get(a); p["deceased"] != true {
		t.Fatalf("a year-only death date must mean deceased: %v", p["deceased"])
	}
	b := famID(t, e.do("POST", "/api/admin/family/persons", map[string]any{"givenName": "Bert", "surname": "Teil", "gender": "m",
		"birthDate": "1931", "deathDate": "--11-20"}, cadm), "person")
	check(b, "1931", "year", "--11-20", "day_month")

	// update: year-only → full → day/month → cleared
	for _, c := range []struct{ in, out, prec string }{{"1950-07-01", "1950-07-01", "full"}, {"--07-01", "--07-01", "day_month"}, {"", "", ""}} {
		if r := e.do("PUT", "/api/admin/family/persons/"+b, map[string]any{"birthDate": c.in}, cadm); r.code != 200 {
			t.Fatalf("update %q: %d %v", c.in, r.code, r.body)
		}
		check(b, c.out, c.prec, "--11-20", "day_month")
	}
	for _, bad := range []string{"--02-30", "1931-13-01", "31", "07/01/1950"} {
		if r := e.do("PUT", "/api/admin/family/persons/"+b, map[string]any{"birthDate": bad}, cadm); r.code != 400 {
			t.Errorf("invalid birth date %q accepted: %d", bad, r.code)
		}
	}
	// death before birth: only when certain
	if r := e.do("PUT", "/api/admin/family/persons/"+a, map[string]any{"birthDate": "2001-12-24"}, cadm); r.code != 200 {
		t.Fatalf("same-year year-only death rejected: %d %v", r.code, r.body)
	}
	if r := e.do("PUT", "/api/admin/family/persons/"+a, map[string]any{"birthDate": "2002"}, cadm); r.code != 400 {
		t.Fatalf("death year before the birth year accepted: %d", r.code)
	}

	// list rows: birthYear/deathYear null for day/month dates
	r := e.do("GET", "/api/admin/family/persons", nil, cadm)
	for _, x := range r.body["persons"].([]any) {
		p := x.(map[string]any)
		switch p["id"] {
		case a:
			if p["birthYear"] != 2001.0 || p["deathYear"] != 2001.0 {
				t.Errorf("Anna years: %v %v", p["birthYear"], p["deathYear"])
			}
		case b:
			if p["birthYear"] != nil || p["deathYear"] != nil {
				t.Errorf("Bert years: %v %v", p["birthYear"], p["deathYear"])
			}
		}
	}
}

// TestFamilyTodayPartialDates: a day/month birthday shows up without years, a year-only birthday never; days of
// death need day and month.
func TestFamilyTodayPartialDates(t *testing.T) {
	e := newManualEnv(t)
	tn := e.familyTenant(plans.Basic, false)
	adminID := e.user(tn, "admin-today-partial@fam.test", store.RoleTenantAdmin)
	cadm := e.sessionFor(tn, adminID, store.RoleTenantAdmin).cookies[0]
	now := time.Now().In(tn.Location())
	dm := fmt.Sprintf("--%02d-%02d", int(now.Month()), now.Day())
	if dm == "--02-29" {
		t.Skip("leap day")
	}
	add := func(body map[string]any) {
		t.Helper()
		body["surname"] = "Teil"
		famID(t, e.do("POST", "/api/admin/family/persons", body, cadm), "person")
	}
	add(map[string]any{"givenName": "Dora", "gender": "f", "birthDate": dm})                          // birthday, years unknown
	add(map[string]any{"givenName": "Emil", "gender": "m", "birthDate": fmt.Sprint(now.Year() - 30)}) // year only: never
	add(map[string]any{"givenName": "Fritz", "gender": "m", "birthDate": "1920", "deathDate": dm})    // day of death, no years
	add(map[string]any{"givenName": "Gerda", "gender": "f", "birthDate": "1925",
		"deathDate": now.AddDate(-10, 0, 0).Format("2006-01-02")}) // day of death 10 years ago, ages from Jan 1, 1925

	r := e.do("GET", "/api/family/today", nil, cadm)
	got := map[string]map[string]any{}
	for _, x := range r.body["events"].([]any) {
		m := x.(map[string]any)
		got[m["kind"].(string)+":"+m["persons"].([]any)[0].(map[string]any)["name"].(string)] = m
	}
	if len(got) != 3 {
		t.Fatalf("events: %v", r.body["events"])
	}
	if ev := got["birthday:Dora Teil"]; ev == nil || ev["years"] != nil {
		t.Errorf("day/month birthday: %v", ev)
	}
	if ev := got["death:Fritz Teil"]; ev == nil || ev["years"] != nil || ev["ageAtDeath"] != nil {
		t.Errorf("day/month day of death: %v", ev)
	}
	ev := got["death:Gerda Teil"]
	if ev == nil || ev["years"] != 10.0 {
		t.Fatalf("full day of death: %v", ev)
	}
	death := now.AddDate(-10, 0, 0)
	if want := float64(death.Year() - 1925); ev["ageAtDeath"] != want || ev["ageToday"] != float64(now.Year()-1925) {
		t.Errorf("ages from January 1: %v %v, want %v", ev["ageAtDeath"], ev["ageToday"], want)
	}
}
