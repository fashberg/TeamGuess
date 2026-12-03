package family

// GEDCOM 5.5.1 export (lineage-linked, UTF-8) of a family graph.
//
// The writer exports every person of the graph it gets – the caller builds that graph from exactly the persons the
// viewer may see, with private fields already removed (api/family_export.go). Mapping:
//   - persons → INDI: NAME (given + middle as GIVN, surname as SURN, nickname as NICK); with a maiden name the first
//     NAME is the birth name (TYPE birth, _MARNM = current surname) and a second NAME the current one (TYPE
//     married); SEX M/F/U; BIRT/DEAT with DATE; deceased without a date → "DEAT Y"; OCCU; RESI/PLAC. Pets are
//     skipped (GEDCOM has no pets).
//   - partial dates: full → "14 MAR 1952", year only → "1952"; day and month without a year is no valid GEDCOM date
//     (ABT needs a year as well) → the event is written as "BIRT Y"/"DEAT Y" with the day and month in a NOTE.
//   - parent/child → FAM records: children are grouped by their (one or two) parents, the parents are HUSB/WIFE
//     (by gender; single parents get a FAM with one spouse). Partner relations → FAM of the couple (merged with
//     the couple's children family): civil and church weddings are two MARR events with TYPE Civil / Religious
//     and their DATE (an event is omitted when no_civil / no_church is set); married without a dated event →
//     "MARR Y"; a former marriage → "DIV Y"; former unmarried partners → EVEN with TYPE Separation.
//   - explicit sibling edges (siblings without stored parents): full siblings of whom none has a parent in the
//     export share a FAM without spouses; half siblings and siblings of whom one has exported parents are skipped
//     (any FAM would claim parents that are not known).
//   - godparents → ASSO on the godchild (RELA Godparent / Pate). Friends, colleagues, neighbors, bosses, wedding
//     witnesses and pet owners are omitted (no genealogical data).
//   - photos (GEDCOMHeader.Media) → OBJE with FILE (relative path inside the ZIP archive), FORM jpg and TITL.
//
// Xrefs are stable: @I<first 16 hex digits of the person id>@; families are numbered in a deterministic order.

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

// GEDCOMHeader: header data of an export.
type GEDCOMHeader struct {
	Submitter string    // name of the exporting user
	FileName  string    // "<tenant>-stammbaum-YYYY-MM-DD.ged"
	Lang      string    // "de" | "en": LANG and the few generated texts (notes, RELA)
	Date      time.Time // export time (tenant time zone)
	// Media: person id → relative path of the person's photo inside the export archive ("media/I….jpg"); written
	// as OBJE/FILE/FORM jpg/TITL. Only photos the viewer may see and that were actually added to the archive.
	Media map[uuid.UUID]string
}

// GEDCOMMediaPath: the archive path of a person's photo ("media/I<16 hex digits>.jpg").
func GEDCOMMediaPath(id uuid.UUID) string {
	return "media/" + strings.Trim(GEDCOMXref(id), "@") + ".jpg"
}

const (
	gedMaxLine  = 255 // GEDCOM 5.5.1: maximum line length incl. level, tag and terminator
	gedMaxValue = 200 // value bytes per CONC/CONT chunk (leaves room for level, xref and tag)
	gedEOL      = "\r\n"
)

var gedMonths = [...]string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}

// GEDCOMDate formats a partial date as a GEDCOM date ("14 MAR 1952", "1952"); ok = false for dates without a year.
func GEDCOMDate(d *PDate) (string, bool) {
	if d == nil || !d.HasYear() {
		return "", false
	}
	if !d.HasDayMonth() {
		return fmt.Sprintf("%d", d.Year), true
	}
	return fmt.Sprintf("%d %s %d", d.Day, gedMonths[d.Month-1], d.Year), true
}

func gedTimeDate(t time.Time) string {
	return fmt.Sprintf("%d %s %d", t.Day(), gedMonths[t.Month()-1], t.Year())
}

// GEDCOMXref: the stable xref of a person.
func GEDCOMXref(id uuid.UUID) string {
	return "@I" + strings.ToUpper(strings.ReplaceAll(id.String(), "-", "")[:16]) + "@"
}

type gedFam struct {
	husb, wife *uuid.UUID
	kids       []uuid.UUID
	partner    *Relation
	xref       string
}

type gedWriter struct {
	w   *bufio.Writer
	err error
}

// line writes one line; the value is cleaned (control characters removed, "@" doubled) and cut to the maximum
// line length (for values that must not be continued, like names).
func (g *gedWriter) line(level int, tag, value string) {
	head := fmt.Sprintf("%d %s", level, tag)
	value = gedClean(value)
	if value != "" {
		value = gedTruncate(gedEscape(value), gedMaxLine-len(head)-1-len(gedEOL))
		head += " " + value
	}
	g.raw(head)
}

// raw writes a prebuilt line as is (pointers like "1 FAMC @F1@" and fixed tags; no escaping).
func (g *gedWriter) raw(s string) {
	if g.err != nil {
		return
	}
	_, g.err = g.w.WriteString(s + gedEOL)
}

// text writes a value that may be long or contain line breaks: CONT for line breaks, CONC for long lines.
func (g *gedWriter) text(level int, tag, value string) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(value), "\r\n", "\n"), "\n")
	for i, l := range lines {
		chunks := gedSplit(gedClean(l), gedMaxValue)
		if len(chunks) == 0 {
			chunks = []string{""}
		}
		for j, c := range chunks {
			switch {
			case i == 0 && j == 0:
				g.line(level, tag, c)
			case j == 0:
				g.line(level+1, "CONT", c)
			default:
				g.line(level+1, "CONC", c)
			}
		}
	}
}

// gedClean removes control characters and surrounding white space.
func gedClean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s))
}

func gedEscape(s string) string { return strings.ReplaceAll(s, "@", "@@") }

// gedEscapedLen: the byte length of s after escaping.
func gedEscapedLen(s string) int { return len(s) + strings.Count(s, "@") }

// gedTruncate cuts an (escaped) value to max bytes at a rune boundary without splitting an "@@" pair.
func gedTruncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	s = s[:cut]
	if n := len(s) - len(strings.TrimRight(s, "@")); n%2 == 1 {
		s = s[:len(s)-1]
	}
	return strings.TrimSpace(s)
}

// gedSplit splits a (cleaned, unescaped) value into chunks of at most max escaped bytes for CONC; a chunk never
// ends or starts with a space when that can be avoided (readers trim line values).
func gedSplit(s string, max int) []string {
	var out []string
	for s != "" {
		if gedEscapedLen(s) <= max {
			out = append(out, s)
			break
		}
		// longest rune prefix that fits
		cut, size := 0, 0
		for i, r := range s {
			n := utf8.RuneLen(r)
			if r == '@' {
				n = 2
			}
			if size+n > max {
				break
			}
			size += n
			cut = i + utf8.RuneLen(r)
		}
		// move the cut so that neither side of it is a space
		best := cut
		for c := cut; c > cut/2; c-- {
			if !utf8.RuneStart(s[c]) {
				continue
			}
			if s[c] != ' ' && s[c-1] != ' ' {
				best = c
				break
			}
		}
		out = append(out, s[:best])
		s = s[best:]
	}
	return out
}

// gedNamePart: a name piece without the slashes GEDCOM uses as surname delimiters.
func gedNamePart(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(gedClean(s), "/", " ")), " ")
}

// gedPlace: a place on one line (PLAC values cannot be continued; line breaks become ", ").
func gedPlace(s string) string {
	var parts []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if l = gedClean(l); l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, ", ")
}

func gedSex(gender string) string {
	switch gender {
	case "m":
		return "M"
	case "f":
		return "F"
	}
	return "U"
}

// spouseSlots assigns one or two parents/partners to HUSB and WIFE by gender (women as WIFE, men as HUSB; same
// gender or unknown: in the given order).
func spouseSlots(g *Graph, ids []uuid.UUID) (husb, wife *uuid.UUID) {
	gender := func(id uuid.UUID) string {
		if p := g.Person(id); p != nil {
			return p.Gender
		}
		return ""
	}
	switch len(ids) {
	case 0:
		return nil, nil
	case 1:
		id := ids[0]
		if gender(id) == "f" {
			return nil, &id
		}
		return &id, nil
	}
	a, b := ids[0], ids[1]
	if (gender(a) == "f" && gender(b) != "f") || (gender(b) == "m" && gender(a) != "m") {
		a, b = b, a
	}
	return &a, &b
}

// pairKey: an order-independent key of one or two person ids.
func pairKey(ids []uuid.UUID) string {
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = id.String()
	}
	sort.Strings(s)
	return strings.Join(s, "|")
}

func gedSortedIDs(ids []uuid.UUID) []uuid.UUID {
	out := append([]uuid.UUID(nil), ids...)
	sort.Slice(out, func(i, j int) bool { return lessID(out[i], out[j]) })
	return out
}

// gedText: the few generated texts.
func gedText(lang, key string) string {
	de := map[string]string{"dayMonth": "Tag und Monat bekannt, Jahr unbekannt: %s", "godparent": "Pate", "separation": "Trennung"}
	en := map[string]string{"dayMonth": "Day and month known, year unknown: %s", "godparent": "Godparent", "separation": "Separation"}
	if lang == "en" {
		return en[key]
	}
	return de[key]
}

// WriteGEDCOM writes the graph as GEDCOM 5.5.1 and returns the number of exported persons (INDI records).
func WriteGEDCOM(out io.Writer, g *Graph, h GEDCOMHeader) (int, error) {
	gw := &gedWriter{w: bufio.NewWriter(out)}

	// persons (no pets), sorted by surname, given name, id
	var ids []uuid.UUID
	for id, p := range g.Persons {
		if !p.IsPet() {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := g.Persons[ids[i]], g.Persons[ids[j]]
		if x, y := strings.ToLower(a.Surname), strings.ToLower(b.Surname); x != y {
			return x < y
		}
		if x, y := strings.ToLower(a.GivenName), strings.ToLower(b.GivenName); x != y {
			return x < y
		}
		return lessID(a.ID, b.ID)
	})
	exported := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		exported[id] = true
	}

	// families: couples first, then children grouped by their parents, then parentless full siblings
	fams := map[string]*gedFam{}
	var famOrder []string
	famOf := func(key string, members []uuid.UUID) *gedFam {
		if f, ok := fams[key]; ok {
			return f
		}
		f := &gedFam{}
		f.husb, f.wife = spouseSlots(g, members)
		fams[key] = f
		famOrder = append(famOrder, key)
		return f
	}
	rels := append([]Relation(nil), g.Relations()...)
	sort.Slice(rels, func(i, j int) bool { return lessID(rels[i].ID, rels[j].ID) })
	for i := range rels {
		r := rels[i]
		if r.Kind != RelPartner || !exported[r.A] || !exported[r.B] {
			continue
		}
		f := famOf(pairKey([]uuid.UUID{r.A, r.B}), []uuid.UUID{r.A, r.B})
		if f.partner == nil {
			f.partner = &rels[i]
		}
	}
	parentsOf := func(id uuid.UUID) []uuid.UUID {
		var ps []uuid.UUID
		for _, p := range g.Parents(id) {
			if exported[p] {
				ps = append(ps, p)
			}
		}
		return gedSortedIDs(ps)
	}
	for _, id := range ids {
		if ps := parentsOf(id); len(ps) > 0 {
			f := famOf(pairKey(ps), ps)
			f.kids = append(f.kids, id)
		}
	}
	// explicit full-sibling edges between persons without exported parents: union-find components
	root := map[uuid.UUID]uuid.UUID{}
	var find func(uuid.UUID) uuid.UUID
	find = func(x uuid.UUID) uuid.UUID {
		if r, ok := root[x]; ok && r != x {
			root[x] = find(r)
			return root[x]
		}
		root[x] = x
		return x
	}
	for _, r := range rels {
		if r.Kind != RelSibling || r.Half || !exported[r.A] || !exported[r.B] || len(parentsOf(r.A)) > 0 || len(parentsOf(r.B)) > 0 {
			continue
		}
		a, b := find(r.A), find(r.B)
		if a != b {
			root[a] = b
		}
	}
	groups := map[uuid.UUID][]uuid.UUID{}
	for _, id := range ids {
		if _, ok := root[id]; ok {
			groups[find(id)] = append(groups[find(id)], id)
		}
	}
	var sibKeys []uuid.UUID
	for k, m := range groups {
		if len(m) > 1 {
			sibKeys = append(sibKeys, k)
		}
	}
	sort.Slice(sibKeys, func(i, j int) bool { return lessID(sibKeys[i], sibKeys[j]) })
	for _, k := range sibKeys {
		f := famOf("siblings|"+k.String(), nil)
		f.kids = append(f.kids, groups[k]...)
	}

	// deterministic family numbering: by the first spouse's (or child's) position in the person order
	pos := make(map[uuid.UUID]int, len(ids))
	for i, id := range ids {
		pos[id] = i
	}
	famRank := func(f *gedFam) [3]int {
		r := [3]int{len(ids), len(ids), len(ids)}
		if f.husb != nil {
			r[0] = pos[*f.husb]
		}
		if f.wife != nil {
			r[1] = pos[*f.wife]
		}
		if r[0] > r[1] {
			r[0], r[1] = r[1], r[0]
		}
		if len(f.kids) > 0 {
			r[2] = pos[f.kids[0]]
		}
		return r
	}
	for _, f := range fams {
		sort.Slice(f.kids, func(i, j int) bool { return gedOlderFirst(g.Persons[f.kids[i]], g.Persons[f.kids[j]], pos) })
	}
	sort.SliceStable(famOrder, func(i, j int) bool {
		a, b := famRank(fams[famOrder[i]]), famRank(fams[famOrder[j]])
		for k := range a {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return famOrder[i] < famOrder[j]
	})
	famc := map[uuid.UUID][]string{}
	fams2 := map[uuid.UUID][]string{}
	for i, key := range famOrder {
		f := fams[key]
		f.xref = fmt.Sprintf("@F%d@", i+1)
		for _, s := range []*uuid.UUID{f.husb, f.wife} {
			if s != nil {
				fams2[*s] = append(fams2[*s], f.xref)
			}
		}
		for _, k := range f.kids {
			famc[k] = append(famc[k], f.xref)
		}
	}

	// header + submitter
	gw.raw("0 HEAD")
	gw.raw("1 SOUR TEAMGUESS")
	gw.raw("2 NAME TeamGuess")
	gw.raw("1 DATE " + gedTimeDate(h.Date))
	gw.raw("2 TIME " + h.Date.Format("15:04:05"))
	gw.raw("1 SUBM @U1@")
	if h.FileName != "" {
		gw.line(1, "FILE", h.FileName)
	}
	gw.raw("1 GEDC")
	gw.raw("2 VERS 5.5.1")
	gw.raw("2 FORM LINEAGE-LINKED")
	gw.raw("1 CHAR UTF-8")
	if h.Lang == "en" {
		gw.raw("1 LANG English")
	} else {
		gw.raw("1 LANG German")
	}
	gw.raw("0 @U1@ SUBM")
	sub := gedClean(h.Submitter)
	if sub == "" {
		sub = "TeamGuess"
	}
	gw.line(1, "NAME", sub)

	// individuals
	for _, id := range ids {
		p := g.Persons[id]
		gw.raw("0 " + GEDCOMXref(id) + " INDI")
		given := strings.TrimSpace(gedNamePart(p.GivenName) + " " + gedNamePart(p.MiddleName))
		surname, maiden := gedNamePart(p.Surname), gedNamePart(p.MaidenName)
		nick := gedNamePart(p.Nickname)
		name := func(sur, typ, marnm string, withNick bool) {
			gw.line(1, "NAME", strings.TrimSpace(given+" /"+sur+"/"))
			if typ != "" {
				gw.line(2, "TYPE", typ)
			}
			if given != "" {
				gw.line(2, "GIVN", given)
			}
			if withNick && nick != "" {
				gw.line(2, "NICK", nick)
			}
			if sur != "" {
				gw.line(2, "SURN", sur)
			}
			if marnm != "" {
				gw.line(2, "_MARNM", marnm)
			}
		}
		if maiden != "" && !strings.EqualFold(maiden, surname) {
			name(maiden, "birth", surname, true)
			if surname != "" {
				name(surname, "married", "", false)
			}
		} else {
			name(surname, "", "", true)
		}
		gw.raw("1 SEX " + gedSex(p.Gender))
		gw.event(1, "BIRT", p.Birth, false, h.Lang)
		gw.event(1, "DEAT", p.Death, p.Deceased, h.Lang)
		if s := strings.TrimSpace(p.Profession); s != "" {
			gw.text(1, "OCCU", s) // long texts continue with CONC/CONT
		}
		if s := gedPlace(p.Residence); s != "" {
			gw.raw("1 RESI")
			gw.line(2, "PLAC", s)
		}
		if path := h.Media[id]; path != "" {
			gw.raw("1 OBJE")
			gw.line(2, "FILE", path)
			gw.raw("3 FORM jpg")
			gw.line(2, "TITL", p.DisplayName())
		}
		for _, gp := range gedSortedIDs(g.Godparents(id)) {
			if exported[gp] {
				gw.raw("1 ASSO " + GEDCOMXref(gp))
				gw.line(2, "RELA", gedText(h.Lang, "godparent"))
			}
		}
		for _, x := range famc[id] {
			gw.raw("1 FAMC " + x)
		}
		for _, x := range fams2[id] {
			gw.raw("1 FAMS " + x)
		}
	}

	// families
	for _, key := range famOrder {
		f := fams[key]
		gw.raw("0 " + f.xref + " FAM")
		if f.husb != nil {
			gw.raw("1 HUSB " + GEDCOMXref(*f.husb))
		}
		if f.wife != nil {
			gw.raw("1 WIFE " + GEDCOMXref(*f.wife))
		}
		if r := f.partner; r != nil {
			if r.Married {
				n := 0
				if r.CivilDate != nil && !r.NoCivil {
					gw.raw("1 MARR")
					gw.raw("2 TYPE Civil")
					gw.raw("2 DATE " + gedTimeDate(*r.CivilDate))
					n++
				}
				if r.ChurchDate != nil && !r.NoChurch {
					gw.raw("1 MARR")
					gw.raw("2 TYPE Religious")
					gw.raw("2 DATE " + gedTimeDate(*r.ChurchDate))
					n++
				}
				if n == 0 {
					gw.raw("1 MARR Y")
				}
				if r.Status == StatusFormer {
					gw.raw("1 DIV Y")
				}
			} else if r.Status == StatusFormer {
				gw.raw("1 EVEN")
				gw.line(2, "TYPE", gedText(h.Lang, "separation"))
			}
		}
		for _, k := range f.kids {
			gw.raw("1 CHIL " + GEDCOMXref(k))
		}
	}
	gw.raw("0 TRLR")
	if gw.err != nil {
		return 0, gw.err
	}
	return len(ids), gw.w.Flush()
}

// event writes BIRT/DEAT: with a GEDCOM date, "Y" + a note for day/month dates, "Y" for flagged events without a
// date (deceased), nothing otherwise.
func (g *gedWriter) event(level int, tag string, d *PDate, flagged bool, lang string) {
	if s, ok := GEDCOMDate(d); ok {
		g.raw(fmt.Sprintf("%d %s", level, tag))
		g.raw(fmt.Sprintf("%d DATE %s", level+1, s))
		return
	}
	if d != nil && d.HasDayMonth() {
		g.raw(fmt.Sprintf("%d %s Y", level, tag))
		g.line(level+1, "NOTE", fmt.Sprintf(gedText(lang, "dayMonth"), fmt.Sprintf("%d %s", d.Day, gedMonths[d.Month-1])))
		return
	}
	if flagged {
		g.raw(fmt.Sprintf("%d %s Y", level, tag))
	}
}

// gedOlderFirst: children order inside a family – by birth (unknown last), then by the person order.
func gedOlderFirst(a, b *Person, pos map[uuid.UUID]int) bool {
	ab, bb := a.BirthAt(), b.BirthAt()
	if (ab == nil) != (bb == nil) {
		return ab != nil
	}
	if ab != nil && !ab.Equal(*bb) {
		return ab.Before(*bb)
	}
	return pos[a.ID] < pos[b.ID]
}

// WithoutPrivate: a copy of the person without the fields marked private (birth date, residence, profession,
// middle name, photo) – what a viewer without canSeePrivate may see and export.
func (p Person) WithoutPrivate() Person {
	if p.IsPrivate(FieldBirthDate) {
		p.Birth = nil
	}
	if p.IsPrivate(FieldResidence) {
		p.Residence = ""
	}
	if p.IsPrivate(FieldProfession) {
		p.Profession = ""
	}
	if p.IsPrivate(FieldMiddleName) {
		p.MiddleName = ""
	}
	if p.IsPrivate(FieldPhoto) {
		p.PhotoKey = ""
	}
	p.PrivateFields = nil
	return p
}
