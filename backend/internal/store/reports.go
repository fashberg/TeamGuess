package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- Question reports (migration 00022) ----

// ErrAlreadyReported: the person already reported this question.
var ErrAlreadyReported = errors.New("already reported")

// report kinds
const (
	ReportPersonalized = "personalized"
	ReportCompany      = "company"
	ReportAuto         = "auto"
	ReportSpecial      = "special"
)

// QuestionKey: q:<id> for stored questions, a:<template>|<subject> for auto-generated/special questions.
func QuestionKey(questionID *uuid.UUID, template string, subject uuid.UUID) string {
	if questionID != nil {
		return "q:" + questionID.String()
	}
	return "a:" + template + "|" + subject.String()
}

// ParseQuestionKey is the inverse of QuestionKey (ok=false for malformed keys).
func ParseQuestionKey(key string) (questionID *uuid.UUID, template string, subject uuid.UUID, ok bool) {
	switch {
	case strings.HasPrefix(key, "q:"):
		id, err := uuid.Parse(key[2:])
		if err != nil {
			return nil, "", uuid.Nil, false
		}
		return &id, "", uuid.Nil, true
	case strings.HasPrefix(key, "a:"):
		i := strings.LastIndex(key, "|")
		if i < 3 {
			return nil, "", uuid.Nil, false
		}
		s, err := uuid.Parse(key[i+1:])
		if err != nil {
			return nil, "", uuid.Nil, false
		}
		return nil, key[2:i], s, true
	}
	return nil, "", uuid.Nil, false
}

type NewReport struct {
	TenantID         uuid.UUID
	ReporterID       uuid.UUID
	InstanceID       uuid.UUID
	Kind             string
	QuestionID       *uuid.UUID
	Template         *string
	SubjectID        *uuid.UUID
	Key              string
	TextDe, TextEn   string
	Reason, Comment  string
	ReporterInAnswer bool
	LostPoints       int // points the answer cost the reporter (refunded if the report turns out justified)
}

// InsertReport stores a report; ErrAlreadyReported if the person already reported the question.
func InsertReport(ctx context.Context, q Q, n NewReport) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `INSERT INTO question_reports (tenant_id, reporter_id, instance_id, kind, question_id, template,
		subject_id, question_key, text_de, text_en, reason, comment, reporter_in_answer, lost_points)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (reporter_id, question_key) DO NOTHING RETURNING id`,
		n.TenantID, n.ReporterID, n.InstanceID, n.Kind, n.QuestionID, n.Template, n.SubjectID, n.Key, n.TextDe, n.TextEn,
		n.Reason, n.Comment, n.ReporterInAnswer, n.LostPoints).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrAlreadyReported
	}
	return id, err
}

// LockReportKey serializes reports on the same question (transaction-scoped advisory lock), so two
// simultaneous reports can't both miss the second-report rule.
func LockReportKey(ctx context.Context, q Q, tenantID uuid.UUID, key string) error {
	_, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, tenantID.String()+"/"+key)
	return err
}

// CountRecentReporters: distinct people who reported the question since since (dismissed reports don't count).
func CountRecentReporters(ctx context.Context, q Q, key string, since time.Time) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(DISTINCT reporter_id) FROM question_reports
		WHERE question_key=$1 AND status <> 'dismissed' AND created_at > $2`, key, since).Scan(&n)
	return n, err
}

// MarkReportTookOffline: this report took the question offline.
func MarkReportTookOffline(ctx context.Context, q Q, id uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE question_reports SET took_offline=true WHERE id=$1`, id)
	return err
}

// ReportedOffline: did a (not dismissed) report of the question take it offline?
func ReportedOffline(ctx context.Context, q Q, key string) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM question_reports WHERE question_key=$1 AND took_offline
		AND status <> 'dismissed')`, key).Scan(&ok)
	return ok, err
}

// ResolveReports sets all open reports of the question to status (dismissed | confirmed); returns the count.
func ResolveReports(ctx context.Context, q Q, key, status string, by uuid.UUID) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE question_reports SET status=$2, resolved_by=$3, resolved_at=now()
		WHERE question_key=$1 AND status='open'`, key, status, by)
	return tag.RowsAffected(), err
}

// ---- Rewards for justified reports (migration 00068) ----

// ReportLoss: what is known about the cost of a reported answer – lost_points of the report (nil = report from
// before it was recorded) and, as long as the served instance exists, its recorded facts (game.ReportLostPoints).
type ReportLoss struct {
	LostPoints  *int    `db:"lost_points" json:"-"`
	InstResult  *string `db:"inst_result" json:"-"`
	InstChosen  *int    `db:"inst_chosen" json:"-"`
	InstDiff    *int    `db:"inst_difficulty" json:"-"`
	InstQotd    *bool   `db:"inst_qotd" json:"-"`
	InstMissed  *int    `db:"inst_missed" json:"-"`
	InstPenalty *int    `db:"inst_penalty" json:"-"`
	InstPayload []byte  `db:"inst_payload" json:"-"`
}

const reportLossCols = `r.lost_points, qi.result AS inst_result, qi.chosen_index AS inst_chosen,
	qi.difficulty AS inst_difficulty, qi.is_qotd AS inst_qotd, qi.missed_points AS inst_missed, qi.penalty AS inst_penalty,
	qi.payload AS inst_payload`

// RewardCandidate: an open report of a question that is about to be resolved as justified.
type RewardCandidate struct {
	ID         uuid.UUID `db:"id"`
	ReporterID uuid.UUID `db:"reporter_id"`
	ReportLoss
}

// OpenReportsForReward: the open, not yet rewarded reports of the question (oldest first).
func OpenReportsForReward(ctx context.Context, q Q, key string) ([]RewardCandidate, error) {
	rows, _ := q.Query(ctx, `SELECT r.id, r.reporter_id, `+reportLossCols+`
		FROM question_reports r LEFT JOIN question_instances qi ON qi.id = r.instance_id
		WHERE r.question_key=$1 AND r.status='open' AND r.reward_points IS NULL ORDER BY r.created_at, r.id`, key)
	return pgx.CollectRows(rows, pgx.RowToStructByName[RewardCandidate])
}

// MarkReportRewarded records the credit on the report (total = refund + finder's fee). false = already rewarded or
// no longer open (another resolution came first) → the caller must not credit anything.
func MarkReportRewarded(ctx context.Context, q Q, id uuid.UUID, total, refund int) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE question_reports SET reward_points=$2, reward_refund=$3, rewarded_at=now()
		WHERE id=$1 AND status='open' AND reward_points IS NULL`, id, total, refund)
	return tag.RowsAffected() == 1, err
}

// ClearReportsTookOffline: after a reactivation no report counts as "took offline" any more.
func ClearReportsTookOffline(ctx context.Context, q Q, key string) error {
	_, err := q.Exec(ctx, `UPDATE question_reports SET took_offline=false WHERE question_key=$1 AND took_offline`, key)
	return err
}

// DeleteOldResolvedReports: privacy – resolved reports are deleted some time after their resolution (and after
// the last message of their conversation with the reporter; the messages cascade).
func DeleteOldResolvedReports(ctx context.Context, q Q, before time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM question_reports r WHERE status <> 'open' AND resolved_at < $1
		AND NOT EXISTS (SELECT 1 FROM report_messages m WHERE m.report_id = r.id AND m.created_at >= $1)`, before)
	return tag.RowsAffected(), err
}

// ---- Taking questions offline / back online ----

// DeactivateReportedQuestion: personalized/company question → deactivated with reason "reported" (only if it
// is currently in play or moderation). Returns whether something changed and the creator (uuid.Nil for company
// questions).
func DeactivateReportedQuestion(ctx context.Context, q Q, id uuid.UUID) (changed bool, creator uuid.UUID, err error) {
	var c *uuid.UUID
	err = q.QueryRow(ctx, `UPDATE questions SET status='deactivated', status_reason='reported', deactivated_at=now()
		WHERE id=$1 AND status IN ('active','pending','review') RETURNING creator_id`, id).Scan(&c)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, uuid.Nil, nil
	}
	if err != nil {
		return false, uuid.Nil, err
	}
	if c != nil {
		creator = *c
	}
	return true, creator, nil
}

// ReactivateReportedQuestion: undo DeactivateReportedQuestion (only questions deactivated because of reports;
// fresh start for the stale rule like an admin reactivation).
func ReactivateReportedQuestion(ctx context.Context, q Q, id uuid.UUID) (changed bool, creator uuid.UUID, err error) {
	var c *uuid.UUID
	err = q.QueryRow(ctx, `UPDATE questions SET status='active', status_reason=NULL, deactivated_at=NULL,
		activated_at=now(), last_shown_at=NULL
		WHERE id=$1 AND status='deactivated' AND status_reason='reported' RETURNING creator_id`, id).Scan(&c)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, uuid.Nil, nil
	}
	if err != nil {
		return false, uuid.Nil, err
	}
	if c != nil {
		creator = *c
	}
	return true, creator, nil
}

// DisableReportedAutogen: disable an auto-generated (template, subject) combination with reason "reported"
// (an existing deactivation keeps its reason).
func DisableReportedAutogen(ctx context.Context, q Q, tenantID uuid.UUID, template string, subject uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `INSERT INTO autogen_stats (tenant_id, template, subject_id, disabled, disabled_reason)
		VALUES ($1,$2,$3,true,'reported') ON CONFLICT (tenant_id, template, subject_id)
		DO UPDATE SET disabled=true, disabled_reason='reported' WHERE NOT autogen_stats.disabled`, tenantID, template, subject)
	return tag.RowsAffected() > 0, err
}

// EnableReportedAutogen: undo DisableReportedAutogen (only deactivations because of reports).
func EnableReportedAutogen(ctx context.Context, q Q, template string, subject uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE autogen_stats SET disabled=false, disabled_reason=NULL
		WHERE template=$1 AND subject_id=$2 AND disabled AND disabled_reason='reported'`, template, subject)
	return tag.RowsAffected() > 0, err
}

// DisableReportedSpecial: disable a special question template (only if enabled).
func DisableReportedSpecial(ctx context.Context, q Q, id uuid.UUID) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE special_templates SET enabled=false WHERE id=$1 AND enabled`, id)
	return tag.RowsAffected() > 0, err
}

// ---- Admin list ----

// ReportRow: one report incl. names for the admin list.
type ReportRow struct {
	ID               uuid.UUID  `db:"id" json:"id"`
	Key              string     `db:"question_key" json:"-"`
	Kind             string     `db:"kind" json:"-"`
	QuestionID       *uuid.UUID `db:"question_id" json:"-"`
	Template         *string    `db:"template" json:"-"`
	SubjectID        *uuid.UUID `db:"subject_id" json:"-"`
	TextDe           string     `db:"text_de" json:"-"`
	TextEn           string     `db:"text_en" json:"-"`
	ReporterID       *uuid.UUID `db:"reporter_id" json:"reporterId"`
	ReporterName     *string    `db:"reporter_name" json:"reporterName"`
	Reason           string     `db:"reason" json:"reason"`
	Comment          string     `db:"comment" json:"comment"`
	CreatedAt        time.Time  `db:"created_at" json:"createdAt"`
	ReporterInAnswer bool       `db:"reporter_in_answer" json:"reporterInAnswer"`
	TookOffline      bool       `db:"took_offline" json:"tookOffline"`
	Status           string     `db:"status" json:"status"`
	ResolvedByName   *string    `db:"resolved_by_name" json:"resolvedByName"`
	ResolvedAt       *time.Time `db:"resolved_at" json:"resolvedAt"`
	// reward of a justified report: total credited (refund + finder's fee) and the refund part; nil = not rewarded
	RewardPoints *int       `db:"reward_points" json:"rewardPoints"`
	RewardRefund *int       `db:"reward_refund" json:"rewardRefund"`
	RewardedAt   *time.Time `db:"rewarded_at" json:"rewardedAt"`
	ReportLoss
	// LostPointsView: points the answer cost the reporter (game.ReportLostPoints; filled by the API), LostEstimated:
	// estimated (report from before lost points were recorded)
	LostPointsView int  `db:"-" json:"lostPoints"`
	LostEstimated  bool `db:"-" json:"lostEstimated,omitempty"`
	// current state of the question (live)
	Offline        bool    `db:"offline" json:"-"`
	QuestionStatus *string `db:"question_status" json:"-"`
	CurTextDe      *string `db:"cur_text_de" json:"-"`
	CurTextEn      *string `db:"cur_text_en" json:"-"`
	SubjectName    *string `db:"subject_name" json:"-"`
	// conversation with the reporter (report_messages); nil = no messages yet
	Thread *ThreadSummary `db:"-" json:"thread"`
	// the question exactly as the reporter saw it (question_instances); nil once the instance is gone
	ShownPayload []byte       `db:"shown_payload" json:"-"`
	CorrectIndex *int         `db:"correct_index" json:"-"`
	ChosenIndex  *int         `db:"chosen_index" json:"-"`
	Result       *string      `db:"result" json:"-"`
	Asked        *ReportAsked `db:"-" json:"asked"`
}

// ReportAsked: the served question of a report – text, whether it had a photo, the answer options (which one was
// correct, which one the reporter chose) and the outcome (correct | wrong | skipped | expired, empty = unanswered).
type ReportAsked struct {
	TextDe   string        `json:"textDe"`
	TextEn   string        `json:"textEn"`
	HasImage bool          `json:"hasImage"`
	Image    string        `json:"image,omitempty"` // media key of the question photo (staff view)
	Options  []AskedOption `json:"options"`
	Result   string        `json:"result"`
}

type AskedOption struct {
	De      string `json:"de"`
	En      string `json:"en"`
	Correct bool   `json:"correct"`
	Chosen  bool   `json:"chosen"`
	Image   string `json:"image,omitempty"`  // photo answers: media key
	Person  bool   `json:"person,omitempty"` // the answer is a person (initials when there is no photo)
}

func (r *ReportRow) asked() *ReportAsked {
	if len(r.ShownPayload) == 0 {
		return nil
	}
	var p InstancePayload
	if json.Unmarshal(r.ShownPayload, &p) != nil {
		return nil
	}
	a := &ReportAsked{TextDe: p.TextDe, TextEn: p.TextEn, HasImage: p.Image != "", Image: p.Image, Options: []AskedOption{}, Result: deref(r.Result)}
	for i, o := range p.Options {
		a.Options = append(a.Options, AskedOption{De: o.De, En: o.En, Image: o.Image, Person: o.Person,
			Correct: r.CorrectIndex != nil && *r.CorrectIndex == i, Chosen: r.ChosenIndex != nil && *r.ChosenIndex == i})
	}
	return a
}

// ReportGroup: all reports of one question.
type ReportGroup struct {
	Key            string      `json:"key"`
	Kind           string      `json:"kind"`
	QuestionID     *uuid.UUID  `json:"questionId"`
	Template       *string     `json:"template"`
	SubjectID      *uuid.UUID  `json:"subjectId"`
	SubjectName    *string     `json:"subjectName"` // auto-generated questions: the person asked about
	TextDe         string      `json:"textDe"`
	TextEn         string      `json:"textEn"`
	Offline        bool        `json:"offline"`
	QuestionStatus *string     `json:"questionStatus"`
	LastAt         time.Time   `json:"lastAt"`
	Reports        []ReportRow `json:"reports"`
}

// ListReportGroups: open (resolved=false) or resolved reports, grouped by question, newest group first.
func ListReportGroups(ctx context.Context, q Q, resolved bool, limit int) ([]ReportGroup, error) {
	rows, _ := q.Query(ctx, `SELECT r.id, r.question_key, r.kind, r.question_id, r.template, r.subject_id, r.text_de, r.text_en,
		r.reporter_id, u.display_name AS reporter_name, r.reason, r.comment, r.created_at, r.reporter_in_answer,
		r.took_offline, r.status, b.display_name AS resolved_by_name, r.resolved_at,
		x.status AS question_status, x.text_de AS cur_text_de, x.text_en AS cur_text_en, su.display_name AS subject_name,
		qi.payload AS shown_payload, qi.correct_index, qi.chosen_index, qi.result,
		r.reward_points, r.reward_refund, r.rewarded_at, `+reportLossCols+`,
		CASE r.kind
			WHEN 'special' THEN coalesce(NOT st.enabled, false)
			WHEN 'auto' THEN coalesce(a.disabled, false)
			ELSE coalesce(x.status IN ('deactivated','rejected'), false) END AS offline
		FROM question_reports r
		LEFT JOIN users u ON u.id = r.reporter_id
		LEFT JOIN users b ON b.id = r.resolved_by
		LEFT JOIN questions x ON x.id = r.question_id
		LEFT JOIN question_instances qi ON qi.id = r.instance_id
		LEFT JOIN users su ON r.kind = 'auto' AND su.id = r.subject_id
		LEFT JOIN autogen_stats a ON r.kind = 'auto' AND a.tenant_id = r.tenant_id AND a.template = r.template AND a.subject_id = r.subject_id
		LEFT JOIN special_templates st ON r.kind = 'special' AND st.id = r.subject_id
		WHERE (r.status <> 'open') = $1
		ORDER BY coalesce(r.resolved_at, r.created_at) DESC LIMIT $2`, resolved, limit)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[ReportRow])
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(list))
	for i, r := range list {
		ids[i] = r.ID
	}
	threads, err := ReportThreadSummaries(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Thread = threads[list[i].ID]
		list[i].Asked = list[i].asked()
	}
	groups := []ReportGroup{}
	idx := map[string]int{}
	for _, r := range list {
		i, ok := idx[r.Key]
		if !ok {
			g := ReportGroup{Key: r.Key, Kind: r.Kind, QuestionID: r.QuestionID, Template: r.Template, SubjectID: r.SubjectID,
				SubjectName: r.SubjectName, TextDe: r.TextDe, TextEn: r.TextEn, Offline: r.Offline, QuestionStatus: r.QuestionStatus, LastAt: r.CreatedAt}
			if r.CurTextDe != nil && *r.CurTextDe != "" { // stored question: current text (may have been edited)
				g.TextDe = *r.CurTextDe
			}
			if r.CurTextEn != nil && *r.CurTextEn != "" {
				g.TextEn = *r.CurTextEn
			}
			if resolved && r.ResolvedAt != nil {
				g.LastAt = *r.ResolvedAt
			}
			idx[r.Key] = len(groups)
			groups = append(groups, g)
			i = len(groups) - 1
		}
		groups[i].Reports = append(groups[i].Reports, r)
	}
	return groups, nil
}

// OpenReportKeys: number of questions with open reports.
func OpenReportKeys(ctx context.Context, q Q) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(DISTINCT question_key) FROM question_reports WHERE status='open'`).Scan(&n)
	return n, err
}

// StaffRecipient: moderator/admin of the tenant who receives report emails.
type StaffRecipient struct {
	ID     uuid.UUID `db:"id"`
	Email  string    `db:"email"`
	Name   string    `db:"display_name"`
	Locale string    `db:"locale"`
}

// StaffRecipients: enabled moderators and tenant admins of the tenant (not guests).
func StaffRecipients(ctx context.Context, q Q) ([]StaffRecipient, error) {
	rows, _ := q.Query(ctx, `SELECT u.id, u.email, u.display_name, coalesce(s.locale, 'auto') AS locale
		FROM users u LEFT JOIN user_settings s ON s.user_id = u.id
		WHERE u.role IN ('moderator','tenant_admin') AND u.account_enabled AND NOT u.guest
		ORDER BY u.display_name`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[StaffRecipient])
}
