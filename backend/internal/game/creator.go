package game

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// Eligibility describes whether and which question the player may currently create.
type Eligibility struct {
	Credits        int                  `json:"credits"`
	CreditProgress int                  `json:"creditProgress"`
	CreditEvery    int                  `json:"creditEvery"`
	CanCreate      bool                 `json:"canCreate"`
	Reason         string               `json:"reason,omitempty"`     // no_credits | last_question_pending
	GateFree       bool                 `json:"gateFree,omitempty"`   // allowed without credit/open limit: needed for the level gate
	GateLocked     bool                 `json:"gateLocked,omitempty"` // the level gate pauses the game until own questions are submitted
	GeneralAllowed bool                 `json:"generalAllowed"`
	LastPlays      int                  `json:"lastPlays"`
	RequiredPlays  int                  `json:"requiredPlays"`
	MaxOpen        int                  `json:"maxOpen"`
	OpenQuestions  []store.OpenQuestion `json:"openQuestions"`
	TotalQuestions int                  `json:"totalQuestions"`
	PersonalCount  int                  `json:"personalCount"`
	GeneralCount   int                  `json:"generalCount"`
	// family tenants: "about someone else" questions (category other) – count and whether the type is offered
	OtherCount      int    `json:"otherCount"`
	OtherAllowed    bool   `json:"otherAllowed"`
	HasDepartment   bool   `json:"hasDepartment"`
	OwnDepartment   string `json:"ownDepartment,omitempty"`
	OwnName         string `json:"ownName"`
	OwnPhotoPresent bool   `json:"ownPhotoPresent"`
	// demo guest: never part of a question → only general questions (allowed right away, no personal one first)
	Guest bool `json:"guest,omitempty"`
}

func (e *Engine) eligibility(ctx context.Context, tx pgx.Tx, tenantID, userID uuid.UUID) (Eligibility, error) {
	el := Eligibility{CreditEvery: CreditEvery, MaxOpen: MaxOpenQuestions}
	stats, err := store.GetStats(ctx, tx, userID)
	if err != nil {
		return el, err
	}
	el.Credits, el.CreditProgress = stats.Credits, stats.CreditProgress
	el.CreditEvery = store.CreditsNeeded(stats.CreditsEarned) // rising curve
	counts, err := store.GetCreatorCounts(ctx, tx, userID)
	if err != nil {
		return el, err
	}
	el.TotalQuestions, el.PersonalCount, el.GeneralCount, el.OtherCount = counts.Total, counts.Personal, counts.General, counts.Other
	if fam, err := e.isFamily(ctx, tenantID); err != nil {
		return el, err
	} else if fam {
		el.OtherAllowed = true
	}
	el.RequiredPlays = counts.RequiredPlays
	// General only after ≥1 personal question and max. 50 % of all own questions.
	el.GeneralAllowed = counts.Personal >= 1 && (counts.General+1)*2 <= counts.Total+1
	optedOut := false
	if u, err := store.GetUser(ctx, tx, userID); err == nil {
		optedOut = u.UserOptOut || u.AdminOptOut
		el.HasDepartment = u.DepartmentID != nil
		el.OwnName = u.DisplayName
		el.OwnPhotoPresent = u.PhotoKey != nil
		if u.Guest {
			el.Guest, el.GeneralAllowed, el.OtherAllowed = true, true, false
		}
		if u.DepartmentName != nil {
			el.OwnDepartment = *u.DepartmentName
		}
	}
	el.CanCreate = true
	el.OpenQuestions = counts.Open
	if el.OpenQuestions == nil {
		el.OpenQuestions = []store.OpenQuestion{}
	}
	if counts.Last != nil {
		el.LastPlays = counts.Last.Plays
	}
	// At most 2 questions at a time in the warm-up phase (played by fewer than 20 % of the active players, see
	// store.OpenPlaysRequired): two at the start, the third only once one of them is warmed up.
	if len(counts.Open) >= MaxOpenQuestions {
		el.CanCreate, el.Reason = false, "questions_pending"
	}
	if el.Credits < 1 {
		el.CanCreate, el.Reason = false, "no_credits"
	}
	// Level gate (questiongate.go): while the game is locked for missing own questions, those questions can
	// always be created – without a credit and beyond the open-question limit. Otherwise a player who reached
	// the gate level via bonuses (daily streak, referrals, family contributions) before earning a credit, or
	// whose open questions haven't been played yet, could never play on (deadlock).
	if g, err := e.QuestionGate(ctx, tx, userID, LevelFromXP(stats.XP).Level); err == nil && g.Locked {
		el.GateLocked = true // suggestions (company/family questions) don't count for the gate → the UI hides them
		if el.Reason == "no_credits" || el.Reason == "questions_pending" {
			el.CanCreate, el.Reason, el.GateFree = true, "", true
		}
	}
	if optedOut { // anyone who doesn't want to appear in questions can't ask questions about themselves
		el.CanCreate, el.Reason = false, "opted_out"
	}
	return el, nil
}

func (e *Engine) Eligibility(ctx context.Context, tenantID, userID uuid.UUID) (Eligibility, error) {
	var el Eligibility
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		el, err = e.eligibility(ctx, tx, tenantID, userID)
		return err
	})
	return el, err
}

// CreateInput from the question creator.
type CreateInput struct {
	Category     string       `json:"category"` // personal | general | other (family: about someone else)
	Target       string       `json:"target"`   // person | department (personal); other: person (default) | freetext
	Lang         string       `json:"lang"`     // de | en
	Text         string       `json:"text"`
	Distractors  []Distractor `json:"distractors"`  // personal: exactly 3
	Answers      []string     `json:"answers"`      // general: exactly 4
	CorrectIndex int          `json:"correctIndex"` // general
	ImageKey     *string      `json:"imageKey"`
	// ConfirmOverlap: the creator confirmed a soft auto-question overlap warning (autooverlap.go); hard ones stay refused
	ConfirmOverlap bool `json:"confirmOverlap"`
	// SubjectPersonID: category other (family) – the family person the question is about (mode 1 target person: the correct answer;
	// mode 2 target freetext: the person the text answers describe)
	// (family_persons.id; fixed after creation)
	SubjectPersonID *uuid.UUID `json:"subjectPersonId"`
}

// overlapWho: whose facts the auto-question overlap check compares with – the subject of an "about someone else"
// question, otherwise the creator.
func (in CreateInput) overlapWho(userID uuid.UUID) uuid.UUID {
	if in.Category == CategoryOther && in.SubjectPersonID != nil {
		return *in.SubjectPersonID
	}
	return userID
}

type Distractor struct {
	Mode string     `json:"mode"` // random | pick
	Ref  *uuid.UUID `json:"ref"`  // pick: users.id (company), family_persons.id (family) or department id
	// Kind (optional): "user" is refused in family tenants (persons only, see person_options.go)
	Kind string `json:"kind,omitempty"`
}

// MaxOpenQuestions: this many own questions may be in the warm-up phase at the same time.
const MaxOpenQuestions = 2

// ValidationError is reported to the client as 400 with a code.
type ValidationError struct{ Code string }

func (v ValidationError) Error() string { return v.Code }

func validateBasics(tenantID uuid.UUID, in *CreateInput) error {
	in.Text = strings.TrimSpace(in.Text)
	if n := utf8.RuneCountInString(in.Text); n < 8 || n > 300 {
		return ValidationError{"text_length"}
	}
	if in.Lang != "de" && in.Lang != "en" {
		return ValidationError{"lang"}
	}
	if in.ImageKey != nil && !strings.HasPrefix(*in.ImageKey, tenantID.String()+"/uploads/") {
		return ValidationError{"image"}
	}
	return nil
}

// buildOptions validates the answers and builds the stored options (index 0 = correct).
// guest: demo guest – never part of a question (not in the question pool), so general questions only.
func buildOptions(dir *Directory, userID uuid.UUID, in CreateInput, generalAllowed, guest bool) (string, []store.Option, error) {
	self := dir.Get(userID)
	if self == nil && !guest {
		return "", nil, ValidationError{"inactive_user"}
	}
	if guest && in.Category != "general" {
		return "", nil, ValidationError{"guest_personal"}
	}
	var opts []store.Option
	var target string
	switch in.Category {
	case "personal", CategoryOther:
		other := in.Category == CategoryOther
		var subject uuid.UUID
		if other { // family only: a visible person (with or without login, deceased allowed), never oneself
			if !dir.IsFamily() {
				return "", nil, ValidationError{"category"}
			}
			if in.SubjectPersonID == nil {
				return "", nil, ValidationError{"subject_required"}
			}
			subject = *in.SubjectPersonID
			if subject == userID || subject == self.ID {
				return "", nil, ValidationError{"subject_self"}
			}
			if dir.familyAnswerPerson(subject) == nil { // invisible, excluded (opted out) or a pet
				return "", nil, subjectRefusal(dir, subject)
			}
			if in.Target == "freetext" { // mode 2 "question about the person": four free-text answers like general
				opts, err := textOptions(in)
				return "freetext", opts, err
			}
			in.Target = "person" // mode 1 "the person is the answer" (default, also for older clients)
		}
		if in.Target != "person" && in.Target != "department" {
			return "", nil, ValidationError{"target"}
		}
		if in.Target == "department" && dir.IsFamily() { // family tenants have no departments
			return "", nil, ValidationError{"target"}
		}
		if in.Target == "department" && self.DepartmentID == nil {
			return "", nil, ValidationError{"no_department"}
		}
		if len(in.Distractors) != 3 {
			return "", nil, ValidationError{"distractors"}
		}
		target = in.Target
		used := map[uuid.UUID]bool{userID: true, self.ID: true} // family: self.ID is the creator's person
		if other {
			opts = append(opts, store.Option{Kind: store.OptionPerson, Ref: &subject})
			used[subject] = true
		} else {
			opts = append(opts, store.Option{Kind: store.OptionSelf})
		}
		if self.DepartmentID != nil && in.Target == "department" {
			used[*self.DepartmentID] = true
			for _, id := range self.ExtraDeptIDs { // own additional departments would also be correct
				used[id] = true
			}
		}
		for _, d := range in.Distractors {
			if d.Mode != "pick" || d.Ref == nil {
				opts = append(opts, store.Option{Kind: "random"})
				continue
			}
			if used[*d.Ref] {
				return "", nil, ValidationError{"duplicate_option"}
			}
			used[*d.Ref] = true
			switch {
			case in.Target == "person" && dir.IsFamily():
				// family: a visible family person (incl. persons without login) by person id – never a login id
				// (person_options.go); dir is the creator's view, so invisible persons are unknown here
				if d.Kind == store.OptionUser || dir.familyAnswerPerson(*d.Ref) == nil {
					return "", nil, ValidationError{"unknown_user"}
				}
				opts = append(opts, store.Option{Kind: store.OptionPerson, Ref: d.Ref})
			case in.Target == "person":
				if dir.Get(*d.Ref) == nil {
					return "", nil, ValidationError{"unknown_user"}
				}
				opts = append(opts, store.Option{Kind: store.OptionUser, Ref: d.Ref})
			default:
				if _, ok := dir.DeptName(*d.Ref); !ok {
					return "", nil, ValidationError{"unknown_department"}
				}
				opts = append(opts, store.Option{Kind: "department", Ref: d.Ref})
			}
		}
	case "general":
		if !generalAllowed {
			return "", nil, ValidationError{"general_not_allowed"}
		}
		target = "freetext"
		var err error
		if opts, err = textOptions(in); err != nil {
			return "", nil, err
		}
	default:
		return "", nil, ValidationError{"category"}
	}

	return target, opts, nil
}

// textOptions: the four free-text answers of a general question or an "about someone else" question in mode 2
// (index 0 = correct, text in the source language).
func textOptions(in CreateInput) ([]store.Option, error) {
	if len(in.Answers) != 4 || in.CorrectIndex < 0 || in.CorrectIndex > 3 {
		return nil, ValidationError{"answers"}
	}
	seen := map[string]bool{}
	opts := make([]store.Option, 0, 4)
	ordered := append([]string{in.Answers[in.CorrectIndex]}, append(append([]string{}, in.Answers[:in.CorrectIndex]...), in.Answers[in.CorrectIndex+1:]...)...)
	for _, a := range ordered {
		a = strings.TrimSpace(a)
		if n := utf8.RuneCountInString(a); n < 1 || n > 80 {
			return nil, ValidationError{"answer_length"}
		}
		if seen[strings.ToLower(a)] {
			return nil, ValidationError{"duplicate_option"}
		}
		seen[strings.ToLower(a)] = true
		o := store.Option{Kind: "text"}
		if in.Lang == "de" {
			o.De = a
		} else {
			o.En = a
		}
		opts = append(opts, o)
	}
	return opts, nil
}

func (e *Engine) CreateQuestion(ctx context.Context, tenantID, userID uuid.UUID, in CreateInput) (uuid.UUID, error) {
	if err := validateBasics(tenantID, &in); err != nil {
		return uuid.Nil, err
	}
	if err := e.checkQuestionLang(ctx, tenantID, in.Lang); err != nil {
		return uuid.Nil, err
	}
	tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		el, err := e.eligibility(ctx, tx, tenantID, userID)
		if err != nil {
			return err
		}
		if !el.CanCreate {
			return ValidationError{el.Reason}
		}
		dir, err := e.viewerDirByID(ctx, tx, tenantID, userID) // family visibility filter: only visible persons
		if err != nil {
			return err
		}
		target, opts, err := buildOptions(dir, userID, in, el.GeneralAllowed, el.Guest)
		if err != nil {
			return err
		}
		var subjectStatus *string
		if in.Category == CategoryOther {
			if subjectStatus, err = checkSubject(ctx, tx, dir, *in.SubjectPersonID); err != nil {
				return err
			}
		}
		if err := e.checkAutoOverlap(ctx, tx, tenant, dir, userID, in); err != nil {
			return err
		}
		stats, err := store.GetStatsForUpdate(ctx, tx, userID, tenantID)
		if err != nil {
			return err
		}
		if !el.GateFree { // questions required by the level gate cost no credit
			stats.Credits--
		}
		if err := store.SaveStats(ctx, tx, stats); err != nil {
			return err
		}
		nq := store.NewQuestion{TenantID: tenantID, CreatorID: userID, Category: in.Category, Target: target,
			SourceLang: in.Lang, ImageKey: in.ImageKey, Options: opts}
		if in.Category == CategoryOther {
			nq.SubjectPersonID, nq.SubjectStatus = in.SubjectPersonID, subjectStatus
		}
		if in.Lang == "de" {
			nq.TextDe = &in.Text
		} else {
			nq.TextEn = &in.Text
		}
		id, err = store.CreateQuestion(ctx, tx, nq)
		return err
	})
	return id, err
}

// UpdateQuestion: change text, language, answers and image. Type and target stay; the question is
// re-moderated/re-translated and starts with fresh stats (new question content-wise).
func (e *Engine) UpdateQuestion(ctx context.Context, tenantID, userID, id uuid.UUID, in CreateInput) error {
	if err := validateBasics(tenantID, &in); err != nil {
		return err
	}
	if err := e.checkQuestionLang(ctx, tenantID, in.Lang); err != nil {
		return err
	}
	tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return err
	}
	return e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		q, err := store.GetQuestion(ctx, tx, id)
		if err != nil {
			return err
		}
		if q.CreatorID != userID {
			return store.ErrNotFound
		}
		in.Category = q.Category
		if q.Category == "personal" {
			in.Target = q.Target
		}
		if q.Category == CategoryOther { // subject and mode stay; a question the subject rejected can't come back by editing
			in.Target = q.Target
			if q.SubjectStatus != nil && *q.SubjectStatus == SubjectRejected {
				return ErrSubjectRejected
			}
			in.SubjectPersonID = q.SubjectPersonID
			if in.SubjectPersonID == nil { // the person was deleted
				return ValidationError{"subject_not_visible"}
			}
		}
		dir, err := e.viewerDirByID(ctx, tx, tenantID, userID) // family visibility filter: only visible persons
		if err != nil {
			return err
		}
		guest, err := store.IsGuest(ctx, tx, userID)
		if err != nil {
			return err
		}
		_, opts, err := buildOptions(dir, userID, in, true, guest)
		if err != nil {
			return err
		}
		if in.Category == CategoryOther {
			if _, err := checkSubject(ctx, tx, dir, *in.SubjectPersonID); err != nil {
				return err
			}
		}
		if err := e.checkAutoOverlap(ctx, tx, tenant, dir, userID, in); err != nil {
			return err
		}
		var de, en *string
		if in.Lang == "de" {
			de = &in.Text
		} else {
			en = &in.Text
		}
		_, err = tx.Exec(ctx, `UPDATE questions SET source_lang=$2, text_de=$3, text_en=$4, image_key=$5, options=$6,
			status='pending', status_reason=NULL, plays=0, correct=0, skips=0, rank_score=1,
			last_shown_at=NULL, activated_at=NULL, deactivated_at=NULL, updated_at=now(),
			subject_status = CASE WHEN subject_status IS NULL THEN NULL ELSE 'open' END, subject_decided_at=NULL, subject_reason=NULL
			WHERE id=$1`, id, in.Lang, de, en, in.ImageKey, opts)
		return err
	})
}

// EditableOption: option with resolved name for the edit form.
type EditableOption struct {
	store.Option
	Name  string  `json:"name,omitempty"`
	Photo *string `json:"photo,omitempty"`
}

// GetOwnQuestion returns an own question incl. resolved people/departments.
func (e *Engine) GetOwnQuestion(ctx context.Context, tenantID, userID, id uuid.UUID) (store.Question, []EditableOption, error) {
	var q store.Question
	var opts []EditableOption
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		if q, err = store.GetQuestion(ctx, tx, id); err != nil {
			return err
		}
		if q.CreatorID != userID {
			return store.ErrNotFound
		}
		dir, err := e.viewerDirByID(ctx, tx, tenantID, userID) // family visibility filter: only visible persons
		if err != nil {
			return err
		}
		opts = editableOptions(dir, q)
		return nil
	})
	return q, opts, err
}

// editableOptions resolves the options' people/departments from dir (names, photos) for the edit form.
func editableOptions(dir *Directory, q store.Question) []EditableOption {
	opts := make([]EditableOption, 0, len(q.Options))
	for _, o := range q.Options {
		eo := EditableOption{Option: o}
		if o.Ref != nil {
			if u := dir.Get(*o.Ref); u != nil {
				eo.Name, eo.Photo = u.Name, u.PhotoKey
				if dir.IsFamily() { // legacy rows (kind "user", login id): the edit form round-trips the person
					id := u.ID
					eo.Kind, eo.Ref = store.OptionPerson, &id
				}
			} else if n, ok := dir.DeptName(*o.Ref); ok {
				eo.Name = n
			}
		}
		opts = append(opts, eo)
	}
	return opts
}

// StaffEditor: the creator as seen in the staff editor (the correct answer of a personal question).
type StaffEditor struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Photo      *string   `json:"photo"`
	Department *string   `json:"department"`
}

// StaffEditableQuestion: an own question of any creator for the staff editor – options resolved from the creator's
// view (like the creator's own edit form), plus the creator (name, photo, department).
func (e *Engine) StaffEditableQuestion(ctx context.Context, tenantID, id uuid.UUID) (store.Question, []EditableOption, StaffEditor, error) {
	var q store.Question
	var opts []EditableOption
	var creator StaffEditor
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		if q, err = store.GetQuestion(ctx, tx, id); err != nil {
			return err
		}
		if q.Category == "company" {
			return ValidationError{"category"}
		}
		dir, err := e.viewerDirByID(ctx, tx, tenantID, q.CreatorID)
		if err != nil {
			return err
		}
		opts = editableOptions(dir, q)
		creator.ID = q.CreatorID
		if u := dir.Get(q.CreatorID); u != nil {
			creator.Name, creator.Photo, creator.Department = u.Name, u.PhotoKey, u.Department
		} else {
			creator.Name = store.UserName(ctx, tx, q.CreatorID)
		}
		return nil
	})
	return q, opts, creator, err
}

// DeleteQuestion deletes an own question. Never played → credit refunded.
func (e *Engine) DeleteQuestion(ctx context.Context, tenantID, userID, id uuid.UUID) (refunded bool, err error) {
	err = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		q, err := store.GetQuestion(ctx, tx, id)
		if err != nil {
			return err
		}
		if q.CreatorID != userID {
			return store.ErrNotFound
		}
		// (a question its subject rejected was refunded then already)
		if q.Plays == 0 && q.Skips == 0 && q.Status != "rejected" && (q.SubjectStatus == nil || *q.SubjectStatus != SubjectRejected) {
			st, err := store.GetStatsForUpdate(ctx, tx, userID, tenantID)
			if err != nil {
				return err
			}
			st.Credits++
			if err := store.SaveStats(ctx, tx, st); err != nil {
				return err
			}
			refunded = true
		}
		_, err = tx.Exec(ctx, `DELETE FROM questions WHERE id=$1`, id)
		return err
	})
	return refunded, err
}

// ---- Moderation & translation ----

// checkQuestionLang: a tenant with a single question language (settings.questionLanguages) accepts new and
// edited questions only in that language (→ 400 question_lang).
func (e *Engine) checkQuestionLang(ctx context.Context, tenantID uuid.UUID, lang string) error {
	t, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return err
	}
	if ql := t.Settings.QuestionLang(); ql != "" && lang != ql {
		return ValidationError{"question_lang"}
	}
	return nil
}

// checkCompanyLang: checkQuestionLang for company/family questions; with a single question language, answer
// texts/captions sent in the other language are dropped (nothing is stored in a language nobody sees).
func (e *Engine) checkCompanyLang(ctx context.Context, tenantID uuid.UUID, in *CompanyInput) error {
	t, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return err
	}
	ql := t.Settings.QuestionLang()
	if ql == "" {
		return nil
	}
	if in.Lang != ql {
		return ValidationError{"question_lang"}
	}
	for i := range in.Answers {
		if ql == "de" {
			in.Answers[i].En = ""
		} else {
			in.Answers[i].De = ""
		}
	}
	return nil
}

// AISettings loads the effective AI settings for a tenant.
func (e *Engine) AISettings(ctx context.Context, tenant store.Tenant) ai.Settings {
	global, _ := store.GetPlatformSetting(ctx, e.DB.Sys, "ai")
	return ai.Resolve(global, tenant.AISettings)
}

func (e *Engine) Provider(s ai.Settings) (ai.Provider, error) {
	key := ""
	if s.APIKeyEnc != "" {
		var err error
		if key, err = e.Box.Decrypt(s.APIKeyEnc); err != nil {
			return nil, fmt.Errorf("API-Key nicht entschlüsselbar: %w", err)
		}
	}
	return ai.NewProvider(s, key)
}

// ProcessQuestion moderates + translates a new question and sets the status.
// The AI call counts against the creator's daily quota (except bypassQuota, e.g. admin retry).
// If it is exhausted, the question stays pending (reason ai_quota) and AIQuotaError is returned –
// the caller schedules processing for the next day.
func (e *Engine) ProcessQuestion(ctx context.Context, tenantID, questionID uuid.UUID, bypassQuota bool) error {
	tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return err
	}
	var q store.Question
	if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		q, err = store.GetQuestion(ctx, tx, questionID)
		return err
	}); err != nil {
		return err
	}
	if q.Category == CategoryCompany {
		if isNewSuggestion(q) { // Player suggestion: regular AI moderation, then always manual review
			return e.processSuggestion(ctx, tenant, q, bypassQuota)
		}
		// Admin content: translate only, also for already active questions (editing)
		return e.processCompany(ctx, tenant, q)
	}
	if q.Status != "pending" {
		return nil
	}
	s := e.AISettings(ctx, tenant)

	setStatus := func(status, reason string, translate func(tx pgx.Tx) error) error {
		err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
			if translate != nil {
				if err := translate(tx); err != nil {
					return err
				}
			}
			var r *string
			if reason != "" {
				r = &reason
			}
			if err := store.SetQuestionStatus(ctx, tx, q.ID, status, r); err != nil {
				return err
			}
			if status == "rejected" { // refund credit
				st, err := store.GetStatsForUpdate(ctx, tx, q.CreatorID, tenantID)
				if err != nil {
					return err
				}
				st.Credits++
				return store.SaveStats(ctx, tx, st)
			}
			return nil
		})
		if err == nil {
			e.Hub.ToUser(ctx, q.CreatorID, realtime.Event{Type: "question_status",
				Data: map[string]any{"questionId": q.ID, "status": status, "reason": reason}})
			if status == "active" { // about someone else: the subject (player) is asked to accept or reject it
				e.NotifySubject(ctx, tenantID, q.ID)
			}
		}
		return err
	}

	// duplicates an automatic question type (e.g. created before the check existed, admin retry) → rejected
	// without an AI call; the creator gets the reason as a message
	if ov, err := e.hardOverlap(ctx, tenant, q); err != nil {
		return err
	} else if ov != nil {
		if err := setStatus("rejected", OverlapReason(*ov, "de"), nil); err != nil {
			return err
		}
		e.sendRejectionMessage(ctx, tenant, q, func(lang string) string { return OverlapReason(*ov, lang) })
		return nil
	}
	if !s.Enabled {
		return setStatus("review", "ai_disabled", nil)
	}
	provider, err := e.Provider(s)
	if err != nil {
		slog.Warn("ai provider", "err", err)
		return setStatus("review", "ai_unavailable", nil)
	}

	// single question language: moderation only – no translation is requested or stored
	moderateOnly := tenant.Settings.QuestionLang() != ""
	in := ai.ModerationInput{SourceLang: q.SourceLang, Question: q.Text(q.SourceLang), Hints: s.Hints, Family: tenant.IsFamily(),
		ModerateOnly: moderateOnly, AboutOther: q.Category == CategoryOther}
	// duplicates of automatic question types: the editor already refused clear cases and warned on unsure ones –
	// a text that matched a topic there was confirmed by the creator, so only paraphrases go to the AI check
	edition := EditionCompany
	if tenant.IsFamily() {
		edition = EditionFamily
	}
	if !MentionsAutoTopic(in.Question, edition) {
		in.AutoTopics = AutoTopicsFor(edition, tenant.Settings.Shortcodes)
	}
	freetext := q.Target == "freetext"
	if freetext {
		for _, o := range q.Options {
			if q.SourceLang == "de" {
				in.Options = append(in.Options, o.De)
			} else {
				in.Options = append(in.Options, o.En)
			}
		}
	}
	visionOK, _ := s.VisionSupport()
	if q.ImageKey != nil && visionOK {
		img, err := e.loadImage(ctx, *q.ImageKey)
		if err != nil {
			return err
		}
		in.Image, in.CheckImage = img, true
	}

	refund := func() {}
	if !bypassQuota || tenant.Settings.Demo { // demo tenants: every AI call is charged (also admin retries)
		var qerr error
		if refund, qerr = e.ChargeAI(ctx, tenant, s, q.CreatorID); qerr != nil {
			if qe, ok := qerr.(AIQuotaError); ok && qe.ToReview() { // demo pool / monthly plan quota used up → manual review
				return setStatus("review", qe.ReviewReason(), nil)
			}
			if q.StatusReason == nil || *q.StatusReason != ReasonAIQuota {
				if err := setStatus("pending", ReasonAIQuota, nil); err != nil {
					return err
				}
			}
			return qerr
		}
	}

	res, raw, err := ai.ModerateAndTranslate(ctx, provider, s, in)
	if err != nil {
		refund() // provider errors are not charged against the quota (job retry)
	}
	verdict := "approved"
	switch {
	case err != nil:
		verdict = "error"
	case !res.Allowed || (in.CheckImage && !res.ImageAllowed):
		verdict = "rejected"
	case res.Decision == ai.DecisionReview: // family: unclear case → staff review
		verdict = "review"
	}
	reasons := res.Reason
	if err != nil {
		reasons = err.Error()
	}
	_ = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		if err == nil && in.Family { // family: the AI's 14+ flag, whatever the verdict
			if err := store.SetQuestionMature(ctx, tx, q.ID, res.Mature); err != nil {
				return err
			}
		}
		return store.InsertModerationLog(ctx, tx, tenantID, q.ID, s.Provider, s.Model, verdict, reasons, []byte(jsonOrNull(raw)))
	})
	if err != nil {
		return err // job retry; after max. attempts the question ends up in manual review
	}
	if verdict == "rejected" {
		if res.Reason == "" {
			res.Reason = "Inhalt nicht zulässig"
		}
		if err := setStatus("rejected", res.Reason, nil); err != nil {
			return err
		}
		e.sendRejectionMessage(ctx, tenant, q, func(lang string) string { return rejectionText(res.Reason, lang) })
		return nil
	}

	translate := func(tx pgx.Tx) error {
		opts := make([]store.Option, len(q.Options))
		copy(opts, q.Options)
		textDe, textEn := q.TextDe, q.TextEn
		tr := res.Translation.Question
		if q.SourceLang == "de" {
			textEn = &tr
		} else {
			textDe = &tr
		}
		if freetext {
			for i := range opts {
				if q.SourceLang == "de" {
					opts[i].En = res.Translation.Options[i]
				} else {
					opts[i].De = res.Translation.Options[i]
				}
			}
		}
		return store.SetQuestionTranslation(ctx, tx, q.ID, textDe, textEn, opts)
	}
	if moderateOnly || strings.TrimSpace(res.Translation.Question) == "" || (freetext && len(res.Translation.Options) != len(q.Options)) {
		translate = nil // single question language, or no usable translation (e.g. refused → family review)
	}
	if verdict == "review" { // family: unclear case – staff decide (image rules included), the AI reason is shown
		return setStatus("review", res.Reason, translate)
	}

	if q.ImageKey != nil && !visionOK {
		if s.ImagePolicy == "reject" {
			if err := setStatus("rejected", "image_not_checkable", nil); err != nil {
				return err
			}
			e.sendRejectionMessage(ctx, tenant, q, func(lang string) string { return rejectionText("image_not_checkable", lang) })
			return nil
		}
		return setStatus("review", "image_needs_review", translate)
	}
	return setStatus("active", "", translate)
}

// MarkForReview: after the AI check failed for good. Company questions are instead
// activated without translation (no moderation needed) – except still unreviewed player suggestions.
func (e *Engine) MarkForReview(ctx context.Context, tenantID, questionID uuid.UUID, reason string) error {
	var company *store.Question
	if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		q, err := store.GetQuestion(ctx, tx, questionID)
		if err != nil {
			return err
		}
		if q.Category == CategoryCompany && !isNewSuggestion(q) {
			company = &q
			return nil
		}
		return store.SetQuestionStatus(ctx, tx, questionID, "review", &reason)
	}); err != nil || company == nil {
		return err
	}
	return e.finishCompany(ctx, tenantID, *company, nil, nil)
}

func (e *Engine) loadImage(ctx context.Context, key string) (*ai.Image, error) {
	rc, _, ct, err := e.Storage.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 8<<20))
	if err != nil {
		return nil, err
	}
	if ct == "" {
		ct = "image/jpeg"
	}
	return &ai.Image{MediaType: ct, Data: data}, nil
}

func jsonOrNull(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "{") {
		return s
	}
	return "null"
}

// ---- Lifecycle ----

type LifecycleReport struct {
	Deactivated int `json:"deactivated"`
	Rescored    int `json:"rescored"`
	AutoOff     int `json:"autoDisabled"`
	Expired     int `json:"expired"`  // older open questions (> 24 h), only marked as expired
	TimedOut    int `json:"timedOut"` // abandoned questions, counted as wrong like a timeout
}

// RunLifecycle applies all deactivation rules and recomputes rank scores.
func (e *Engine) RunLifecycle(ctx context.Context, tenantID uuid.UUID) (LifecycleReport, error) {
	var rep LifecycleReport
	var notify []struct {
		creator, id uuid.UUID
		reason      string
	}
	now := time.Now()
	// Count abandoned questions (deadline + tolerance passed, never answered) exactly like a timeout –
	// same path as in Next, so no double counting (only instances without a result).
	tenant, err := store.GetTenant(ctx, e.DB.Sys, tenantID)
	if err != nil {
		return rep, err
	}
	var abandoned []store.Abandoned
	if err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var err error
		abandoned, err = store.AbandonedInstances(ctx, tx, uuid.Nil, now.Add(-abandonedWindow), now, answerGrace)
		return err
	}); err != nil {
		return rep, err
	}
	if rep.TimedOut, err = e.closeAbandoned(ctx, tenant, abandoned); err != nil {
		return rep, err
	}
	err = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		n, err := store.ExpireOpenInstances(ctx, tx, now.Add(-abandonedWindow))
		if err != nil {
			return err
		}
		rep.Expired = int(n)
		active, err := store.ListActiveQuestions(ctx, tx)
		if err != nil {
			return err
		}
		for _, q := range active {
			qs := QuestionStats{Plays: q.Plays, Correct: q.Correct, Skips: q.Skips}
			if q.Category == CategoryCompany { // admins manage company questions manually – no auto-deactivation
				if err := store.SetRankScore(ctx, tx, q.ID, RankScore(qs)); err != nil {
					return err
				}
				rep.Rescored++
				continue
			}
			reason := CheckRules(qs)
			if reason == "" && CheckStale(q.LastShownAt, q.ActivatedAt, now) {
				reason = ReasonStale
			}
			if reason == "" && q.ActivatedAt != nil && now.Sub(*q.ActivatedAt) > 24*time.Hour {
				unseen, err := store.UnseenActiveUsers(ctx, tx, q.ID, q.CreatorID, now.Add(-ActiveWindow))
				if err != nil {
					return err
				}
				if unseen == 0 {
					reason = ReasonExhausted
				}
			}
			if reason != "" {
				if err := store.SetQuestionStatus(ctx, tx, q.ID, "deactivated", &reason); err != nil {
					return err
				}
				rep.Deactivated++
				notify = append(notify, struct {
					creator, id uuid.UUID
					reason      string
				}{q.CreatorID, q.ID, reason})
				continue
			}
			if err := store.SetRankScore(ctx, tx, q.ID, RankScore(qs)); err != nil {
				return err
			}
			rep.Rescored++
		}
		autos, err := store.AllAutogenStats(ctx, tx)
		if err != nil {
			return err
		}
		for _, a := range autos {
			if a.Disabled || strings.HasPrefix(a.Template, SpecialPrefix) {
				continue // already off (reason is kept); special questions are never turned off automatically, as in Answer
			}
			if r := CheckRules(QuestionStats{Plays: a.Plays, Correct: a.Correct, Skips: a.Skips}); r != "" {
				if err := store.SetAutogenDisabled(ctx, tx, tenantID, a.Template, a.SubjectID, true, &r); err != nil {
					return err
				}
				rep.AutoOff++
			}
		}
		return nil
	})
	for _, n := range notify {
		e.Hub.ToUser(ctx, n.creator, realtime.Event{Type: "question_status",
			Data: map[string]any{"questionId": n.id, "status": "deactivated", "reason": n.reason}})
	}
	return rep, err
}
