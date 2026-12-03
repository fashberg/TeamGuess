package game

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/store"
)

// Company questions (category "company"): created by admins (or suggested by players), without credits and
// without creation rules. Each question has an answer type (answer_type) that applies to all 4 answers; each answer is
// either fixed (value stored) or random (drawn from the matching pool when served). Index 0 = correct
// (like all questions), the correct answer must be fixed. Admin content is considered trustworthy: no
// AI moderation, only translation (without daily quota); lifecycle rules don't apply.
const CategoryCompany = "company"

// UntranslatedReason: active company question only in the source language (AI off/unavailable/failed).
const UntranslatedReason = "untranslated"

// Answer types of company questions. Stored per answer:
//   - person_*: kind "user" + ref users.id in company tenants, kind "person" + ref family_persons.id in family tenants
//     (person_options.go; name / profile photo / title / short code of the person is shown when served)
//   - department: kind "department" + ref (department ID)
//   - location: kind "location" + De/En (location, free input)
//   - image: kind "image" + media (upload) + optional caption De/En
//   - text: kind "text" + De/En
//   - random: kind "random" (not for image/text and not as the correct answer)
//
// AnswerMixed is legacy only (free text and people mixed) and is served as before.
const (
	AnswerPersonName  = "person_name"
	AnswerPersonPhoto = "person_photo"
	AnswerPersonTitle = "person_title"
	AnswerPersonCode  = "person_code"
	AnswerDepartment  = "department"
	AnswerLocation    = "location"
	AnswerImage       = "image"
	AnswerText        = "text"
	AnswerMixed       = "mixed"
)

// CompanyAnswerTypes: all answer types selectable in the editor.
var CompanyAnswerTypes = []string{AnswerPersonName, AnswerPersonPhoto, AnswerPersonTitle, AnswerPersonCode,
	AnswerDepartment, AnswerLocation, AnswerImage, AnswerText}

// Family tenants ("family questions"): people are family persons (incl. persons without login, never pets),
// person_title shows the person's profession, location stands for the residence; departments and short codes
// don't exist there.
var familyAnswerTypes = []string{AnswerPersonName, AnswerPersonPhoto, AnswerPersonTitle, AnswerLocation, AnswerImage, AnswerText}

// answerTypeAllowed: answer type usable in the directory's edition.
func answerTypeAllowed(dir *Directory, t string) bool {
	if !dir.IsFamily() {
		return true
	}
	for _, x := range familyAnswerTypes {
		if x == t {
			return true
		}
	}
	return false
}

// personTitle: "title" of a person for person_title – job title in company tenants, the public profession in
// family tenants ("" if unknown or private).
func personTitle(dir *Directory, p *store.DirEntry) string {
	if dir.IsFamily() {
		if fp := dir.fp(p.ID); fp != nil {
			return fp.profession
		}
		return ""
	}
	if p.Title != nil {
		return strings.TrimSpace(*p.Title)
	}
	return ""
}

// companyPerson: person of a person answer (family: user ids map to the linked person; pets are no people answers).
func companyPerson(dir *Directory, id uuid.UUID) *store.DirEntry {
	p := dir.Get(id)
	if p != nil && dir.IsFamily() {
		if fp := dir.fp(p.ID); fp == nil || fp.p.IsPet() {
			return nil
		}
	}
	return p
}

// locationPool: values for random location answers – office locations, or public residences (never of
// minors) in family tenants.
func locationPool(dir *Directory) []string {
	if dir.IsFamily() {
		return dir.fam.residences
	}
	return dir.locations
}

func validAnswerType(t string) bool {
	for _, x := range CompanyAnswerTypes {
		if x == t {
			return true
		}
	}
	return false
}

// IsPersonAnswer: answer type with people as answers.
func IsPersonAnswer(t string) bool {
	return t == AnswerPersonName || t == AnswerPersonPhoto || t == AnswerPersonTitle || t == AnswerPersonCode
}

// randomAllowed: answer types with a random pool (images and free text have none).
func randomAllowed(t string) bool { return t != AnswerImage && t != AnswerText }

// CompanyAnswerType: answer type of a stored company question (legacy without column: derived from target).
func CompanyAnswerType(q store.Question) string {
	if q.AnswerType != nil && *q.AnswerType != "" {
		return *q.AnswerType
	}
	switch q.Target {
	case "freetext":
		return AnswerText
	case "person":
		return AnswerPersonName
	}
	return AnswerMixed
}

// CompanyAnswer: one answer from the editor. New format: mode + value matching the answer type;
// legacy format (without answerType): kind text | user | random with text or ref.
type CompanyAnswer struct {
	Mode     string     `json:"mode"`     // fixed | random (empty: derived from kind)
	Kind     string     `json:"kind"`     // legacy format: text | user | random
	Text     string     `json:"text"`     // legacy format: free text in language lang
	De       string     `json:"de"`       // text: answer, image: caption (source language required for text)
	En       string     `json:"en"`       // optional in the other language – otherwise the AI translates
	Ref      *uuid.UUID `json:"ref"`      // person_*: person, department: department
	Location string     `json:"location"` // location
	Media    *string    `json:"media"`    // image: media key (tenant upload)
}

// CompanyInput from the editor (admin and suggestions).
type CompanyInput struct {
	Lang         string          `json:"lang"` // de | en
	Text         string          `json:"text"`
	ImageKey     *string         `json:"imageKey"`
	AnswerType   string          `json:"answerType"` // empty = legacy format (type per answer via kind)
	Answers      []CompanyAnswer `json:"answers"`    // exactly 4
	CorrectIndex int             `json:"correctIndex"`
	// ConfirmOverlap: player suggestions only – the suggester confirmed a soft auto-question overlap warning
	ConfirmOverlap bool `json:"confirmOverlap"`
	// Mature: staff only (admin editor) – the 14+ flag (family edition); nil = unchanged (create: false)
	Mature *bool `json:"mature,omitempty"`
}

func (a CompanyAnswer) random() bool {
	return a.Mode == "random" || (a.Mode == "" && a.Kind == "random")
}

// legacyAnswerType: legacy format → text (free text only), person_name (people only) or mixed.
func legacyAnswerType(answers []CompanyAnswer) string {
	texts := 0
	for _, a := range answers {
		if a.Kind == "text" {
			texts++
		}
	}
	switch texts {
	case len(answers):
		return AnswerText
	case 0:
		return AnswerPersonName
	}
	return AnswerMixed
}

// personValue: display value of a person for the answer type ("" = person lacks the attribute);
// lower-cased so that equal values (two people with the same title) are detected.
func personValue(dir *Directory, t string, p *store.DirEntry) string {
	switch t {
	case AnswerPersonPhoto:
		return photo(p)
	case AnswerPersonTitle:
		return strings.ToLower(personTitle(dir, p))
	case AnswerPersonCode:
		if dir.hasCode(p) {
			return p.Code
		}
		return ""
	}
	return strings.ToLower(strings.TrimSpace(p.Name))
}

// personMissing: error code if a fixed person lacks the attribute required by the answer type.
var personMissing = map[string]string{AnswerPersonPhoto: "no_photo", AnswerPersonTitle: "no_title", AnswerPersonCode: "no_code"}

func trimmedLen(s string, maxLen int) (string, bool) {
	s = strings.TrimSpace(s)
	return s, utf8.RuneCountInString(s) <= maxLen
}

// buildCompanyOptions validates the answers and returns target (person | department | freetext | mixed), answer type
// and options (index 0 = correct). shortcodes: short codes enabled for the tenant (prerequisite for person_code).
func buildCompanyOptions(dir *Directory, tenantID uuid.UUID, shortcodes bool, in *CompanyInput) (string, string, []store.Option, error) {
	basics := CreateInput{Lang: in.Lang, Text: in.Text, ImageKey: in.ImageKey}
	if err := validateBasics(tenantID, &basics); err != nil {
		return "", "", nil, err
	}
	in.Text = basics.Text
	if len(in.Answers) != 4 || in.CorrectIndex < 0 || in.CorrectIndex > 3 {
		return "", "", nil, ValidationError{"answers"}
	}
	at := in.AnswerType
	if at == "" {
		at = legacyAnswerType(in.Answers)
	} else if !validAnswerType(at) || !answerTypeAllowed(dir, at) {
		return "", "", nil, ValidationError{"answer_type"}
	}
	if at == AnswerPersonCode && !shortcodes {
		return "", "", nil, ValidationError{"shortcodes_disabled"}
	}
	ordered := append([]CompanyAnswer{in.Answers[in.CorrectIndex]},
		append(append([]CompanyAnswer{}, in.Answers[:in.CorrectIndex]...), in.Answers[in.CorrectIndex+1:]...)...)
	seen := map[string]bool{}
	opts := make([]store.Option, 0, 4)
	for i, a := range ordered {
		if a.Mode != "" && a.Mode != "fixed" && a.Mode != "random" {
			return "", "", nil, ValidationError{"answer_mode"}
		}
		if a.random() {
			if i == 0 {
				return "", "", nil, ValidationError{"correct_must_be_fixed"}
			}
			if !randomAllowed(at) {
				return "", "", nil, ValidationError{"random_not_allowed"}
			}
			opts = append(opts, store.Option{Kind: "random"})
			continue
		}
		kind := at // type of this answer; for mixed from the legacy format
		if at == AnswerMixed {
			switch a.Kind {
			case "text":
				kind = AnswerText
			case store.OptionUser, store.OptionPerson:
				kind = AnswerPersonName
			default:
				return "", "", nil, ValidationError{"answer_kind"}
			}
		}
		var o store.Option
		var key string
		switch {
		case IsPersonAnswer(kind):
			var p *store.DirEntry
			if a.Ref != nil {
				if dir.IsFamily() { // family: person ids only (incl. persons without login), never login ids
					p = dir.familyAnswerPerson(*a.Ref)
				} else {
					p = companyPerson(dir, *a.Ref) // unknown, deactivated or opted out → nil
				}
			}
			if p == nil || (dir.IsFamily() && a.Kind == store.OptionUser) {
				return "", "", nil, ValidationError{"unknown_user"}
			}
			v := personValue(dir, kind, p)
			if v == "" {
				return "", "", nil, ValidationError{personMissing[kind]}
			}
			ref := p.ID
			o, key = store.Option{Kind: personOptionKind(dir), Ref: &ref}, "p:"+v
		case kind == AnswerDepartment:
			name, ok := "", false
			if a.Ref != nil {
				name, ok = dir.DeptName(*a.Ref)
			}
			if !ok {
				return "", "", nil, ValidationError{"unknown_department"}
			}
			ref := *a.Ref
			o, key = store.Option{Kind: "department", Ref: &ref}, "d:"+strings.ToLower(strings.TrimSpace(name))
		case kind == AnswerLocation:
			loc, ok := trimmedLen(a.Location, 80)
			if !ok || loc == "" {
				return "", "", nil, ValidationError{"answer_length"}
			}
			o, key = store.Option{Kind: "location", De: loc, En: loc}, "l:"+strings.ToLower(loc)
		case kind == AnswerImage:
			if a.Media == nil || !strings.HasPrefix(*a.Media, tenantID.String()+"/uploads/") {
				return "", "", nil, ValidationError{"image"}
			}
			src, ok1 := trimmedLen(langField(a, in.Lang), 80)
			other, ok2 := trimmedLen(langField(a, otherLang(in.Lang)), 80)
			if !ok1 || !ok2 {
				return "", "", nil, ValidationError{"answer_length"}
			}
			if src == "" {
				other = "" // Translation without a caption in the source language makes no sense
			}
			o, key = store.Option{Kind: "image", Media: *a.Media}, "i:"+*a.Media
			setLang(&o, in.Lang, src)
			setLang(&o, otherLang(in.Lang), other)
		default: // text
			srcRaw := a.Text
			if srcRaw == "" {
				srcRaw = langField(a, in.Lang)
			}
			src, ok1 := trimmedLen(srcRaw, 80)
			other, ok2 := trimmedLen(langField(a, otherLang(in.Lang)), 80)
			if !ok1 || !ok2 || src == "" {
				return "", "", nil, ValidationError{"answer_length"}
			}
			o, key = store.Option{Kind: "text"}, "t:"+strings.ToLower(src)
			setLang(&o, in.Lang, src)
			setLang(&o, otherLang(in.Lang), other)
		}
		if seen[key] {
			return "", "", nil, ValidationError{"duplicate_option"}
		}
		seen[key] = true
		opts = append(opts, o)
	}
	target := "freetext"
	switch {
	case IsPersonAnswer(at):
		target = "person"
	case at == AnswerDepartment:
		target = "department"
	case at == AnswerMixed:
		target = "mixed"
	}
	return target, at, opts, nil
}

func otherLang(lang string) string {
	if lang == "en" {
		return "de"
	}
	return "en"
}

func langField(a CompanyAnswer, lang string) string {
	if lang == "de" {
		return a.De
	}
	return a.En
}

func setLang(o *store.Option, lang, v string) {
	if lang == "de" {
		o.De = v
	} else {
		o.En = v
	}
}

// translatable: option with text that gets translated (free-text answer or caption).
func translatable(o store.Option) bool {
	return o.Kind == "text" || (o.Kind == "image" && (o.De != "" || o.En != ""))
}

// shortcodesEnabled: short codes enabled for the tenant (prerequisite for answer type person_code).
func (e *Engine) shortcodesEnabled(ctx context.Context, tenantID uuid.UUID) bool {
	t, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	return err == nil && t.Settings.Shortcodes
}

func companySource(lang, text string) (de, en *string) {
	if lang == "de" {
		return &text, nil
	}
	return nil, &text
}

// CreateCompanyQuestion creates a company question (status pending until translated, then active).
func (e *Engine) CreateCompanyQuestion(ctx context.Context, tenantID, adminID uuid.UUID, in CompanyInput) (uuid.UUID, error) {
	var id uuid.UUID
	if err := e.checkCompanyLang(ctx, tenantID, &in); err != nil {
		return id, err
	}
	sc := e.shortcodesEnabled(ctx, tenantID)
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		dir, err := e.requestDir(ctx, tx, tenantID) // family visibility filter: the editor's view
		if err != nil {
			return err
		}
		target, at, opts, err := buildCompanyOptions(dir, tenantID, sc, &in)
		if err != nil {
			return err
		}
		de, en := companySource(in.Lang, in.Text)
		id, err = store.CreateCompanyQuestion(ctx, tx, store.NewQuestion{TenantID: tenantID, Target: target,
			SourceLang: in.Lang, TextDe: de, TextEn: en, ImageKey: in.ImageKey, Options: opts, AnswerType: &at,
			Mature: in.Mature != nil && *in.Mature}, adminID)
		return err
	})
	return id, err
}

// getCompany: a live company question (soft-deleted ones count as missing: no editing, toggling or jobs).
func getCompany(ctx context.Context, tx pgx.Tx, id uuid.UUID) (store.Question, error) {
	q, err := store.GetQuestion(ctx, tx, id)
	if err == nil && (q.Category != CategoryCompany || q.Status == StatusDeleted) {
		return q, store.ErrNotFound
	}
	return q, err
}

// UpdateCompanyQuestion updates a company question. Existing translations of unchanged texts are kept;
// if a translation is missing afterwards, returns retranslate=true (caller schedules the translation job).
// Content changes (text/answers) reset the stats; the active status is kept.
func (e *Engine) UpdateCompanyQuestion(ctx context.Context, tenantID, id uuid.UUID, in CompanyInput) (retranslate bool, err error) {
	if err := e.checkCompanyLang(ctx, tenantID, &in); err != nil {
		return false, err
	}
	sc := e.shortcodesEnabled(ctx, tenantID)
	err = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		q, err := getCompany(ctx, tx, id)
		if err != nil {
			return err
		}
		if q.Status == StatusConverted {
			return ErrQuestionConverted
		}
		dir, err := e.requestDir(ctx, tx, tenantID) // family visibility filter: the editor's view
		if err != nil {
			return err
		}
		target, at, opts, err := buildCompanyOptions(dir, tenantID, sc, &in)
		if err != nil {
			return err
		}
		other := otherLang(in.Lang)
		// Keep translations of unchanged texts (key: source language + source text)
		known := map[string]string{}
		if q.SourceLang == in.Lang {
			if src := langText(q.TextDe, q.TextEn, in.Lang); src != "" {
				known[src] = langText(q.TextDe, q.TextEn, other)
			}
			for _, o := range q.Options {
				if translatable(o) {
					known[optText(o, in.Lang)] = optText(o, other)
				}
			}
		}
		de, en := companySource(in.Lang, in.Text)
		if tr := known[in.Text]; tr != "" {
			if other == "en" {
				en = &tr
			} else {
				de = &tr
			}
		} else {
			retranslate = true
		}
		for i := range opts {
			if !translatable(opts[i]) || optText(opts[i], other) != "" { // translation given in the editor
				continue
			}
			tr := known[optText(opts[i], in.Lang)]
			if tr == "" {
				retranslate = true
			} else if other == "en" {
				opts[i].En = tr
			} else {
				opts[i].De = tr
			}
		}
		changed := q.SourceLang != in.Lang || langText(q.TextDe, q.TextEn, q.SourceLang) != in.Text ||
			!sameOptions(q.Options, opts) || CompanyAnswerType(q) != at
		_, err = tx.Exec(ctx, `UPDATE questions SET target=$2, source_lang=$3, text_de=$4, text_en=$5, image_key=$6, options=$7,
			plays = CASE WHEN $8 THEN 0 ELSE plays END, correct = CASE WHEN $8 THEN 0 ELSE correct END,
			skips = CASE WHEN $8 THEN 0 ELSE skips END, rank_score = CASE WHEN $8 THEN 1 ELSE rank_score END,
			answer_type=$9, mature=coalesce($10, mature) WHERE id=$1`, id, target, in.Lang, de, en, in.ImageKey, opts, changed, at,
			in.Mature)
		return err
	})
	return retranslate, err
}

func langText(de, en *string, lang string) string {
	if lang == "de" {
		return deref(de)
	}
	return deref(en)
}

func optText(o store.Option, lang string) string {
	if lang == "de" {
		return o.De
	}
	return o.En
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// sameOptions compares type, reference, image and texts (incl. order, index 0 = correct).
func sameOptions(a, b []store.Option) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Kind != b[i].Kind || a[i].De != b[i].De || a[i].En != b[i].En || a[i].Media != b[i].Media ||
			(a[i].Ref == nil) != (b[i].Ref == nil) || (a[i].Ref != nil && *a[i].Ref != *b[i].Ref) {
			return false
		}
	}
	return true
}

// SetCompanyActive manually toggles a company question on/off.
func (e *Engine) SetCompanyActive(ctx context.Context, tenantID, id uuid.UUID, active bool) error {
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		if q, err := getCompany(ctx, tx, id); err != nil {
			return err
		} else if q.Status == StatusConverted {
			return ErrQuestionConverted
		}
		if !active {
			reason := "admin"
			return store.SetQuestionStatus(ctx, tx, id, "deactivated", &reason)
		}
		_, err := tx.Exec(ctx, `UPDATE questions SET status='active', activated_at=now(), deactivated_at=NULL,
			status_reason = CASE WHEN status_reason = $2 THEN status_reason END WHERE id=$1`, id, UntranslatedReason)
		return err
	})
}

// SetCompanyMature sets the 14+ flag of a company/family question (staff).
func (e *Engine) SetCompanyMature(ctx context.Context, tenantID, id uuid.UUID, mature bool) error {
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		if _, err := getCompany(ctx, tx, id); err != nil {
			return err
		}
		return store.SetQuestionMature(ctx, tx, id, mature)
	})
}

// StatusDeleted: soft-deleted company/family question (restorable, purged after store.DeletedRetention).
const StatusDeleted = "deleted"

// StatusConverted: family question turned into an own player question (ConvertFamilyQuestion) – kept as history,
// never served, reactivated or edited (status reason "converted", link questions.converted_to).
const StatusConverted = "converted"

// ErrQuestionConverted: reactivating or editing a converted family question (→ 409 question_converted).
var ErrQuestionConverted = errors.New("question_converted")

// DeleteCompanyQuestion soft-deletes a company question (restore: RestoreCompanyQuestion, final: PurgeCompanyQuestion).
func (e *Engine) DeleteCompanyQuestion(ctx context.Context, tenantID, id uuid.UUID) error {
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.SoftDeleteCompanyQuestion(ctx, tx, id) })
}

// RestoreCompanyQuestion brings a soft-deleted question back as inactive.
func (e *Engine) RestoreCompanyQuestion(ctx context.Context, tenantID, id uuid.UUID) error {
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.RestoreCompanyQuestion(ctx, tx, id) })
}

// PurgeCompanyQuestion deletes a soft-deleted question for good (images are left alone, as with the former hard
// delete: uploads may be shared between questions).
func (e *Engine) PurgeCompanyQuestion(ctx context.Context, tenantID, id uuid.UUID) error {
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error { return store.PurgeCompanyQuestion(ctx, tx, id) })
}

// PurgeDeletedCompanyQuestions: daily auto purge of questions (company and own ones) soft-deleted more than store.DeletedRetention ago.
func (e *Engine) PurgeDeletedCompanyQuestions(ctx context.Context, tenantID uuid.UUID, now time.Time) (int64, error) {
	var n int64
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		n, err = store.PurgeDeletedQuestionsBefore(ctx, tx, now.Add(-store.DeletedRetention))
		return err
	})
	return n, err
}

// CompanyQuestionView: company question for the admin list incl. resolved display values and stats.
type CompanyQuestionView struct {
	store.Question
	AnswerType string              `json:"answerType"` // resolved (legacy without column: from target)
	Options    []CompanyOptionView `json:"options"`
	Accuracy   float64             `json:"accuracy"`
	SkipRate   float64             `json:"skipRate"`
	Image      string              `json:"image,omitempty"`
	// Player suggestion: person (nil for admin questions or deleted account), status see suggestionStatus
	SuggestedBy *store.Suggester `json:"suggestedBy"`
	// admin who created the question (nil for suggestions, generated questions or deleted accounts)
	CreatedBy *store.Suggester `json:"createdBy"`
	// player suggestion that repeats an automatic question type (QuestionOverlaps)
	AutoOverlap *AutoOverlap `json:"autoOverlap,omitempty"`
	// moderation thread with the suggester (question_messages); omitted when there is none
	Thread *store.ThreadSummary `json:"thread,omitempty"`
	// soft-deleted: purged for good at this time
	PurgeAt *time.Time `json:"purgeAt,omitempty"`
}

// CompanyOptionView: stored answer + resolved display (person, department, image).
type CompanyOptionView struct {
	store.Option
	Mode       string  `json:"mode"` // fixed | random
	Name       string  `json:"name,omitempty"`
	Photo      *string `json:"photo,omitempty"`
	Title      string  `json:"title,omitempty"`
	Code       string  `json:"code,omitempty"`
	Department string  `json:"department,omitempty"`
	// person/department still exists and (person_*) has the required attribute – otherwise replaced when played or –
	// as the correct answer – not playable
	Available bool `json:"available"`
}

// companyOptionView resolves a stored answer for editor/list.
func companyOptionView(dir *Directory, at string, o store.Option) CompanyOptionView {
	ov := CompanyOptionView{Option: o, Mode: "fixed", Available: true}
	switch o.Kind {
	case "random":
		ov.Mode = "random"
	case store.OptionUser, store.OptionPerson:
		if o.Ref == nil {
			ov.Available = false
			break
		}
		u := companyPerson(dir, *o.Ref)
		if u == nil {
			ov.Available = false
			break
		}
		if dir.IsFamily() { // legacy family rows (kind "user", maybe a login id): the editor round-trips the person
			id := u.ID
			ov.Kind, ov.Ref = store.OptionPerson, &id
		}
		ov.Name, ov.Photo, ov.Code = u.Name, u.PhotoKey, u.Code
		ov.Title = personTitle(dir, u)
		if at == AnswerPersonCode && !dir.hasCode(u) {
			ov.Code = ""
		}
		if IsPersonAnswer(at) && personValue(dir, at, u) == "" {
			ov.Available = false
		}
	case "department":
		if o.Ref != nil {
			ov.Department, ov.Available = dir.DeptName(*o.Ref)
		} else {
			ov.Available = false
		}
	}
	return ov
}

// ListCompanyQuestions: all company questions (newest first) as admin views.
func (e *Engine) ListCompanyQuestions(ctx context.Context, tenantID uuid.UUID) ([]CompanyQuestionView, error) {
	var out []CompanyQuestionView
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		list, err := store.ListCompanyQuestions(ctx, tx)
		if err != nil {
			return err
		}
		out, err = e.companyViews(ctx, tx, tenantID, list)
		return err
	})
	return out, err
}

// CompanyQuestionPage: one page of the admin list.
type CompanyQuestionPage struct {
	Questions []CompanyQuestionView       `json:"questions"`
	Total     int                         `json:"total"`
	Counts    store.CompanyQuestionCounts `json:"counts"`
}

// ListCompanyQuestionsPage: admin list with paging, status group, search and sort (store.ListCompanyQuestionsPage).
func (e *Engine) ListCompanyQuestionsPage(ctx context.Context, tenantID uuid.UUID, f store.CompanyQuestionFilter) (CompanyQuestionPage, error) {
	var out CompanyQuestionPage
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		list, total, counts, err := store.ListCompanyQuestionsPage(ctx, tx, f)
		if err != nil {
			return err
		}
		out.Total, out.Counts = total, counts
		out.Questions, err = e.companyViews(ctx, tx, tenantID, list)
		return err
	})
	return out, err
}

// companyViews resolves options, stats, overlaps and moderation threads for the admin list.
func (e *Engine) companyViews(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, list []store.Question) ([]CompanyQuestionView, error) {
	out := []CompanyQuestionView{}
	err := func() error {
		dir, err := e.requestDir(ctx, tx, tenantID) // family visibility filter: the editor's view
		if err != nil {
			return err
		}
		tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
		if err != nil {
			return err
		}
		overlaps, err := e.QuestionOverlaps(ctx, tx, tenant, list)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(list))
		for i, q := range list {
			ids[i] = q.ID
		}
		threads, err := store.QuestionThreadSummaries(ctx, tx, ids)
		if err != nil {
			return err
		}
		for _, q := range list {
			st := QuestionStats{Plays: q.Plays, Correct: q.Correct, Skips: q.Skips}
			at := CompanyAnswerType(q)
			v := CompanyQuestionView{Question: q, AnswerType: at, Accuracy: st.Accuracy(), SkipRate: st.SkipRate(), SuggestedBy: q.Suggester(),
				CreatedBy: q.Creator(), AutoOverlap: overlaps[q.ID], Thread: threads[q.ID]}
			if q.ImageKey != nil {
				v.Image = *q.ImageKey
			}
			for _, o := range q.Options {
				v.Options = append(v.Options, companyOptionView(dir, at, o))
			}
			if q.DeletedAt != nil {
				at := store.PurgeAt(*q.DeletedAt)
				v.PurgeAt = &at
			}
			out = append(out, v)
		}
		return nil
	}()
	return out, err
}

// CompanyEditorOptions: selection lists for the editor (from the directory – only playable values).
type CompanyEditorOptions struct {
	Departments []CompanyDept `json:"departments"`
	Locations   []CompanyLoc  `json:"locations"`
	Shortcodes  bool          `json:"shortcodes"` // person_code selectable
	AnswerTypes []string      `json:"answerTypes"`
	// QuestionLang: the tenant's single question language ("de" | "en"); "" = both (editor offers both languages)
	QuestionLang string `json:"questionLang"`
}

type CompanyDept struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	People int       `json:"people"`
}

type CompanyLoc struct {
	Name   string `json:"name"`
	People int    `json:"people"`
}

// CompanyPerson: hit of the person search in the editor (code only with short codes enabled).
type CompanyPerson struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Photo      *string   `json:"photo"`
	Title      string    `json:"title,omitempty"`
	Code       string    `json:"code,omitempty"`
	Department string    `json:"department,omitempty"`
}

func (e *Engine) companyDir(ctx context.Context, tenantID uuid.UUID) (*Directory, error) {
	var dir *Directory
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		dir, err = e.requestDir(ctx, tx, tenantID) // family visibility filter: only visible persons in the editor
		return err
	})
	return dir, err
}

func (e *Engine) GetCompanyEditorOptions(ctx context.Context, tenant store.Tenant) (CompanyEditorOptions, error) {
	out := CompanyEditorOptions{Departments: []CompanyDept{}, Locations: []CompanyLoc{}, Shortcodes: tenant.Settings.Shortcodes,
		QuestionLang: tenant.Settings.QuestionLang()}
	dir, err := e.companyDir(ctx, tenant.ID)
	if err != nil {
		return out, err
	}
	if dir.IsFamily() { // family persons: residences instead of locations, no departments/short codes
		out.Shortcodes = false
		out.AnswerTypes = familyAnswerTypes
		resCount := map[string]int{}
		for _, u := range dir.Users {
			if fp := dir.fp(u.ID); fp != nil && fp.residence != "" {
				resCount[strings.ToLower(fp.residence)]++
			}
		}
		for _, l := range dir.fam.residences {
			out.Locations = append(out.Locations, CompanyLoc{Name: l, People: resCount[strings.ToLower(l)]})
		}
		sort.Slice(out.Locations, func(i, j int) bool {
			return strings.ToLower(out.Locations[i].Name) < strings.ToLower(out.Locations[j].Name)
		})
		return out, nil
	}
	for _, t := range CompanyAnswerTypes {
		if t != AnswerPersonCode || out.Shortcodes {
			out.AnswerTypes = append(out.AnswerTypes, t)
		}
	}
	deptCount, locCount := map[uuid.UUID]int{}, map[string]int{}
	for _, u := range dir.Users {
		if u.DepartmentID != nil {
			deptCount[*u.DepartmentID]++
		}
		for _, id := range u.ExtraDeptIDs {
			deptCount[id]++
		}
		if u.Location != nil {
			locCount[strings.ToLower(strings.TrimSpace(*u.Location))]++
		}
	}
	for id, n := range deptCount {
		if name, ok := dir.DeptName(id); ok {
			out.Departments = append(out.Departments, CompanyDept{ID: id, Name: name, People: n})
		}
	}
	sort.Slice(out.Departments, func(i, j int) bool {
		return strings.ToLower(out.Departments[i].Name) < strings.ToLower(out.Departments[j].Name)
	})
	for _, l := range dir.locations {
		out.Locations = append(out.Locations, CompanyLoc{Name: l, People: locCount[strings.ToLower(l)]})
	}
	sort.Slice(out.Locations, func(i, j int) bool {
		return strings.ToLower(out.Locations[i].Name) < strings.ToLower(out.Locations[j].Name)
	})
	return out, nil
}

// SearchCompanyPeople: person search for the editor, filtered to people with the attribute of the answer type
// (profile photo, title, unique short code). At most 20 hits.
func (e *Engine) SearchCompanyPeople(ctx context.Context, tenant store.Tenant, q, answerType string) ([]CompanyPerson, error) {
	out := []CompanyPerson{}
	if !IsPersonAnswer(answerType) {
		answerType = AnswerPersonName
	}
	if answerType == AnswerPersonCode && !tenant.Settings.Shortcodes {
		return out, nil
	}
	dir, err := e.companyDir(ctx, tenant.ID)
	if err != nil {
		return out, err
	}
	if !answerTypeAllowed(dir, answerType) {
		return out, nil
	}
	family := dir.IsFamily()
	needle := foldName(q)
	for _, u := range dir.Users {
		if personValue(dir, answerType, u) == "" {
			continue
		}
		title := personTitle(dir, u)
		hay := foldName(u.Name)
		if title != "" {
			hay += " " + foldName(title)
		}
		code := ""
		if !family && tenant.Settings.Shortcodes && dir.hasCode(u) {
			code = u.Code
			hay += " " + strings.ToLower(code)
		}
		if needle != "" && !strings.Contains(hay, needle) {
			continue
		}
		p := CompanyPerson{ID: u.ID, Name: u.Name, Photo: u.PhotoKey, Code: code, Title: title}
		if u.Department != nil {
			p.Department = *u.Department
		}
		out = append(out, p)
		if len(out) >= 20 {
			break
		}
	}
	return out, nil
}

// processCompany translates a company question (without moderation, without daily quota) and activates it
// if it is still pending. Without AI only the source language remains (the client falls back to it).
func (e *Engine) processCompany(ctx context.Context, tenant store.Tenant, q store.Question) error {
	s := e.AISettings(ctx, tenant)
	other := "en"
	if q.SourceLang == "en" {
		other = "de"
	}
	var srcOpts []string
	missing := langText(q.TextDe, q.TextEn, other) == ""
	for _, o := range q.Options {
		if translatable(o) {
			srcOpts = append(srcOpts, optText(o, q.SourceLang))
			missing = missing || optText(o, other) == ""
		}
	}
	family := tenant.IsFamily()
	translate := missing && tenant.Settings.QuestionLang() == "" // incomplete and not a single question language
	// family: the AI also checks the 14+ flag of staff questions (no moderation verdict: status stays with staff)
	if !translate && !family {
		return e.finishCompany(ctx, tenant.ID, q, nil, nil)
	}
	if !s.Enabled {
		return e.finishCompany(ctx, tenant.ID, q, nil, nil)
	}
	provider, err := e.Provider(s)
	if err != nil {
		slog.Warn("ai provider", "err", err)
		return e.finishCompany(ctx, tenant.ID, q, nil, nil)
	}
	refund, qerr := e.ChargeDemoAI(ctx, tenant, s) // demo tenants: staff questions draw from the demo pool too
	if qerr != nil {
		return e.finishCompany(ctx, tenant.ID, q, nil, nil)
	}
	in := ai.ModerationInput{SourceLang: q.SourceLang, Question: langText(q.TextDe, q.TextEn, q.SourceLang),
		Options: srcOpts, Hints: s.Hints, Family: family, ModerateOnly: !translate}
	res, raw, err := ai.ModerateAndTranslate(ctx, provider, s, in)
	if err != nil {
		refund()
	}
	verdict, reasons := "translated", "Firmenfrage (Admin): nur Übersetzung, keine Moderation"
	if family {
		reasons = "Familienfrage (Admin): nur Übersetzung und Altersprüfung (ab 14), keine Moderation"
	}
	if err != nil {
		verdict, reasons = "error", err.Error()
	}
	_ = e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		return store.InsertModerationLog(ctx, tx, tenant.ID, q.ID, s.Provider, s.Model, verdict, reasons, []byte(jsonOrNull(raw)))
	})
	if err != nil {
		if !translate { // only the age check failed: activate anyway (staff can set the flag)
			return e.finishCompany(ctx, tenant.ID, q, nil, nil)
		}
		return err // job retry; failed for good → MarkForReview activates without translation
	}
	if family && res.Mature { // the AI only raises the flag of staff questions, never clears a staff choice
		if err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
			return store.SetQuestionMature(ctx, tx, q.ID, true)
		}); err != nil {
			return err
		}
	}
	if !translate {
		return e.finishCompany(ctx, tenant.ID, q, nil, nil)
	}
	tr := strings.TrimSpace(res.Translation.Question)
	if tr == "" || len(res.Translation.Options) != len(srcOpts) { // e.g. refused
		return e.finishCompany(ctx, tenant.ID, q, nil, nil)
	}
	return e.finishCompany(ctx, tenant.ID, q, &tr, res.Translation.Options)
}

// finishCompany writes the translation (only if the source text hasn't changed in the meantime)
// and activates a still-waiting question; without translation with reason "untranslated".
func (e *Engine) finishCompany(ctx context.Context, tenantID uuid.UUID, orig store.Question, text *string, opts []string) error {
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		q, err := getCompany(ctx, tx, orig.ID)
		if err != nil {
			return err
		}
		if q.SourceLang != orig.SourceLang || langText(q.TextDe, q.TextEn, q.SourceLang) != langText(orig.TextDe, orig.TextEn, orig.SourceLang) ||
			!sameOptions(q.Options, orig.Options) {
			return nil // edited in the meantime – the new job takes over
		}
		translated := text != nil
		if translated {
			if err := saveCompanyTranslation(ctx, tx, q, *text, opts); err != nil {
				return err
			}
		}
		complete := langText(q.TextDe, q.TextEn, "de") != "" && langText(q.TextDe, q.TextEn, "en") != ""
		if t, err := store.GetTenant(ctx, e.DB.Sys, tenantID); err == nil && t.Settings.QuestionLang() != "" {
			complete = true // single question language: a missing translation is expected, not "untranslated"
		}
		var reason *string
		if !translated && !complete {
			r := UntranslatedReason
			reason = &r
		}
		if q.Status == "pending" {
			return store.SetQuestionStatus(ctx, tx, q.ID, "active", reason)
		}
		// already active/deactivated (e.g. manually): status is kept, only the translation note is updated
		_, err = tx.Exec(ctx, `UPDATE questions SET status_reason=$2 WHERE id=$1 AND status='active'
			AND (status_reason IS NULL OR status_reason=$3)`, q.ID, reason, UntranslatedReason)
		return err
	})
}

// saveCompanyTranslation writes the translation of the question text and free-text answers/captions
// (opts in order of the translatable options); translations given in the editor are kept.
func saveCompanyTranslation(ctx context.Context, tx pgx.Tx, q store.Question, text string, opts []string) error {
	de, en := q.TextDe, q.TextEn
	newOpts := make([]store.Option, len(q.Options))
	copy(newOpts, q.Options)
	j := 0
	for i := range newOpts {
		if !translatable(newOpts[i]) {
			continue
		}
		t := strings.TrimSpace(opts[j])
		j++
		if q.SourceLang == "de" && newOpts[i].En == "" {
			newOpts[i].En = t
		} else if q.SourceLang == "en" && newOpts[i].De == "" {
			newOpts[i].De = t
		}
	}
	if q.SourceLang == "de" {
		en = &text
	} else {
		de = &text
	}
	return store.SetQuestionTranslation(ctx, tx, q.ID, de, en, newOpts)
}

// companyOptions fills the answers of a company question for a player depending on the answer type.
// Correct answer not (or no longer) available (person gone/lacks attribute, department gone) or the player themselves →
// not playable; missing or colliding wrong answers are replaced by random ones. All displayed
// values are distinct. photoOnly: answers as image tiles (profile photo or uploaded image).
func companyOptions(dir *Directory, q store.Question, userID uuid.UUID, shortcodes bool, dist *Distances) ([]store.PayloadOption, *store.Reveal, bool, bool) {
	if len(q.Options) != 4 {
		return nil, nil, false, false
	}
	if at := CompanyAnswerType(q); at != AnswerMixed && !answerTypeAllowed(dir, at) {
		return nil, nil, false, false // e.g. department question in a family tenant
	}
	switch at := CompanyAnswerType(q); {
	case IsPersonAnswer(at):
		if at == AnswerPersonCode && !shortcodes {
			return nil, nil, false, false
		}
		return companyPersonOptions(dir, q, at, userID, dist)
	case at == AnswerDepartment:
		opts, ok := companyDeptOptions(dir, q)
		return opts, nil, false, ok
	case at == AnswerLocation:
		opts, ok := companyLocationOptions(dir, q)
		return opts, nil, false, ok
	case at == AnswerImage:
		opts := make([]store.PayloadOption, 0, 4)
		for _, o := range q.Options {
			if o.Kind != "image" || o.Media == "" {
				return nil, nil, false, false
			}
			de, en := bothLangs(o)
			opts = append(opts, store.PayloadOption{De: de, En: en, Image: o.Media})
		}
		return opts, nil, true, true
	case at == AnswerText:
		opts := make([]store.PayloadOption, 0, 4)
		for _, o := range q.Options {
			if o.Kind != "text" {
				return nil, nil, false, false
			}
			de, en := bothLangs(o)
			opts = append(opts, store.PayloadOption{De: de, En: en})
		}
		return opts, nil, false, true
	default:
		opts, rv, ok := companyMixedOptions(dir, q, userID, dist)
		return opts, rv, false, ok
	}
}

// bothLangs: text in both languages with fallback to the other one.
func bothLangs(o store.Option) (string, string) {
	de, en := o.De, o.En
	if de == "" {
		de = en
	}
	if en == "" {
		en = de
	}
	return de, en
}

// companyPersonOptions: person answers (name, profile photo, title or short code). Random people need the
// attribute of the answer type; people whose display value is already taken (e.g. same title) are skipped.
func companyPersonOptions(dir *Directory, q store.Question, at string, userID uuid.UUID, dist *Distances) ([]store.PayloadOption, *store.Reveal, bool, bool) {
	used := map[uuid.UUID]bool{userID: true, dir.PlayerID(userID): true} // family: the player's own person too
	vals := map[string]bool{}
	people := make([]*store.DirEntry, 4)
	for i, o := range q.Options { // fixed people first, so random people don't collide with them
		ref, ok := o.PersonRef()
		if !ok {
			if i == 0 { // the correct answer must be a fixed person (e.g. its person was deleted)
				return nil, nil, false, false
			}
			continue
		}
		if p := companyPerson(dir, ref); p != nil && !used[p.ID] {
			if v := personValue(dir, at, p); v != "" && !vals[v] {
				people[i], used[p.ID], vals[v] = p, true, true
				continue
			}
		}
		if i == 0 {
			return nil, nil, false, false
		}
	}
	// random people preferably at a similar distance to the player as the correct person
	order := make([]*store.DirEntry, 0, len(dir.Users))
	for _, j := range rand.Perm(len(dir.Users)) {
		order = append(order, dir.Users[j])
	}
	if people[0] != nil {
		dist.nearFirst(people[0], order)
	}
	for i := range people {
		if people[i] != nil {
			continue
		}
		for _, c := range order {
			if used[c.ID] {
				continue
			}
			if v := personValue(dir, at, c); v != "" && !vals[v] {
				people[i], used[c.ID], vals[v] = c, true, true
				break
			}
		}
		if people[i] == nil {
			return nil, nil, false, false
		}
	}
	opts := make([]store.PayloadOption, 4)
	for i, p := range people {
		id := p.ID
		switch at {
		case AnswerPersonPhoto: // photo only – the name stays secret until the reveal
			opts[i] = store.PayloadOption{Image: photo(p), Ref: &id}
		case AnswerPersonTitle: // title/profession only, without a person (a ref would e.g. switch a QotD repair to names)
			t := personTitle(dir, p)
			opts[i] = store.PayloadOption{De: t, En: t}
		case AnswerPersonCode:
			opts[i] = store.PayloadOption{De: p.Code, En: p.Code}
		default:
			opts[i] = store.PayloadOption{De: p.Name, En: p.Name, Image: photo(p), Ref: &id}
		}
	}
	rv := revealOf(dir, people[0])
	switch at { // the asked fact is highlighted on the card
	case AnswerPersonTitle:
		rv.Highlight = "title"
		if dir.IsFamily() {
			rv.Highlight = "profession"
		}
	case AnswerPersonCode:
		rv.Highlight = "code"
	default:
		rv.Highlight = "name"
	}
	return opts, rv, at == AnswerPersonPhoto, true
}

// companyDeptOptions: departments; random ones from the (primary) departments of the directory, distinct names.
func companyDeptOptions(dir *Directory, q store.Question) ([]store.PayloadOption, bool) {
	usedID, usedName := map[uuid.UUID]bool{}, map[string]bool{}
	names := make([]string, 4)
	for i, o := range q.Options {
		if o.Kind != "department" || o.Ref == nil {
			continue
		}
		if n, ok := dir.DeptName(*o.Ref); ok && !usedID[*o.Ref] && !usedName[strings.ToLower(n)] {
			names[i], usedID[*o.Ref], usedName[strings.ToLower(n)] = n, true, true
		} else if i == 0 {
			return nil, false
		}
	}
	for i := range names {
		if names[i] != "" {
			continue
		}
		for _, j := range rand.Perm(len(dir.depts)) {
			d := dir.depts[j]
			if !usedID[d.ID] && !usedName[strings.ToLower(d.Name)] {
				names[i], usedID[d.ID], usedName[strings.ToLower(d.Name)] = d.Name, true, true
				break
			}
		}
		if names[i] == "" {
			return nil, false
		}
	}
	opts := make([]store.PayloadOption, 4)
	for i, n := range names {
		opts[i] = store.PayloadOption{De: n, En: n}
	}
	return opts, true
}

// companyLocationOptions: locations; fixed ones are free input, random ones come from the directory.
func companyLocationOptions(dir *Directory, q store.Question) ([]store.PayloadOption, bool) {
	used := map[string]bool{}
	locs := make([]string, 4)
	for i, o := range q.Options {
		if o.Kind != "location" {
			continue
		}
		l := strings.TrimSpace(o.De)
		if l == "" {
			l = strings.TrimSpace(o.En)
		}
		if l != "" && !used[strings.ToLower(l)] {
			locs[i], used[strings.ToLower(l)] = l, true
		} else if i == 0 {
			return nil, false
		}
	}
	for i := range locs {
		if locs[i] != "" {
			continue
		}
		pool := locationPool(dir)
		for _, j := range rand.Perm(len(pool)) {
			if l := pool[j]; !used[strings.ToLower(l)] {
				locs[i], used[strings.ToLower(l)] = l, true
				break
			}
		}
		if locs[i] == "" {
			return nil, false
		}
	}
	opts := make([]store.PayloadOption, 4)
	for i, l := range locs {
		opts[i] = store.PayloadOption{De: l, En: l}
	}
	return opts, true
}

// companyMixedOptions: legacy data with mixed free-text and person answers (behaves as before).
func companyMixedOptions(dir *Directory, q store.Question, userID uuid.UUID, dist *Distances) ([]store.PayloadOption, *store.Reveal, bool) {
	used := map[uuid.UUID]bool{userID: true, dir.PlayerID(userID): true}
	people := make([]*store.DirEntry, 4)
	for i, o := range q.Options {
		ref, ok := o.PersonRef()
		if !ok {
			continue
		}
		if p := companyPerson(dir, ref); p != nil && !used[p.ID] {
			people[i], used[p.ID] = p, true
		} else if i == 0 {
			return nil, nil, false
		}
	}
	opts := make([]store.PayloadOption, 0, 4)
	for i, o := range q.Options {
		switch o.Kind {
		case "text":
			de, en := bothLangs(o)
			opts = append(opts, store.PayloadOption{De: de, En: en})
		case store.OptionUser, store.OptionPerson, store.OptionRandom:
			p := people[i]
			if p == nil {
				if p = randomUserNear(dir, used, dist, people[0]); p == nil {
					return nil, nil, false
				}
				used[p.ID] = true
			}
			id := p.ID
			opts = append(opts, store.PayloadOption{De: p.Name, En: p.Name, Image: photo(p), Ref: &id})
		default:
			return nil, nil, false
		}
	}
	var rv *store.Reveal
	if _, ok := q.Options[0].PersonRef(); ok {
		rv = revealOf(dir, people[0])
		rv.Highlight = "name"
	}
	return opts, rv, true
}
