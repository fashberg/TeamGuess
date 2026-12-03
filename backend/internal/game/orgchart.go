package game

import (
	"sort"
	"strings"

	"github.com/google/uuid"
)

// ChartPerson is one visible person of the interactive org chart (GET /api/directory/chart).
type ChartPerson struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Title       *string    `json:"title"`
	Department  *string    `json:"department"`
	Departments []string   `json:"departments"` // all departments, primary first
	ManagerID   *uuid.UUID `json:"managerId"`   // nearest visible manager (nil = top of a tree)
	Photo       *string    `json:"photo"`
	Code        string     `json:"code,omitempty"`    // short code (the handler drops it unless the tenant enabled short codes)
	Creator     bool       `json:"creator,omitempty"` // super admin (easter egg banner); only the flag is sent
}

// OrgChart returns all people that may be shown to colleagues (active accounts, no opt-out, no guests), sorted by name.
// Hidden managers are skipped: their reports hang under the nearest visible manager above them (or become roots), so
// the chart never reveals an opted-out person. Manager cycles are cut. Computed once per cached directory (5 minutes).
func (d *Directory) OrgChart() []ChartPerson {
	d.chartOnce.Do(func() {
		visible := func(id uuid.UUID) bool { e := d.all[id]; return e != nil && !e.Hidden }
		out := make([]ChartPerson, 0, len(d.all))
		for _, e := range d.all {
			if e.Hidden {
				continue
			}
			// walk up to the nearest visible manager (guards against cycles and dangling references)
			var mgr *uuid.UUID
			seen := map[uuid.UUID]bool{e.ID: true}
			for cur := e.ManagerID; cur != nil && !seen[*cur]; {
				seen[*cur] = true
				m := d.all[*cur]
				if m == nil {
					break
				}
				if visible(m.ID) {
					id := m.ID
					mgr = &id
					break
				}
				cur = m.ManagerID
			}
			depts := e.AllDepartments()
			if depts == nil {
				depts = []string{}
			}
			out = append(out, ChartPerson{ID: e.ID, Name: e.Name, Title: e.Title, Department: e.Department, Departments: depts,
				ManagerID: mgr, Photo: e.PhotoKey, Code: e.Code, Creator: e.Creator})
		}
		// cut remaining cycles among visible people (A → B → A): the member where the cycle is first entered becomes a root
		byID := make(map[uuid.UUID]*ChartPerson, len(out))
		sort.Slice(out, func(i, j int) bool {
			a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
			return a < b || (a == b && out[i].ID.String() < out[j].ID.String())
		})
		for i := range out {
			byID[out[i].ID] = &out[i]
		}
		for i := range out {
			seen := map[uuid.UUID]bool{}
			for p := &out[i]; p.ManagerID != nil; p = byID[*p.ManagerID] {
				if seen[p.ID] {
					p.ManagerID = nil
					break
				}
				seen[p.ID] = true
				if byID[*p.ManagerID] == nil {
					p.ManagerID = nil
					break
				}
			}
		}
		d.chart = out
	})
	return d.chart
}
