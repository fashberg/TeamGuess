package game

import (
	"context"
	"math/rand/v2"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Lobby screen quiz (GET /api/lobby): questions generated fresh per request for a kiosk display. Nothing is
// written – no question instances, no autogen/question stats, no "shown" timestamps – so nobody's game is affected.
//
//   - general: questions about the company/family as a whole – active company questions (curated by the admins;
//     family: family questions) alternating with special questions (counts, "most frequent", company edition only).
//     They have no player perspective.
//   - perspective: an ordinary automatic question generated as if a random active player were playing (their level,
//     their distances; family: within that person's visibility view) – only for variety. The person is never shown:
//     the screen is a public quiz, so questions addressing the player ("du/dein", "you/your", "Wer ist deine
//     Tante?") are skipped (lobbyAnonymous) and nothing viewer-relative is put into the reveal.
//
// All questions are multiple choice with four options (nothing that needs typing or other interaction).

const (
	LobbyGeneral     = "general"
	LobbyPerspective = "perspective"
	// lobbyMaxLevel caps the perspective player's level: the audience in front of the screen doesn't know the
	// person, so the hardest tiers (similar names, tiny distance bands) would be guesswork.
	lobbyMaxLevel = 6
	// lobbyPlayerPool: the most recently active players considered for the perspective questions.
	lobbyPlayerPool = 50
)

// LobbyQuestion: one prepared quiz question incl. the correct index and the reveal (image fields are media keys).
type LobbyQuestion struct {
	Kind        string             `json:"kind"` // general | perspective
	Perspective *store.LobbyPlayer `json:"-"`
	Template    string             `json:"template,omitempty"`
	Category    string             `json:"category,omitempty"`
	TextDe      string             `json:"textDe"`
	TextEn      string             `json:"textEn"`
	Image       string             `json:"image,omitempty"`
	Options     []store.PayloadOption
	Correct     int
	PhotoOnly   bool
	Reveal      *store.Reveal
	Difficulty  int        `json:"-"`                // live duel: scoring
	SubjectID   *uuid.UUID `json:"-"`                // person asked about (nil: none, e.g. counts)
	Mature      bool       `json:"mature,omitempty"` // only for players aged 14+ (never on the lobby screen)
	// Newbies: per option, the person behind it started less than 6 weeks ago (lobby screen: 🌱 stamp on the photo)
	Newbies []bool `json:"-"`
}

// LobbyQuiz prepares up to general + perspective questions (fewer if the tenant has too little material; missing
// general questions are filled with perspective ones). Order: general and perspective alternating.
func (e *Engine) LobbyQuiz(ctx context.Context, tenant store.Tenant, general, perspective int) ([]LobbyQuestion, error) {
	var gen, persp []LobbyQuestion
	var base *Directory
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		dir, err := e.Directory(ctx, tx, tenant.ID)
		if err != nil {
			return err
		}
		base = dir
		if len(dir.Users) < MinPeopleToPlay {
			return nil
		}
		disabled, err := store.DisabledAutogen(ctx, tx)
		if err != nil {
			return err
		}
		players, err := store.LobbyPlayers(ctx, tx, lobbyPlayerPool)
		if err != nil {
			return err
		}
		hidden, err := store.LeaderboardHiddenUsers(ctx, tx)
		if err != nil {
			return err
		}
		for id := range hidden { // family: the linked persons too
			if pid := dir.PlayerID(id); pid != id {
				hidden[pid] = true
			}
		}
		rng := rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
		rng.Shuffle(len(players), func(i, j int) { players[i], players[j] = players[j], players[i] })
		used := map[uuid.UUID]bool{} // people already asked about in this loop
		for id := range hidden {
			used[id] = true // never as subject (GenerateRandom's avoid); options are checked by lobbyShows
		}

		// General questions. Family tenants with the visibility filter: built within a random player's view (no
		// fixed person outside every circle shows up), otherwise on the whole directory.
		gdir := dir
		if tenant.FamilyVisibilityOn() {
			gdir = nil
			for _, p := range players {
				if d, view, err := e.viewerDir(ctx, tx, tenant, dir, p.ID); err != nil {
					return err
				} else if view != nil && len(d.Users) >= MinPeopleToPlay {
					gdir = d
					break
				}
			}
		}
		if gdir != nil {
			// public kiosk: never mature questions
			if gen, err = e.lobbyGeneral(ctx, tx, tenant, gdir, general, rng, disabled, used, hidden, false); err != nil {
				return err
			}
		}
		perspective += general - len(gen)
		persp, err = e.lobbyPerspective(ctx, tx, tenant, dir, players, perspective, rng, disabled, used, hidden)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]LobbyQuestion, 0, len(gen)+len(persp))
	for i := 0; i < len(gen) || i < len(persp); i++ {
		if i < len(gen) {
			out = append(out, gen[i])
		}
		if i < len(persp) {
			out = append(out, persp[i])
		}
	}
	if base != nil {
		now := time.Now()
		for i := range out {
			out[i].Newbies = make([]bool, len(out[i].Options))
			for j, o := range out[i].Options {
				if o.Ref != nil {
					if p := base.Get(*o.Ref); p != nil {
						out[i].Newbies[j] = IsNewbie(p.HireDate, now)
					}
				}
			}
		}
	}
	return out, nil
}

// lobbyGeneral: active company questions alternating with special questions (company edition). allowMature: mature
// questions may be used (duel between players aged 14+; never on the lobby screen).
func (e *Engine) lobbyGeneral(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, n int, rng *rand.Rand,
	disabled map[string]bool, used, hidden map[uuid.UUID]bool, allowMature bool) ([]LobbyQuestion, error) {
	all, err := store.ListCompanyQuestions(ctx, tx)
	if err != nil {
		return nil, err
	}
	var company []store.Question
	for _, q := range all {
		if q.Status == "active" && (allowMature || !q.Mature) {
			company = append(company, q)
		}
	}
	rng.Shuffle(len(company), func(i, j int) { company[i], company[j] = company[j], company[i] })
	var specials []store.SpecialTemplate
	if !dir.IsFamily() { // family: counts are ordinary templates, no specials (like pickAuto)
		if specials, err = store.ListSpecials(ctx, tx, true); err != nil {
			return nil, err
		}
		rng.Shuffle(len(specials), func(i, j int) { specials[i], specials[j] = specials[j], specials[i] })
	}
	var out []LobbyQuestion
	ci, si := 0, 0
	for len(out) < n && (ci < len(company) || si < len(specials)) {
		wantCompany := len(out)%2 == 0 // alternate, starting with a company question
		if (wantCompany && ci < len(company)) || si >= len(specials) {
			q := company[ci]
			ci++
			inst, ok := e.materializeFor(dir, q, uuid.Nil, tenant.Settings.Shortcodes, nil)
			if !ok || !lobbyShows(inst.Payload.Options, inst.Payload.Reveal, hidden) ||
				!lobbyAnonymous(inst.Payload.TextDe, inst.Payload.TextEn, inst.Payload.Options) {
				continue
			}
			p := inst.Payload
			out = append(out, LobbyQuestion{Kind: LobbyGeneral, Category: p.Category, TextDe: p.TextDe, TextEn: p.TextEn,
				Image: p.Image, Options: p.Options, Correct: inst.CorrectIndex, PhotoOnly: p.PhotoOnly, Reveal: p.Reveal,
				Difficulty: inst.Difficulty, SubjectID: inst.SubjectID, Mature: q.Mature})
			markUsed(used, p.Reveal)
			continue
		}
		t := specials[si]
		si++
		if disabled[SpecialPrefix+t.ID.String()+"|"+t.ID.String()] {
			continue
		}
		if g, ok := GenerateSpecial(dir, t, tenant.Name, rng); ok && lobbyShows(g.Options, g.Reveal, hidden) && lobbyAnonymous(g.TextDe, g.TextEn, g.Options) {
			out = append(out, lobbyFromGenerated(LobbyGeneral, g, nil))
		}
	}
	return out, nil
}

// lobbyPerspective: automatic questions as if a random active player (re-drawn per question) were playing.
func (e *Engine) lobbyPerspective(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, players []store.LobbyPlayer, n int,
	rng *rand.Rand, disabled map[string]bool, used, hidden map[uuid.UUID]bool) ([]LobbyQuestion, error) {
	var out []LobbyQuestion
	skip := func(key string) bool { return disabled[key] }
	shown := map[uuid.UUID]bool{} // each player is the perspective at most once per loop (if there are enough)
	for round := 0; round < 2 && len(out) < n; round++ {
		for i := range players {
			if len(out) >= n {
				break
			}
			p := players[i]
			if shown[p.ID] {
				continue
			}
			pdir, view, err := e.viewerDir(ctx, tx, tenant, dir, p.ID)
			if err != nil {
				return nil, err
			}
			if view != nil && len(pdir.Users) < MinPeopleToPlay {
				continue
			}
			g := e.anonymousQuestion(ctx, tenant, pdir, p.ID, min(max(p.Level, 1), lobbyMaxLevel), rng, skip, used, hidden)
			if g == nil {
				continue
			}
			shown[p.ID] = true
			out = append(out, lobbyFromGenerated(LobbyPerspective, g, &players[i]))
		}
		if len(players) == 0 {
			break
		}
		clear(shown) // second round: small tenants may show a person twice
	}
	return out, nil
}

// anonymousQuestion: one automatic question generated in dir as if player (level) were playing, without any person
// in used as subject, without hidden persons anywhere and without addressing the player (lobbyAnonymous); nil if
// nothing fits. The subject and the revealed person are added to used.
func (e *Engine) anonymousQuestion(ctx context.Context, tenant store.Tenant, dir *Directory, player uuid.UUID, level int,
	rng *rand.Rand, skip func(string) bool, used, hidden map[uuid.UUID]bool) *Generated {
	o := GenOpts{Level: level, Shortcodes: tenant.Settings.Shortcodes, Dist: e.Distances(ctx, tenant.ID, dir, player), Edition: dir.Edition()}
	avoid := map[uuid.UUID]bool{}
	for id := range used {
		avoid[id] = true
	}
	// a draw that involves a hidden person or addresses the player is discarded
	for try := 0; try < 8; try++ {
		g := GenerateRandom(dir, player, o, rng, skip, avoid)
		if g == nil {
			return nil
		}
		if lobbyShows(g.Options, g.Reveal, hidden) && lobbyAnonymous(g.TextDe, g.TextEn, g.Options) {
			used[g.SubjectID] = true
			markUsed(used, g.Reveal)
			return g
		}
	}
	return nil
}

func lobbyFromGenerated(kind string, g *Generated, p *store.LobbyPlayer) LobbyQuestion {
	return LobbyQuestion{Kind: kind, Perspective: p, Template: g.Template, Category: g.Category, TextDe: g.TextDe, TextEn: g.TextEn,
		Image: g.Image, Options: g.Options, Correct: g.Correct, PhotoOnly: g.PhotoOnly, Reveal: g.Reveal, Difficulty: g.Difficulty,
		SubjectID: subjectOf(g)}
}

func subjectOf(g *Generated) *uuid.UUID {
	if g.SubjectID == uuid.Nil {
		return nil
	}
	id := g.SubjectID
	return &id
}

// secondPerson: words addressing the player (German informal + English). Matched as whole words, case-insensitive.
var secondPerson = map[string]bool{
	"du": true, "dich": true, "dir": true, "dein": true, "deine": true, "deinen": true, "deinem": true, "deiner": true, "deines": true,
	"euch": true, "euer": true, "eure": true, "euren": true, "eurem": true, "eurer": true,
	"you": true, "your": true, "yours": true, "yourself": true, "you're": true, "you've": true,
}

// HasSecondPerson: text addresses the reader ("Wer ist deine Tante?", "Who is your aunt?").
func HasSecondPerson(text string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' && r != '’' }) {
		if secondPerson[strings.ReplaceAll(w, "’", "'")] {
			return true
		}
	}
	return false
}

// lobbyAnonymous: question text and answers make sense for an anonymous audience (no second person).
func lobbyAnonymous(de, en string, opts []store.PayloadOption) bool {
	if HasSecondPerson(de) || HasSecondPerson(en) {
		return false
	}
	for _, o := range opts {
		if HasSecondPerson(o.De) || HasSecondPerson(o.En) {
			return false
		}
	}
	return true
}

// lobbyShows: no person hidden from the leaderboards appears in the answers, the reveal or its proof list.
func lobbyShows(opts []store.PayloadOption, rv *store.Reveal, hidden map[uuid.UUID]bool) bool {
	if len(hidden) == 0 {
		return true
	}
	for _, o := range opts {
		if o.Ref != nil && hidden[*o.Ref] {
			return false
		}
	}
	if rv == nil {
		return true
	}
	for _, id := range []*uuid.UUID{rv.UserID, rv.PersonID, rv.SubjectID, rv.ManagerID} {
		if id != nil && hidden[*id] {
			return false
		}
	}
	for _, p := range rv.People {
		if hidden[p.ID] {
			return false
		}
	}
	return true
}

func markUsed(used map[uuid.UUID]bool, rv *store.Reveal) {
	if rv == nil {
		return
	}
	if rv.UserID != nil {
		used[*rv.UserID] = true
	}
	if rv.PersonID != nil {
		used[*rv.PersonID] = true
	}
}
