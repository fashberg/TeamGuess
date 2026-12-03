package game

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math/rand"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// ---- Staff: convert a family question into an own player question ----
//
// A family question (category company in a family tenant, incl. accepted player suggestions) that is really about
// one person becomes an own question of the suggester (or, without suggester, of the converting staff member). The
// original answers and the original correct answer (options[0]) are kept – staff don't pick anything:
//   - person answers (person_name / person_photo, legacy mixed with a person as the correct answer): the correct person
//     is the owner's own person → "personal" (options[0] = self); otherwise "other" with that person as the subject
//     (who is asked to accept/reject it like any "about someone else" question). The other fixed person answers are
//     kept where they are pickable persons, everything else becomes "random".
//   - every other answer type (text, image, location = residence, person_title = profession): the same four answers
//     and the same correct one, as an "about someone else" question in mode 2 (target freetext) when staff name the
//     person the question is about (not the owner), otherwise as a "general" question of the owner. Texts/locations/professions
//     become free-text answers, images stay image answers (with their caption); random residences/professions are
//     drawn once at conversion time (deterministically per question, so the preview matches). The "at most half of
//     the own questions are general" rule doesn't apply to staff conversions.
//
// No credit is charged, suggestion points stay, texts/image/mature flag are carried over and the new question is
// active right away (already moderated). The family question gets the status "converted" (kept as history, link
// converted_to) and the suggester a message. PreviewConvertFamilyQuestion shows the result without writing;
// ReconvertFamilyQuestion repairs questions converted by the old rules (the correct answer was always the picked
// person, the original answers were dropped) in place.

// ConvertResult: the new own question.
type ConvertResult struct {
	QuestionID  uuid.UUID  `json:"questionId"`
	Category    string     `json:"category"` // personal | other | general
	OwnerID     uuid.UUID  `json:"ownerId"`
	SubjectID   *uuid.UUID `json:"subjectPersonId,omitempty"`
	SubjectName string     `json:"subjectName,omitempty"`
	SuggestedBy *uuid.UUID `json:"-"`
}

// ConvertAnswer: one answer of a conversion preview (index 0 = correct).
type ConvertAnswer struct {
	Kind     string     `json:"kind"` // self | person | random | text | image
	De       string     `json:"de,omitempty"`
	En       string     `json:"en,omitempty"`
	PersonID *uuid.UUID `json:"personId,omitempty"`
	Photo    *string    `json:"photo,omitempty"`
	Media    string     `json:"media,omitempty"` // image answers: media key
	Correct  bool       `json:"correct"`
}

// ConvertPreview: the own question a family question converts into (or, for reconvert, is repaired to).
type ConvertPreview struct {
	SourceID    uuid.UUID       `json:"sourceId"`             // the family question
	QuestionID  *uuid.UUID      `json:"questionId,omitempty"` // reconvert: the derived question (updated in place)
	Category    string          `json:"category"`             // personal | other | general
	Target      string          `json:"target"`               // person | freetext
	AnswerType  string          `json:"answerType"`           // of the family question
	OwnerID     uuid.UUID       `json:"ownerId"`
	OwnerName   string          `json:"ownerName"`
	TextDe      *string         `json:"textDe"`
	TextEn      *string         `json:"textEn"`
	Answers     []ConvertAnswer `json:"answers"`
	SubjectID   *uuid.UUID      `json:"subjectPersonId,omitempty"`
	SubjectName string          `json:"subjectName,omitempty"`
	// non-person answers: the one family person named in the question text (suggestion for the person it is about)
	Suggested *ConvertPerson `json:"suggestedSubject,omitempty"`
	// reconvert only: the derived question already matches the new rules (nothing to do)
	Unchanged *bool `json:"unchanged,omitempty"`
	// reconvert only: the derived question's current category
	CurrentCategory string `json:"currentCategory,omitempty"`

	options       []store.Option
	subjectStatus *string
}

// ConvertPerson: a person suggested as the subject of a conversion.
type ConvertPerson struct {
	ID    uuid.UUID `json:"personId"`
	Name  string    `json:"name"`
	Photo *string   `json:"photo,omitempty"`
}

// suggestSubject: the single pickable person (not the owner) named in the question text, else nil.
func suggestSubject(dir *Directory, q store.Question, self *store.DirEntry) *ConvertPerson {
	var hit *store.DirEntry
	for _, id := range namedIn(dir, q) {
		p := dir.familyAnswerPerson(id)
		if p == nil || p.ID == self.ID || (hit != nil && hit.ID == p.ID) {
			continue
		}
		if hit != nil {
			return nil // several people named: no suggestion
		}
		hit = p
	}
	if hit == nil {
		return nil
	}
	out := &ConvertPerson{ID: hit.ID, Name: hit.Name}
	if ph := photo(hit); ph != "" {
		out.Photo = &ph
	}
	return out
}

// convertPlan computes the own question of family question q owned by owner (see above); dir is the owner's view.
// about: the person the question is about (non-person answers only; nil or the owner → general).
func convertPlan(ctx context.Context, tx pgx.Tx, dir *Directory, q store.Question, owner uuid.UUID, about *uuid.UUID) (ConvertPreview, error) {
	at := CompanyAnswerType(q)
	plan := ConvertPreview{SourceID: q.ID, AnswerType: at, OwnerID: owner, TextDe: q.TextDe, TextEn: q.TextEn}
	self := dir.Get(owner)
	if self == nil { // without an own (visible) person the owner can't have own questions
		return plan, ValidationError{"owner_no_person"}
	}
	plan.OwnerName = self.Name
	if len(q.Options) == 0 {
		return plan, ValidationError{"answers"}
	}
	correctRef, correctIsPerson := q.Options[0].PersonRef()
	personAnswers := at == AnswerPersonName || at == AnswerPersonPhoto || (at == AnswerMixed && correctIsPerson)
	if personAnswers {
		return personPlan(ctx, tx, dir, q, plan, self, correctRef, correctIsPerson)
	}
	plan.Suggested = suggestSubject(dir, q, self)
	plan, err := generalPlan(dir, q, plan, at)
	if err != nil || about == nil {
		return plan, err
	}
	return aboutPlan(ctx, tx, dir, plan, self, *about)
}

// aboutPlan turns a general plan into an "about someone else" question in mode 2 (target freetext) about the person
// about – unless that is the owner's own person (then it stays general).
func aboutPlan(ctx context.Context, tx pgx.Tx, dir *Directory, plan ConvertPreview, self *store.DirEntry, about uuid.UUID) (ConvertPreview, error) {
	subject := about
	if p := companyPerson(dir, about); p != nil {
		subject = p.ID
	}
	if subject == self.ID || about == plan.OwnerID {
		return plan, nil // a question about the owner with text answers is just their general question
	}
	if dir.familyAnswerPerson(subject) == nil {
		return plan, subjectRefusal(dir, subject)
	}
	st, err := checkSubject(ctx, tx, dir, subject)
	if err != nil {
		return plan, err
	}
	s := subject
	plan.Category, plan.SubjectID, plan.subjectStatus = CategoryOther, &s, st
	if p := dir.Get(subject); p != nil {
		plan.SubjectName = p.Name
	}
	return plan, nil
}

// personPlan: person answers → personal (correct = the owner's own person) or other (subject = the correct person).
func personPlan(ctx context.Context, tx pgx.Tx, dir *Directory, q store.Question, plan ConvertPreview, self *store.DirEntry,
	correctRef uuid.UUID, ok bool) (ConvertPreview, error) {
	if !ok {
		return plan, ValidationError{"answers"}
	}
	plan.Target = "person"
	subject := correctRef
	if p := companyPerson(dir, correctRef); p != nil { // family: a login id maps to the linked person
		subject = p.ID
	}
	plan.Category = CategoryOther
	if subject == self.ID || correctRef == plan.OwnerID {
		plan.Category, subject = "personal", self.ID
	} else if dir.familyAnswerPerson(subject) == nil {
		return plan, subjectRefusal(dir, subject)
	}
	if plan.Category == CategoryOther {
		st, err := checkSubject(ctx, tx, dir, subject)
		if err != nil {
			return plan, err
		}
		s := subject
		plan.subjectStatus, plan.SubjectID = st, &s
		if p := dir.Get(subject); p != nil {
			plan.SubjectName = p.Name
		}
	}
	used := map[uuid.UUID]bool{plan.OwnerID: true, self.ID: true, subject: true}
	opts := make([]store.Option, 0, 4)
	if plan.Category == CategoryOther {
		s := subject
		opts = append(opts, store.Option{Kind: store.OptionPerson, Ref: &s})
	} else {
		opts = append(opts, store.Option{Kind: store.OptionSelf})
	}
	for i, o := range q.Options {
		if i == 0 || len(opts) == 4 {
			continue
		}
		if ref, ok := o.PersonRef(); ok {
			if p := companyPerson(dir, ref); p != nil && !used[p.ID] && dir.familyAnswerPerson(p.ID) != nil {
				pid := p.ID
				used[pid] = true
				opts = append(opts, store.Option{Kind: store.OptionPerson, Ref: &pid})
				continue
			}
		}
		opts = append(opts, store.Option{Kind: store.OptionRandom})
	}
	for len(opts) < 4 {
		opts = append(opts, store.Option{Kind: store.OptionRandom})
	}
	plan.options = opts
	plan.Answers = convertAnswers(dir, opts, self)
	return plan, nil
}

// generalPlan: any other answer type → general question with the same four answers (index 0 = correct).
func generalPlan(dir *Directory, q store.Question, plan ConvertPreview, at string) (ConvertPreview, error) {
	plan.Category, plan.Target = "general", "freetext"
	seen := map[string]bool{}
	key := func(o store.Option) string {
		if o.Kind == "image" {
			return "i:" + o.Media
		}
		de, en := bothLangs(o)
		return "t:" + strings.ToLower(strings.TrimSpace(de)) + "|" + strings.ToLower(strings.TrimSpace(en))
	}
	opts := make([]store.Option, 0, 4)
	random := 0
	for i, o := range q.Options {
		if len(opts)+random == 4 {
			break
		}
		var n store.Option
		switch {
		case o.Kind == "image" && o.Media != "":
			n = store.Option{Kind: "image", Media: o.Media, De: o.De, En: o.En}
		case o.Kind == "text" || o.Kind == "location":
			n = store.Option{Kind: "text", De: strings.TrimSpace(o.De), En: strings.TrimSpace(o.En)}
		default:
			if ref, ok := o.PersonRef(); ok {
				if p := companyPerson(dir, ref); p != nil {
					v := p.Name
					if at == AnswerPersonTitle {
						v = personTitle(dir, p)
					}
					if v = strings.TrimSpace(v); v != "" {
						n = store.Option{Kind: "text", De: v, En: v}
					}
				}
			}
		}
		if n.Kind == "" || (n.Kind == "text" && n.De == "" && n.En == "") || seen[key(n)] {
			if i == 0 { // the correct answer must survive
				return plan, ValidationError{"convert_correct_missing"}
			}
			random++ // drawn below
			continue
		}
		seen[key(n)] = true
		opts = append(opts, n)
	}
	if len(opts) < 4 { // random/unavailable answers: drawn once from the matching pool
		var pool []string
		switch at {
		case AnswerLocation:
			pool = append(pool, locationPool(dir)...)
		case AnswerPersonTitle:
			for _, p := range dir.Users {
				if dir.familyAnswerPerson(p.ID) != nil {
					pool = append(pool, personTitle(dir, p))
				}
			}
		}
		pool = uniqueSorted(pool)
		rng := rand.New(rand.NewSource(int64(binary.BigEndian.Uint64(q.ID[:8]))))
		rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		for _, v := range pool {
			if len(opts) == 4 {
				break
			}
			n := store.Option{Kind: "text", De: v, En: v}
			if !seen[key(n)] {
				seen[key(n)] = true
				opts = append(opts, n)
			}
		}
	}
	if len(opts) != 4 {
		return plan, ValidationError{"convert_answers"}
	}
	plan.options = opts
	plan.Answers = convertAnswers(dir, opts, nil)
	return plan, nil
}

// uniqueSorted: trimmed non-empty values, unique case-insensitively, sorted (stable input for the seeded shuffle).
func uniqueSorted(xs []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		x = strings.TrimSpace(x)
		if x == "" || seen[strings.ToLower(x)] {
			continue
		}
		seen[strings.ToLower(x)] = true
		out = append(out, x)
	}
	sort.Strings(out)
	return out
}

// convertAnswers: display form of the planned options (self = the owner's person).
func convertAnswers(dir *Directory, opts []store.Option, self *store.DirEntry) []ConvertAnswer {
	out := make([]ConvertAnswer, 0, len(opts))
	for i, o := range opts {
		a := ConvertAnswer{Kind: o.Kind, De: o.De, En: o.En, Media: o.Media, Correct: i == 0}
		var p *store.DirEntry
		switch {
		case o.Kind == store.OptionSelf:
			p = self
		case o.Ref != nil:
			p = dir.Get(*o.Ref)
		}
		if p != nil {
			id := p.ID
			a.PersonID, a.De, a.En = &id, p.Name, p.Name
			if ph := photo(p); ph != "" {
				a.Photo = &ph
			}
		}
		out = append(out, a)
	}
	return out
}

// convertSource loads a live family question and the owner of its conversion (suggester, else staffID).
func (e *Engine) convertSource(ctx context.Context, tx pgx.Tx, tenant store.Tenant, staffID, id uuid.UUID) (store.Question, uuid.UUID, *Directory, error) {
	q, err := getCompany(ctx, tx, id)
	if err != nil {
		return q, uuid.Nil, nil, err
	}
	if q.Status == StatusConverted {
		return q, uuid.Nil, nil, ErrQuestionConverted
	}
	owner := staffID
	if q.SuggestedByID != nil {
		owner = *q.SuggestedByID
	}
	dir, err := e.viewerDirByID(ctx, tx, tenant.ID, owner) // the owner's view: the question becomes theirs
	return q, owner, dir, err
}

// PreviewConvertFamilyQuestion: what ConvertFamilyQuestion would create – nothing is written.
func (e *Engine) PreviewConvertFamilyQuestion(ctx context.Context, tenant store.Tenant, staffID, id uuid.UUID, about *uuid.UUID) (ConvertPreview, error) {
	var plan ConvertPreview
	if !tenant.IsFamily() {
		return plan, ErrNotFamily
	}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		q, owner, dir, err := e.convertSource(ctx, tx, tenant, staffID, id)
		if err != nil {
			return err
		}
		plan, err = convertPlan(ctx, tx, dir, q, owner, about)
		return err
	})
	return plan, err
}

// ConvertFamilyQuestion converts the family question id (see above); staffID is the converting moderator/admin,
// about the person a question with non-person answers is about (nil: general; ignored for person answers).
func (e *Engine) ConvertFamilyQuestion(ctx context.Context, tenant store.Tenant, staffID, id uuid.UUID, about *uuid.UUID) (ConvertResult, error) {
	var res ConvertResult
	if !tenant.IsFamily() {
		return res, ErrNotFamily
	}
	var unread int
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		q, owner, dir, err := e.convertSource(ctx, tx, tenant, staffID, id)
		if err != nil {
			return err
		}
		plan, err := convertPlan(ctx, tx, dir, q, owner, about)
		if err != nil {
			return err
		}
		nq := store.NewQuestion{TenantID: tenant.ID, CreatorID: owner, Category: plan.Category, Target: plan.Target,
			SourceLang: q.SourceLang, TextDe: q.TextDe, TextEn: q.TextEn, ImageKey: q.ImageKey, Options: plan.options,
			SubjectPersonID: plan.SubjectID, SubjectStatus: plan.subjectStatus}
		newID, err := store.CreateQuestion(ctx, tx, nq)
		if err != nil {
			return err
		}
		if err := store.SetQuestionMature(ctx, tx, newID, q.Mature); err != nil {
			return err
		}
		if err := store.SetQuestionStatus(ctx, tx, newID, "active", nil); err != nil {
			return err
		}
		reason := StatusConverted
		if _, err := tx.Exec(ctx, `UPDATE questions SET status='converted', status_reason=$2, converted_to=$3,
			deactivated_at=coalesce(deactivated_at, now()) WHERE id=$1`, q.ID, reason, newID); err != nil {
			return err
		}
		res = ConvertResult{QuestionID: newID, Category: plan.Category, OwnerID: owner, SubjectID: plan.SubjectID,
			SubjectName: plan.SubjectName, SuggestedBy: q.SuggestedByID}
		if q.SuggestedByID != nil { // message to the suggester in the family question's thread
			body := convertedText(plan.Category, plan.SubjectName, recipientLang(ctx, tx, tenant, owner))
			if _, err := store.InsertQuestionMessage(ctx, tx, tenant.ID, q.ID, staffID, store.ReportMsgStaff, body,
				store.QuestionMsgApproved); err != nil {
				return err
			}
			if unread, err = store.CountCreatorUnreadThreads(ctx, tx, owner); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	if res.SuggestedBy != nil {
		e.Hub.ToUser(ctx, *res.SuggestedBy, realtime.Event{Type: "question_message",
			Data: map[string]any{"questionId": id, "questionMessages": unread}})
	}
	e.NotifySubject(ctx, tenant.ID, res.QuestionID)
	return res, nil
}

// ---- Repair: re-convert questions converted by the old rules ----

// ReconvertResult: outcome of ReconvertFamilyQuestion.
type ReconvertResult struct {
	ConvertPreview
	PrevCategory  string     `json:"prevCategory"`
	PrevSubjectID *uuid.UUID `json:"prevSubjectPersonId,omitempty"`
}

// ConvertedQuestion: one converted family question with its derived question (list for staff/MCP).
type ConvertedQuestion struct {
	ID              uuid.UUID  `json:"id"` // the family question
	TextDe          *string    `json:"textDe"`
	TextEn          *string    `json:"textEn"`
	AnswerType      string     `json:"answerType"`
	DerivedID       *uuid.UUID `json:"derivedQuestionId"`
	DerivedCategory string     `json:"derivedCategory,omitempty"`
	DerivedStatus   string     `json:"derivedStatus,omitempty"`
	OwnerID         *uuid.UUID `json:"ownerId,omitempty"`
	OwnerName       string     `json:"ownerName,omitempty"`
	// Matches: the derived question already follows the new rules (nil: can't be checked, see Problem)
	Matches *bool  `json:"matchesNewRules"`
	Problem string `json:"problem,omitempty"` // why it can't be re-converted (error code)
}

// derivedMatches: the derived question d already has the planned shape (category, target, subject, correct answer;
// text answers: all of them – person distractors may legitimately differ after directory changes).
func derivedMatches(d store.Question, plan ConvertPreview) bool {
	if d.Category != plan.Category || d.Target != plan.Target || !sameID(d.SubjectPersonID, plan.SubjectID) ||
		len(d.Options) != len(plan.options) {
		return false
	}
	n := len(plan.options)
	if plan.Target == "person" {
		n = 1
	}
	for i := 0; i < n; i++ {
		a, _ := json.Marshal(d.Options[i])
		b, _ := json.Marshal(plan.options[i])
		if string(a) != string(b) {
			return false
		}
	}
	return true
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// reconvertSource loads a converted family question and its derived question, planned with the derived question's owner.
func (e *Engine) reconvertSource(ctx context.Context, tx pgx.Tx, tenant store.Tenant, id uuid.UUID) (store.Question, store.Question, ConvertPreview, error) {
	var d store.Question
	var plan ConvertPreview
	q, err := store.GetQuestion(ctx, tx, id)
	if err != nil {
		return q, d, plan, err
	}
	if q.Category != CategoryCompany || q.Status != StatusConverted {
		return q, d, plan, ValidationError{"not_converted"}
	}
	if q.ConvertedTo == nil {
		return q, d, plan, ValidationError{"derived_missing"}
	}
	if d, err = store.GetQuestion(ctx, tx, *q.ConvertedTo); err == store.ErrNotFound || (err == nil && d.Status == StatusDeleted) {
		return q, d, plan, ValidationError{"derived_missing"}
	} else if err != nil {
		return q, d, plan, err
	}
	dir, err := e.viewerDirByID(ctx, tx, tenant.ID, d.CreatorID) // the owner keeps the question
	if err != nil {
		return q, d, plan, err
	}
	// the person it is about: the derived question's subject (the old rules made the picked person the subject)
	var about *uuid.UUID
	if d.Category == CategoryOther {
		about = d.SubjectPersonID
	}
	plan, err = convertPlan(ctx, tx, dir, q, d.CreatorID, about)
	if err != nil {
		return q, d, plan, err
	}
	did := d.ID
	plan.QuestionID, plan.CurrentCategory = &did, d.Category
	unchanged := derivedMatches(d, plan)
	plan.Unchanged = &unchanged
	return q, d, plan, nil
}

// ReconvertFamilyQuestion recomputes the derived question of the converted family question id with the current
// rules and updates it in place (id, owner, texts, image, mature flag and stats stay; no credit, no message to the
// owner). preview: nothing is written. A subject that changes is asked again (subject_status open); a general
// question has no subject. A derived question that was taken offline only because of its (old) subject comes back
// online when it no longer has that subject.
func (e *Engine) ReconvertFamilyQuestion(ctx context.Context, tenant store.Tenant, id uuid.UUID, preview bool) (ReconvertResult, error) {
	var res ReconvertResult
	if !tenant.IsFamily() {
		return res, ErrNotFamily
	}
	notify := false
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		_, d, plan, err := e.reconvertSource(ctx, tx, tenant, id)
		if err != nil {
			return err
		}
		res = ReconvertResult{ConvertPreview: plan, PrevCategory: d.Category, PrevSubjectID: d.SubjectPersonID}
		if preview || *plan.Unchanged {
			return nil
		}
		sameSubject := sameID(d.SubjectPersonID, plan.SubjectID)
		status, reason := plan.subjectStatus, (*string)(nil)
		keepDecision := sameSubject && plan.SubjectID != nil
		if _, err := tx.Exec(ctx, `UPDATE questions SET category=$2, target=$3, options=$4, subject_person_id=$5,
			subject_status=CASE WHEN $7 THEN subject_status ELSE $6 END,
			subject_decided_at=CASE WHEN $7 THEN subject_decided_at ELSE NULL END,
			subject_reason=CASE WHEN $7 THEN subject_reason ELSE $8 END WHERE id=$1`,
			d.ID, plan.Category, plan.Target, plan.options, plan.SubjectID, status, keepDecision, reason); err != nil {
			return err
		}
		// taken offline only because of the old subject (rejected / opted out) → back online without that subject
		if !sameSubject && d.Status == "deactivated" && d.StatusReason != nil &&
			(*d.StatusReason == ReasonSubjectRejected || *d.StatusReason == ReasonSubjectOptedOut) {
			if err := store.SetQuestionStatus(ctx, tx, d.ID, "active", nil); err != nil {
				return err
			}
		}
		notify = !sameSubject && plan.Category == CategoryOther
		return nil
	})
	if err == nil && notify {
		e.NotifySubject(ctx, tenant.ID, *res.QuestionID)
	}
	return res, err
}

// ListConvertedFamilyQuestions: all converted family questions with their derived question and whether it already
// follows the current conversion rules (staff repair overview).
func (e *Engine) ListConvertedFamilyQuestions(ctx context.Context, tenant store.Tenant) ([]ConvertedQuestion, error) {
	out := []ConvertedQuestion{}
	if !tenant.IsFamily() {
		return out, ErrNotFamily
	}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `SELECT id FROM questions WHERE category='company' AND status='converted' ORDER BY created_at DESC`)
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, id := range ids {
			q, d, plan, err := e.reconvertSource(ctx, tx, tenant, id)
			if q.ID == uuid.Nil {
				if err != nil {
					return err
				}
				continue
			}
			row := ConvertedQuestion{ID: q.ID, TextDe: q.TextDe, TextEn: q.TextEn, AnswerType: CompanyAnswerType(q), DerivedID: q.ConvertedTo}
			if d.ID != uuid.Nil {
				cid := d.CreatorID
				row.DerivedCategory, row.DerivedStatus, row.OwnerID = d.Category, d.Status, &cid
				if d.CreatorName != nil {
					row.OwnerName = *d.CreatorName
				}
			}
			var ve ValidationError
			switch {
			case err == nil:
				row.Matches = plan.Unchanged
			case asValidation(err, &ve):
				row.Problem = ve.Code
			default:
				return err
			}
			out = append(out, row)
		}
		return nil
	})
	return out, err
}

func asValidation(err error, ve *ValidationError) bool {
	v, ok := err.(ValidationError)
	if ok {
		*ve = v
	}
	return ok
}

// convertedText: message to the suggester whose family question was converted.
func convertedText(category, name, lang string) string {
	switch {
	case lang == "en" && category == "personal":
		return "Your family question was turned into a personal question about you – it now counts as one of your own questions."
	case lang == "en" && category == "general":
		return "Your family question was turned into a general question of yours (same answers) – it now counts as one of your own questions."
	case lang == "en":
		return "Your family question was turned into a question about " + name + " – it now counts as one of your own questions."
	case category == "personal":
		return "Deine Familienfrage wurde in eine persönliche Frage über dich umgewandelt – sie zählt jetzt als deine eigene Frage."
	case category == "general":
		return "Deine Familienfrage wurde in eine allgemeine Frage von dir umgewandelt (mit denselben Antworten) – sie zählt jetzt als deine eigene Frage."
	}
	return "Deine Familienfrage wurde in eine Frage über " + name + " umgewandelt – sie zählt jetzt als deine eigene Frage."
}
