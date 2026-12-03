package family

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var gedLineRe = regexp.MustCompile(`^(0|[1-9][0-9]?) (@[A-Za-z0-9_]+@ )?([A-Z_][A-Z0-9_]*)( (.*))?$`)

type gedLine struct {
	level int
	xref  string
	tag   string
	value string
}

// validateGEDCOM checks the structural rules of GEDCOM 5.5.1 lines: syntax, level steps, line length, HEAD/TRLR,
// pointers to existing records, unescaped "@" only in pointers.
func validateGEDCOM(t *testing.T, raw string) []gedLine {
	t.Helper()
	if !strings.HasSuffix(raw, "\r\n") {
		t.Fatalf("missing final CRLF")
	}
	var out []gedLine
	defined, used := map[string]bool{}, map[string]bool{}
	prev := -1
	for i, l := range strings.Split(strings.TrimSuffix(raw, "\r\n"), "\r\n") {
		if len(l)+2 > gedMaxLine {
			t.Errorf("line %d too long (%d): %q", i+1, len(l)+2, l)
		}
		m := gedLineRe.FindStringSubmatch(l)
		if m == nil {
			t.Fatalf("line %d invalid: %q", i+1, l)
		}
		lv := int(m[1][0] - '0')
		if len(m[1]) == 2 {
			lv = lv*10 + int(m[1][1]-'0')
		}
		if lv > prev+1 {
			t.Errorf("line %d: level jumps from %d to %d", i+1, prev, lv)
		}
		prev = lv
		gl := gedLine{level: lv, xref: strings.TrimSpace(m[2]), tag: m[3], value: m[5]}
		if gl.xref != "" {
			if lv != 0 || defined[gl.xref] {
				t.Errorf("line %d: bad/duplicate xref %q", i+1, gl.xref)
			}
			defined[gl.xref] = true
		}
		if regexp.MustCompile(`^@[A-Z0-9]+@$`).MatchString(gl.value) {
			used[gl.value] = true
		} else if strings.Count(gl.value, "@")%2 == 1 || strings.Contains(strings.ReplaceAll(gl.value, "@@", ""), "@") {
			t.Errorf("line %d: unescaped @: %q", i+1, l)
		}
		if gl.tag == "CONC" && strings.HasPrefix(gl.value, " ") {
			t.Errorf("line %d: CONC starts with a space", i+1)
		}
		out = append(out, gl)
	}
	if len(out) < 2 || out[0].tag != "HEAD" || out[len(out)-1].tag != "TRLR" {
		t.Fatalf("HEAD/TRLR missing")
	}
	for x := range used {
		if !defined[x] {
			t.Errorf("pointer %s has no record", x)
		}
	}
	return out
}

// gedRecords: records by xref (lines of the record without the level-0 line).
func gedRecords(lines []gedLine) map[string][]gedLine {
	out := map[string][]gedLine{}
	cur := ""
	for _, l := range lines {
		if l.level == 0 {
			cur = l.xref
			continue
		}
		if cur != "" {
			out[cur] = append(out[cur], l)
		}
	}
	return out
}

func gedHas(rec []gedLine, level int, tag, value string) bool {
	for _, l := range rec {
		if l.level == level && l.tag == tag && l.value == value {
			return true
		}
	}
	return false
}

// gedFamOf: the FAM record xref that has all of the given (tag, xref) members.
func gedFamOf(t *testing.T, recs map[string][]gedLine, members ...[2]string) string {
	t.Helper()
	found := ""
	for x, rec := range recs {
		if !strings.HasPrefix(x, "@F") {
			continue
		}
		ok := true
		for _, m := range members {
			ok = ok && gedHas(rec, 1, m[0], m[1])
		}
		if ok {
			if found != "" {
				t.Fatalf("two families match %v", members)
			}
			found = x
		}
	}
	if found == "" {
		t.Fatalf("no family with %v", members)
	}
	return found
}

func TestWriteGEDCOM(t *testing.T) {
	id := func() uuid.UUID { return uuid.New() }
	d := func(s string) *PDate {
		p, err := ParsePDate(s)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	day := func(s string) *time.Time { v, _ := time.Parse("2006-01-02", s); return &v }
	hans, erika, peter, anna, sabine, lena := id(), id(), id(), id(), id(), id()
	clara, max, otto, ida, kurt, rex, lisa := id(), id(), id(), id(), id(), id(), id()
	long := strings.Repeat("Werkzeugmacherin und Ingenieurin @ Firma ", 12)
	priv := Person{ID: lisa, GivenName: "Lisa", MiddleName: "Geheim", Surname: "Privat", Gender: "f", Birth: d("1990-01-02"),
		Residence: "Geheimstadt", Profession: "Geheimjob", PrivateFields: []string{FieldBirthDate, FieldResidence, FieldProfession, FieldMiddleName}}
	persons := []Person{
		{ID: hans, GivenName: "Hans", MiddleName: "Georg", Surname: "Brandt", Gender: "m", Birth: d("1952-03-14"), Death: d("2010"),
			Residence: "Köln", Profession: "Schreiner"},
		{ID: erika, GivenName: "Erika", Surname: "Brandt", MaidenName: "Schulz", Gender: "f", Birth: d("1955"), Nickname: "Riki"},
		{ID: peter, GivenName: "Peter", Surname: "Brandt", Gender: "m", Birth: d("--07-21"), Residence: "Bonn\nRheinland"},
		{ID: anna, GivenName: "Anna", Surname: "Brandt", Gender: "f", Birth: d("1980-02-29"), Profession: long + "\nzweite Zeile"},
		{ID: sabine, GivenName: "Sabine", Surname: "Ex", Gender: "f"},
		{ID: lena, GivenName: "Lena", Surname: "Brandt", Gender: "f", Birth: d("2005-06-01")},
		{ID: clara, GivenName: "Clara", Surname: "Solo", Gender: "f", Deceased: true},
		{ID: max, GivenName: "Max", Surname: "Solo", Gender: "m", Death: d("--12-24")},
		{ID: otto, GivenName: "Otto", Surname: "Geschwister", Gender: "m"},
		{ID: ida, GivenName: "Ida", Surname: "Geschwister", Gender: "f"},
		{ID: kurt, GivenName: "Kurt", Surname: "Halb", Gender: "m"},
		{ID: rex, Kind: KindPet, GivenName: "Rex", Species: "Hund"},
		priv.WithoutPrivate(),
	}
	rel := func(kind string, a, b uuid.UUID, mod func(*Relation)) Relation {
		r := Relation{ID: uuid.New(), Kind: kind, A: a, B: b, Status: StatusCurrent}
		if mod != nil {
			mod(&r)
		}
		return r
	}
	rels := []Relation{
		rel(RelPartner, hans, erika, func(r *Relation) { r.Married, r.CivilDate, r.ChurchDate = true, day("1975-05-02"), day("1975-05-03") }),
		rel(RelParent, hans, peter, nil), rel(RelParent, erika, peter, nil),
		rel(RelParent, hans, anna, nil), rel(RelParent, erika, anna, nil),
		// divorced; the church date is flagged no_church → omitted
		rel(RelPartner, sabine, peter, func(r *Relation) {
			r.Married, r.Status, r.CivilDate, r.ChurchDate, r.NoChurch = true, StatusFormer, day("2003-08-08"), day("2003-08-09"), true
		}),
		rel(RelParent, peter, lena, nil), rel(RelParent, sabine, lena, nil),
		rel(RelParent, clara, max, nil), // single parent
		rel(RelSibling, otto, ida, nil),
		rel(RelSibling, ida, kurt, func(r *Relation) { r.Half = true }),
		rel(RelGodparent, hans, lena, nil),
		rel(RelFriend, anna, clara, nil),
		rel(RelOwner, anna, rex, nil),
		rel(RelPartner, anna, kurt, func(r *Relation) { r.Status = StatusFormer }), // former unmarried partners
	}
	g := New(persons, rels)
	var buf bytes.Buffer
	n, err := WriteGEDCOM(&buf, g, GEDCOMHeader{Submitter: "Jonas @ Home", FileName: "fam-stammbaum-2026-10-31.ged", Lang: "de",
		Date: time.Date(2026, 10, 31, 12, 30, 0, 0, time.UTC), Media: map[uuid.UUID]string{hans: GEDCOMMediaPath(hans)}})
	if err != nil {
		t.Fatal(err)
	}
	raw := buf.String()
	if n != 12 {
		t.Errorf("persons: %d, want 12 (no pet)", n)
	}
	lines := validateGEDCOM(t, raw)
	for _, want := range []string{"0 HEAD\r\n1 SOUR TEAMGUESS\r\n", "1 DATE 31 OCT 2026\r\n2 TIME 12:30:00\r\n", "1 GEDC\r\n2 VERS 5.5.1\r\n2 FORM LINEAGE-LINKED\r\n",
		"1 CHAR UTF-8\r\n", "0 @U1@ SUBM\r\n1 NAME Jonas @@ Home\r\n"} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, leak := range []string{"Rex", "Hund", "Geheim", "1990", "Geheimjob"} {
		if strings.Contains(raw, leak) {
			t.Errorf("leaks %q", leak)
		}
	}
	recs := gedRecords(lines)
	x := GEDCOMXref
	h := recs[x(hans)]
	for _, want := range []gedLine{{1, "", "NAME", "Hans Georg /Brandt/"}, {2, "", "GIVN", "Hans Georg"}, {2, "", "SURN", "Brandt"},
		{1, "", "SEX", "M"}, {2, "", "DATE", "14 MAR 1952"}, {2, "", "DATE", "2010"}, {1, "", "OCCU", "Schreiner"}, {2, "", "PLAC", "Köln"}} {
		if !gedHas(h, want.level, want.tag, want.value) {
			t.Errorf("Hans: missing %v in %v", want, h)
		}
	}
	if mp := GEDCOMMediaPath(hans); mp != "media/"+strings.Trim(x(hans), "@")+".jpg" ||
		!strings.Contains(raw, "1 OBJE\r\n2 FILE "+mp+"\r\n3 FORM jpg\r\n2 TITL Hans Brandt\r\n") || strings.Count(raw, "1 OBJE") != 1 {
		t.Errorf("photo OBJE missing or duplicated")
	}
	e := recs[x(erika)]
	if !gedHas(e, 1, "NAME", "Erika /Schulz/") || !gedHas(e, 2, "TYPE", "birth") || !gedHas(e, 2, "_MARNM", "Brandt") ||
		!gedHas(e, 1, "NAME", "Erika /Brandt/") || !gedHas(e, 2, "TYPE", "married") || !gedHas(e, 2, "NICK", "Riki") || !gedHas(e, 2, "DATE", "1955") {
		t.Errorf("Erika: %v", e)
	}
	p := recs[x(peter)]
	if !gedHas(p, 1, "BIRT", "Y") || !gedHas(p, 2, "NOTE", "Tag und Monat bekannt, Jahr unbekannt: 21 JUL") || !gedHas(p, 2, "PLAC", "Bonn, Rheinland") {
		t.Errorf("Peter (day/month birth, multi-line residence): %v", p)
	}
	if c := recs[x(clara)]; !gedHas(c, 1, "DEAT", "Y") {
		t.Errorf("Clara deceased: %v", c)
	}
	if m := recs[x(max)]; !gedHas(m, 1, "DEAT", "Y") || !gedHas(m, 2, "NOTE", "Tag und Monat bekannt, Jahr unbekannt: 24 DEC") {
		t.Errorf("Max: %v", m)
	}
	if l := recs[x(lisa)]; !gedHas(l, 1, "NAME", "Lisa /Privat/") || gedHas(l, 1, "BIRT", "") || gedHas(l, 1, "RESI", "") {
		t.Errorf("Lisa (private fields): %v", l)
	}
	if l := recs[x(lena)]; !gedHas(l, 1, "ASSO", x(hans)) || !gedHas(l, 2, "RELA", "Pate") {
		t.Errorf("Lena godparent: %v", l)
	}
	// long profession: OCCU + CONC chunks rebuild the original text (with "@" doubled)
	a := recs[x(anna)]
	var occ strings.Builder
	for i, l := range a {
		if l.tag == "OCCU" {
			occ.WriteString(l.value)
			for _, c := range a[i+1:] {
				if c.tag != "CONC" {
					break
				}
				occ.WriteString(c.value)
			}
		}
	}
	if strings.ReplaceAll(occ.String(), "@@", "@") != strings.TrimSpace(long) || !gedHas(a, 2, "CONT", "zweite Zeile") {
		t.Errorf("OCCU/CONC/CONT: %q %v", occ.String(), a)
	}

	// families
	f1 := gedFamOf(t, recs, [2]string{"HUSB", x(hans)}, [2]string{"WIFE", x(erika)})
	fr := recs[f1]
	if !gedHas(fr, 1, "CHIL", x(peter)) || !gedHas(fr, 1, "CHIL", x(anna)) || !gedHas(fr, 2, "TYPE", "Civil") || !gedHas(fr, 2, "DATE", "2 MAY 1975") ||
		!gedHas(fr, 2, "TYPE", "Religious") || !gedHas(fr, 2, "DATE", "3 MAY 1975") || gedHas(fr, 1, "DIV", "Y") {
		t.Errorf("Hans ∞ Erika: %v", fr)
	}
	fr = recs[gedFamOf(t, recs, [2]string{"HUSB", x(peter)}, [2]string{"WIFE", x(sabine)})]
	if !gedHas(fr, 1, "CHIL", x(lena)) || !gedHas(fr, 1, "DIV", "Y") || !gedHas(fr, 2, "TYPE", "Civil") || gedHas(fr, 2, "TYPE", "Religious") {
		t.Errorf("Peter ∞ Sabine (divorced, no church): %v", fr)
	}
	fr = recs[gedFamOf(t, recs, [2]string{"WIFE", x(clara)})]
	if !gedHas(fr, 1, "CHIL", x(max)) || len(fr) != 2 {
		t.Errorf("single parent Clara: %v", fr)
	}
	fr = recs[gedFamOf(t, recs, [2]string{"CHIL", x(otto)}, [2]string{"CHIL", x(ida)})]
	if gedHas(fr, 1, "CHIL", x(kurt)) || len(fr) != 2 {
		t.Errorf("siblings without parents: %v", fr)
	}
	fr = recs[gedFamOf(t, recs, [2]string{"HUSB", x(kurt)}, [2]string{"WIFE", x(anna)})]
	if !gedHas(fr, 1, "EVEN", "") || !gedHas(fr, 2, "TYPE", "Trennung") || gedHas(fr, 1, "MARR", "Y") {
		t.Errorf("former unmarried partners: %v", fr)
	}
	if strings.Count(raw, " FAM\r\n") != 5 {
		t.Errorf("families: %d, want 5", strings.Count(raw, " FAM\r\n"))
	}
	// FAMC/FAMS back-references
	if !gedHas(recs[x(peter)], 1, "FAMC", f1) || !gedHas(recs[x(hans)], 1, "FAMS", f1) {
		t.Errorf("FAMC/FAMS")
	}
	// deterministic output
	var again bytes.Buffer
	_, _ = WriteGEDCOM(&again, New(persons, rels), GEDCOMHeader{Submitter: "Jonas @ Home", FileName: "fam-stammbaum-2026-10-31.ged", Lang: "de",
		Date: time.Date(2026, 10, 31, 12, 30, 0, 0, time.UTC), Media: map[uuid.UUID]string{hans: GEDCOMMediaPath(hans)}})
	if again.String() != raw {
		t.Errorf("output not deterministic")
	}
}

func TestGEDCOMDate(t *testing.T) {
	for in, want := range map[string]string{"1952-03-14": "14 MAR 1952", "1952": "1952", "0987-12-01": "1 DEC 987", "--03-14": ""} {
		d, _ := ParsePDate(in)
		got, ok := GEDCOMDate(d)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v", in, got, ok)
		}
	}
}

func TestGEDCOMSplit(t *testing.T) {
	s := strings.Repeat("ä@ b", 150)
	chunks := gedSplit(s, 50)
	if strings.Join(chunks, "") != s {
		t.Fatalf("split loses text")
	}
	for _, c := range chunks {
		if gedEscapedLen(c) > 50 || strings.HasPrefix(c, " ") || strings.HasSuffix(c, " ") {
			t.Errorf("chunk %q", c)
		}
	}
}
