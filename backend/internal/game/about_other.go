package game

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// ---- Family own questions "about someone else" (category other) ----
//
// The creator picks a family person they see (with or without login, deceased allowed; never themselves, never
// excluded/opted-out persons), stored as questions.subject_person_id. Two modes: target person ("Wer fährt einen
// Mazda?") – that person is the correct answer (options[0] = {kind: person, ref}), wrong answers work like personal
// questions; target freetext ("Wie ist der 2. Vorname von Joscha?") – the question is about that person and has four
// free-text answers like a general question (options[0] = the correct text). Everything else is the same for both.
// It costs a credit and counts as an own question; after the AI check (family three-way moderation with a stricter privacy rule, ai.ModerationInput.AboutOther)
// it goes live right away. A subject with a login is asked on the home page (subject_status open) and may accept or
// reject it: rejecting deactivates the question, refunds the creator's credit and tells the creator via the
// moderation message thread. The creator never gets the question (CandidateQuestions excludes own questions), nor does
// the subject (CandidateQuestions + materializeFor). Opting out deactivates questions about the person
// (store.PurgeGameData) and opting in restores them (store.RestoreOptOutQuestions).

// CategoryOther: family own question about another family member.
const CategoryOther = "other"

// ErrSubjectRejected: reactivating a question its subject rejected (→ 409 subject_rejected).
var ErrSubjectRejected = errors.New("subject_rejected")

// subject decisions (questions.subject_status)
const (
	SubjectOpen     = "open"
	SubjectAccepted = "accepted"
	SubjectRejected = "rejected"
	// ReasonSubjectRejected: status reason of a question the subject rejected
	ReasonSubjectRejected = "subject_rejected"
	// ReasonSubjectOptedOut: status reason of a question whose subject opted out (store.PurgeGameData)
	ReasonSubjectOptedOut = "subject_opted_out"
	// maxSubjectReason: length limit of the optional rejection reason
	maxSubjectReason = 300
)

// subjectRefusal: why personID can't be the subject in dir (it isn't a pickable person there).
func subjectRefusal(dir *Directory, personID uuid.UUID) error {
	if fp := dir.fp(personID); fp != nil && !fp.p.IsPet() && fp.p.Excluded {
		return ValidationError{"subject_excluded"}
	}
	return ValidationError{"subject_not_visible"}
}

// checkSubject: the subject's login must not be opted out (the person is visible in dir – buildOptions checked it);
// returns the initial subject status ("open" for persons with a login, nil otherwise).
func checkSubject(ctx context.Context, tx pgx.Tx, dir *Directory, personID uuid.UUID) (*string, error) {
	uid, optedOut, err := store.SubjectLogin(ctx, tx, personID)
	if err == store.ErrNotFound {
		return nil, ValidationError{"subject_not_visible"}
	}
	if err != nil {
		return nil, err
	}
	if optedOut {
		return nil, ValidationError{"subject_opted_out"}
	}
	if uid == nil {
		return nil, nil
	}
	open := SubjectOpen
	return &open, nil
}

// recipientLang: the language for messages to userID (their locale, else the tenant's question language, else de).
func recipientLang(ctx context.Context, tx pgx.Tx, tenant store.Tenant, userID uuid.UUID) string {
	lang := tenant.Settings.QuestionLang()
	if st, err := store.GetSettings(ctx, tx, userID, tenant.ID); err == nil && (st.Locale == "de" || st.Locale == "en") {
		lang = st.Locale
	}
	if lang == "" {
		lang = "de"
	}
	return lang
}

// NotifySubject: realtime hint "question_about_me" to the subject of an "about someone else" question that is live
// and still waiting for their decision (no-op otherwise). Errors are only logged.
func (e *Engine) NotifySubject(ctx context.Context, tenantID, questionID uuid.UUID) {
	var to *uuid.UUID
	var open int
	name := ""
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		q, err := store.GetQuestion(ctx, tx, questionID)
		if err != nil {
			return err
		}
		if q.CreatorName != nil {
			name = *q.CreatorName
		}
		if q.Category != CategoryOther || q.SubjectPersonID == nil || q.SubjectStatus == nil ||
			*q.SubjectStatus != SubjectOpen || q.Status != "active" {
			return nil
		}
		if to, _, err = store.SubjectLogin(ctx, tx, *q.SubjectPersonID); err != nil || to == nil {
			return err
		}
		open, err = store.CountOpenQuestionsAboutUser(ctx, tx, *to)
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "notify question subject", "tenant", tenantID, "question", questionID, "err", err)
		return
	}
	if to != nil {
		e.Hub.ToUser(ctx, *to, realtime.Event{Type: "question_about_me",
			Data: map[string]any{"questionId": questionID, "questionsAboutMe": open, "name": name}})
	}
}

// AboutMeCreator: who asked the question.
type AboutMeCreator struct {
	UserID uuid.UUID `json:"userId"`
	Name   string    `json:"name"`
	Photo  *string   `json:"photo"`
}

// AboutMeOption: a stored answer of a question about the viewer (index 0 = the viewer, the correct answer).
type AboutMeOption struct {
	Kind     string     `json:"kind"`         // person | random | text (mode 2 "question about the person")
	De       string     `json:"de,omitempty"` // text answers
	En       string     `json:"en,omitempty"`
	PersonID *uuid.UUID `json:"personId,omitempty"`
	Name     string     `json:"name,omitempty"`
	Photo    *string    `json:"photo,omitempty"`
	Correct  bool       `json:"correct"`
}

// AboutMeQuestion: a question someone else asked about the viewer.
type AboutMeQuestion struct {
	ID             uuid.UUID       `json:"id"`
	Creator        AboutMeCreator  `json:"creator"`
	TextDe         *string         `json:"textDe"`
	TextEn         *string         `json:"textEn"`
	SourceLang     string          `json:"sourceLang"`
	Target         string          `json:"target"` // person (the viewer is the answer) | freetext (a question about the viewer)
	Image          string          `json:"image,omitempty"`
	Options        []AboutMeOption `json:"options"`
	Status         string          `json:"status"`         // subject decision: open | accepted | rejected
	QuestionStatus string          `json:"questionStatus"` // active | deactivated | …
	Reason         *string         `json:"reason,omitempty"`
	Mature         bool            `json:"mature"`
	CreatedAt      time.Time       `json:"createdAt"`
	DecidedAt      *time.Time      `json:"decidedAt,omitempty"`
}

// QuestionsAboutMe lists the questions others asked about the viewer (family tenants; empty elsewhere).
func (e *Engine) QuestionsAboutMe(ctx context.Context, tenant store.Tenant, userID uuid.UUID) ([]AboutMeQuestion, error) {
	out := []AboutMeQuestion{}
	if !tenant.IsFamily() {
		return out, nil
	}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		list, err := store.ListQuestionsAboutUser(ctx, tx, userID)
		if err != nil || len(list) == 0 {
			return err
		}
		dir, _, err := e.ViewerDirectory(ctx, tx, tenant, userID)
		if err != nil {
			return err
		}
		for _, q := range list {
			out = append(out, aboutMeView(ctx, tx, dir, q))
		}
		return nil
	})
	return out, err
}

func aboutMeView(ctx context.Context, tx pgx.Tx, dir *Directory, q store.Question) AboutMeQuestion {
	v := AboutMeQuestion{ID: q.ID, TextDe: q.TextDe, TextEn: q.TextEn, SourceLang: q.SourceLang, QuestionStatus: q.Status,
		Mature: q.Mature, CreatedAt: q.CreatedAt, DecidedAt: q.SubjectDecidedAt, Options: []AboutMeOption{}}
	if q.SubjectStatus != nil {
		v.Status = *q.SubjectStatus
	}
	if q.ImageKey != nil {
		v.Image = *q.ImageKey
	}
	v.Creator.UserID = q.CreatorID
	if q.CreatorName != nil {
		v.Creator.Name = *q.CreatorName
	}
	if c := dir.Any(q.CreatorID); c != nil { // the creator's person (name/photo as in the family tree)
		v.Creator.Name, v.Creator.Photo = c.Name, c.PhotoKey
	} else if u, err := store.GetUser(ctx, tx, q.CreatorID); err == nil {
		v.Creator.Photo = u.PhotoKey
	}
	if v.Status == SubjectRejected {
		v.Reason, _ = store.SubjectReason(ctx, tx, q.ID)
	}
	v.Target = q.Target
	for i, o := range q.Options {
		ao := AboutMeOption{Kind: "random", Correct: i == 0}
		if o.Kind == "text" || o.Kind == "image" { // mode 2: the free-text answers
			ao.Kind = "text"
			ao.De, ao.En = bothLangs(o)
			v.Options = append(v.Options, ao)
			continue
		}
		if ref, ok := o.PersonRef(); ok {
			if p := companyPerson(dir, ref); p != nil || i == 0 {
				id := ref
				ao.Kind, ao.PersonID = store.OptionPerson, &id
				if p != nil {
					ao.Name, ao.Photo = p.Name, p.PhotoKey
				}
			}
		}
		v.Options = append(v.Options, ao)
	}
	return v
}

// DecideAboutMe: the subject accepts (open → accepted) or rejects (open/accepted → rejected) a question about them.
// Rejecting deactivates the question, refunds the creator's credit and tells the creator in the question's moderation
// thread. Returns the question (before the change).
func (e *Engine) DecideAboutMe(ctx context.Context, tenant store.Tenant, userID, questionID uuid.UUID, accept bool, reason string) (store.Question, error) {
	var q store.Question
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > maxSubjectReason {
		return q, ValidationError{"reason_length"}
	}
	if !tenant.IsFamily() {
		return q, ErrNotFamily
	}
	var creatorUnread, open int
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		if q, err = store.GetQuestion(ctx, tx, questionID); err != nil {
			return err
		}
		if q.Category != CategoryOther || q.SubjectPersonID == nil || q.SubjectStatus == nil || q.Status == StatusDeleted {
			return store.ErrNotFound
		}
		uid, _, err := store.SubjectLogin(ctx, tx, *q.SubjectPersonID)
		if err != nil {
			return err
		}
		if uid == nil || *uid != userID {
			return store.ErrNotFound
		}
		cur := *q.SubjectStatus
		if accept {
			if cur != SubjectOpen {
				return ValidationError{"already_decided"}
			}
			if err := store.SetSubjectDecision(ctx, tx, q.ID, SubjectAccepted, nil); err != nil {
				return err
			}
		} else {
			if cur == SubjectRejected {
				return ValidationError{"already_decided"}
			}
			var rp *string
			if reason != "" {
				rp = &reason
			}
			if err := store.SetSubjectDecision(ctx, tx, q.ID, SubjectRejected, rp); err != nil {
				return err
			}
			if q.Status == "pending" || q.Status == "review" || q.Status == "active" ||
				(q.Status == "deactivated" && q.StatusReason != nil && *q.StatusReason != "opt_out" &&
					*q.StatusReason != ReasonSubjectOptedOut) {
				r := ReasonSubjectRejected
				if err := store.SetQuestionStatus(ctx, tx, q.ID, "deactivated", &r); err != nil {
					return err
				}
			}
			st, err := store.GetStatsForUpdate(ctx, tx, q.CreatorID, tenant.ID) // refund the creator's credit
			if err != nil {
				return err
			}
			st.Credits++
			if err := store.SaveStats(ctx, tx, st); err != nil {
				return err
			}
			name := ""
			if u, err := store.GetUser(ctx, tx, userID); err == nil {
				name = u.DisplayName
			}
			body := subjectRejectedText(name, reason, recipientLang(ctx, tx, tenant, q.CreatorID))
			if _, err := store.InsertQuestionMessage(ctx, tx, tenant.ID, q.ID, uuid.Nil, store.ReportMsgStaff, body,
				store.QuestionMsgSubjectRejected); err != nil {
				return err
			}
			if creatorUnread, err = store.CountCreatorUnreadThreads(ctx, tx, q.CreatorID); err != nil {
				return err
			}
		}
		open, err = store.CountOpenQuestionsAboutUser(ctx, tx, userID)
		return err
	})
	if err != nil {
		return q, err
	}
	e.Hub.ToUser(ctx, userID, realtime.Event{Type: "question_about_me", Data: map[string]any{"questionId": q.ID, "questionsAboutMe": open}})
	if !accept {
		e.Hub.ToUser(ctx, q.CreatorID, realtime.Event{Type: "question_status",
			Data: map[string]any{"questionId": q.ID, "status": "deactivated", "reason": ReasonSubjectRejected}})
		e.Hub.ToUser(ctx, q.CreatorID, realtime.Event{Type: "question_message",
			Data: map[string]any{"questionId": q.ID, "questionMessages": creatorUnread}})
	}
	return q, nil
}

// subjectRejectedText: message to the creator when the subject rejected the question.
func subjectRejectedText(name, reason, lang string) string {
	if lang == "en" {
		s := name + " doesn't want this question, so it has been switched off. You got your credit back."
		if reason != "" {
			s += " Reason: “" + reason + "”"
		}
		return s
	}
	s := name + " möchte diese Frage nicht, deshalb wurde sie abgeschaltet. Du bekommst deinen Credit zurück."
	if reason != "" {
		s += " Grund: „" + reason + "“"
	}
	return s
}

// ---- Subject detection (editor preflight for general questions and family question suggestions) ----

// SubjectDetection: answer of POST /api/questions/detect-subject.
type SubjectDetection struct {
	AboutPerson bool          `json:"aboutPerson"`
	PersonID    *uuid.UUID    `json:"personId,omitempty"`
	PersonName  string        `json:"personName,omitempty"`
	Confidence  float64       `json:"confidence"`
	PersonPhoto *string       `json:"personPhoto,omitempty"`
	Person      *PersonOption `json:"person,omitempty"` // editor row (photo, kinship) of the detected person
}

// DetectSubject asks the AI whether text is about one specific person the player sees and maps the answer to a
// visible, pickable person (never the player, a pet, an excluded person or an opted-out login).
func (e *Engine) DetectSubject(ctx context.Context, tenant store.Tenant, userID uuid.UUID, p ai.Provider, hints, text string, options []string) (SubjectDetection, error) {
	var out SubjectDetection
	var dir *Directory
	var me uuid.UUID
	var cands []ai.SubjectCandidate
	byKey := map[string]*store.DirEntry{}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		if dir, err = e.familyEditorDir(ctx, tx, tenant, userID); err != nil {
			return err
		}
		optedOut, err := store.OptedOutUserIDs(ctx, tx)
		if err != nil {
			return err
		}
		me = dir.PlayerID(userID)
		dist := dir.ComputeDistances(userID)
		type row struct {
			e *store.DirEntry
			d float64
		}
		var rows []row
		for _, u := range dir.Users {
			fp := dir.fp(u.ID)
			if u.ID == me || fp == nil || fp.p.IsPet() || dir.familyAnswerPerson(u.ID) == nil ||
				(fp.p.UserID != nil && optedOut[*fp.p.UserID]) {
				continue
			}
			d, ok := dist.Of(u.ID)
			if !ok {
				d = 1e9
			}
			rows = append(rows, row{u, d})
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].d < rows[j].d })
		for i, r := range rows {
			if i >= ai.MaxSubjectCandidates {
				break
			}
			key := "p" + strconv.Itoa(i+1)
			fp := dir.fp(r.e.ID)
			po := dir.personOption(r.e, me)
			c := ai.SubjectCandidate{Key: key, Name: r.e.Name}
			for _, a := range []string{fp.p.GivenName, fp.p.Nickname, po.Relation, po.RelationEn} {
				if a = strings.TrimSpace(a); a != "" && a != r.e.Name {
					c.Aliases = append(c.Aliases, a)
				}
			}
			cands = append(cands, c)
			byKey[key] = r.e
		}
		return nil
	})
	if err != nil || len(cands) == 0 {
		return out, err
	}
	res, err := ai.DetectSubject(ctx, p, hints, ai.SubjectInput{Question: text, Options: options, Candidates: cands})
	if err != nil {
		return out, err
	}
	out.Confidence = res.Confidence
	if hit := byKey[res.Key]; res.AboutPerson && hit != nil {
		id := hit.ID
		po := dir.personOption(hit, me)
		out.AboutPerson, out.PersonID, out.PersonName, out.PersonPhoto, out.Person = true, &id, hit.Name, hit.PhotoKey, &po
	}
	return out, nil
}
