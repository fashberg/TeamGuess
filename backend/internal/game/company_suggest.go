package game

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/ai"
	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// Company question suggestions: players can suggest company questions at any time (same format as the admin editor).
// Flow: AI pre-check (regular moderation + translation, counts against the person's AI daily quota),
// then manual review (status review). Family tenants: the AI decides three-way – approve goes live right away
// (accepted, SuggestionPoints), review waits for staff with the AI reason, reject as usual. The question belongs to the company
// (creator_id/created_by NULL); suggested_by is only for attribution. On first acceptance there are one-time
// SuggestionPoints. If the account is deleted, the question stays (suggested_by → NULL).
const (
	SuggestionPoints      = 100
	MaxPendingSuggestions = 5  // concurrently unreviewed suggestions per person
	MaxSuggestionsPerDay  = 10 // suggestions per person in 24 hours
	// SuggestionReviewReason: AI found no issues, waiting for manual review.
	SuggestionReviewReason = "company_suggestion"
)

// ErrTooManySuggestions: rate limit for suggestions (→ 429 too_many_suggestions).
var ErrTooManySuggestions = errors.New("too_many_suggestions")

// isNewSuggestion: suggestion that goes through the AI pre-check (again) – not yet accepted and pending.
func isNewSuggestion(q store.Question) bool {
	return q.SuggestionStatus != nil && *q.SuggestionStatus != "accepted" && q.Status == "pending"
}

// SuggestCompanyQuestion creates a suggestion (status pending until the AI pre-check).
func (e *Engine) SuggestCompanyQuestion(ctx context.Context, tenantID, userID uuid.UUID, in CompanyInput) (uuid.UUID, error) {
	var id uuid.UUID
	if err := e.checkCompanyLang(ctx, tenantID, &in); err != nil {
		return id, err
	}
	sc := e.shortcodesEnabled(ctx, tenantID)
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		var pending, today int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE suggestion_status='pending' AND status <> 'deleted'),
			count(*) FILTER (WHERE created_at > now() - interval '24 hours')
			FROM questions WHERE suggested_by=$1`, userID).Scan(&pending, &today); err != nil {
			return err
		}
		if pending >= MaxPendingSuggestions || today >= MaxSuggestionsPerDay {
			return ErrTooManySuggestions
		}
		dir, err := e.viewerDirByID(ctx, tx, tenantID, userID) // family visibility filter: only visible persons
		if err != nil {
			return err
		}
		target, at, opts, err := buildCompanyOptions(dir, tenantID, sc, &in)
		if err != nil {
			return err
		}
		// a suggestion that only asks what the automatic questions already ask is refused (autooverlap.go)
		if err := e.checkOverlap(ctx, tx, sc, dir, userID, strings.TrimSpace(in.Text), CategoryCompany, in.ConfirmOverlap); err != nil {
			return err
		}
		de, en := companySource(in.Lang, in.Text)
		return tx.QueryRow(ctx, `INSERT INTO questions (tenant_id, category, target, source_lang, text_de, text_en,
			image_key, options, suggested_by, suggestion_status, answer_type) VALUES ($1,'company',$2,$3,$4,$5,$6,$7,$8,'pending',$9) RETURNING id`,
			tenantID, target, in.Lang, de, en, in.ImageKey, opts, userID, at).Scan(&id)
	})
	return id, err
}

// processSuggestion: AI pre-check of a suggestion. Rejected → rejected; otherwise (also without AI) → review.
func (e *Engine) processSuggestion(ctx context.Context, tenant store.Tenant, q store.Question, bypassQuota bool) error {
	// duplicates an automatic question type → rejected right away, without an AI call (also on the admin retry of
	// older suggestions)
	if ov, err := e.hardOverlap(ctx, tenant, q); err != nil {
		return err
	} else if ov != nil {
		return e.rejectSuggestionByAI(ctx, tenant, q, OverlapReason(*ov, "de"), func(lang string) string { return OverlapReason(*ov, lang) })
	}
	s := e.AISettings(ctx, tenant)
	if !s.Enabled {
		return e.suggestionToReview(ctx, tenant.ID, q, "ai_disabled", nil, nil)
	}
	provider, err := e.Provider(s)
	if err != nil {
		slog.Warn("ai provider", "err", err)
		return e.suggestionToReview(ctx, tenant.ID, q, "ai_unavailable", nil, nil)
	}
	var srcOpts []string
	for _, o := range q.Options {
		if translatable(o) { // free-text answers and captions are checked too
			srcOpts = append(srcOpts, optText(o, q.SourceLang))
		}
	}
	in := ai.ModerationInput{SourceLang: q.SourceLang, Question: langText(q.TextDe, q.TextEn, q.SourceLang),
		Options: srcOpts, Hints: s.Hints, Family: tenant.IsFamily(), ModerateOnly: tenant.Settings.QuestionLang() != ""}
	visionOK, _ := s.VisionSupport()
	if q.ImageKey != nil && visionOK {
		img, err := e.loadImage(ctx, *q.ImageKey)
		if err != nil {
			return err
		}
		in.Image, in.CheckImage = img, true
	}

	refund := func() {}
	if (!bypassQuota && q.SuggestedByID != nil) || tenant.Settings.Demo { // demo tenants: every AI call is charged
		var qerr error
		suggester := uuid.Nil
		if q.SuggestedByID != nil {
			suggester = *q.SuggestedByID
		}
		if refund, qerr = e.ChargeAI(ctx, tenant, s, suggester); qerr != nil {
			if qe, ok := qerr.(AIQuotaError); ok && qe.ToReview() { // demo pool / monthly plan quota used up → manual review
				return e.suggestionToReview(ctx, tenant.ID, q, qe.ReviewReason(), nil, nil)
			}
			if q.StatusReason == nil || *q.StatusReason != ReasonAIQuota {
				if err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
					r := ReasonAIQuota
					return store.SetQuestionStatus(ctx, tx, q.ID, "pending", &r)
				}); err != nil {
					return err
				}
			}
			return qerr // caller schedules processing for the next day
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
	_ = e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		if err == nil && in.Family { // family: the AI's 14+ flag, whatever the verdict
			if err := store.SetQuestionMature(ctx, tx, q.ID, res.Mature); err != nil {
				return err
			}
		}
		return store.InsertModerationLog(ctx, tx, tenant.ID, q.ID, s.Provider, s.Model, verdict, reasons, []byte(jsonOrNull(raw)))
	})
	if err != nil {
		return err // job retry; failed for good → MarkForReview (manual review)
	}
	if verdict == "rejected" {
		if res.Reason == "" {
			res.Reason = "Inhalt nicht zulässig"
		}
		return e.rejectSuggestionByAI(ctx, tenant, q, res.Reason, nil)
	}
	if q.ImageKey != nil && !visionOK && s.ImagePolicy == "reject" {
		return e.rejectSuggestionByAI(ctx, tenant, q, "image_not_checkable", nil)
	}
	reason := SuggestionReviewReason
	// family: the AI decides – approve goes live right away (accepted, points), review waits for staff with the AI
	// reason; company suggestions always go to manual review
	status := "review"
	switch {
	case verdict == "review":
		reason = res.Reason
	case in.Family:
		status = "active"
	}
	if q.ImageKey != nil && !visionOK {
		reason, status = "image_needs_review", "review"
	}
	var tr string
	var trOpts []string
	if !in.ModerateOnly { // single question language: nothing to translate
		tr, trOpts = strings.TrimSpace(res.Translation.Question), res.Translation.Options
		if tr == "" || len(trOpts) != len(srcOpts) { // e.g. refused → review without translation
			if status == "active" || reason == SuggestionReviewReason {
				reason = UntranslatedReason
			}
			tr, trOpts, status = "", nil, "review"
		}
	}
	var trp *string
	if tr != "" {
		trp = &tr
	}
	if status == "active" {
		ok, err := e.suggestionTo(ctx, tenant.ID, q, "active", "", trp, trOpts)
		if err == nil && ok {
			e.ReviewSuggestion(ctx, tenant, q.ID, uuid.Nil, true) // accepted by the AI: suggestion points
		}
		return err
	}
	return e.suggestionToReview(ctx, tenant.ID, q, reason, trp, trOpts)
}

// suggestionToReview stores the translation if any and hands the suggestion over to manual review –
// only if it is still waiting unchanged (otherwise the new job takes over).
func (e *Engine) suggestionToReview(ctx context.Context, tenantID uuid.UUID, orig store.Question, reason string, text *string, opts []string) error {
	_, err := e.suggestionTo(ctx, tenantID, orig, "review", reason, text, opts)
	return err
}

// suggestionTo stores the translation if any and sets the suggestion's status (review, or active for a family
// suggestion approved by the AI) – only if it is still waiting unchanged (ok=false: the new job takes over).
func (e *Engine) suggestionTo(ctx context.Context, tenantID uuid.UUID, orig store.Question, status, reason string, text *string, opts []string) (ok bool, err error) {
	err = e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		q, err := getCompany(ctx, tx, orig.ID)
		if err != nil {
			return err
		}
		if !isNewSuggestion(q) || q.SourceLang != orig.SourceLang ||
			langText(q.TextDe, q.TextEn, q.SourceLang) != langText(orig.TextDe, orig.TextEn, orig.SourceLang) ||
			!sameOptions(q.Options, orig.Options) {
			return nil
		}
		if text != nil {
			if err := saveCompanyTranslation(ctx, tx, q, *text, opts); err != nil {
				return err
			}
		}
		var rp *string
		if reason != "" {
			rp = &reason
		}
		if err := store.SetQuestionStatus(ctx, tx, q.ID, status, rp); err != nil {
			return err
		}
		ok = true
		// re-check of a rejected suggestion (admin retry) → open again (activation: ReviewSuggestion accepts it)
		_, err = tx.Exec(ctx, `UPDATE questions SET suggestion_status='pending' WHERE id=$1 AND suggestion_status='rejected'`, q.ID)
		return err
	})
	return ok, err
}

// rejectSuggestionByAI: automatic rejection (AI or auto-question overlap). Admins see the reason as status reason,
// the suggester gets it as a message in the question's thread (body: text per language; nil = the reason itself).
func (e *Engine) rejectSuggestionByAI(ctx context.Context, tenant store.Tenant, q store.Question, reason string, body func(lang string) string) error {
	id := q.ID
	if err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		if err := store.SetQuestionStatus(ctx, tx, id, "rejected", &reason); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE questions SET suggestion_status='rejected' WHERE id=$1 AND suggestion_status IN ('pending','rejected')`, id)
		return err
	}); err != nil {
		return err
	}
	if body == nil {
		body = func(lang string) string { return rejectionText(reason, lang) }
	}
	e.sendRejectionMessage(ctx, tenant, q, body)
	return nil
}

// ReviewSuggestion is called after an admin status change (activate or reject/deactivate).
// Acceptance (question is now active): once suggestion_status accepted and SuggestionPoints for the
// suggesting person – never twice, not even after another off/on. Rejection only from pending.
// No company question suggestions → no-op.
func (e *Engine) ReviewSuggestion(ctx context.Context, tenant store.Tenant, id, reviewerID uuid.UUID, accepted bool) {
	var credited *uuid.UUID
	var reviewer *uuid.UUID // uuid.Nil: accepted by the AI moderation (family) → reviewed_by NULL
	if reviewerID != uuid.Nil {
		reviewer = &reviewerID
	}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		if !accepted {
			_, err := tx.Exec(ctx, `UPDATE questions SET suggestion_status='rejected', reviewed_by=$2, reviewed_at=now()
				WHERE id=$1 AND suggestion_status='pending' AND status IN ('rejected','deactivated')`, id, reviewer)
			return err
		}
		// an accepted suggestion the suggester edited (UpdateSuggestion) is accepted again – its points were paid already
		if _, err := tx.Exec(ctx, `UPDATE questions SET suggestion_status='accepted'
			WHERE id=$1 AND suggestion_status='pending' AND suggestion_points > 0 AND status='active'`, id); err != nil {
			return err
		}
		var by *uuid.UUID
		err := tx.QueryRow(ctx, `UPDATE questions SET suggestion_status='accepted',
			suggestion_points = CASE WHEN suggested_by IS NULL THEN 0 ELSE $2 END, reviewed_by=$3, reviewed_at=now()
			WHERE id=$1 AND suggestion_status IN ('pending','rejected') AND suggestion_points=0 AND status='active'
			RETURNING suggested_by`, id, SuggestionPoints, reviewer).Scan(&by)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && by == nil) {
			return nil // no suggestion, already accepted or account deleted
		}
		if err != nil {
			return err
		}
		st, err := store.GetStatsForUpdate(ctx, tx, *by, tenant.ID)
		if err != nil {
			return err
		}
		st.Points += SuggestionPoints
		if err := store.SaveStats(ctx, tx, st); err != nil {
			return err
		}
		credited = by
		return store.AddPoints(ctx, tx, tenant.ID, *by, SuggestionPoints, "company_suggestion")
	})
	if err != nil {
		slog.Warn("review suggestion", "question", id, "err", err)
		return
	}
	if credited != nil {
		e.Board.Add(ctx, tenant, *credited, SuggestionPoints)
		e.Hub.ToUser(ctx, *credited, realtime.Event{Type: "suggestion_accepted", Data: map[string]any{"points": SuggestionPoints, "questionId": id}})
		e.Hub.ToTenant(ctx, tenant.ID, realtime.Event{Type: "leaderboard", Data: map[string]any{"userId": *credited, "points": SuggestionPoints}})
	}
}

// SuggestionSummary: numbers only, no question texts ("3 submitted, 2 accepted, 100 points").
type SuggestionSummary struct {
	Submitted int `json:"submitted"`
	Accepted  int `json:"accepted"`
	Pending   int `json:"pending"`
	Rejected  int `json:"rejected"`
	Points    int `json:"points"`
}

func (e *Engine) MySuggestionSummary(ctx context.Context, tenantID, userID uuid.UUID) (SuggestionSummary, error) {
	var s SuggestionSummary
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE suggestion_status='accepted'),
			count(*) FILTER (WHERE suggestion_status='pending' AND status <> 'deleted'), count(*) FILTER (WHERE suggestion_status='rejected'),
			coalesce(sum(suggestion_points), 0) FROM questions WHERE suggested_by=$1 AND suggestion_status IS NOT NULL`, userID).
			Scan(&s.Submitted, &s.Accepted, &s.Pending, &s.Rejected, &s.Points)
	})
	return s, err
}

// MySuggestions: the family question suggestions of a person with everything the editor needs (texts, resolved
// answers, image, status, mature, thread) – also converted ones (status "converted", convertedTo = the new question).
func (e *Engine) MySuggestions(ctx context.Context, tenant store.Tenant, userID uuid.UUID) ([]CompanyQuestionView, error) {
	out := []CompanyQuestionView{}
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		list, err := store.ListSuggestionsBy(ctx, tx, userID)
		if err != nil || len(list) == 0 {
			return err
		}
		out, err = e.companyViews(ctx, tx, tenant.ID, list)
		return err
	})
	return out, err
}

// UpdateSuggestion: the suggester edits their family question suggestion (any status – also accepted ones – except
// deleted and converted). Same validation as SuggestCompanyQuestion; the question goes back to pending and through the
// family three-way AI moderation again (the caller enqueues it). Points of an accepted suggestion are never paid twice
// (ReviewSuggestion). Returns the question before the change.
func (e *Engine) UpdateSuggestion(ctx context.Context, tenant store.Tenant, userID, id uuid.UUID, in CompanyInput) (store.Question, error) {
	var q store.Question
	if !tenant.IsFamily() {
		return q, ErrNotFamily
	}
	in.Mature = nil // staff only
	if err := e.checkCompanyLang(ctx, tenant.ID, &in); err != nil {
		return q, err
	}
	sc := e.shortcodesEnabled(ctx, tenant.ID)
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		var err error
		if q, err = getCompany(ctx, tx, id); err != nil {
			return err
		}
		if q.SuggestedByID == nil || *q.SuggestedByID != userID || q.SuggestionStatus == nil {
			return store.ErrNotFound
		}
		if q.Status == StatusConverted {
			return ErrQuestionConverted
		}
		dir, err := e.viewerDirByID(ctx, tx, tenant.ID, userID) // family visibility filter: only visible persons
		if err != nil {
			return err
		}
		target, at, opts, err := buildCompanyOptions(dir, tenant.ID, sc, &in)
		if err != nil {
			return err
		}
		if err := e.checkOverlap(ctx, tx, sc, dir, userID, strings.TrimSpace(in.Text), CategoryCompany, in.ConfirmOverlap); err != nil {
			return err
		}
		de, en := companySource(in.Lang, in.Text)
		_, err = tx.Exec(ctx, `UPDATE questions SET target=$2, source_lang=$3, text_de=$4, text_en=$5, image_key=$6, options=$7,
			answer_type=$8, status='pending', status_reason=NULL, suggestion_status='pending', mature=false,
			plays=0, correct=0, skips=0, rank_score=1, last_shown_at=NULL, activated_at=NULL, deactivated_at=NULL,
			updated_at=now() WHERE id=$1`, id, target, in.Lang, de, en, in.ImageKey, opts, at)
		return err
	})
	return q, err
}
