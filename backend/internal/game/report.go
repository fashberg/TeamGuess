package game

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/realtime"
	"github.com/teamguess/backend/internal/store"
)

// ---- Question reports ("report question" on the result card) ----
//
// Rules:
//   - one report per person and question (store.ErrAlreadyReported), only for own answered questions;
//   - the reporter appears in the answer (subject, answer option, revealed person, counted person, creator or
//     referenced person of a stored question) → the question goes offline immediately;
//   - otherwise it goes offline as soon as ReportOfflineThreshold different people reported it within
//     ReportWindow (dismissed reports don't count).
// "Offline": personalized/company question → deactivated (reason "reported"); auto-generated question → the
// (template, subject) combination is disabled (autogen_stats, reason "reported"); special question → the special
// template is disabled. Moderators/admins dismiss (reactivate) or confirm.

const (
	ReportWindow           = 28 * 24 * time.Hour
	ReportOfflineThreshold = 2
	ReportCommentMax       = 500
	// ReportRetention: resolved reports are deleted this long after their resolution (nightly job).
	ReportRetention = 30 * 24 * time.Hour
)

// ReportReasons: allowed reasons.
var ReportReasons = []string{"wrong", "offensive", "other"}

// ReportOutcome: result of a report (for the response and the notifications).
type ReportOutcome struct {
	ReportID         uuid.UUID
	Key              string
	Kind             string
	TextDe, TextEn   string
	ReporterName     string
	ReporterInAnswer bool
	Offline          bool      // question is offline because of reports (now or already before)
	TookOffline      bool      // this report took it offline
	Creator          uuid.UUID // creator to notify about the deactivation (uuid.Nil = none)
	QuestionID       *uuid.UUID
}

// ReportQuestion stores the report of a served (own, answered) question and applies the offline rule.
func (e *Engine) ReportQuestion(ctx context.Context, tenant store.Tenant, userID, instanceID uuid.UUID, reason, comment string) (*ReportOutcome, error) {
	var out ReportOutcome
	err := e.DB.InTenant(ctx, tenant.ID, func(tx pgx.Tx) error {
		inst, err := store.GetInstance(ctx, tx, instanceID, userID)
		if err != nil {
			return err
		}
		if inst.Result == nil {
			return ErrNotAnswered
		}
		var p store.StoredPayload
		if err := json.Unmarshal(inst.Payload, &p); err != nil {
			return err
		}
		reporter, err := store.GetUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		out.ReporterName, out.TextDe, out.TextEn = reporter.DisplayName, p.TextDe, p.TextEn
		var q *store.Question
		var subject uuid.UUID
		template := ""
		switch {
		case inst.QuestionID != nil:
			x, err := store.GetQuestion(ctx, tx, *inst.QuestionID)
			if err != nil {
				return err // question deleted in the meantime → 404
			}
			q = &x
			out.Kind = store.ReportPersonalized
			if x.Category == CategoryCompany {
				out.Kind = store.ReportCompany
			}
			out.QuestionID = inst.QuestionID
		case inst.Template != nil && inst.SubjectID != nil:
			template, subject = *inst.Template, *inst.SubjectID
			out.Kind = store.ReportAuto
			if strings.HasPrefix(template, SpecialPrefix) {
				out.Kind = store.ReportSpecial
			}
		default:
			return store.ErrNotFound
		}
		out.Key = store.QuestionKey(inst.QuestionID, template, subject)
		out.ReporterInAnswer = ReporterInAnswer(reporter, inst, p, q)
		if !out.ReporterInAnswer && tenant.IsFamily() {
			// family edition: subjects/options are person ids → check again with the reporter's person
			if fp, err := store.GetFamilyPersonByUser(ctx, tx, userID); err == nil {
				asPerson := reporter
				asPerson.ID = fp.ID
				out.ReporterInAnswer = ReporterInAnswer(asPerson, inst, p, q)
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}

		if err := store.LockReportKey(ctx, tx, tenant.ID, out.Key); err != nil {
			return err
		}
		n := store.NewReport{TenantID: tenant.ID, ReporterID: userID, InstanceID: inst.ID, Kind: out.Kind,
			QuestionID: inst.QuestionID, Key: out.Key, TextDe: p.TextDe, TextEn: p.TextEn, Reason: reason, Comment: comment,
			ReporterInAnswer: out.ReporterInAnswer, LostPoints: answerLoss(inst)}
		if inst.QuestionID == nil {
			n.Template, n.SubjectID = &template, &subject
		}
		if out.ReportID, err = store.InsertReport(ctx, tx, n); err != nil {
			return err
		}
		offline := out.ReporterInAnswer
		if !offline {
			cnt, err := store.CountRecentReporters(ctx, tx, out.Key, time.Now().Add(-ReportWindow))
			if err != nil {
				return err
			}
			offline = cnt >= ReportOfflineThreshold
		}
		if !offline {
			return nil
		}
		changed, creator, err := takeOffline(ctx, tx, tenant.ID, out.Kind, inst.QuestionID, template, subject)
		if err != nil {
			return err
		}
		out.Offline, out.TookOffline, out.Creator = true, changed, creator
		if changed {
			return store.MarkReportTookOffline(ctx, tx, out.ReportID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out.TookOffline && out.QuestionID != nil {
		// question of the day: replace it if it was the reported question
		if err := e.RepairQotD(ctx, tenant.ID); err != nil {
			slog.Warn("qotd repair after report", "tenant", tenant.ID, "err", err)
		}
	}
	return &out, nil
}

// takeOffline applies the offline mechanism per kind; changed=false if it was already offline.
func takeOffline(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, questionID *uuid.UUID, template string, subject uuid.UUID) (changed bool, creator uuid.UUID, err error) {
	switch kind {
	case store.ReportPersonalized, store.ReportCompany:
		return store.DeactivateReportedQuestion(ctx, tx, *questionID)
	case store.ReportSpecial:
		changed, err = store.DisableReportedSpecial(ctx, tx, subject)
		return changed, uuid.Nil, err
	default:
		changed, err = store.DisableReportedAutogen(ctx, tx, tenantID, template, subject)
		return changed, uuid.Nil, err
	}
}

// ReporterInAnswer: does the reporting person appear in the question/answer? Checks the subject of an
// auto-generated question, the revealed person, the people counted in the proof list, the people behind the
// answer options (refs; for older instances via name/photo) and, for stored questions, the creator and all
// referenced people.
func ReporterInAnswer(reporter store.User, inst store.Instance, p store.StoredPayload, q *store.Question) bool {
	me := reporter.ID
	if inst.Kind == "auto" && inst.SubjectID != nil && *inst.SubjectID == me {
		return true
	}
	if rv := p.Reveal; rv != nil {
		if rv.UserID != nil && *rv.UserID == me {
			return true
		}
		for _, x := range rv.People {
			if x.ID == me {
				return true
			}
		}
	}
	for _, id := range p.OptionRefs {
		if id == me {
			return true
		}
	}
	name := strings.TrimSpace(reporter.DisplayName)
	for _, o := range p.Options {
		if reporter.PhotoKey != nil && *reporter.PhotoKey != "" && o.Image == *reporter.PhotoKey {
			return true
		}
		if name != "" && (strings.EqualFold(strings.TrimSpace(o.De), name) || strings.EqualFold(strings.TrimSpace(o.En), name)) {
			return true
		}
	}
	if q != nil {
		if q.CreatorID == me && q.Category != CategoryCompany {
			return true
		}
		for _, o := range q.Options {
			if o.Ref != nil && *o.Ref == me {
				return true
			}
		}
	}
	return false
}

// ReportResolution: result of an admin decision on the reports of a question.
type ReportResolution struct {
	Resolved int64
	Offline  bool      // question is offline afterwards (as far as reports are concerned)
	Changed  bool      // online state changed (reactivated or taken offline)
	Creator  uuid.UUID // creator to notify (personalized questions)
	Kind     string
	Rewards  []ReportReward // justified: credited reporters (report_reward.go)
}

// ErrNoOpenReports: nothing to resolve for this question.
var ErrNoOpenReports = errors.New("no open reports")

// ResolveReports: moderator/admin decision. dismiss → reports dismissed and the question reactivated if
// reports took it offline; confirm → reports confirmed and the question stays (or goes) offline.
// justified (independent of the action – a bug that is fixed now is dismissed so the fixed question stays online):
// the reporters were right → each open report is rewarded once (rewardReporters).
func (e *Engine) ResolveReports(ctx context.Context, tenant store.Tenant, key, action string, by uuid.UUID, justified bool) (*ReportResolution, error) {
	tenantID := tenant.ID
	qid, template, subject, ok := store.ParseQuestionKey(key)
	if !ok {
		return nil, store.ErrNotFound
	}
	var res ReportResolution
	err := e.DB.InTenant(ctx, tenantID, func(tx pgx.Tx) error {
		if err := store.LockReportKey(ctx, tx, tenantID, key); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT kind FROM question_reports WHERE question_key=$1 AND status='open' LIMIT 1`, key).
			Scan(&res.Kind); errors.Is(err, pgx.ErrNoRows) {
			return ErrNoOpenReports
		} else if err != nil {
			return err
		}
		if justified {
			var err error
			if res.Rewards, err = rewardReporters(ctx, tx, tenant, key); err != nil {
				return err
			}
		}
		if action == "dismiss" {
			wasOffline, err := store.ReportedOffline(ctx, tx, key)
			if err != nil {
				return err
			}
			if wasOffline {
				switch res.Kind {
				case store.ReportPersonalized, store.ReportCompany:
					res.Changed, res.Creator, err = store.ReactivateReportedQuestion(ctx, tx, *qid)
				case store.ReportSpecial:
					res.Changed, err = true, store.SetSpecialEnabled(ctx, tx, subject, true)
				default:
					res.Changed, err = store.EnableReportedAutogen(ctx, tx, template, subject)
				}
				if err != nil {
					return err
				}
				if err := store.ClearReportsTookOffline(ctx, tx, key); err != nil {
					return err
				}
			}
			var err2 error
			res.Resolved, err2 = store.ResolveReports(ctx, tx, key, "dismissed", by)
			return err2
		}
		// confirm: keep offline (or take offline now, e.g. after a single report)
		changed, creator, err := takeOffline(ctx, tx, tenantID, res.Kind, qid, template, subject)
		if err != nil {
			return err
		}
		res.Offline, res.Changed, res.Creator = true, changed, creator
		if changed {
			if _, err := tx.Exec(ctx, `UPDATE question_reports SET took_offline=true
				WHERE id = (SELECT id FROM question_reports WHERE question_key=$1 AND status='open' ORDER BY created_at DESC LIMIT 1)`, key); err != nil {
				return err
			}
		}
		res.Resolved, err = store.ResolveReports(ctx, tx, key, "confirmed", by)
		return err
	})
	if err != nil {
		return nil, err
	}
	if res.Changed && qid != nil {
		if err := e.RepairQotD(ctx, tenantID); err != nil {
			slog.Warn("qotd repair after report resolution", "tenant", tenantID, "err", err)
		}
	}
	for _, rw := range res.Rewards {
		e.Board.Add(ctx, tenant, rw.UserID, rw.Total())
		e.Hub.ToUser(ctx, rw.UserID, realtime.Event{Type: "report_message", Data: map[string]any{"reportId": rw.ReportID,
			"reportMessages": rw.Unread, "reward": rw.Total()}})
		e.Hub.ToTenant(ctx, tenantID, realtime.Event{Type: "leaderboard", Data: map[string]any{"userId": rw.UserID, "points": rw.Total()}})
	}
	return &res, nil
}
