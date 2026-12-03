package game

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/db"
	"github.com/teamguess/backend/internal/leaderboard"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/secret"
	"github.com/teamguess/backend/internal/storage"
	"github.com/teamguess/backend/internal/store"
)

var (
	ErrNoQuestion      = errors.New("keine Frage verfügbar")
	ErrAlreadyAnswered = errors.New("Frage wurde bereits beantwortet")
	ErrExpired         = errors.New("Frage ist abgelaufen")
	ErrQotDPlayed      = errors.New("Frage des Tages bereits gespielt")
	ErrQotDUnavailable = errors.New("heute keine Frage des Tages verfügbar")
)

const defaultPersonalizedShare = 0.7

// RecentPersonWindow: the same person should reappear only after at least this many questions.
const RecentPersonWindow = 10

// Engine is the game's service layer.
type Engine struct {
	DB      *db.DB
	Hub     *realtime.Hub
	Board   *leaderboard.Board
	Storage storage.Store
	Box     *secret.Box
	RDB     *redis.Client // AI daily quota; nil = no limit
	Face    FaceAnalyzer  // Gesichts-Match: local photo analysis (nil = model/runtime not available)
	// AsyncGenders: refresh inferred genders shortly after every InvalidateDirectory (server; off in tests)
	AsyncGenders bool

	dirMu    sync.Mutex
	dirs     map[uuid.UUID]dirCache
	editions map[uuid.UUID]bool            // tenant id → family edition (immutable)
	viewDirs map[[2]uuid.UUID]viewDirEntry // (tenant, user) → directory cut to the family visibility view (visibility.go)
	dist     distLRU                       // distances player ↔ people (distcache.go)

	trainer trainerCache // learning trainer: switch + knowledge per player (trainer.go)
	kids    kidsCache    // kids mode: effective kids per tenant (kids.go)

	// live duel timers (duel.go); DuelTimersOff disables them (tests resolve deadlines lazily)
	duelMu        sync.Mutex
	duelTimers    map[uuid.UUID]*time.Timer
	DuelTimersOff bool
}

type dirCache struct {
	dir    *Directory
	loaded time.Time
}

func NewEngine(d *db.DB, hub *realtime.Hub, board *leaderboard.Board, st storage.Store, box *secret.Box) *Engine {
	return &Engine{DB: d, Hub: hub, Board: board, Storage: st, Box: box, dirs: map[uuid.UUID]dirCache{}}
}

// Directory returns the cached directory index (5 minutes).
func (e *Engine) Directory(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) (*Directory, error) {
	e.dirMu.Lock()
	c, ok := e.dirs[tenantID]
	e.dirMu.Unlock()
	if ok && time.Since(c.loaded) < 5*time.Minute {
		return c.dir, nil
	}
	var dir *Directory
	if fam, err := e.isFamily(ctx, tenantID); err != nil {
		return nil, err
	} else if fam { // family edition: persons from the kinship graph
		g, err := store.LoadFamilyGraph(ctx, tx)
		if err != nil {
			return nil, err
		}
		dir = NewFamilyDirectory(g)
	} else {
		entries, err := store.LoadDirectory(ctx, tx)
		if err != nil {
			return nil, err
		}
		dir = NewDirectory(entries)
	}
	// Gesichts-Match traits of the photos (empty when the feature is off: switching off deletes them)
	traits, err := store.LoadPhotoTraits(ctx, tx)
	if err != nil {
		return nil, err
	}
	dir.AttachTraits(traits)
	colors, err := store.LoadPhotoColors(ctx, tx) // colour grids (independent of Gesichts-Match)
	if err != nil {
		return nil, err
	}
	dir.AttachColors(colors)
	activity, err := store.LoadPlayerActivity(ctx, tx) // distractors of own questions prefer active players
	if err != nil {
		return nil, err
	}
	dir.AttachActivity(activity)
	e.dirMu.Lock()
	e.dirs[tenantID] = dirCache{dir: dir, loaded: time.Now()}
	e.dirMu.Unlock()
	return dir, nil
}

// isFamily: tenant edition (immutable → cached for the process lifetime).
func (e *Engine) isFamily(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	e.dirMu.Lock()
	fam, ok := e.editions[tenantID]
	e.dirMu.Unlock()
	if ok {
		return fam, nil
	}
	t, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	e.dirMu.Lock()
	if e.editions == nil {
		e.editions = map[uuid.UUID]bool{}
	}
	e.editions[tenantID] = t.IsFamily()
	e.dirMu.Unlock()
	return t.IsFamily(), nil
}

func (e *Engine) InvalidateDirectory(tenantID uuid.UUID) {
	e.InvalidateDirectoryOnly(tenantID)
	if e.AsyncGenders {
		e.refreshGendersSoon(tenantID) // names may have changed (gender.go)
	}
}

// InvalidateDirectoryOnly clears the cached directory without the gender refresh.
func (e *Engine) InvalidateDirectoryOnly(tenantID uuid.UUID) {
	e.dirMu.Lock()
	delete(e.dirs, tenantID)
	e.dirMu.Unlock()
}

// QuestionView is the client view of a served question. Images are handles of the instance (MediaHandle).
type QuestionView struct {
	ID uuid.UUID `json:"id"`
	store.InstancePayload
	IsQotd    bool      `json:"isQotd"`
	ExpiresAt time.Time `json:"expiresAt"`
	IssuedAt  time.Time `json:"issuedAt"`
	// remaining time until expiry (from issue) when generating the response – independent of the client clock
	RemainingMs int64 `json:"remainingMs"`
	// AnswerSeconds: the question's answer clock (60, kids mode 120); Kids: served in kids mode (no time pressure:
	// slow answers keep ×1, no wrong-answer penalty)
	AnswerSeconds int  `json:"answerSeconds"`
	Kids          bool `json:"kids,omitempty"`
	// already shown (e.g. after reload): this many ms since the display confirmation
	ShownElapsedMs *int64 `json:"shownElapsedMs,omitempty"`
	// demo tenants only: hint lamp on the correct answer after AfterMs (never sent for normal tenants – anti-cheat)
	Hint *AnswerHint `json:"hint,omitempty"`
}

// AnswerHint: index of the correct answer, lit up by the client AfterMs after the question is displayed.
type AnswerHint struct {
	Index   int   `json:"index"`
	AfterMs int64 `json:"afterMs"`
}

// DemoHintDelay: the hint lamp lights up this long after the question is displayed (demo tenants).
const DemoHintDelay = 3 * time.Second

// withHint adds the hint lamp for demo tenants; for all other tenants the view stays unchanged.
func withHint(v *QuestionView, tenant store.Tenant, correct int) *QuestionView {
	if v != nil && tenant.Settings.Demo && correct >= 0 {
		v.Hint = &AnswerHint{Index: correct, AfterMs: DemoHintDelay.Milliseconds()}
	}
	return v
}

func newView(id uuid.UUID, p store.InstancePayload, qotd bool, issued time.Time, shown *time.Time, now time.Time, ttl time.Duration) *QuestionView {
	v := &QuestionView{ID: id, InstancePayload: clientPayload(id, p), IsQotd: qotd, ExpiresAt: issued.Add(ttl),
		IssuedAt: issued, RemainingMs: max(int64(issued.Add(ttl).Sub(now)/time.Millisecond), 0),
		AnswerSeconds: int(ttl / time.Second), Kids: ttl > answerTTL}
	if shown != nil {
		ms := max(int64(now.Sub(*shown)/time.Millisecond), 0)
		v.ShownElapsedMs = &ms
	}
	return v
}

func viewOf(inst store.Instance) (*QuestionView, error) {
	var p store.StoredPayload
	if err := json.Unmarshal(inst.Payload, &p); err != nil {
		return nil, err
	}
	return newView(inst.ID, p.InstancePayload, inst.IsQotd, inst.IssuedAt, inst.ShownAt, time.Now(), instanceTTL(inst)), nil
}

// Next returns the next question: open question, otherwise personalized (preferred) or auto-generated.
// Never-answered, expired questions are counted as a timeout first (no dodging by reloading).
func (e *Engine) Next(ctx context.Context, tenant store.Tenant, userID uuid.UUID) (*QuestionView, error) {
	view, err := e.next(ctx, tenant, userID, true)
	var ab abandonedError
	if errors.As(err, &ab) {
		if _, err := e.closeAbandoned(ctx, tenant, ab.list); err != nil {
			return nil, err
		}
		view, err = e.next(ctx, tenant, userID, false)
	}
	return view, err
}

func (e *Engine) next(ctx context.Context, tenant store.Tenant, userID uuid.UUID, checkAbandoned bool) (*QuestionView, error) {
	var view *QuestionView
	var touchSubject uuid.UUID // newly served autogen question → last_shown_at after the commit
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		now := time.Now()
		if open, err := store.GetOpenInstance(ctx, tx, userID, false, now); err == nil {
			view, err = viewOf(open)
			view = withHint(view, tenant, open.CorrectIndex)
			return err
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if checkAbandoned {
			list, err := store.AbandonedInstances(ctx, tx, userID, now.Add(-abandonedWindow), now, 0)
			if err != nil {
				return err
			}
			if len(list) > 0 {
				return abandonedError{list: list}
			}
		}
		stats, err := store.GetStats(ctx, tx, userID)
		if err != nil {
			return err
		}
		if g, err := e.QuestionGate(ctx, tx, userID, LevelFromXP(stats.XP).Level); err != nil {
			return err
		} else if g.Locked {
			return QuestionsRequiredError{Gate: g}
		}
		// daily limit ("enough for today") – open questions above may still be answered
		if u, err := e.DailyUsage(ctx, tx, tenant, userID); err != nil {
			return err
		} else if u.Reached() {
			return DailyLimitError{Usage: u}
		}
		dir, err := e.Directory(ctx, tx, tenant.ID)
		if err != nil {
			return err
		}
		if len(dir.Users) < MinPeopleToPlay { // team still being set up: invite colleagues first
			return TooFewPeopleError{Have: len(dir.Users), Need: MinPeopleToPlay}
		}
		// family visibility filter: questions only about (and with answers among) the persons the player sees
		dir, fview, err := e.viewerDir(ctx, tx, tenant, dir, userID)
		if err != nil {
			return err
		}
		if fview != nil && len(dir.Users) < MinPeopleToPlay {
			return ErrFamilyViewTooSmall
		}
		dist := e.Distances(ctx, tenant.ID, dir, userID)
		gate, err := e.personalizedGate(ctx, tx, tenant, userID, stats)
		if err != nil {
			return err
		}
		if gate.noMature, err = IsUnder14(ctx, tx, tenant, userID); err != nil { // mature.go
			return err
		}
		share := tenant.Settings.PersonalizedShare
		if share <= 0 {
			share = defaultPersonalizedShare
		}
		recent, err := store.RecentPersons(ctx, tx, userID, RecentPersonWindow)
		if err != nil {
			return err
		}
		// First with the recently shown people blocked, if necessary (small tenants) without.
		var inst *store.NewInstance
		for _, avoid := range []map[uuid.UUID]bool{recent, nil} {
			personalizedFirst := rand.Float64() < share
			if personalizedFirst {
				if inst, err = e.pickPersonalized(ctx, tx, tenant, dir, userID, stats.Level, dist, avoid, gate); err != nil || inst != nil {
					break
				}
			}
			if inst, err = e.pickAuto(ctx, tx, tenant, dir, userID, stats.Level, dist, avoid); err != nil || inst != nil {
				break
			}
			if !personalizedFirst { // fallback: personalized, even if the draw fell on autogen
				if inst, err = e.pickPersonalized(ctx, tx, tenant, dir, userID, stats.Level, dist, avoid, gate); err != nil || inst != nil {
					break
				}
			}
		}
		if err != nil {
			return err
		}
		if inst == nil && fview != nil {
			return ErrFamilyViewTooSmall
		}
		if inst == nil {
			return ErrNoQuestion
		}
		if inst.Kind == "auto" && inst.SubjectID != nil {
			touchSubject = *inst.SubjectID
		}
		if dir.IsFamily() { // more persons in play → more points (and fewer with a small circle)
			inst.Payload.PointsFactor = PeopleFactor(len(dir.Users))
		}
		kid, err := IsKid(ctx, tx, tenant, userID) // kids mode: longer clock, fixed on the instance
		if err != nil {
			return err
		}
		inst.AnswerTTLMs = kidsTTLMs(kid)
		id, err := store.InsertInstance(ctx, tx, *inst)
		if err != nil {
			return err
		}
		now = time.Now()
		view = withHint(newView(id, inst.Payload.InstancePayload, false, now, nil, now, instanceTTL(store.Instance{AnswerTTLMs: inst.AnswerTTLMs})),
			tenant, inst.CorrectIndex)
		return nil
	})
	if err == nil && view != nil && touchSubject != uuid.Nil {
		e.touchAutogen(ctx, tenant.ID, view.Template, touchSubject)
	}
	return view, err
}

// touchAutogen / recordAutogen: stats of auto-generated questions in their own short transaction after the commit.
// Many players hit the same row (esp. special questions) – in the game transaction the lock would be held until
// the commit, making all requests wait in line.
func (e *Engine) touchAutogen(ctx context.Context, tenantID uuid.UUID, template string, subject uuid.UUID) {
	if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		return store.TouchAutogenShown(ctx, tx, tenantID, template, subject)
	}); err != nil {
		slog.Warn("autogen touch", "err", err)
	}
}

type autogenResult struct {
	template string
	subject  uuid.UUID
	result   string
}

func (e *Engine) recordAutogen(ctx context.Context, tenantID uuid.UUID, r autogenResult) {
	if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		a, err := store.RecordAutogenResult(ctx, tx, tenantID, r.template, r.subject, r.result)
		if err != nil {
			return err
		}
		if reason := CheckRules(QuestionStats{Plays: a.Plays, Correct: a.Correct, Skips: a.Skips}); reason != "" && !strings.HasPrefix(a.Template, SpecialPrefix) {
			return store.SetAutogenDisabled(ctx, tx, tenantID, a.Template, a.SubjectID, true, &reason)
		}
		return nil
	}); err != nil {
		slog.Warn("autogen stats", "err", err)
	}
}

// persGate: which own questions a player may get (onboarding, see PersonalizedAfter).
type persGate struct {
	none        bool                   // no own questions at all yet
	companyOnly bool                   // only company/family questions
	met         map[uuid.UUID]struct{} // learning trainer: people already asked about automatically (nil = no restriction)
	noMature    bool                   // player under 14: no mature questions (mature.go)
}

// personalizedGate: first CompanyQuestionsAfter questions automatic only, then company/family questions too, from
// PersonalizedAfter on everything – with the learning trainer only about people the player has met in automatic
// questions (knowledge entries).
func (e *Engine) personalizedGate(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID, stats store.PlayerStats) (persGate, error) {
	switch n := stats.Answered + stats.Skipped; {
	case n < CompanyQuestionsAfter:
		return persGate{none: true}, nil
	case n < PersonalizedAfter:
		return persGate{companyOnly: true}, nil
	}
	on, know, err := e.Trainer(ctx, tx, tenant, userID)
	if err != nil || !on {
		return persGate{}, err
	}
	return persGate{met: know.subjects()}, nil
}

// allows: q may be served (sought = the person the question is about, as directory id).
func (g persGate) allows(q store.Question, sought uuid.UUID) bool {
	switch {
	case g.none:
		return false
	case g.companyOnly:
		return q.Category == CategoryCompany
	case g.met != nil && q.Category != "general": // general free-text questions are not about a person
		_, ok := g.met[sought]
		return ok
	}
	return true
}

// pickPersonalized picks from unseen active questions weighted by rank_score; target people in the
// tier's distance band are slightly preferred (factor 0.6..1).
func (e *Engine) pickPersonalized(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, userID uuid.UUID, level int, dist *Distances, avoid map[uuid.UUID]bool, gate persGate) (*store.NewInstance, error) {
	if gate.none {
		return nil, nil
	}
	all, err := store.CandidateQuestionsFor(ctx, tx, userID, 30, gate.noMature)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	band := BandFor(Tier(level))
	cands := all[:0]
	var weights []float64
	for _, q := range all {
		sought := q.CreatorID // creator is the target person
		if q.Category == CategoryOther && q.SubjectPersonID != nil {
			sought = *q.SubjectPersonID // about someone else (both modes): the subject
		} else if (q.Category == CategoryCompany || q.Category == CategoryOther) && len(q.Options) > 0 {
			if ref, ok := q.Options[0].PersonRef(); ok {
				sought = ref // company question / about someone else: correct person
			}
		}
		if !avoid[sought] && gate.allows(q, dir.PlayerID(sought)) && !(gate.noMature && q.Mature) {
			w := q.RankScore + 0.05
			if d, ok := dist.Of(dir.PlayerID(sought)); ok { // family: creator user → person
				w *= 0.6 + 0.4*band.Weight(d)
			}
			cands = append(cands, q)
			weights = append(weights, w)
		}
	}
	for len(cands) > 0 {
		total := 0.0
		for _, w := range weights {
			total += w
		}
		r := rand.Float64() * total
		idx := 0
		for i, w := range weights {
			r -= w
			if r <= 0 {
				idx = i
				break
			}
		}
		q := cands[idx]
		if inst, ok := e.materializeFor(dir, q, userID, tenant.Settings.Shortcodes, dist); ok {
			inst.TenantID = tenant.ID
			if err := store.TouchQuestionShown(ctx, tx, q.ID); err != nil {
				return nil, err
			}
			return inst, nil
		}
		cands = append(cands[:idx], cands[idx+1:]...)
		weights = append(weights[:idx], weights[idx+1:]...)
	}
	return nil, nil
}

// materialize fills "random" options, resolves references and shuffles (shortcodes: short codes enabled for the tenant).
func (e *Engine) materialize(dir *Directory, q store.Question, userID uuid.UUID, shortcodes bool) (*store.NewInstance, bool) {
	return e.materializeFor(dir, q, userID, shortcodes, nil)
}

// materializeFor is like materialize; dist (optional): random people preferably at a similar distance to the
// player as the correct person.
func (e *Engine) materializeFor(dir *Directory, q store.Question, userID uuid.UUID, shortcodes bool, dist *Distances) (*store.NewInstance, bool) {
	if dist != nil && dist.dir != dir {
		dist = nil
	}
	if dir.view != nil { // visibility filter: every fixed person answer must be visible (no silent replacement)
		for _, o := range q.Options {
			if ref, ok := o.PersonRef(); ok && dir.hiddenByView(ref) {
				return nil, false
			}
		}
	}
	if q.Category == CategoryCompany { // no creator in the directory needed
		opts, rv, photoOnly, ok := companyOptions(dir, q, userID, shortcodes, dist)
		if !ok {
			return nil, false
		}
		inst := personalizedInstance(q, opts, rv, userID, "")
		inst.Payload.PhotoOnly = photoOnly
		return inst, true
	}
	creator := dir.Get(q.CreatorID)
	if creator == nil {
		return nil, false // creator no longer active or opted out
	}
	opts := make([]store.PayloadOption, 0, 4)
	usedUser := map[uuid.UUID]bool{creator.ID: true, userID: true, dir.PlayerID(userID): true}
	usedDept := map[uuid.UUID]bool{}
	var rv *store.Reveal
	photoOnly := false
	answer := creator                // the person who is the correct answer (target person)
	if q.Category == CategoryOther { // about someone else: the subject – never the player or the creator
		switch {
		case q.Target == "freetext": // mode 2 "question about the person": text answers, the subject must be visible
			if q.SubjectPersonID == nil {
				return nil, false
			}
			if s := companyPerson(dir, *q.SubjectPersonID); s == nil || usedUser[s.ID] {
				return nil, false // subject excluded, invisible, deleted – or the player themselves
			}
		case q.Target != "person" || len(q.Options) == 0:
			return nil, false
		default: // mode 1 "the person is the answer": the subject is options[0]
			ref, ok := q.Options[0].PersonRef()
			if !ok {
				return nil, false
			}
			if answer = companyPerson(dir, ref); answer == nil || usedUser[answer.ID] {
				return nil, false // subject excluded, invisible, deleted – or the player themselves
			}
		}
	}

	switch q.Target {
	case "person":
		// people named in the question ("Wer ist der Bruder von Lukas?") are no answer options
		for _, u := range namedIn(dir, q) {
			usedUser[u] = true
		}
		var near *Distances // distances from the target person, computed on the first random option
		for i, o := range q.Options {
			var p *store.DirEntry
			switch {
			case i == 0 && answer != creator: // about someone else: the subject (even if named in the text)
				p = answer
			case o.Kind == "self":
				p = creator
			case o.Kind == store.OptionUser || o.Kind == store.OptionPerson: // family: person id (legacy "user": login id → its person)
				if o.Ref != nil && !usedUser[*o.Ref] {
					// opted out, invisible or a pet → replaced by a random person
					if p = companyPerson(dir, *o.Ref); p != nil && usedUser[p.ID] {
						p = nil
					}
				}
			}
			if p == nil { // random or no longer available: a plausible person (distractors.go)
				if near == nil {
					near = dir.ComputeDistances(answer.ID)
				}
				p = personalDistractor(dir, usedUser, dist, near, answer)
			}
			if p == nil {
				return nil, false
			}
			usedUser[p.ID] = true
			id := p.ID
			opts = append(opts, store.PayloadOption{De: p.Name, En: p.Name, Image: photo(p), Ref: &id})
		}
		rv = revealOf(dir, answer)
		rv.Highlight = "name"
	case "department":
		if creator.DepartmentID == nil {
			return nil, false
		}
		usedDept[*creator.DepartmentID] = true
		for _, id := range creator.ExtraDeptIDs { // additional departments would also be correct
			usedDept[id] = true
		}
		for _, o := range q.Options {
			var name string
			switch o.Kind {
			case "self":
				name, _ = dir.DeptName(*creator.DepartmentID)
			case "department":
				if o.Ref != nil && !usedDept[*o.Ref] {
					if n, ok := dir.DeptName(*o.Ref); ok {
						name = n
						usedDept[*o.Ref] = true
					}
				}
			}
			if name == "" {
				name = randomDept(dir, usedDept)
			}
			if name == "" {
				return nil, false
			}
			opts = append(opts, store.PayloadOption{De: name, En: name})
		}
		rv = revealOf(dir, creator)
		rv.Highlight = "department"
	default: // freetext (general, about someone else mode 2); image answers only from converted family questions
		images := 0
		for _, o := range q.Options {
			de, en := o.De, o.En
			if de == "" {
				de = en
			}
			if en == "" {
				en = de
			}
			po := store.PayloadOption{De: de, En: en}
			if o.Kind == "image" && o.Media != "" {
				po.Image = o.Media
				images++
			}
			opts = append(opts, po)
		}
		photoOnly = images == len(q.Options) && images > 0
	}
	if len(opts) != 4 {
		return nil, false
	}
	creatorName := ""
	if q.Category == "general" { // for personal questions the name would give away the answer
		creatorName = creator.Name
	}
	inst := personalizedInstance(q, opts, rv, userID, creatorName)
	inst.Payload.PhotoOnly = photoOnly
	return inst, true
}

// personalizedInstance shuffles the answers (index 0 = correct) and builds the payload.
func personalizedInstance(q store.Question, opts []store.PayloadOption, rv *store.Reveal, userID uuid.UUID, creatorName string) *store.NewInstance {
	perm := rand.Perm(4)
	shuffled := make([]store.PayloadOption, 4)
	correct := 0
	for newIdx, oldIdx := range perm {
		shuffled[newIdx] = opts[oldIdx]
		if oldIdx == 0 {
			correct = newIdx
		}
	}
	textDe, textEn := q.Text("de"), q.Text("en")
	payload := store.StoredPayload{InstancePayload: store.InstancePayload{Kind: "personalized", Category: q.Category,
		TextDe: textDe, TextEn: textEn, Options: shuffled, Difficulty: 2, Mature: q.Mature}, Reveal: rv}
	if q.ImageKey != nil {
		payload.Image = *q.ImageKey
	}
	payload.CreatorName = creatorName
	qid := q.ID
	return &store.NewInstance{UserID: userID, Kind: "personalized", QuestionID: &qid, Payload: payload,
		CorrectIndex: correct, Difficulty: 2}
}

// randomUserNear: random person at a similar distance as ref (|Δ| ≤ 1, if needed ≤ 3), otherwise randomUser.
func randomUserNear(dir *Directory, used map[uuid.UUID]bool, dist *Distances, ref *store.DirEntry) *store.DirEntry {
	if dist != nil && ref != nil {
		var free []*store.DirEntry
		for _, u := range dir.Users {
			if !used[u.ID] {
				free = append(free, u)
			}
		}
		if near := dist.sameDistance(ref, free, 1); len(near) > 0 {
			return near[rand.IntN(len(near))]
		}
	}
	return randomUser(dir, used)
}

// namedIn: the people named in the question text (either language): full name, or a given name only one
// person has ("Wer ist der Bruder von Lukas?").
func namedIn(dir *Directory, q store.Question) []uuid.UUID {
	text := strings.ToLower(deref(q.TextDe) + "\n" + deref(q.TextEn))
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && r != '-' }) {
		words[w] = true
	}
	given := map[string][]uuid.UUID{}
	var out []uuid.UUID
	for _, u := range dir.Users {
		if n := strings.ToLower(strings.TrimSpace(u.Name)); strings.Contains(n, " ") && strings.Contains(text, n) {
			out = append(out, u.ID)
		}
		if g := strings.ToLower(strings.TrimSpace(deref(u.GivenName))); g != "" {
			given[g] = append(given[g], u.ID)
		}
	}
	for g, ids := range given {
		if len(ids) == 1 && words[g] {
			out = append(out, ids[0])
		}
	}
	return out
}

func randomUser(dir *Directory, used map[uuid.UUID]bool) *store.DirEntry {
	if len(dir.Users) == 0 {
		return nil
	}
	for i := 0; i < 50; i++ {
		c := dir.Users[rand.IntN(len(dir.Users))]
		if !used[c.ID] {
			return c
		}
	}
	return nil
}

func randomDept(dir *Directory, used map[uuid.UUID]bool) string {
	for _, i := range rand.Perm(len(dir.depts)) {
		d := dir.depts[i]
		if !used[d.ID] {
			used[d.ID] = true
			return d.Name
		}
	}
	return ""
}

// SpecialShare: fraction of special questions (numbers/commonalities) among the automatic questions.
const SpecialShare = 0.15

// pickAuto generates a question on the fly matching the level (occasionally a special question).
func (e *Engine) pickAuto(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, userID uuid.UUID, level int, dist *Distances, avoid map[uuid.UUID]bool) (*store.NewInstance, error) {
	if len(dir.Users) < 5 {
		return nil, nil
	}
	disabled, err := store.DisabledAutogen(ctx, tx)
	if err != nil {
		return nil, err
	}
	seen, err := store.RecentAutogenSeen(ctx, tx, userID, time.Now().Add(-14*24*time.Hour))
	if err != nil {
		return nil, err
	}
	dir.SeenEquivalents(seen)
	rng := rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	var g *Generated
	if !dir.IsFamily() && rng.Float64() < SpecialShare { // family: counts are ordinary templates, no specials
		if g, err = e.pickSpecial(ctx, tx, tenant, dir, level, rng, func(key string) bool { return disabled[key] || seen[key] }); err != nil {
			return nil, err
		}
	}
	o := GenOpts{Level: level, Shortcodes: tenant.Settings.Shortcodes, Dist: dist, Edition: dir.Edition()}
	if g == nil {
		on, know, err := e.Trainer(ctx, tx, tenant, userID)
		if err != nil {
			return nil, err
		}
		if on { // learning trainer: prefer the unknown (without trainer: selection as before)
			o.Know = know.View(dir, userID, time.Now())
		}
	}
	if g == nil {
		g = GenerateRandom(dir, userID, o, rng, func(key string) bool { return disabled[key] || seen[key] }, avoid)
	}
	if g == nil {
		// everything seen recently: allow repeats, but no deactivated ones.
		g = GenerateRandom(dir, userID, o, rng, func(key string) bool { return disabled[key] }, avoid)
	}
	if g == nil {
		return nil, nil
	}
	// Next sets last_shown_at after the commit (touchAutogen) – no row lock during the transaction
	tmpl, subj := g.Template, g.SubjectID
	return &store.NewInstance{TenantID: tenant.ID, UserID: userID, Kind: "auto", Template: &tmpl, SubjectID: &subj,
		Payload: store.StoredPayload{InstancePayload: store.InstancePayload{Kind: "auto", Template: g.Template,
			Category: g.Category, TextDe: g.TextDe, TextEn: g.TextEn, Image: g.Image, Options: g.Options,
			Difficulty: g.Difficulty, PhotoOnly: g.PhotoOnly},
			Reveal: g.Reveal},
		CorrectIndex: g.Correct, Difficulty: g.Difficulty}, nil
}

// pickSpecial draws an active special template matching the level (none seen recently).
func (e *Engine) pickSpecial(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, level int, rng *rand.Rand, skip func(string) bool) (*Generated, error) {
	specials, err := store.ListSpecials(ctx, tx, true)
	if err != nil {
		return nil, err
	}
	for _, i := range rng.Perm(len(specials)) {
		t := specials[i]
		key := SpecialPrefix + t.ID.String()
		if t.MinLevel > level || skip(key+"|"+t.ID.String()) {
			continue
		}
		if g, ok := GenerateSpecial(dir, t, tenant.Name, rng); ok {
			return g, nil
		}
	}
	return nil, nil
}

// GenerateRandom picks template (weighted by tier) and subject at random; skip filters "template|subject",
// avoid blocks people who were just shown (subject and target person).
func GenerateRandom(dir *Directory, player uuid.UUID, o GenOpts, rng *rand.Rand, skip func(string) bool, avoid map[uuid.UUID]bool) *Generated {
	tier := Tier(o.Level)
	var eligible []*Template
	var weights []float64
	total := 0.0
	know := o.Know
	if know != nil && know.dir != dir {
		know = nil // different directory state
	}
	player = dir.PlayerID(player) // family: user id → person id
	templates := templatesFor(dir, o)
	for i := range templates {
		t := &templates[i]
		if t.Allowed(o) && (t.Pool == nil || len(t.Pool(dir)) > 0) {
			f := FacetOf(t.Key)
			// learning trainer: unknown facets more often; basics (face/name, department) first
			w := t.WeightAt(tier) * know.TemplateFactor(f) * BasicsFactor(f, tier, know)
			eligible = append(eligible, t)
			weights = append(weights, w)
			total += w
		}
	}
	if len(dir.Users) == 0 || len(eligible) == 0 {
		return nil // empty tenant (e.g. not yet imported)
	}
	picker := newSubjectPicker(dir, o.Dist, player)
	picker.know = know
	for attempt := 0; attempt < 40; attempt++ {
		r := rng.Float64() * total
		t := eligible[len(eligible)-1]
		for i, w := range weights {
			if r -= w; r <= 0 {
				t = eligible[i]
				break
			}
		}
		// effective tier up front: the "easier variant" also takes a closer person (tier's distance band).
		eff := EffectiveTier(tier, rng)
		facet := FacetOf(t.Key)
		var subject *store.DirEntry
		if t.Pool != nil {
			subject = know.pickFrom(t.Pool(dir), facet, rng)
		} else {
			subject = picker.pick(rng, eff, facet)
		}
		if avoid[subject.ID] || (skip != nil && skip(t.Key+"|"+subject.ID.String())) {
			continue
		}
		if g, ok := Generate(dir, t, subject, player, eff, o, rng); ok {
			if g.Reveal != nil && ((g.Reveal.UserID != nil && avoid[*g.Reveal.UserID]) || (g.Reveal.ManagerID != nil && avoid[*g.Reveal.ManagerID]) || (g.Reveal.PersonID != nil && *g.Reveal.PersonID != subject.ID && avoid[*g.Reveal.PersonID])) {
				continue // e.g. "Who is the manager?" – target person just appeared
			}
			return g
		}
	}
	return nil
}

// TemplateWeight: question types of the current tier appear twice as often as easier ones – easy ones stay in the mix.
func TemplateWeight(minTier, tier int) float64 {
	if minTier == tier {
		return 2
	}
	return 1
}

// EffectiveTier: from tier 2 on every third question is an easier variant (distractors less similar),
// so experienced players also get a sense of achievement.
func EffectiveTier(tier int, rng *rand.Rand) int {
	if tier > 1 && rng.Float64() < 1.0/3 {
		return 1 + rng.IntN(tier-1)
	}
	return tier
}
