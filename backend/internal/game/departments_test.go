package game

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// multiDeptDirectory: 5 departments with 4 people each; everyone from "Marketing" also works in "Vertrieb".
func multiDeptDirectory() (*Directory, map[string]uuid.UUID) {
	names := []string{"Vertrieb", "Marketing", "IT", "Finanzen", "Personal"}
	ids := map[string]uuid.UUID{}
	for _, n := range names {
		ids[n] = uuid.New()
	}
	var entries []store.DirEntry
	for i := 0; i < 20; i++ {
		dn := names[i%len(names)]
		did := ids[dn]
		ph := fmt.Sprintf("t/photos/m%d.jpg", i)
		e := store.DirEntry{ID: uuid.New(), Name: fmt.Sprintf("Person %02d", i), DepartmentID: &did, Department: &dn, PhotoKey: &ph}
		if dn == "Marketing" {
			e.ExtraDeptIDs = []uuid.UUID{ids["Vertrieb"]}
			e.ExtraDepts = []string{"Vertrieb"}
		}
		entries = append(entries, e)
	}
	return NewDirectory(entries), ids
}

// dept_member: distractors must not have the asked department, neither as primary nor as additional.
func TestDeptMemberExcludesExtraDepartments(t *testing.T) {
	dir, ids := multiDeptDirectory()
	rng := rand.New(rand.NewPCG(3, 3))
	tmpl := TemplateByKey("dept_member")
	checked := 0
	for _, subj := range dir.Users {
		if *subj.Department != "Vertrieb" {
			continue
		}
		for i := 0; i < 50; i++ {
			g, ok := Generate(dir, tmpl, subj, uuid.Nil, 3, GenOpts{Level: 10}, rng)
			if !ok {
				t.Fatal("nichts erzeugt")
			}
			for j, op := range g.Options {
				p := dir.Get(*op.Ref)
				if j == g.Correct {
					if p.ID != subj.ID {
						t.Fatal("falscher Index")
					}
					continue
				}
				if p.InDepartment(ids["Vertrieb"]) {
					t.Fatalf("Distraktor %s arbeitet (auch) im Vertrieb: %v", p.Name, p.AllDepartments())
				}
				checked++
			}
		}
	}
	if checked == 0 {
		t.Fatal("keine Distraktoren geprüft")
	}
}

// Department questions: the primary department is correct, additional departments are never distractors; reveal shows all.
func TestDepartmentQuestionsUsePrimary(t *testing.T) {
	dir, _ := multiDeptDirectory()
	rng := rand.New(rand.NewPCG(4, 4))
	for _, key := range []string{"name_department", "photo_department"} {
		tmpl := TemplateByKey(key)
		for _, subj := range dir.Users {
			if *subj.Department != "Marketing" {
				continue
			}
			for i := 0; i < 30; i++ {
				g, ok := Generate(dir, tmpl, subj, uuid.Nil, 4, GenOpts{Level: 15}, rng)
				if !ok {
					t.Fatalf("%s: nichts erzeugt", key)
				}
				if g.Options[g.Correct].De != "Marketing" {
					t.Fatalf("%s: richtige Antwort %q", key, g.Options[g.Correct].De)
				}
				for _, op := range g.Options {
					if op.De == "Vertrieb" {
						t.Fatalf("%s: weitere Abteilung als Distraktor", key)
					}
				}
				if g.Reveal.Department != "Marketing" || !slices.Equal(g.Reveal.Departments, []string{"Marketing", "Vertrieb"}) {
					t.Fatalf("%s: reveal %+v", key, g.Reveal)
				}
			}
		}
	}
	// Additional departments are known names (distractors of own questions), but no separate department list
	if len(dir.Departments()) != 5 {
		t.Errorf("depts: %v", dir.Departments())
	}
}
