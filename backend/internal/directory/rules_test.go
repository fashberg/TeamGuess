package directory

import "testing"

func cand(loc, dept string, groups ...string) Candidate {
	return Candidate{Location: loc, Department: dept, Groups: groups, Email: "x@corp.com",
		GivenName: "Anna", Surname: "Muster", Enabled: true, Licensed: true}
}

func TestDefaultResourceFilters(t *testing.T) {
	rs := Default()
	room := Candidate{DisplayName: "Meeting Room | 509", Enabled: false, Licensed: false}
	if ok, why := rs.Evaluate(room); ok || why != "disabled" {
		t.Fatalf("room: %v %q", ok, why)
	}
	wlan := Candidate{DisplayName: "WLAN Gäste", Enabled: true, Licensed: false}
	if ok, why := rs.Evaluate(wlan); ok || why != "unlicensed" {
		t.Fatalf("wlan: %v %q", ok, why)
	}
	shared := Candidate{DisplayName: "Buchhaltung", Enabled: true, Licensed: true}
	if ok, why := rs.Evaluate(shared); ok || why != "no_name" {
		t.Fatalf("shared: %v %q", ok, why)
	}
	if ok, _ := rs.Evaluate(cand("München", "IT")); !ok {
		t.Fatal("real person filtered")
	}
	rs.IncludeDisabled, rs.IncludeUnlicensed, rs.IncludeWithoutName = true, true, true
	if ok, _ := rs.Evaluate(room); !ok {
		t.Fatal("filters should be switchable off")
	}
}

func TestAllWithExclude(t *testing.T) {
	rs := Rules{Mode: "all", Exclude: []Rule{{Name: "extern", Conditions: []Condition{{Field: FieldGroup, Op: OpStartsWith, Values: []string{"EXT-"}}}}}}
	if ok, _ := rs.Evaluate(cand("München", "IT")); !ok {
		t.Fatal("should include by default")
	}
	if ok, why := rs.Evaluate(cand("München", "IT", "ext-partner")); ok || why != "excluded:extern" {
		t.Fatalf("prefix exclude (case-insensitive) failed: %v %q", ok, why)
	}
}

func TestLocationOrAndDepartment(t *testing.T) {
	// location München OR Zürich AND department Vertrieb
	rs := Rules{Mode: "rules", Include: []Rule{{Conditions: []Condition{
		{Field: FieldLocation, Op: OpEquals, Values: []string{"München", "Zürich"}},
		{Field: FieldDepartment, Op: OpEquals, Values: []string{"Vertrieb"}},
	}}}}
	cases := []struct {
		c    Candidate
		want bool
	}{
		{cand("München", "Vertrieb"), true},
		{cand("zürich", "vertrieb"), true},
		{cand("Berlin", "Vertrieb"), false},
		{cand("München", "IT"), false},
	}
	for _, tc := range cases {
		if got, _ := rs.Evaluate(tc.c); got != tc.want {
			t.Errorf("%+v: got %v want %v", tc.c, got, tc.want)
		}
	}
}

func TestGroupsAndMultipleRules(t *testing.T) {
	rs := Rules{Mode: "rules", Include: []Rule{
		{Conditions: []Condition{{Field: FieldGroup, Op: OpEquals, Values: []string{"TeamGuess-Players"}}}},
		{Conditions: []Condition{{Field: FieldGroup, Op: OpStartsWith, Values: []string{"Team-"}}}},
	}}
	if ok, _ := rs.Evaluate(cand("", "", "teamguess-players")); !ok {
		t.Error("exact group")
	}
	if ok, _ := rs.Evaluate(cand("", "", "Team-Sales")); !ok {
		t.Error("prefix group")
	}
	if ok, why := rs.Evaluate(cand("", "", "Other")); ok || why != "not_included" {
		t.Error("no match")
	}
	exact, prefixes := rs.GroupFilters()
	if len(exact) != 1 || len(prefixes) != 1 {
		t.Errorf("group filters %v %v", exact, prefixes)
	}
}

func TestNameFieldAndEndsWith(t *testing.T) {
	ext := Candidate{DisplayName: "Max Muster (extern)", Email: "max@partner.de", GivenName: "Max", Surname: "Muster", Enabled: true, Licensed: true}
	own := Candidate{DisplayName: "Anna Beispiel", Email: "anna@acme.example", GivenName: "Anna", Surname: "Beispiel", Enabled: true, Licensed: true}
	rs := Rules{Mode: "all", Exclude: []Rule{{Name: "extern", Conditions: []Condition{{Field: FieldName, Op: OpEndsWith, Values: []string{"(EXTERN)"}}}}}}
	if ok, why := rs.Evaluate(ext); ok || why != "excluded:extern" {
		t.Fatalf("name endsWith: %v %q", ok, why)
	}
	if ok, _ := rs.Evaluate(own); !ok {
		t.Fatal("own employee filtered")
	}
	only := Rules{Mode: "rules", Include: []Rule{{Conditions: []Condition{{Field: FieldEmail, Op: OpEndsWith, Values: []string{"@acme.example"}}}}}}
	if ok, _ := only.Evaluate(own); !ok {
		t.Fatal("email endsWith should include")
	}
	if ok, _ := only.Evaluate(ext); ok {
		t.Fatal("email endsWith should exclude partner")
	}
	if ok, _ := (Rules{Mode: "rules", Include: []Rule{{Conditions: []Condition{{Field: FieldName, Op: OpContains, Values: []string{"beisp"}}}}}}).Evaluate(own); !ok {
		t.Fatal("name contains")
	}
}

func TestNegateAndEmptyRule(t *testing.T) {
	rs := Rules{Mode: "rules", Include: []Rule{{Conditions: []Condition{{Field: FieldLocation, Op: OpEquals, Values: []string{"Remote"}, Negate: true}}}, {}}}
	if ok, _ := rs.Evaluate(cand("München", "")); !ok {
		t.Error("negate")
	}
	if ok, _ := rs.Evaluate(cand("Remote", "")); ok {
		t.Error("negate excludes")
	}
}

func TestDepartmentRuleWithSeparator(t *testing.T) {
	rule := func(op Op, v string, negate bool) Rules {
		return Rules{Mode: "rules", Include: []Rule{{Conditions: []Condition{{Field: FieldDepartment, Op: op, Values: []string{v}, Negate: negate}}}}}
	}
	multi := cand("", "Vertrieb; Marketing Online")
	cases := []struct {
		rs   Rules
		sep  string
		want bool
		desc string
	}{
		{rule(OpEquals, "Marketing Online", false), "", false, "ohne Trennzeichen nur Rohwert"},
		{rule(OpEquals, "marketing online", false), ";", true, "equals auf zweitem Teil"},
		{rule(OpEquals, "Vertrieb", false), ";", true, "equals auf primärem Teil"},
		{rule(OpStartsWith, "Market", false), ";", true, "startsWith auf Teil"},
		{rule(OpEndsWith, "trieb", false), ";", true, "endsWith auf Teil (Rohwert endet anders)"},
		{rule(OpContains, "ting On", false), ";", true, "contains"},
		{rule(OpEquals, "Vertrieb; Marketing Online", false), ";", true, "Rohwert passt weiterhin"},
		{rule(OpEquals, "Vertrieb; Marketing Online", false), "", true, "Rohwert ohne Trennzeichen"},
		{rule(OpEquals, "IT", false), ";", false, "kein Teil passt"},
		{rule(OpEquals, "Marketing Online", false), "/", false, "anderes Trennzeichen teilt nicht"},
		{rule(OpEquals, "Marketing Online", true), ";", false, "ist nicht: ein Teil passt → ausgeschlossen"},
		{rule(OpEquals, "IT", true), ";", true, "ist nicht: kein Teil passt"},
	}
	for _, tc := range cases {
		if got, _ := tc.rs.WithSeparator(tc.sep).Evaluate(multi); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.desc, got, tc.want)
		}
	}
	// exclude rules likewise
	ex := Rules{Mode: "all", Exclude: []Rule{{Name: "mkt", Conditions: []Condition{{Field: FieldDepartment, Op: OpEquals, Values: []string{"Marketing Online"}}}}}}
	if ok, why := ex.WithSeparator(";").Evaluate(multi); ok || why != "excluded:mkt" {
		t.Errorf("exclude auf Teil: %v %q", ok, why)
	}
	if ok, _ := ex.Evaluate(multi); !ok {
		t.Error("exclude ohne Trennzeichen darf nicht greifen")
	}
}
