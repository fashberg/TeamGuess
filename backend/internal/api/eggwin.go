package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/game"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// eggWinsPerHour: POST /game/egg-win attempts per person and hour (points only for the first wins of the day).
const eggWinsPerHour = 30

// gameEggWin: POST /api/game/egg-win {"personIds": [...]} – hidden bonus in the org chart (company edition) or the
// family tree (family edition). Company: the ids are org chart ids (GET /directory/chart); the selection must be a
// union of complete teams forming one connected subtree (game.ValidEggSelection). Family: the ids are family person
// ids of the viewer's tree (GET /family/tree, same visibility filter; hidden/unknown persons and pets are invalid);
// the selection must be a connected union of complete families (game.ValidFamilyEggSelection). 50 points per
// selected person, booked like game points (points + XP + level, points_ledger, leaderboard) for the first
// game.EggRewardedWins solves per player and tenant-local day (both editions share the table and counting); later
// solves are still valid but earn 0 points.
// 200 {"points", "people", "round", "capped"} | 400 invalid_selection.
func (s *Server) gameEggWin(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	var in struct {
		PersonIDs []uuid.UUID `json:"personIds"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if len(in.PersonIDs) > game.EggMaxPeople {
		writeErr(w, 400, "invalid_selection")
		return
	}
	pr := principal(r)
	userID := pr.UserID
	day := time.Now().In(t.Location()).Format(time.DateOnly)
	var people, points, round int
	var lvl game.LevelInfo
	var levelUp bool
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		var n int
		var ok bool
		if t.IsFamily() {
			c, err := s.loadFamCtx(r.Context(), tx, t, userID, pr.Role, false)
			if err != nil {
				return err
			}
			n, ok = game.ValidFamilyEggSelection(c.eggPersons(), in.PersonIDs)
		} else {
			dir, err := s.Engine.Directory(r.Context(), tx, t.ID)
			if err != nil {
				return err
			}
			n, ok = game.ValidEggSelection(dir.OrgChart(), in.PersonIDs)
		}
		if !ok {
			return game.ValidationError{Code: "invalid_selection"}
		}
		people, points = n, n*game.EggPointsPerPerson
		var err error
		if round, err = store.RecordEggWin(r.Context(), tx, t.ID, userID, day, people, points, game.EggRewardedWins); err != nil {
			return err
		}
		if round > game.EggRewardedWins {
			points = 0
			return nil
		}
		lvl, levelUp, err = bookEggPoints(r.Context(), tx, t.ID, userID, points, "easter_egg")
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	capped := round > game.EggRewardedWins
	slog.InfoContext(r.Context(), "audit: easter egg solved", "tenant", t.ID.String(), "user", userID.String(),
		"people", people, "points", points, "round", round)
	if capped {
		writeJSON(w, 200, map[string]any{"points": 0, "people": people, "round": round, "capped": true})
		return
	}
	s.publishEggPoints(r, t, userID, points, lvl, levelUp)
	writeJSON(w, 200, map[string]any{"points": points, "people": people, "round": round, "capped": false})
}

// gameEggBoard: POST /api/game/egg-board {"personIds": [...]} – "board meeting" bonus of the hidden org chart game
// (company edition): the selection (org chart ids) contains all top-level people (no visible manager) and there
// are at least two of them (game.ValidEggBoardSelection). game.EggBoardPoints once per player and tenant-local day
// (own counter, independent of the team solves), booked like egg-win; later solves that day earn 0.
// 200 {"points", "capped"} | 400 invalid_selection | 403 edition.
func (s *Server) gameEggBoard(w http.ResponseWriter, r *http.Request) {
	t := tenantFrom(r.Context())
	if t.IsFamily() {
		writeErr(w, http.StatusForbidden, "edition")
		return
	}
	var in struct {
		PersonIDs []uuid.UUID `json:"personIds"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "bad_request")
		return
	}
	if len(in.PersonIDs) > game.EggMaxPeople {
		writeErr(w, 400, "invalid_selection")
		return
	}
	userID := principal(r).UserID
	day := time.Now().In(t.Location()).Format(time.DateOnly)
	points, round := game.EggBoardPoints, 0
	var lvl game.LevelInfo
	var levelUp bool
	err := s.DB.InTenant(r.Context(), t.ID, func(tx pgx.Tx) error {
		dir, err := s.Engine.Directory(r.Context(), tx, t.ID)
		if err != nil {
			return err
		}
		if !game.ValidEggBoardSelection(dir.OrgChart(), in.PersonIDs) {
			return game.ValidationError{Code: "invalid_selection"}
		}
		if round, err = store.RecordEggBoardWin(r.Context(), tx, t.ID, userID, day, points); err != nil {
			return err
		}
		if round > 1 {
			points = 0
			return nil
		}
		lvl, levelUp, err = bookEggPoints(r.Context(), tx, t.ID, userID, points, "easter_egg_board")
		return err
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	capped := round > 1
	slog.InfoContext(r.Context(), "audit: easter egg board solved", "tenant", t.ID.String(), "user", userID.String(),
		"points", points, "round", round)
	if !capped {
		s.publishEggPoints(r, t, userID, points, lvl, levelUp)
	}
	writeJSON(w, 200, map[string]any{"points": points, "capped": capped})
}

// bookEggPoints credits egg bonus points like game points: player_stats (points, XP, level) + points_ledger.
func bookEggPoints(ctx context.Context, tx pgx.Tx, tenantID, userID uuid.UUID, points int, reason string) (game.LevelInfo, bool, error) {
	return game.BookPoints(ctx, tx, tenantID, userID, points, reason)
}

// publishEggPoints: leaderboard update + realtime events after a rewarded egg solve.
func (s *Server) publishEggPoints(r *http.Request, t store.Tenant, userID uuid.UUID, points int, lvl game.LevelInfo, levelUp bool) {
	s.Board.Add(r.Context(), t, userID, points)
	s.Hub.ToTenant(r.Context(), t.ID, realtime.Event{Type: "leaderboard", Data: map[string]any{"userId": userID, "points": points}})
	if levelUp {
		s.Hub.ToUser(r.Context(), userID, realtime.Event{Type: "level_up", Data: lvl})
	}
}

// eggPersons: the persons of the viewer's family tree (exactly the nodes of GET /family/tree) with their visible
// parents, current partners and exes, for game.ValidFamilyEggSelection.
func (c *famCtx) eggPersons() []game.FamilyEggPerson {
	out := make([]game.FamilyEggPerson, 0, len(c.rows))
	for id := range c.rows {
		p := c.person(id)
		if p == nil {
			continue
		}
		ep := game.FamilyEggPerson{ID: id, Pet: p.IsPet()}
		for _, par := range c.g.Parents(id) {
			if c.sees(par) {
				ep.Parents = append(ep.Parents, par)
			}
		}
		for _, pt := range c.g.Partners(id) {
			if !c.sees(pt.Other) {
				continue
			}
			if pt.Current {
				ep.Partners = append(ep.Partners, pt.Other)
			} else {
				ep.Exes = append(ep.Exes, pt.Other)
			}
		}
		out = append(out, ep)
	}
	return out
}
