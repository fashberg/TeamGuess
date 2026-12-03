package game

import (
	"testing"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// Manager cycles and dangling managers never make the chart loop; hidden people never appear.
func TestOrgChartCycles(t *testing.T) {
	a, b, c, h := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	missing := uuid.New()
	d := NewDirectory([]store.DirEntry{
		{ID: a, Name: "Anna", ManagerID: &b},
		{ID: b, Name: "Bert", ManagerID: &a},
		{ID: c, Name: "Carl", ManagerID: &missing},
		{ID: h, Name: "Hidden", Hidden: true, Excluded: true, ManagerID: &a},
	})
	chart := d.OrgChart()
	if len(chart) != 3 || chart[0].Name != "Anna" || chart[2].Name != "Carl" {
		t.Fatalf("chart: %+v", chart)
	}
	roots := 0
	for _, p := range chart {
		if p.ManagerID == nil {
			roots++
		}
	}
	if roots != 2 || chart[2].ManagerID != nil { // one member of the A↔B cycle + Carl (dangling manager)
		t.Errorf("roots: %d %+v", roots, chart)
	}
}
