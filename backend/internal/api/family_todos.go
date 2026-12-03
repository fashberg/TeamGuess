package api

import (
	"context"
	"hash/fnv"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/teamguess/backend/internal/family"
)

// maxFamilyTodos: at most this many items in the to-do response (the card shows a few at a time; count is
// the full number of open to-dos).
const maxFamilyTodos = 30

// Rotation of "Deine Familien-Aufgaben": the open to-dos are a pool; besides the pinned ones (todoRank < 3) the
// order is shuffled per viewer and day (stable within the day, so the list doesn't jump on every refetch), and
// to-dos the viewer put off ("Später") move to the back for todoSkipTTL. Handled to-dos drop out of the pool,
// so the card refills with the next ones while any remain.
const (
	todoSkipTTL = 3 * 24 * time.Hour
	todoSkipMax = 200 // remembered skips per person
	todoKeyMax  = 120
)

func todoSkipKey(userID uuid.UUID) string { return "famtodo:skip:" + userID.String() }

// familyTodo: one item of "Deine Familien-Aufgaben" (§5.2).
type familyTodo struct {
	Kind       string         `json:"kind"`
	PersonID   *uuid.UUID     `json:"personId,omitempty"`
	PersonName string         `json:"personName,omitempty"`
	Kinship    *famKinship    `json:"kinship,omitempty"`
	RelationID *uuid.UUID     `json:"relationId,omitempty"`
	OtherID    *uuid.UUID     `json:"otherId,omitempty"` // relation_suggestion: "person is <preset.kind> of other"
	Fields     []string       `json:"fields,omitempty"`  // self_missing_field: which fields
	Text       string         `json:"text,omitempty"`    // unconfirmed_fact / review_dispute (German)
	TextEn     string         `json:"textEn,omitempty"`
	Points     int            `json:"points"`
	Action     string         `json:"action"` // add_relation | add_person | edit_person | upload_photo | confirm_person | confirm_relation | edit_relation | wedding_yesno | invite | review_relation | confirm_claim | confirm_complete
	Preset     map[string]any `json:"preset,omitempty"`
	// NotRecord: aspect for "Diese Beziehung nicht erfassen" (POST …/persons/{personId}/not-recorded); empty = no option
	NotRecord string `json:"notRecord,omitempty"`
	// Key identifies the to-do across requests (skip, POST /api/family/todos/skip); Pinned: always on top, not skippable
	Key    string `json:"key"`
	Pinned bool   `json:"pinned,omitempty"`
	dist   int
}

// todoKey: kind + person + relation – the same identity the de-duplication in todos() uses.
func todoKey(t familyTodo) string {
	k := t.Kind + ":"
	if t.PersonID != nil {
		k += t.PersonID.String()
	}
	k += ":"
	if t.RelationID != nil {
		k += t.RelationID.String()
	}
	if t.OtherID != nil {
		k += ":" + t.OtherID.String()
	}
	return k
}

// todos computes the viewer's family to-do list (guests: none).
func (c *famCtx) todos() []familyTodo {
	if c.guest() {
		return []familyTodo{}
	}
	var out []familyTodo
	seen := map[string]bool{}
	add := func(t familyTodo) {
		if !c.todoVisible(t) {
			return
		}
		t.Key = todoKey(t)
		t.Pinned = todoRank(t.Kind) < 3
		if !seen[t.Key] {
			seen[t.Key] = true
			out = append(out, t)
		}
	}
	ref := func(id uuid.UUID) *uuid.UUID { return &id }
	if c.me == nil {
		// first login: "Who are you?" – pick an existing person or create yourself
		add(familyTodo{Kind: "link_self", Action: "link_self", Points: 0})
	}
	dist := map[uuid.UUID]int{}
	if c.me != nil {
		me := c.me
		dist = c.g.DistAll(me.ID)
		if !me.Confirmed {
			add(familyTodo{Kind: "confirm_self", PersonID: ref(me.ID), PersonName: me.DisplayName(), Action: "confirm_person"})
		}
		var missing []string
		if me.Birth == nil { // a partial birth date counts as known
			missing = append(missing, "birthDate")
		}
		if me.Residence == "" {
			missing = append(missing, "residence")
		}
		if me.Profession == "" {
			missing = append(missing, "profession")
		}
		if me.PhotoKey == "" {
			missing = append(missing, "photo")
		}
		if len(missing) > 0 {
			add(familyTodo{Kind: "self_missing_field", PersonID: ref(me.ID), PersonName: me.DisplayName(), Fields: missing, Action: "edit_person"})
		}
		// facts about me entered by others: "Stimmt das?"
		for _, fr := range c.g.RelationsOf(me.ID) {
			rel := c.rels[fr.ID]
			if rel.ConfirmedAt != nil || rel.DisputedBy != nil || (rel.CreatedBy != nil && *rel.CreatedBy == c.userID) {
				continue
			}
			other := rel.AID
			if other == me.ID {
				other = rel.BID
			}
			op := c.g.Person(other)
			k := c.relationKinship(rel, me.ID)
			by := c.names[derefID(rel.CreatedBy)]
			if by == "" {
				by = "Jemand"
			}
			byEn := c.names[derefID(rel.CreatedBy)]
			if byEn == "" {
				byEn = "Someone"
			}
			add(familyTodo{Kind: "unconfirmed_fact", RelationID: ref(rel.ID), PersonID: ref(other), PersonName: op.DisplayName(),
				Text:   by + " hat eingetragen: " + op.DisplayName() + " ist " + c.g.LabelYour(k, "de", op) + ".",
				TextEn: byEn + " added: " + op.DisplayName() + " is " + c.g.LabelYour(k, "en", op) + ".",
				Action: "confirm_relation", dist: 0})
		}
		// weddings of my own and my parents' marriages, one question per kind: "Haben A & B kirchlich geheiratet?" –
		// yes → the dates editor (known dates prefilled), no → "no church wedding / not known" (noChurch); asked until a
		// date or the flag is recorded. Both parents reach the same marriage: one to-do per relation and kind.
		weddings := map[string]bool{}
		for _, pid := range append([]uuid.UUID{me.ID}, c.g.Parents(me.ID)...) {
			for _, pt := range c.g.Partners(pid) {
				if !pt.Married || c.notRecorded(pid, aspectWedding) || c.notRecorded(pt.Other, aspectWedding) {
					continue
				}
				a, b := c.g.Person(pid), c.g.Person(pt.Other)
				for _, w := range []struct {
					kind, which string
					open        bool
				}{{"wedding_civil", "civil", pt.Civil == nil && !pt.NoCivil}, {"wedding_church", "church", pt.Church == nil && !pt.NoChurch}} {
					key := w.kind + pt.RelationID.String()
					if !w.open || weddings[key] {
						continue
					}
					weddings[key] = true
					add(familyTodo{Kind: w.kind, RelationID: ref(pt.RelationID), PersonID: ref(pid),
						PersonName: a.DisplayName() + " & " + b.DisplayName(), Action: "wedding_yesno", NotRecord: aspectWedding, dist: dist[pid],
						Preset: map[string]any{"which": w.which, "civilDate": dateStr(pt.Civil), "churchDate": dateStr(pt.Church)}})
				}
			}
		}
	}
	// pending claims of persons the viewer entered: "Ist <login> wirklich <person>?"
	for id, p := range c.g.Persons {
		if !p.ClaimPending || p.UserID == nil || c.isMe(id) || p.CreatedBy == nil || *p.CreatedBy != c.userID {
			continue
		}
		login, loginEn := c.nameOr(p.UserID, "Jemand"), c.nameOr(p.UserID, "Someone")
		add(familyTodo{Kind: "confirm_claim", PersonID: ref(id), PersonName: p.DisplayName(), Action: "confirm_claim",
			Text: "Ist " + login + " wirklich " + p.DisplayName() + "?", TextEn: "Is " + loginEn + " really " + p.DisplayName() + "?"})
	}
	// relatives
	for id, p := range c.g.Persons {
		if c.isMe(id) {
			continue
		}
		d, related := dist[id]
		if p.IsPet() {
			if len(c.g.Owners(id)) == 0 {
				if !c.notRecorded(id, aspectOwner) {
					add(familyTodo{Kind: "pet_owner_missing", PersonID: ref(id), PersonName: p.DisplayName(), Points: familyRelationPoints,
						Action: "add_relation", Preset: map[string]any{"kind": "owner", "kinds": []string{"owner"}, "otherId": id},
						NotRecord: aspectOwner, dist: 9})
				}
			} else if p.PhotoKey == "" && c.isOwnerOf(id) && !c.notRecorded(id, aspectPhoto) {
				add(familyTodo{Kind: "missing_photo", PersonID: ref(id), PersonName: p.DisplayName(), Action: "upload_photo",
					NotRecord: aspectPhoto, dist: 1})
			}
			continue
		}
		if len(c.g.RelationsOf(id)) == 0 {
			if !c.notRecorded(id, aspectRelations) {
				add(familyTodo{Kind: "isolated_person", PersonID: ref(id), PersonName: p.DisplayName(), Points: familyRelationPoints,
					Action: "add_relation", Preset: map[string]any{"personId": id}, NotRecord: aspectRelations, dist: 9})
			}
			continue
		}
		if !related {
			continue
		}
		kin := c.kinshipFor(id)
		if d <= 3 {
			if t, ok := c.parentsTodo(p); ok {
				t.Kinship, t.dist = kin, d
				add(t)
			}
		}
		if d <= 3 && p.Birth == nil && !c.notRecorded(id, aspectBirthday) {
			add(familyTodo{Kind: "missing_birthday", PersonID: ref(id), PersonName: p.DisplayName(), Kinship: kin, Action: "edit_person",
				NotRecord: aspectBirthday, dist: d})
		}
		if d <= 2 && p.PhotoKey == "" && !p.IsPrivate(family.FieldPhoto) && c.canPhoto(p) && !c.notRecorded(id, aspectPhoto) {
			add(familyTodo{Kind: "missing_photo", PersonID: ref(id), PersonName: p.DisplayName(), Kinship: kin, Action: "upload_photo",
				NotRecord: aspectPhoto, dist: d})
		}
		if d <= 3 && p.UserID == nil && !p.Deceased && c.t.PlayersInvite() && !c.notRecorded(id, aspectInvite) { // closed beta: admins invite
			if age, ok := p.AgeToday(c.now); ok && age >= family.MinorAge {
				add(familyTodo{Kind: "invite", PersonID: ref(id), PersonName: p.DisplayName(), Kinship: kin, Action: "invite",
					NotRecord: aspectInvite, dist: d})
			}
		}
	}
	// two parents of the same child without a partner edge
	for id := range c.g.Persons {
		ps := c.g.Parents(id)
		if len(ps) != 2 {
			continue
		}
		linked := false
		for _, pt := range c.g.Partners(ps[0]) {
			linked = linked || pt.Other == ps[1]
		}
		if linked || c.notRecorded(ps[0], aspectPartner) || c.notRecorded(ps[1], aspectPartner) {
			continue
		}
		d, ok := dist[ps[0]]
		if c.me != nil && (!ok || d > 3) {
			continue
		}
		a, b := c.g.Person(ps[0]), c.g.Person(ps[1])
		de, en := c.coupleTexts(a, b)
		add(familyTodo{Kind: "missing_partner", PersonID: ref(ps[0]), PersonName: a.DisplayName() + " & " + b.DisplayName(),
			Text: de, TextEn: en, Points: familyRelationPoints, Action: "add_relation", NotRecord: aspectPartner,
			Preset: map[string]any{"kind": "partner", "kinds": []string{"married", "partner"}, "personId": ps[0], "otherId": ps[1]}, dist: d})
	}
	// no pets at all in the family (once)
	hasPet := false
	for _, p := range c.g.Persons {
		hasPet = hasPet || p.IsPet()
	}
	if !hasPet && c.me != nil && !c.notRecorded(c.me.ID, aspectPets) { // "Ich habe keine" hides it for the viewer
		add(familyTodo{Kind: "add_pets", PersonID: ref(c.me.ID), Points: familyPersonPoints, Action: "add_person",
			Preset: map[string]any{"kind": "pet"}, NotRecord: aspectPets, dist: 8})
	}
	// admins: disputed facts to review
	if c.admin {
		for _, rel := range c.rels {
			if rel.DisputedBy == nil {
				continue
			}
			a, b := c.g.Person(rel.AID), c.g.Person(rel.BID)
			if a == nil || b == nil {
				continue
			}
			k := c.relationKinship(rel, rel.AID)
			add(familyTodo{Kind: "review_dispute", RelationID: ref(rel.ID), PersonName: b.DisplayName(),
				Text:   c.names[*rel.DisputedBy] + " bestreitet: " + b.DisplayName() + " ist " + c.g.Label(k, "de", b) + " von " + a.DisplayName() + ".",
				TextEn: c.names[*rel.DisputedBy] + " disputes: " + b.DisplayName() + " is " + a.DisplayName() + "'s " + c.g.Label(k, "en", b) + ".",
				Action: "review_relation", dist: -1})
		}
	}
	// relation guesses ("Ist Maria die Mutter von Anna?") around me and my closest relatives, at most 3:
	// "Stimmt so" creates the relation, "Falsch" stores the no – both worth familySuggestionPoints
	if c.me != nil {
		around := []uuid.UUID{c.me.ID}
		for id, d := range dist {
			if d >= 1 && d <= 2 {
				around = append(around, id)
			}
		}
		sort.SliceStable(around[1:], func(i, j int) bool {
			a, b := around[1+i], around[1+j]
			if dist[a] != dist[b] {
				return dist[a] < dist[b]
			}
			return a.String() < b.String()
		})
		taken := map[string]bool{}
		for _, id := range around {
			if len(taken) >= familySuggestionsMax {
				break
			}
			for _, sg := range c.g.SuggestionsFor(id, familySuggestionsMax, c.suggestionSkip) {
				k := suggestionKey(sg)                                                      // "child of" and "mother of" are the same guess
				if sg.Kind == "partner" || taken[k] || len(taken) >= familySuggestionsMax { // couples: missing_partner to-do
					continue
				}
				taken[k] = true
				de, en := c.suggestionTexts(sg)
				add(familyTodo{Kind: "relation_suggestion", PersonID: ref(sg.Person), OtherID: ref(sg.Other),
					PersonName: c.g.Person(sg.Person).DisplayName(), Text: de, TextEn: en, Points: familySuggestionPoints,
					Action: "suggestion", Preset: map[string]any{"kind": sg.Kind, "personId": sg.Person, "otherId": sg.Other, "subject": id},
					dist: dist[id]})
			}
		}
		// missing genders (kinship labels depend on them): Männlich / Weiblich / Nichts davon, closest people first
		var noGender []uuid.UUID
		for id := range dist {
			if !c.isMe(id) && c.genderMissing(id) { // own gender: self_missing_field
				noGender = append(noGender, id)
			}
		}
		sort.Slice(noGender, func(i, j int) bool {
			a, b := noGender[i], noGender[j]
			if dist[a] != dist[b] {
				return dist[a] < dist[b]
			}
			return a.String() < b.String()
		})
		for i, id := range noGender {
			if i >= genderTodosMax {
				break
			}
			add(familyTodo{Kind: "missing_gender", PersonID: ref(id), PersonName: c.g.Person(id).DisplayName(), Points: familySuggestionPoints,
				Action: "gender_answer", dist: dist[id]})
		}
		// "Sind das alle Kinder von …?" (family_completeness.go), at most completeTodosMax
		for _, t := range c.completeTodos(dist) {
			add(t)
		}
		// residence guesses ("Wohnt Anna auch in Kassel?") for the same people, at most 2
		guesses := 0
		for _, id := range around {
			if guesses >= 2 {
				break
			}
			places := c.residenceGuesses(id)
			if len(places) == 0 {
				continue
			}
			guesses++
			de, en := c.residenceGuessTexts(id, places)
			add(familyTodo{Kind: "residence_suggestion", PersonID: ref(id), PersonName: c.g.Person(id).DisplayName(), Text: de, TextEn: en,
				Points: familySuggestionPoints, Action: "residence_guess", Preset: map[string]any{"places": places}, dist: dist[id]})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Points != out[j].Points {
			return out[i].Points > out[j].Points
		}
		if out[i].dist != out[j].dist {
			return out[i].dist < out[j].dist
		}
		return out[i].PersonName < out[j].PersonName
	})
	// "Stimmt das?", own data and the first-login step always come first
	sort.SliceStable(out, func(i, j int) bool { return todoRank(out[i].Kind) < todoRank(out[j].Kind) })
	if out == nil {
		out = []familyTodo{}
	}
	return out
}

// todoVisible: the to-do is only about persons the viewer sees (visibility filter) – its person, both sides of its
// relation and the persons preset in its dialog.
func (c *famCtx) todoVisible(t familyTodo) bool {
	if !c.view.Filtered() {
		return true
	}
	if t.PersonID != nil && !c.sees(*t.PersonID) {
		return false
	}
	if t.RelationID != nil {
		if _, ok := c.relation(*t.RelationID); !ok {
			return false
		}
	}
	for _, k := range []string{"personId", "otherId", "ofPersonId"} {
		if id, ok := t.Preset[k].(uuid.UUID); ok && !c.sees(id) {
			return false
		}
	}
	return true
}

// parentsTodo: the parents to-do of a person – asks only for what is still open ("Wer ist der Vater von …?"
// when the mother is known, "… der zweite Elternteil …" when the known parent has no gender); none when
// both parents are stored or the rest is marked as not recorded. Preset.kinds lists the relation kinds the
// dialog offers (only the missing ones).
func (c *famCtx) parentsTodo(p *family.Person) (familyTodo, bool) {
	if gen, ok := c.g.Generation(p.ID); !ok || gen <= 0 {
		return familyTodo{}, false
	}
	miss := c.missingParentAspects(p.ID)
	id := p.ID
	t := familyTodo{PersonID: &id, PersonName: p.DisplayName(), Points: familyPersonPoints, Action: "add_relation"}
	switch {
	case len(miss) == 0:
		return t, false
	case len(miss) == 2:
		t.Kind, t.NotRecord = "missing_parents", aspectParents
		t.Preset = map[string]any{"kinds": []string{"mother", "father"}, "ofPersonId": id}
	case miss[0] == aspectFather:
		t.Kind, t.NotRecord = "missing_father", aspectFather
		t.Preset = map[string]any{"kind": "father", "kinds": []string{"father"}, "ofPersonId": id}
	case miss[0] == aspectMother:
		t.Kind, t.NotRecord = "missing_mother", aspectMother
		t.Preset = map[string]any{"kind": "mother", "kinds": []string{"mother"}, "ofPersonId": id}
	default: // second parent, gender of the known one unknown
		t.Kind, t.NotRecord = "missing_parent", aspectParents
		t.Preset = map[string]any{"kinds": []string{"mother", "father"}, "ofPersonId": id}
	}
	return t, true
}

func todoRank(kind string) int {
	switch kind {
	case "link_self":
		return 0
	case "unconfirmed_fact", "review_dispute", "confirm_claim":
		return 1
	case "confirm_self", "self_missing_field", "missing_gender":
		return 2
	}
	return 3
}

func derefID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

// rotateTodos orders the pool for display: pinned to-dos first (in their order), then the others shuffled by
// seed (viewer + day) with a slight preference for close relatives and to-dos with points, then the skipped ones
// (key → skip time), longest-skipped first. The input order (points, distance) only breaks ties.
func rotateTodos(items []familyTodo, seed string, skipped map[string]float64) []familyTodo {
	score := make(map[string]float64, len(items))
	for _, t := range items {
		h := fnv.New64a()
		_, _ = h.Write([]byte(seed + "|" + t.Key))
		sc := float64(h.Sum64()>>11) / float64(1<<53) // [0,1)
		sc += 0.08 * float64(min(max(t.dist, 0), 9))
		if t.Points > 0 {
			sc -= 0.15
		}
		score[t.Key] = sc
	}
	group := func(t familyTodo) int {
		switch _, skip := skipped[t.Key]; {
		case t.Pinned:
			return 0
		case skip:
			return 2
		}
		return 1
	}
	out := append([]familyTodo(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		gi, gj := group(out[i]), group(out[j])
		switch {
		case gi != gj:
			return gi < gj
		case gi == 0:
			return false // pinned: keep order
		case gi == 2:
			return skipped[out[i].Key] < skipped[out[j].Key]
		}
		return score[out[i].Key] < score[out[j].Key]
	})
	return out
}

// todoSkips: the viewer's recently skipped to-dos (key → unix time); expired entries are dropped.
func (s *Server) todoSkips(ctx context.Context, userID uuid.UUID) map[string]float64 {
	out := map[string]float64{}
	if s.RDB == nil {
		return out
	}
	key := todoSkipKey(userID)
	cutoff := time.Now().Add(-todoSkipTTL).Unix()
	_ = s.RDB.ZRemRangeByScore(ctx, key, "-inf", "("+strconv.FormatInt(cutoff, 10)).Err()
	zs, err := s.RDB.ZRangeWithScores(ctx, key, 0, -1).Result()
	if err != nil {
		return out
	}
	for _, z := range zs {
		if m, ok := z.Member.(string); ok {
			out[m] = z.Score
		}
	}
	return out
}

// familyTodos: GET /api/family/todos – count = all open to-dos, items = the rotated first maxFamilyTodos.
func (s *Server) familyTodos(w http.ResponseWriter, r *http.Request) {
	var items []familyTodo
	var day string
	if !s.withFamily(w, r, false, func(ctx context.Context, tx pgx.Tx, c *famCtx) error {
		items = c.todos()
		day = c.now.Format("2006-01-02")
		return nil
	}) {
		return
	}
	uid := principal(r).UserID
	items = rotateTodos(items, uid.String()+"|"+day, s.todoSkips(r.Context(), uid))
	count := len(items)
	if len(items) > maxFamilyTodos {
		items = items[:maxFamilyTodos]
	}
	writeOK(w, map[string]any{"count": count, "items": items})
}

// skipFamilyTodo: POST /api/family/todos/skip {"key": "<todo key>"} – "Später": the to-do moves to the back of
// the viewer's list for a few days (Redis, per person; nothing is stored about the family itself).
func (s *Server) skipFamilyTodo(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if err := decode(r, &in); err != nil || in.Key == "" || len(in.Key) > todoKeyMax {
		writeErr(w, 400, "bad_key")
		return
	}
	if _, ok := s.familyTenant(w, r, false); !ok {
		return
	}
	uid := principal(r).UserID
	key := todoSkipKey(uid)
	pipe := s.RDB.TxPipeline()
	pipe.ZAdd(r.Context(), key, redis.Z{Score: float64(time.Now().Unix()), Member: in.Key})
	pipe.ZRemRangeByRank(r.Context(), key, 0, -todoSkipMax-1) // keep the newest todoSkipMax
	pipe.Expire(r.Context(), key, todoSkipTTL)
	if _, err := pipe.Exec(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	writeOK(w, map[string]bool{"ok": true})
}

// familyMe: the /me "family" block (personId, todos count, canContribute) – nil for company tenants.
func (s *Server) familyMe(ctx context.Context, tx pgx.Tx, c *famCtx) map[string]any {
	var personID any
	if c.me != nil {
		personID = c.me.ID
	}
	// claimPending: the own person was claimed and waits for confirmation ("Deine Zuordnung wartet auf Bestätigung")
	out := map[string]any{"personId": personID, "todos": len(c.todos()), "canContribute": c.requireWriter() == nil,
		"claimPending": c.me != nil && c.me.ClaimPending}
	// inviter: preselected in "Wie bist du mit … verwandt?" while the own person doesn't exist yet
	if inv, err := c.inviterPerson(ctx, tx); err != nil {
		slog.WarnContext(ctx, "family me: inviter", "err", err)
	} else if inv != nil {
		out["inviter"] = map[string]any{"personId": inv.ID, "name": inv.DisplayName(), "gender": inv.Gender}
	}
	return out
}

// coupleTexts: "Heinz und Christiane Simonis haben eine gemeinsame Tochter (Anna). Wie waren oder sind die beiden
// verbunden?" – the shared (visible) children are the reason for the question.
func (c *famCtx) coupleTexts(a, b *family.Person) (string, string) {
	var kids []*family.Person
	for _, ch := range c.g.Children(a.ID) {
		if slices.Contains(c.g.Parents(ch), b.ID) && c.person(ch) != nil {
			kids = append(kids, c.g.Person(ch))
		}
	}
	names := make([]string, 0, len(kids))
	for _, k := range kids {
		names = append(names, k.ShownGivenName())
	}
	de, en := "ein gemeinsames Kind", "a child together"
	switch {
	case len(kids) > 1:
		de, en = "gemeinsame Kinder", "children together"
	case len(kids) == 1 && kids[0].Gender == family.GenderFemale:
		de, en = "eine gemeinsame Tochter", "a daughter together"
	case len(kids) == 1 && kids[0].Gender == family.GenderMale:
		de, en = "einen gemeinsamen Sohn", "a son together"
	}
	list := strings.Join(names, ", ")
	if list != "" {
		de, en = de+" ("+list+")", en+" ("+list+")"
	}
	pair := a.DisplayName() + " und " + b.DisplayName()
	pairEn := a.DisplayName() + " and " + b.DisplayName()
	return pair + " haben " + de + ". Wie waren oder sind die beiden verbunden?",
		pairEn + " have " + en + ". How were or are they connected?"
}
