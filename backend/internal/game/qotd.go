package game

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/store"
)

// Question of the day: selected at midnight (tenant's local time), deliberately hard and frozen identically
// for everyone (answers, reveal); only the order of the answers is shuffled per person.
// Only an import that removes an involved person (deactivated, opt-out) leads to a correction or
// a replacement.

// Difficulty window for personalized candidates: hard, but not broken (< 20 % gets deactivated anyway).
const (
	qotdMinPlays    = 5
	qotdMaxAccuracy = 0.55
	qotdDifficulty  = 3
)

// hardTemplates: autogen question types for the QotD in difficulty tiers, hardest first. Within a
// tier they are shuffled (otherwise e.g. "Who is …?" with similar names would come every day). Short code questions only with
// short codes enabled (Template.Shortcodes, checked in Generate).
var hardTemplates = [][]string{
	{"similar_name_photo", "code_photo", "reports_to"}, // similar names/short codes (level 13: most similar distractors)
	{"manager_of", "name_spelling", "surname_spelling", "dept_code", "photo_code"},
	{"name_photo", "photo_department", "name_title", "years_at_company", "photo_who"},
}

// pickHardQotD picks a hard question and freezes it.
func (e *Engine) pickHardQotD(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, day time.Time, avoidQuestion *uuid.UUID) (*store.QotD, error) {
	return e.pickHardQotDFor(ctx, tx, tenant, dir, day, []*uuid.UUID{avoidQuestion}, uuid.Nil, false)
}

// pickHardQotDFor: pickHardQotD for one player (personal question of the day: dir is the player's directory; the
// player is never the subject, creator or an answer). player uuid.Nil = tenant-wide. Personalized questions in
// avoid (nil entries ignored) are not picked. noMature: no mature question (player under 14, mature.go).
func (e *Engine) pickHardQotDFor(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, day time.Time, avoid []*uuid.UUID, player uuid.UUID, noMature bool) (*store.QotD, error) {
	x := &store.QotD{TenantID: tenant.ID, Day: day, Difficulty: qotdDifficulty}
	active, err := store.ListActiveQuestions(ctx, tx)
	if err != nil {
		return nil, err
	}
	var cands []store.Question
	for _, q := range active {
		acc := float64(q.Correct) / float64(max(q.Plays, 1))
		if q.Plays >= qotdMinPlays && acc <= qotdMaxAccuracy && dir.Get(q.CreatorID) != nil &&
			!avoided(avoid, q.ID) && (player == uuid.Nil || q.CreatorID != player) && !(noMature && q.Mature) {
			cands = append(cands, q)
		}
	}
	// the hardest three, one of them at random (otherwise it would be the same every day)
	sort.Slice(cands, func(i, j int) bool {
		return float64(cands[i].Correct)/float64(cands[i].Plays) < float64(cands[j].Correct)/float64(cands[j].Plays)
	})
	for _, i := range rand.Perm(min(len(cands), 3)) {
		q := cands[i]
		if inst, ok := e.materialize(dir, q, player, tenant.Settings.Shortcodes); ok {
			if player != uuid.Nil && inst.CorrectIndex < len(inst.Payload.Options) {
				if ref := inst.Payload.Options[inst.CorrectIndex].Ref; ref != nil && dir.PlayerID(player) == *ref {
					continue // company question about the player themselves
				}
			}
			id, creator := q.ID, q.CreatorID
			x.QuestionID, x.SubjectID = &id, &creator
			return x, freeze(x, inst.Payload, inst.CorrectIndex, inst.Difficulty)
		}
	}
	// autogen: highest tier (most similar distractors), hard question types preferred
	disabled, err := store.DisabledAutogen(ctx, tx)
	if err != nil {
		return nil, err
	}
	rng := newRng()
	o := GenOpts{Level: hardLevel, Shortcodes: tenant.Settings.Shortcodes}
	if g := hardAutogen(dir, o, rng, func(key string) bool { return disabled[key] }, player); g != nil {
		tmpl, subj := g.Template, g.SubjectID
		x.Template, x.SubjectID = &tmpl, &subj
		return x, freeze(x, store.StoredPayload{InstancePayload: store.InstancePayload{Kind: "auto", Template: g.Template,
			TextDe: g.TextDe, TextEn: g.TextEn, Image: g.Image, Options: g.Options, Difficulty: g.Difficulty,
			PhotoOnly: g.PhotoOnly}, Reveal: g.Reveal}, g.Correct, g.Difficulty)
	}
	return nil, ErrQotDUnavailable
}

// avoided: id is one of the (non-nil) ids in avoid.
func avoided(avoid []*uuid.UUID, id uuid.UUID) bool {
	for _, a := range avoid {
		if a != nil && *a == id {
			return true
		}
	}
	return false
}

// hardLevel: level for QotD generation (highest tier, all question types unlocked).
const hardLevel = 13

// familyHardTemplates: hard question types of family tenants (QotD), hardest first.
var familyHardTemplates = [][]string{
	{"fam_kinship_person", "fam_kinship_label", "fam_godchild_of", "fam_count_cousins", "fam_wedding_year_church", "fam_deceased_year"},
	{"fam_maiden_who", "fam_ex_partner_of", "fam_same_generation", "fam_godparent_of", "fam_count_grandchildren", "fam_wedding_year_civil",
		"fam_nickname_who", "fam_real_name"},
	{"fam_name_photo", "fam_birth_year", "fam_older", "fam_maiden_name", "fam_photo_who", "fam_partner_of", "fam_pet_owner", "fam_nickname_of"},
}

func hardAutogen(dir *Directory, o GenOpts, rng *rand.Rand, skip func(string) bool, player uuid.UUID) *Generated {
	self := uuid.Nil // personal question of the day: never about the player
	if player != uuid.Nil {
		self = dir.PlayerID(player)
	}
	if len(dir.Users) < 5 {
		return nil
	}
	groups := hardTemplates
	if dir.IsFamily() {
		groups = familyHardTemplates
	}
	for _, group := range groups {
		keys := append([]string(nil), group...)
		rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
		for _, key := range keys {
			t := TemplateByKey(key)
			if t == nil || !t.Allowed(o) {
				continue
			}
			// rare conditions (similar names, short codes): draw subject from the matching pool
			var pool []*store.DirEntry
			if t.Pool != nil {
				if pool = t.Pool(dir); len(pool) == 0 {
					continue
				}
			}
			for attempt := 0; attempt < 15; attempt++ {
				subject := dir.RandomSubject(rng)
				if pool != nil {
					subject = pool[rng.IntN(len(pool))]
				}
				if skip(key+"|"+subject.ID.String()) || (self != uuid.Nil && subject.ID == self) {
					continue
				}
				if g, ok := Generate(dir, t, subject, player, Tier(o.Level), o, rng); ok {
					return g
				}
			}
		}
	}
	return nil
}

func freeze(x *store.QotD, p store.StoredPayload, correct, difficulty int) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	x.Payload, x.CorrectIndex, x.Difficulty = b, &correct, max(difficulty, qotdDifficulty)
	x.OptionRefs = make([]uuid.UUID, len(p.Options))
	for i, o := range p.Options {
		if o.Ref != nil {
			x.OptionRefs[i] = *o.Ref
		}
	}
	return nil
}

// EnsureQotD sets the question of the day (scheduler shortly after midnight; otherwise on first fetch).
// Legacy data without a frozen payload is replaced once.
func (e *Engine) EnsureQotD(ctx context.Context, tx pgx.Tx, tenant store.Tenant, day time.Time) (store.QotD, error) {
	cur, err := store.GetQotD(ctx, tx, day)
	if err == nil && cur.Payload != nil {
		if fresh, changed, err := freshPhotoKeys(ctx, tx, tenant.ID, cur.Payload); err != nil {
			return store.QotD{}, err
		} else if changed {
			cur.Payload = fresh
			if err := store.SetQotD(ctx, tx, cur, true); err != nil {
				return store.QotD{}, err
			}
		}
		return cur, nil
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.QotD{}, err
	}
	dir, err := e.Directory(ctx, tx, tenant.ID)
	if err != nil {
		return store.QotD{}, err
	}
	var avoid *uuid.UUID // not the same personalized question twice in a row
	if y, err := store.GetQotD(ctx, tx, day.AddDate(0, 0, -1)); err == nil {
		avoid = y.QuestionID
	}
	x, err := e.pickHardQotD(ctx, tx, tenant, dir, day, avoid)
	if err != nil {
		return store.QotD{}, err
	}
	if err := store.SetQotD(ctx, tx, *x, cur.Payload == nil && cur.Day.Equal(day)); err != nil {
		return store.QotD{}, err
	}
	return store.GetQotD(ctx, tx, day)
}

// ensurePersonalQotD: the player's question of the day, created lazily on the first call of the day and frozen for
// the player. Used with the family visibility filter (dir = the player's view) and as a replacement for players
// excluded from the tenant-wide question (dir = tenant directory; avoidToday = today's tenant-wide question).
// A frozen question is checked against dir: missing distractors are replaced, a missing subject/correct answer
// leads to a new question (like RepairQotD). noMature (player under 14): a mature question is never picked, a frozen
// one (flagged later) is replaced.
func (e *Engine) ensurePersonalQotD(ctx context.Context, tx pgx.Tx, tenant store.Tenant, dir *Directory, userID uuid.UUID, day time.Time, avoidToday *uuid.UUID, noMature bool) (store.QotD, error) {
	cur, err := store.GetPersonalQotD(ctx, tx, userID, day)
	exists := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.QotD{}, err
	}
	if exists && cur.Payload != nil {
		if fresh, changed, err := freshPhotoKeys(ctx, tx, tenant.ID, cur.Payload); err != nil {
			return store.QotD{}, err
		} else if changed {
			cur.Payload = fresh
			if err := store.SetPersonalQotD(ctx, tx, userID, cur, true); err != nil {
				return store.QotD{}, err
			}
		}
		active := true
		if cur.QuestionID != nil {
			q, err := store.GetQuestion(ctx, tx, *cur.QuestionID)
			active = err == nil && q.Status == "active" && !(noMature && q.Mature)
		}
		changed, replace, err := repairQotD(dir, &cur, active, newRng())
		if err != nil {
			return store.QotD{}, err
		}
		var p store.StoredPayload
		if err := json.Unmarshal(cur.Payload, &p); err != nil {
			return store.QotD{}, err
		}
		if !replace && payloadVisible(dir, cur.SubjectID, nil, p) {
			if changed {
				if err := store.SetPersonalQotD(ctx, tx, userID, cur, true); err != nil {
					return store.QotD{}, err
				}
			}
			return cur, nil
		}
	}
	var avoid *uuid.UUID // not the same personalized question twice in a row
	if y, err := store.GetPersonalQotD(ctx, tx, userID, day.AddDate(0, 0, -1)); err == nil {
		avoid = y.QuestionID
	}
	x, err := e.pickHardQotDFor(ctx, tx, tenant, dir, day, []*uuid.UUID{avoid, avoidToday}, userID, noMature)
	if err != nil {
		return store.QotD{}, err
	}
	if err := store.SetPersonalQotD(ctx, tx, userID, *x, exists); err != nil {
		return store.QotD{}, err
	}
	return store.GetPersonalQotD(ctx, tx, userID, day)
}

// photoKeyRe: a profile photo key in a frozen payload – "<tenant>/photos/<owner>[-version].jpg".
var photoKeyRe = regexp.MustCompile(`[0-9a-f-]{36}/photos/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})[0-9a-zA-Z-]*\.jpg`)

// freshPhotoKeys points the photos of a frozen question of the day at the owners' current photo versions: auto
// crop, directory sync and uploads store a new version and delete the old file, which would leave the frozen
// question with broken images for the rest of the day.
func freshPhotoKeys(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, payload []byte) ([]byte, bool, error) {
	s := string(payload)
	prefix := tenantID.String() + "/photos/"
	found := map[string]uuid.UUID{}
	var owners []uuid.UUID
	for _, m := range photoKeyRe.FindAllStringSubmatch(s, -1) {
		if !strings.HasPrefix(m[0], prefix) {
			continue
		}
		if _, ok := found[m[0]]; !ok {
			o, err := uuid.Parse(m[1])
			if err != nil {
				continue
			}
			found[m[0]] = o
			owners = append(owners, o)
		}
	}
	if len(owners) == 0 {
		return payload, false, nil
	}
	cur, err := store.CurrentPhotoKeys(ctx, tx, owners)
	if err != nil {
		return nil, false, err
	}
	changed := false
	for old, o := range found {
		if k, ok := cur[o]; ok && k != old && strings.HasPrefix(k, prefix) {
			s = strings.ReplaceAll(s, `"`+old+`"`, `"`+k+`"`)
			changed = true
		}
	}
	return []byte(s), changed, nil
}

// excludedFromQotD: whoever is the target or created the question (or is its correct answer) cannot play the
// tenant-wide QotD today – they get a personal replacement question instead (see QotD).
func excludedFromQotD(x store.QotD, userID uuid.UUID) bool {
	if x.SubjectID != nil && *x.SubjectID == userID {
		return true
	}
	if x.CorrectIndex != nil && *x.CorrectIndex < len(x.OptionRefs) && x.OptionRefs[*x.CorrectIndex] == userID {
		return true
	}
	return false
}

// QotD returns the status of the question of the day; start=true issues the ticket (content identical for all,
// answer order shuffled per person).
func (e *Engine) QotD(ctx context.Context, tenant store.Tenant, userID uuid.UUID, start bool) (*QotDState, error) {
	state := &QotDState{Bonus: QotDBonus}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		local, day := dayStart(tenant, time.Now())
		// family visibility filter: a personal question of the day, picked from the player's view
		var pdir *Directory
		if tenant.FamilyVisibilityOn() {
			d, view, err := e.ViewerDirectory(ctx, tx, tenant, userID)
			if err != nil {
				return err
			}
			if view != nil {
				pdir, state.Personal = d, true
			}
		}
		played, err := store.QotDResult(ctx, tx, userID, local)
		if err != nil {
			return err
		}
		if played != nil {
			if pdir == nil { // replacement question of the day (excluded from the tenant-wide one)
				if _, err := store.GetPersonalQotD(ctx, tx, userID, day); err == nil {
					state.Personal = true
				} else if !errors.Is(err, store.ErrNotFound) {
					return err
				}
			}
			if played.Result == nil && time.Since(played.IssuedAt) < instanceTTL(*played) {
				state.Available = true
				state.Question, err = viewOf(*played)
				state.Question = withHint(state.Question, tenant, played.CorrectIndex)
				return err
			}
			state.Available, state.Played = true, true
			state.Correct = played.Result != nil && *played.Result == "correct"
			return nil
		}
		minor, err := IsUnder14(ctx, tx, tenant, userID) // mature.go: no mature question of the day under 14
		if err != nil {
			return err
		}
		var x store.QotD
		if pdir != nil {
			x, err = e.ensurePersonalQotD(ctx, tx, tenant, pdir, userID, day, nil, minor)
		} else {
			x, err = e.EnsureQotD(ctx, tx, tenant, day)
		}
		if errors.Is(err, ErrQotDUnavailable) {
			return nil
		} else if err != nil {
			return err
		}
		self := userID // family: the subject/correct answer is a person id
		dir, err := e.Directory(ctx, tx, tenant.ID)
		if err == nil {
			self = dir.PlayerID(userID)
		}
		excluded := func(x store.QotD) bool {
			return excludedFromQotD(x, userID) || excludedFromQotD(x, self) || x.CorrectIndex == nil
		}
		tooMature := false // today's tenant-wide question is mature and the player is under 14
		if minor && pdir == nil {
			if tooMature, err = questionMature(ctx, tx, x.QuestionID); err != nil {
				return err
			}
		}
		if (excluded(x) || tooMature) && pdir == nil && dir != nil && x.CorrectIndex != nil {
			// the player is the subject/creator/answer of today's tenant-wide question (or is under 14 and it is
			// mature): a personal replacement question of the day (frozen per player and day like with the
			// visibility filter)
			x, err = e.ensurePersonalQotD(ctx, tx, tenant, dir, userID, day, x.QuestionID, minor)
			if errors.Is(err, ErrQotDUnavailable) {
				return nil
			} else if err != nil {
				return err
			}
			state.Personal = true
		}
		if excluded(x) {
			state.Personal = state.Personal && pdir != nil
			return nil
		}
		var payload store.StoredPayload
		if err := json.Unmarshal(x.Payload, &payload); err != nil {
			return err
		}
		// the current 14+ flag (staff may change it after the question was frozen)
		if payload.Mature, err = questionMature(ctx, tx, x.QuestionID); err != nil {
			return err
		}
		if minor && payload.Mature { // safety net: never a mature question under 14
			state.Personal = state.Personal && pdir != nil
			return nil
		}
		state.Available = true
		if !start {
			return nil
		}
		// level threshold: the question of the day also requires enough own questions
		st, err := store.GetStats(ctx, tx, userID)
		if err != nil {
			return err
		}
		if g, err := e.QuestionGate(ctx, tx, userID, LevelFromXP(st.XP).Level); err != nil {
			return err
		} else if g.Locked {
			return QuestionsRequiredError{Gate: g}
		}
		kind := "auto"
		if x.QuestionID != nil {
			kind = "personalized"
		}
		// content frozen identically for all, answer order shuffled per person (no comparing notes among bots)
		payload, correct := shuffleOptions(payload, *x.CorrectIndex)
		payload.OptionRefs = x.OptionRefs // frozen payload has no option refs (json:"-")
		inst := store.NewInstance{TenantID: tenant.ID, UserID: userID, Kind: kind, QuestionID: x.QuestionID,
			Template: x.Template, SubjectID: x.SubjectID, Payload: payload, CorrectIndex: correct,
			Difficulty: x.Difficulty, IsQotd: true}
		if kind == "personalized" {
			inst.SubjectID = nil // for personalized questions SubjectID is internal only (creator)
		}
		kid, err := IsKid(ctx, tx, tenant, userID) // kids mode: longer clock, fixed on the instance
		if err != nil {
			return err
		}
		inst.AnswerTTLMs = kidsTTLMs(kid)
		id, err := store.InsertInstance(ctx, tx, inst)
		if err != nil {
			return err
		}
		now := time.Now()
		state.Question = withHint(newView(id, payload.InstancePayload, true, now, nil, now, instanceTTL(store.Instance{AnswerTTLMs: inst.AnswerTTLMs})),
			tenant, correct)
		return nil
	})
	return state, err
}

// repairQotD checks a frozen QotD against the current directory.
// replace=true: target person / creator / correct answer missing → replace the whole question.
// Otherwise missing distractor people are replaced by others (same position).
func repairQotD(dir *Directory, x *store.QotD, questionActive bool, rng *rand.Rand) (changed, replace bool, err error) {
	if x.Payload == nil || x.CorrectIndex == nil {
		return false, false, nil
	}
	if (x.QuestionID != nil && !questionActive) || (x.SubjectID != nil && dir.Get(*x.SubjectID) == nil) {
		return false, true, nil
	}
	if c := *x.CorrectIndex; c < len(x.OptionRefs) && x.OptionRefs[c] != uuid.Nil && dir.Get(x.OptionRefs[c]) == nil {
		return false, true, nil
	}
	var p store.StoredPayload
	if err := json.Unmarshal(x.Payload, &p); err != nil {
		return false, false, err
	}
	used := map[uuid.UUID]bool{}
	if x.SubjectID != nil {
		used[*x.SubjectID] = true
	}
	names := map[string]bool{}
	for i, ref := range x.OptionRefs {
		used[ref] = true
		if i < len(p.Options) {
			names[p.Options[i].De] = true
		}
	}
	for i, ref := range x.OptionRefs {
		if ref == uuid.Nil || dir.Get(ref) != nil || i >= len(p.Options) {
			continue
		}
		needPhoto := p.Options[i].Image != "" || p.PhotoOnly
		var repl *store.DirEntry
		for _, j := range rng.Perm(len(dir.Users)) {
			c := dir.Users[j]
			if !used[c.ID] && !names[c.Name] && (!needPhoto || c.PhotoKey != nil) {
				repl = c
				break
			}
		}
		if repl == nil {
			return false, true, nil // no replacement possible → new question
		}
		used[repl.ID], names[repl.Name] = true, true
		o := store.PayloadOption{De: repl.Name, En: repl.Name}
		if p.PhotoOnly {
			o = store.PayloadOption{} // photo only, name stays secret
		}
		if needPhoto {
			o.Image = *repl.PhotoKey
		}
		p.Options[i] = o
		x.OptionRefs[i] = repl.ID
		changed = true
	}
	if changed {
		if x.Payload, err = json.Marshal(p); err != nil {
			return false, false, err
		}
	}
	return changed, false, nil
}

// RepairQotD runs after every import: fixes or replaces today's QotD if involved people are missing.
func (e *Engine) RepairQotD(ctx context.Context, tenantID uuid.UUID) error {
	tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return err
	}
	e.InvalidateDirectory(tenantID)
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		_, day := dayStart(tenant, time.Now())
		x, err := store.GetQotD(ctx, tx, day)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		dir, err := e.Directory(ctx, tx, tenantID)
		if err != nil {
			return err
		}
		active := true
		if x.QuestionID != nil {
			q, err := store.GetQuestion(ctx, tx, *x.QuestionID)
			active = err == nil && q.Status == "active"
		}
		changed, replace, err := repairQotD(dir, &x, active, newRng())
		if err != nil {
			return err
		}
		switch {
		case replace:
			nx, err := e.pickHardQotD(ctx, tx, tenant, dir, day, x.QuestionID)
			if errors.Is(err, ErrQotDUnavailable) {
				return nil
			} else if err != nil {
				return err
			}
			slog.Info("qotd replaced after import", "tenant", tenant.Slug)
			return store.SetQotD(ctx, tx, *nx, true)
		case changed:
			slog.Info("qotd corrected after import", "tenant", tenant.Slug)
			return store.SetQotD(ctx, tx, x, true)
		}
		return nil
	})
}
