package game

import (
	"testing"
)

// Count questions are only eligible once the counted set is confirmed complete (family completeness marks).
func TestFamilyCountGatedOnCompleteness(t *testing.T) {
	eligible := func(f *famFix, key, who string) bool {
		d := f.dir()
		return famTemplate(t, key).Eligible(d, d.Get(f.id(who)))
	}
	f := newFamFix()
	f.noMarks = true
	for _, c := range [][2]string{{"fam_count_children", "monika"}, {"fam_count_grandchildren", "helga"},
		{"fam_count_siblings", "sabine"}, {"fam_count_cousins", "lena"}} {
		if eligible(f, c[0], c[1]) {
			t.Errorf("%s eligible for %s without completeness marks", c[0], c[1])
		}
	}
	// children: Monika's own mark is enough
	f.marked = []string{"monika"}
	if !eligible(f, "fam_count_children", "monika") {
		t.Error("children count not eligible with a mark")
	}
	// siblings incl. half: both parents (Monika and Klaus) of Sabine must be complete
	if eligible(f, "fam_count_siblings", "sabine") {
		t.Error("siblings eligible with only one parent complete")
	}
	f.marked = []string{"monika", "klaus"}
	if !eligible(f, "fam_count_siblings", "sabine") {
		t.Error("siblings not eligible with both parents complete")
	}
	// Daniel (Monika's son with Jürgen): Jürgen's children aren't confirmed
	if eligible(f, "fam_count_siblings", "daniel") {
		t.Error("Daniel's siblings eligible although Jürgen's children are unconfirmed")
	}
	// grandchildren: Helga and each of her children
	f.marked = []string{"helga", "monika", "bernd"}
	if eligible(f, "fam_count_grandchildren", "helga") {
		t.Error("grandchildren eligible with Renate unconfirmed")
	}
	f.marked = append(f.marked, "renate")
	if !eligible(f, "fam_count_grandchildren", "helga") {
		t.Error("grandchildren not eligible")
	}
	// cousins of Lena: parents' siblings complete (grandparents) and every aunt/uncle's children
	f.marked = []string{"monika", "klaus", "heinz", "gisela", "thomas", "stefan", "carola"}
	if eligible(f, "fam_count_cousins", "lena") {
		t.Error("cousins eligible with half-uncle Daniel unconfirmed")
	}
	f.marked = append(f.marked, "daniel")
	if !eligible(f, "fam_count_cousins", "lena") {
		t.Error("cousins not eligible")
	}
}
