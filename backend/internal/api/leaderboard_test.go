package api

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/store"
)

// TestLeaderboardPeriodsAndGroups: individual and group boards per period (week/month/all time) and the company
// groups department and location.
func TestLeaderboardPeriodsAndGroups(t *testing.T) {
	e := newManualEnv(t)
	ctx := context.Background()
	tn := e.tenant(store.TenantActive, false)
	loc := tn.Location()
	now := time.Now()
	week, month := leaderboard.WeekStart(now, loc), leaderboard.MonthStart(now, loc)
	// earlier this month but not this week – only exists if the week started after the 1st
	var midMonth *time.Time
	if week.After(month) {
		m := month.Add(week.Sub(month) / 2)
		midMonth = &m
	}
	older := month
	if week.Before(older) {
		older = week
	}
	older = older.Add(-24 * time.Hour) // before both the week and the month

	// player(dept, location, points at time …)
	player := func(given, dept, location string, pts int, at time.Time) uuid.UUID {
		t.Helper()
		id := e.user(tn, given+"-"+uuid.NewString()[:6]+"@corp.test", store.RolePlayer)
		if err := e.s.DB.InTenant(ctx, tn.ID, func(tx pgx.Tx) error {
			if err := store.SaveProfile(ctx, tx, tn.ID, id, store.Profile{GivenName: given, Surname: "Muster", JobTitle: "Dev",
				Departments: []string{dept}, Location: location}); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO player_stats (user_id, tenant_id, points, xp) VALUES ($1,$2,$3,$3)`, id, tn.ID, pts); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO points_ledger (tenant_id, user_id, points, reason, created_at) VALUES ($1,$2,$3,'test',$4)`,
				tn.ID, id, pts, at)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a := player("Anna", "Sales", "Berlin", 100, now)
	var b uuid.UUID
	if midMonth != nil {
		b = player("Ben", "Sales", "Hamburg", 70, *midMonth)
	}
	c := player("Carl", "R&D", "Berlin", 300, older)
	sess := e.sessionFor(tn, a, store.RolePlayer).cookies

	type entry struct {
		id  string
		pts float64
	}
	board := func(period string) []entry {
		t.Helper()
		r := e.do("GET", "/api/leaderboard?period="+period, nil, sess...)
		if r.code != 200 {
			t.Fatalf("leaderboard %s: %d %v", period, r.code, r.body)
		}
		var out []entry
		for _, x := range r.body["rows"].([]any) {
			m := x.(map[string]any)
			out = append(out, entry{m["userId"].(string), m["points"].(float64)})
		}
		return out
	}
	type group struct {
		name    string
		pts     float64
		players float64
	}
	groups := func(period, by string) []group {
		t.Helper()
		r := e.do("GET", "/api/leaderboard/departments?period="+period+"&by="+by, nil, sess...)
		if r.code != 200 {
			t.Fatalf("groups %s/%s: %d %v", period, by, r.code, r.body)
		}
		var out []group
		for _, x := range r.body["rows"].([]any) {
			m := x.(map[string]any)
			out = append(out, group{m["department"].(string), m["points"].(float64), m["players"].(float64)})
		}
		return out
	}

	if got := board("week"); len(got) != 1 || got[0] != (entry{a.String(), 100}) {
		t.Errorf("week board %v", got)
	}
	wantMonth := []entry{{a.String(), 100}}
	if midMonth != nil {
		wantMonth = append(wantMonth, entry{b.String(), 70})
	}
	if got := board("month"); len(got) != len(wantMonth) || got[0] != wantMonth[0] || (len(got) > 1 && got[1] != wantMonth[1]) {
		t.Errorf("month board %v, want %v", got, wantMonth)
	}
	if got := board("all"); len(got) < 2 || got[0] != (entry{c.String(), 300}) || got[1] != (entry{a.String(), 100}) {
		t.Errorf("all-time board %v", got)
	}

	if got := groups("week", "department"); len(got) != 1 || got[0] != (group{"Sales", 100, 1}) {
		t.Errorf("week departments %v", got)
	}
	sales := group{"Sales", 100, 1}
	if midMonth != nil {
		sales = group{"Sales", 170, 2}
	}
	if got := groups("month", "department"); len(got) != 1 || got[0] != sales {
		t.Errorf("month departments %v, want %v", got, sales)
	}
	if got := groups("all", "department"); len(got) != 2 || got[0] != (group{"R&D", 300, 1}) || got[1] != sales {
		t.Errorf("all-time departments %v", got)
	}
	// default (no by): departments; no period: all time
	if got := groups("", ""); len(got) != 2 || got[0].name != "R&D" {
		t.Errorf("default groups %v", got)
	}
	if got := groups("week", "location"); len(got) != 1 || got[0] != (group{"Berlin", 100, 1}) {
		t.Errorf("week locations %v", got)
	}
	wantLoc := []group{{"Berlin", 400, 2}}
	if midMonth != nil {
		wantLoc = append(wantLoc, group{"Hamburg", 70, 1})
	}
	if got := groups("all", "location"); len(got) != len(wantLoc) || got[0] != wantLoc[0] || (len(got) > 1 && got[1] != wantLoc[1]) {
		t.Errorf("all-time locations %v, want %v", got, wantLoc)
	}

	// Realtime credit: a new point goes into the week, month and all-time keys alike.
	e.s.Board.Add(ctx, tn, c, 5)
	if got := board("week"); len(got) != 2 || got[1] != (entry{c.String(), 5}) {
		t.Errorf("week board after credit %v", got)
	}
	for _, p := range []string{"month", "all"} {
		found := false
		for _, x := range board(p) {
			if x.id == c.String() {
				found = true
				if want := map[string]float64{"month": 5, "all": 305}[p]; x.pts != want {
					t.Errorf("%s points of c after credit = %v, want %v", p, x.pts, want)
				}
			}
		}
		if !found {
			t.Errorf("c missing on the %s board after credit", p)
		}
	}
}
