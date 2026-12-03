package store

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Company questions have no creator (creator_id NULL) → read as uuid.Nil, creator_name NULL; created_by = the admin
// who created it (NULL for player suggestions, generated/seeded questions or deleted accounts).
const questionSelect = `SELECT q.id, q.tenant_id, coalesce(q.creator_id, '00000000-0000-0000-0000-000000000000'::uuid) AS creator_id,
	c.display_name AS creator_name, q.category, q.target,
	q.source_lang, q.text_de, q.text_en, q.image_key, q.options, q.status, q.status_reason, q.plays, q.correct,
	q.skips, q.rank_score, q.last_shown_at, q.activated_at, q.deactivated_at, q.created_at,
	q.suggested_by, sg.display_name AS suggested_by_name, q.suggestion_status, q.suggestion_points, q.answer_type, q.deleted_at, q.mature,
	q.subject_person_id, q.subject_status, q.subject_decided_at, q.updated_at, q.converted_to,
	q.created_by, cb.display_name AS created_by_name
	FROM questions q LEFT JOIN users c ON c.id = q.creator_id LEFT JOIN users sg ON sg.id = q.suggested_by
	LEFT JOIN users cb ON cb.id = q.created_by`

type NewQuestion struct {
	TenantID   uuid.UUID
	CreatorID  uuid.UUID
	Category   string
	Target     string
	SourceLang string
	TextDe     *string
	TextEn     *string
	ImageKey   *string
	Options    []Option
	AnswerType *string // company questions only (person_name, department, …)
	Mature     bool    // only for players aged 14+ (family edition)
	// family "about someone else" (category other): the subject person (= correct answer) and, for subjects with a
	// login, the initial decision status "open" (nil otherwise)
	SubjectPersonID *uuid.UUID
	SubjectStatus   *string
}

func CreateQuestion(ctx context.Context, q Q, n NewQuestion) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `INSERT INTO questions (tenant_id, creator_id, category, target, source_lang, text_de, text_en,
		image_key, options, subject_person_id, subject_status) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`,
		n.TenantID, n.CreatorID, n.Category, n.Target, n.SourceLang, n.TextDe, n.TextEn, n.ImageKey, n.Options,
		n.SubjectPersonID, n.SubjectStatus).Scan(&id)
	return id, err
}

// CreateCompanyQuestion creates a company question (without creator, createdBy = admin).
func CreateCompanyQuestion(ctx context.Context, q Q, n NewQuestion, createdBy uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `INSERT INTO questions (tenant_id, category, target, source_lang, text_de, text_en,
		image_key, options, created_by, answer_type, mature) VALUES ($1,'company',$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
		n.TenantID, n.Target, n.SourceLang, n.TextDe, n.TextEn, n.ImageKey, n.Options, createdBy, n.AnswerType, n.Mature).Scan(&id)
	return id, err
}

// ListCompanyQuestions: all company questions of the tenant (newest first).
func ListCompanyQuestions(ctx context.Context, q Q) ([]Question, error) {
	rows, _ := q.Query(ctx, questionSelect+` WHERE q.category='company' ORDER BY q.created_at DESC`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Question])
}

// CompanyQuestionFilter: admin list of company/family questions (paging, status group, search, sort).
type CompanyQuestionFilter struct {
	Status string // all | moderate | active | inactive | deleted
	Query  string // full text: question texts, answer options, creator/suggester name
	Sort   string // status (default) | created | creator | type | plays | accuracy | skips
	Desc   *bool  // nil = default direction of the sort
	Limit  int
	Offset int
	ID     *uuid.UUID // single question (any status)
}

// CompanyQuestionCounts: matches per status group for the current search.
type CompanyQuestionCounts struct {
	All      int `json:"all"`
	Moderate int `json:"moderate"`
	Active   int `json:"active"`
	Inactive int `json:"inactive"`
	Deleted  int `json:"deleted"`
}

// companyGroupSQL: status group of a company question, also the order of the default sort (0 = to moderate first).
const companyGroupSQL = `(CASE WHEN q.status = 'deleted' THEN 3
	WHEN q.suggestion_status = 'pending' OR q.status IN ('pending', 'review') THEN 0
	WHEN q.status = 'active' THEN 1 ELSE 2 END)`

var companyGroups = map[string]int{"moderate": 0, "active": 1, "inactive": 2, "deleted": 3}

// ListCompanyQuestionsPage: one page of the admin list plus total (current filter) and counts per group (current search).
func ListCompanyQuestionsPage(ctx context.Context, q Q, f CompanyQuestionFilter) ([]Question, int, CompanyQuestionCounts, error) {
	var counts CompanyQuestionCounts
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 25
	}
	pattern := "%" + likeEscape(strings.TrimSpace(f.Query)) + "%"
	search := ` WHERE q.category='company' AND ($1::uuid IS NULL OR q.id = $1) AND ($2 = '%%' OR coalesce(q.text_de,'') ILIKE $2
		OR coalesce(q.text_en,'') ILIKE $2 OR q.options::text ILIKE $2 OR coalesce(c.display_name,'') ILIKE $2
		OR coalesce(sg.display_name,'') ILIKE $2 OR coalesce(cb.display_name,'') ILIKE $2)`
	from := ` FROM questions q LEFT JOIN users c ON c.id = q.creator_id LEFT JOIN users sg ON sg.id = q.suggested_by
		LEFT JOIN users cb ON cb.id = q.created_by`
	if err := q.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE `+companyGroupSQL+` = 0), count(*) FILTER (WHERE `+companyGroupSQL+` = 1),
		count(*) FILTER (WHERE `+companyGroupSQL+` = 2), count(*) FILTER (WHERE `+companyGroupSQL+` = 3)`+from+search, f.ID, pattern).
		Scan(&counts.All, &counts.Moderate, &counts.Active, &counts.Inactive, &counts.Deleted); err != nil {
		return nil, 0, counts, err
	}
	group, ok := companyGroups[f.Status]
	total := counts.All
	where := search
	if ok {
		where += ` AND ` + companyGroupSQL + ` = ` + strconv.Itoa(group)
		total = []int{counts.Moderate, counts.Active, counts.Inactive, counts.Deleted}[group]
	}
	// sort keys (whitelisted); ties: newest first
	key, desc := companyGroupSQL, false
	switch f.Sort {
	case "created":
		key, desc = "q.created_at", true
	case "creator":
		key = "lower(coalesce(sg.display_name, cb.display_name, c.display_name, ''))"
	case "type":
		key = "coalesce(q.answer_type, '')"
	case "plays":
		key, desc = "q.plays", true
	case "accuracy":
		key, desc = "(CASE WHEN q.plays = 0 THEN 0 ELSE q.correct::float / q.plays END)", true
	case "skips":
		key, desc = "(CASE WHEN q.plays + q.skips = 0 THEN 0 ELSE q.skips::float / (q.plays + q.skips) END)", true
	}
	if f.Desc != nil {
		desc = *f.Desc
	}
	dir := " ASC"
	if desc {
		dir = " DESC"
	}
	rows, _ := q.Query(ctx, questionSelect+where+` ORDER BY `+key+dir+`, q.created_at DESC, q.id LIMIT $3 OFFSET $4`,
		f.ID, pattern, f.Limit, max(f.Offset, 0))
	list, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[Question])
	return list, total, counts, err
}

// likeEscape escapes LIKE wildcards in user input (default escape character backslash).
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

// SoftDeleteCompanyQuestion: status "deleted" (restorable for DeletedRetention).
func SoftDeleteCompanyQuestion(ctx context.Context, q Q, id uuid.UUID) error {
	tag, err := q.Exec(ctx, `UPDATE questions SET status='deleted', deleted_at=now(), deactivated_at=coalesce(deactivated_at, now())
		WHERE id=$1 AND category='company' AND status <> 'deleted'`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// RestoreCompanyQuestion: a soft-deleted question comes back inactive (the admin activates it again).
func RestoreCompanyQuestion(ctx context.Context, q Q, id uuid.UUID) error {
	// a converted family question (status reason "converted") comes back converted, never reactivatable
	tag, err := q.Exec(ctx, `UPDATE questions SET status = CASE WHEN status_reason='converted' THEN 'converted' ELSE 'deactivated' END,
		status_reason = CASE WHEN status_reason='converted' THEN 'converted' ELSE 'admin' END, deleted_at=NULL
		WHERE id=$1 AND category='company' AND status='deleted'`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotDeleted
	}
	return err
}

// PurgeCompanyQuestion deletes a soft-deleted question for good (ErrNotDeleted for live or missing ones).
func PurgeCompanyQuestion(ctx context.Context, q Q, id uuid.UUID) error {
	tag, err := q.Exec(ctx, `DELETE FROM questions WHERE id=$1 AND category='company' AND status='deleted'`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotDeleted
	}
	return err
}

// SoftDeleteQuestion: staff soft-delete any question of the moderation list (own questions, suggestions); restorable
// for DeletedRetention, then purged.
func SoftDeleteQuestion(ctx context.Context, q Q, id uuid.UUID) error {
	tag, err := q.Exec(ctx, `UPDATE questions SET status='deleted', deleted_at=now(), deactivated_at=coalesce(deactivated_at, now())
		WHERE id=$1 AND status <> 'deleted'`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// RestoreQuestion: a soft-deleted question comes back deactivated (converted family questions: converted).
func RestoreQuestion(ctx context.Context, q Q, id uuid.UUID) error {
	tag, err := q.Exec(ctx, `UPDATE questions SET status = CASE WHEN status_reason='converted' THEN 'converted' ELSE 'deactivated' END,
		status_reason = CASE WHEN status_reason='converted' THEN 'converted' ELSE 'admin' END, deleted_at=NULL
		WHERE id=$1 AND status='deleted'`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotDeleted
	}
	return err
}

// PurgeDeletedQuestionsBefore deletes questions soft-deleted before cutoff for good (tenant tx; auto purge).
func PurgeDeletedQuestionsBefore(ctx context.Context, q Q, cutoff time.Time) (int64, error) {
	tag, err := q.Exec(ctx, `DELETE FROM questions WHERE status='deleted' AND deleted_at < $1`, cutoff)
	return tag.RowsAffected(), err
}

func GetQuestion(ctx context.Context, q Q, id uuid.UUID) (Question, error) {
	rows, _ := q.Query(ctx, questionSelect+` WHERE q.id=$1`, id)
	x, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[Question])
	return x, notFound(err)
}

func ListQuestionsByCreator(ctx context.Context, q Q, creator uuid.UUID) ([]Question, error) {
	rows, _ := q.Query(ctx, questionSelect+` WHERE q.creator_id=$1 AND q.status <> 'deleted' ORDER BY q.created_at DESC`, creator)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Question])
}

type QuestionFilter struct {
	Status string // "" = all (without converted/deleted) | pending | review (incl. pending ai_quota) | active | rejected | deactivated | converted | deleted
	Query  string
	Sort   string // created (default) | status | creator | category | plays | accuracy | skips
	Desc   *bool  // nil = default direction of the sort
	Limit  int
	Offset int
}

// QuestionStatusCounts: matches per status for the current search (admin question list chips).
type QuestionStatusCounts struct {
	All         int `json:"all"`
	Pending     int `json:"pending"`
	Review      int `json:"review"`
	Active      int `json:"active"`
	Rejected    int `json:"rejected"`
	Deactivated int `json:"deactivated"`
	Converted   int `json:"converted"`
	Deleted     int `json:"deleted"`
}

// questionGroupSQL: order of the status sort (to moderate first, then active, then the rest).
const questionGroupSQL = `(CASE WHEN q.status = 'review' OR (q.status = 'pending' AND q.status_reason = 'ai_quota') THEN 0
	WHEN q.status = 'pending' THEN 1 WHEN q.status = 'active' THEN 2 WHEN q.status = 'deactivated' THEN 3 ELSE 4 END)`

func ListQuestions(ctx context.Context, q Q, f QuestionFilter) ([]Question, int, error) {
	list, total, _, err := ListQuestionsPage(ctx, q, f)
	return list, total, err
}

// ListQuestionsPage: one page of the admin list (player questions and company suggestions), its total and the counts
// per status for the current search.
func ListQuestionsPage(ctx context.Context, q Q, f QuestionFilter) ([]Question, int, QuestionStatusCounts, error) {
	var counts QuestionStatusCounts
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	pattern := "%" + likeEscape(strings.TrimSpace(f.Query)) + "%"
	// Company questions are deliberately missing here – they have their own management (ListCompanyQuestions);
	// exception: player suggestions (suggestion_status set) need manual review.
	search := ` WHERE (q.category <> 'company' OR q.suggestion_status IS NOT NULL)
		AND (coalesce(q.text_de,'') ILIKE $2 OR coalesce(q.text_en,'') ILIKE $2 OR coalesce(c.display_name,'') ILIKE $2)`
	from := ` FROM questions q LEFT JOIN users c ON c.id=q.creator_id`
	reviewSQL := `(q.status = 'review' OR (q.status = 'pending' AND q.status_reason = 'ai_quota'))`
	if err := q.QueryRow(ctx, `SELECT count(*) FILTER (WHERE q.status NOT IN ('converted', 'deleted')), count(*) FILTER (WHERE q.status = 'pending'),
		count(*) FILTER (WHERE `+reviewSQL+`), count(*) FILTER (WHERE q.status = 'active'),
		count(*) FILTER (WHERE q.status = 'rejected'), count(*) FILTER (WHERE q.status = 'deactivated'),
		count(*) FILTER (WHERE q.status = 'converted'), count(*) FILTER (WHERE q.status = 'deleted')`+from+
		strings.Replace(search, "$2", "$1", -1), pattern).
		Scan(&counts.All, &counts.Pending, &counts.Review, &counts.Active, &counts.Rejected, &counts.Deactivated, &counts.Converted, &counts.Deleted); err != nil {
		return nil, 0, counts, err
	}
	// "review" (moderation tab) also includes questions postponed due to the AI quota (pending + ai_quota).
	where := search + ` AND (($1 = '' AND q.status NOT IN ('converted', 'deleted')) OR q.status = $1 OR ($1 = 'review' AND ` + reviewSQL + `))`
	total := map[string]int{"": counts.All, "pending": counts.Pending, "review": counts.Review, "active": counts.Active,
		"rejected": counts.Rejected, "deactivated": counts.Deactivated, "converted": counts.Converted, "deleted": counts.Deleted}[f.Status]
	// sort keys (whitelisted); ties: newest first
	key, desc := "q.created_at", true
	switch f.Sort {
	case "status":
		key, desc = questionGroupSQL, false
	case "creator":
		key, desc = "lower(coalesce(c.display_name, ''))", false
	case "category":
		key, desc = "q.category", false
	case "plays":
		key = "q.plays"
	case "accuracy":
		key = "(CASE WHEN q.plays = 0 THEN 0 ELSE q.correct::float / q.plays END)"
	case "skips":
		key = "(CASE WHEN q.plays + q.skips = 0 THEN 0 ELSE q.skips::float / (q.plays + q.skips) END)"
	}
	if f.Desc != nil {
		desc = *f.Desc
	}
	dir := " ASC"
	if desc {
		dir = " DESC"
	}
	rows, _ := q.Query(ctx, questionSelect+where+` ORDER BY `+key+dir+`, q.created_at DESC, q.id LIMIT $3 OFFSET $4`,
		f.Status, pattern, f.Limit, max(f.Offset, 0))
	list, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[Question])
	return list, total, counts, err
}

// CandidateQuestions: active questions the player has neither created/suggested nor already seen.
func CandidateQuestions(ctx context.Context, q Q, userID uuid.UUID, limit int) ([]Question, error) {
	return CandidateQuestionsFor(ctx, q, userID, limit, false)
}

// CandidateQuestionsFor is CandidateQuestions; noMature: without mature questions (players under 14).
func CandidateQuestionsFor(ctx context.Context, q Q, userID uuid.UUID, limit int, noMature bool) ([]Question, error) {
	rows, _ := q.Query(ctx, questionSelect+` WHERE q.status='active' AND q.creator_id IS DISTINCT FROM $1
		AND q.suggested_by IS DISTINCT FROM $1 AND NOT ($3 AND q.mature)
		AND NOT EXISTS (SELECT 1 FROM family_persons sp WHERE sp.id=q.subject_person_id AND sp.user_id=$1)
		AND NOT EXISTS (SELECT 1 FROM question_seen i WHERE i.user_id=$1 AND i.question_id=q.id)
		ORDER BY q.rank_score DESC, q.created_at DESC LIMIT $2`, userID, limit, noMature)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Question])
}

// SetQuestionMature sets the 14+ flag of a question.
func SetQuestionMature(ctx context.Context, q Q, id uuid.UUID, mature bool) error {
	tag, err := q.Exec(ctx, `UPDATE questions SET mature=$2 WHERE id=$1`, id, mature)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func SetQuestionStatus(ctx context.Context, q Q, id uuid.UUID, status string, reason *string) error {
	_, err := q.Exec(ctx, `UPDATE questions SET status=$2, status_reason=$3,
		activated_at = CASE WHEN $2='active' THEN coalesce(activated_at, now()) ELSE activated_at END,
		deactivated_at = CASE WHEN $2 IN ('deactivated','rejected') THEN now() ELSE NULL END
		WHERE id=$1`, id, status, reason)
	return err
}

func SetQuestionTranslation(ctx context.Context, q Q, id uuid.UUID, textDe, textEn *string, options []Option) error {
	_, err := q.Exec(ctx, `UPDATE questions SET text_de=$2, text_en=$3, options=$4 WHERE id=$1`, id, textDe, textEn, options)
	return err
}

func TouchQuestionShown(ctx context.Context, q Q, id uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE questions SET last_shown_at=now() WHERE id=$1`, id)
	return err
}

// RecordQuestionResult counts the result and returns the updated counters.
func RecordQuestionResult(ctx context.Context, q Q, id uuid.UUID, result string) (Question, error) {
	if _, err := q.Exec(ctx, `UPDATE questions SET
		plays = plays + ($2 <> 'skipped')::int,
		correct = correct + ($2 = 'correct')::int,
		skips = skips + ($2 = 'skipped')::int
		WHERE id=$1`, id, result); err != nil {
		return Question{}, err
	}
	return GetQuestion(ctx, q, id)
}

func SetRankScore(ctx context.Context, q Q, id uuid.UUID, score float64) error {
	_, err := q.Exec(ctx, `UPDATE questions SET rank_score=$2 WHERE id=$1`, id, score)
	return err
}

func ListActiveQuestions(ctx context.Context, q Q) ([]Question, error) {
	rows, _ := q.Query(ctx, questionSelect+` WHERE q.status='active'`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Question])
}

// UnseenActiveUsers counts active players (excluding the creator and the subject of an "about someone else"
// question, who never get it) who haven't seen a question yet.
func UnseenActiveUsers(ctx context.Context, q Q, questionID, creatorID uuid.UUID, since time.Time) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM users u WHERE u.account_enabled AND u.last_active_at > $3 AND u.id <> $2
		AND NOT EXISTS (SELECT 1 FROM question_seen i WHERE i.user_id=u.id AND i.question_id=$1)
		AND NOT EXISTS (SELECT 1 FROM questions x JOIN family_persons sp ON sp.id=x.subject_person_id
			WHERE x.id=$1 AND sp.user_id=u.id)`,
		questionID, creatorID, since).Scan(&n)
	return n, err
}

type CreatorCounts struct {
	Total    int
	Personal int
	General  int
	Other    int // family: about someone else
	Last     *Question
	Open     []OpenQuestion // still in the warm-up phase (< RequiredPlays plays, not rejected/deactivated)
	// RequiredPlays: plays that end the warm-up phase (OpenPlaysRequired)
	RequiredPlays int
}

type OpenQuestion struct {
	ID     uuid.UUID `json:"id"`
	TextDe *string   `json:"textDe"`
	TextEn *string   `json:"textEn"`
	Plays  int       `json:"plays"`
	Status string    `json:"status"`
}

// An own question counts as "warmed up" once OpenPlaysPercent % of the active players (logged in within
// OpenPlaysActiveDays, the creator not counted) have played it – at least once.
const (
	OpenPlaysPercent    = 20
	OpenPlaysActiveDays = 28
)

// OpenPlaysRequired: plays after which an own question of creator counts as warmed up (see OpenPlaysPercent).
func OpenPlaysRequired(ctx context.Context, q Q, creator uuid.UUID) (int, error) {
	var n int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM users WHERE account_enabled AND NOT guest AND deleted_at IS NULL
		AND role <> $2 AND id <> $1 AND last_active_at >= now() - make_interval(days => $3)`,
		creator, RoleEmployee, OpenPlaysActiveDays).Scan(&n); err != nil {
		return 0, err
	}
	return max(1, (n*OpenPlaysPercent+99)/100), nil
}

// GetCreatorCounts returns counters for the creation rules (50% rule, last question).
// OwnQuestionCount: submitted own questions (personal/general and company suggestions), excluding rejected ones.
func OwnQuestionCount(ctx context.Context, q Q, userID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM questions WHERE
		(creator_id = $1 AND status NOT IN ('rejected', 'deleted')) OR (suggested_by = $1 AND coalesce(suggestion_status,'') <> 'rejected')`, userID).Scan(&n)
	return n, err
}

func GetCreatorCounts(ctx context.Context, q Q, creator uuid.UUID) (CreatorCounts, error) {
	var c CreatorCounts
	if err := q.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE category='personal'),
		count(*) FILTER (WHERE category='general'), count(*) FILTER (WHERE category='other')
		FROM questions WHERE creator_id=$1 AND status NOT IN ('rejected', 'deleted')`, creator).Scan(&c.Total, &c.Personal, &c.General, &c.Other); err != nil {
		return c, err
	}
	rows, _ := q.Query(ctx, questionSelect+` WHERE q.creator_id=$1 AND q.status <> 'deleted' ORDER BY q.created_at DESC LIMIT 1`, creator)
	last, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[Question])
	if err == nil {
		c.Last = &last
	} else if err != pgx.ErrNoRows {
		return c, err
	}
	required, err := OpenPlaysRequired(ctx, q, creator)
	if err != nil {
		return c, err
	}
	c.RequiredPlays = required
	orows, err := q.Query(ctx, `SELECT id, text_de, text_en, plays, status FROM questions
		WHERE creator_id=$1 AND status IN ('pending','review','active') AND plays < $2 ORDER BY created_at`, creator, required)
	if err != nil {
		return c, err
	}
	defer orows.Close()
	for orows.Next() {
		var o OpenQuestion
		if err := orows.Scan(&o.ID, &o.TextDe, &o.TextEn, &o.Plays, &o.Status); err != nil {
			return c, err
		}
		c.Open = append(c.Open, o)
	}
	return c, orows.Err()
}

func InsertModerationLog(ctx context.Context, q Q, tenantID, questionID uuid.UUID, provider, model, verdict, reasons string, raw []byte) error {
	_, err := q.Exec(ctx, `INSERT INTO moderation_log (tenant_id, question_id, provider, model, verdict, reasons, raw)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, tenantID, questionID, provider, model, verdict, reasons, raw)
	return err
}

type ModerationEntry struct {
	ID        int64     `db:"id" json:"id"`
	Provider  string    `db:"provider" json:"provider"`
	Model     string    `db:"model" json:"model"`
	Verdict   string    `db:"verdict" json:"verdict"`
	Reasons   *string   `db:"reasons" json:"reasons"`
	CreatedAt time.Time `db:"created_at" json:"createdAt"`
}

func ListModerationLog(ctx context.Context, q Q, questionID uuid.UUID) ([]ModerationEntry, error) {
	rows, _ := q.Query(ctx, `SELECT id, provider, model, verdict, reasons, created_at FROM moderation_log
		WHERE question_id=$1 ORDER BY created_at DESC`, questionID)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[ModerationEntry])
}

type PendingRef struct {
	TenantID uuid.UUID `db:"tenant_id"`
	ID       uuid.UUID `db:"id"`
}

// PendingQuestions (sys pool, across tenants): stuck moderations.
// Questions with reason ai_quota are deliberately missing – a job is already scheduled for them on the next day.
func PendingQuestions(ctx context.Context, q Q, olderThan time.Time) ([]PendingRef, error) {
	rows, _ := q.Query(ctx, `SELECT tenant_id, id FROM questions WHERE status='pending'
		AND status_reason IS DISTINCT FROM 'ai_quota' AND created_at < $1 LIMIT 100`, olderThan)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[PendingRef])
}

// RequeueAIErrors puts questions whose AI check failed for good (review/ai_error, e.g. invalid API key or provider
// outage) back to pending and returns them for a new moderation run. Without RLS (sys pool).
func RequeueAIErrors(ctx context.Context, q Q) ([]PendingRef, error) {
	rows, _ := q.Query(ctx, `UPDATE questions SET status='pending', status_reason=NULL
		WHERE id IN (SELECT id FROM questions WHERE status='review' AND status_reason='ai_error' LIMIT 100)
		RETURNING tenant_id, id`)
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[PendingRef])
}

// ReferencedUploads returns the keys from keys that are still referenced: question image (questions.image_key),
// media in answer options (questions.options, e.g. company questions) or a frozen question of the
// day (payload). Without RLS (sys pool) – hence explicitly filtered by tenant.
func ReferencedUploads(ctx context.Context, q Q, tenantID uuid.UUID, keys []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT k FROM unnest($2::text[]) AS k
		WHERE EXISTS (SELECT 1 FROM questions WHERE tenant_id=$1 AND (image_key=k OR strpos(options::text, k) > 0))
		   OR EXISTS (SELECT 1 FROM question_of_day WHERE tenant_id=$1 AND payload IS NOT NULL AND strpos(payload::text, k) > 0)
		   OR EXISTS (SELECT 1 FROM question_of_day_personal WHERE tenant_id=$1 AND payload IS NOT NULL AND strpos(payload::text, k) > 0)`,
		tenantID, keys)
	if err != nil {
		return nil, err
	}
	refs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, k := range refs {
		out[k] = true
	}
	return out, err
}
