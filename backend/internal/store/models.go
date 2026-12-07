// Package store contains data models and SQL access. Functions take a Q
// so they can run both in RLS transactions (db.InTenant) and in the sys pool.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/teamguess/backend/internal/directory"
	"github.com/teamguess/backend/internal/storage"
)

var ErrNotFound = errors.New("not found")

// Q is the common interface of pgx.Tx and *pgxpool.Pool.
type Q interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

type TenantSettings struct {
	ImportRules       *directory.Rules `json:"importRules,omitempty"`
	AllowSelfSignup   bool             `json:"allowSelfSignup,omitempty"`   // allow SSO login without prior import
	ProfileEditURL    string           `json:"profileEditUrl,omitempty"`    // empty = Microsoft profile
	PersonalizedShare float64          `json:"personalizedShare,omitempty"` // share of personalized questions (0..1), default 0.7
	Timezone          string           `json:"timezone,omitempty"`          // default Europe/Berlin
	// origin (https://host[:port], also https://*.example.com) allowed to embed the lobby screen /<slug>/dashboard in an
	// iframe ("" = nowhere); set only via PUT /api/admin/tenants/{id}/lobby-link/embed (api/lobby_embed.go)
	LobbyEmbedOrigin string `json:"lobbyEmbedOrigin,omitempty"`
	Skin             string `json:"skin,omitempty"` // tenant default skin: "" (= platform default) | default | company | arcade | notebook | glass | rocket | slate
	// skins players may choose (empty = all public skins; private skins such as "company" (the tenant's brand
	// package) only when they are the tenant default); the default skin must be in the list if one is set (see api/skins.go)
	AllowedSkins  []string `json:"allowedSkins,omitempty"`
	AuthMode      string   `json:"authMode,omitempty"`      // sign-in: "" / entra (SSO + Graph import) | manual (email + password, XLSX import)
	AllowNewUsers bool     `json:"allowNewUsers,omitempty"` // manual: self-registration with matching email domain, profile freely editable
	PrivacyDe     string   `json:"privacyDe,omitempty"`     // privacy notice (empty = global default)
	PrivacyEn     string   `json:"privacyEn,omitempty"`
	Shortcodes    bool     `json:"shortcodes,omitempty"` // show and quiz short codes (UPN part before the @)
	// multiple departments: split the value at this separator ("" = off | ; | / | - | |); the first is the primary one
	DepartmentSeparator string `json:"departmentSeparator,omitempty"`
	DailyQuestionLimit  *int   `json:"dailyQuestionLimit,omitempty"` // max. questions per day and person (nil = default, 0 = off)
	// limit period: 0/nil = calendar day (tenant's local time), 1–168 = rolling window of that many hours;
	// only used together with DailyQuestionLimit (nil limit = platform default incl. its period)
	DailyLimitHours *int `json:"dailyLimitHours,omitempty"`
	// learning trainer (prefers questions about people/properties the player doesn't know yet):
	// nil = default (on), false = disabled for the tenant
	LearnTrainer *bool `json:"learnTrainer,omitempty"`
	// question language: "" / "both" = German + English (questions get AI-translated), "de" | "en" = questions only in
	// that language (no AI translation; every player sees them in it, the UI stays in the person's language)
	QuestionLanguages string `json:"questionLanguages,omitempty"`
	// demo tenant (super admin only): visitors sign in as anonymous guests via POST /api/auth/demo/enter, one
	// shared AI pool (game.DemoAIPool), hint lamp on the correct answer while answering
	Demo bool `json:"demo,omitempty"`
	// Gesichts-Match (local age/gender photo analysis for look-alike distractors and the gender prefill):
	// "" = inherit the platform setting (game.GameSettings.FaceMatch, default local) | off | local
	FaceMatch string `json:"faceMatch,omitempty"`
	// family edition: visibility filter for tenants holding several family branches (nil = off: everyone sees everyone)
	FamilyVisibility *FamilyVisibility `json:"familyVisibility,omitempty"`
	// automatic face crop geometry (admin page "Auto-Zuschnitt"; nil = storage.DefaultAutoCrop), see AutoCropParams
	AutoCrop *storage.AutoCropParams `json:"autoCrop,omitempty"`
}

// AutoCropParams: the tenant's effective auto crop geometry (own setting clamped to the allowed ranges, else the default).
func (s TenantSettings) AutoCropParams() storage.AutoCropParams {
	if s.AutoCrop == nil {
		return storage.DefaultAutoCrop
	}
	return s.AutoCrop.Clamp()
}

// FamilyVisibility: players see only persons within their radius (family.Graph.VisibleFrom, kinship steps);
// each player picks a radius from 1 up to Max (default: Default). Admins always see everyone.
type FamilyVisibility struct {
	Enabled bool `json:"enabled"`
	Default int  `json:"default"` // 1..Max
	Max     int  `json:"max"`     // 1..10
	// ConfirmClaims: claiming an existing person ("Bist du …?") needs a confirmation (moderator/admin or the person's
	// creator) before the claimer sees that person's family
	ConfirmClaims bool `json:"confirmClaims"`
}

// Family visibility radius: defaults when a tenant enables the filter without choosing values, and the smallest
// radius anybody may use (smaller circles leave too few people for fair questions and leaderboards).
const (
	FamilyRadiusMin     = 5
	FamilyRadiusDefault = 6
	FamilyRadiusMax     = 10
)

// FamilyVisibilityOn: the visibility filter is active (family tenants only).
func (t Tenant) FamilyVisibilityOn() bool {
	return t.IsFamily() && t.Settings.FamilyVisibility != nil && t.Settings.FamilyVisibility.Enabled
}

// FamilyConfirmClaims: claims of existing persons wait for a confirmation (filter on + confirmClaims).
func (t Tenant) FamilyConfirmClaims() bool {
	return t.FamilyVisibilityOn() && t.Settings.FamilyVisibility.ConfirmClaims
}

// FamilyRadius: the effective radius for a player's own choice (nil = tenant default), clamped to FamilyRadiusMin..max.
func (t Tenant) FamilyRadius(own *int) int {
	v := t.Settings.FamilyVisibility
	def, mx := FamilyRadiusDefault, FamilyRadiusMax
	if v != nil && v.Max >= 1 {
		mx = min(v.Max, 10)
	}
	if v != nil && v.Default >= 1 {
		def = v.Default
	}
	r := def
	if own != nil {
		r = *own
	}
	return max(FamilyRadiusMin, min(r, mx))
}

// LearnTrainerEnabled: learning trainer allowed for the tenant (default: yes)?
func (s TenantSettings) LearnTrainerEnabled() bool { return s.LearnTrainer == nil || *s.LearnTrainer }

// question languages of a tenant (TenantSettings.QuestionLanguages)
const (
	QuestionLangsBoth = "both"
	QuestionLangsDe   = "de"
	QuestionLangsEn   = "en"
)

// ValidQuestionLanguages: allowed values of settings.questionLanguages ("" = default both).
func ValidQuestionLanguages(v string) bool {
	return v == "" || v == QuestionLangsBoth || v == QuestionLangsDe || v == QuestionLangsEn
}

// QuestionLang: the tenant's only question language ("de" | "en"); "" = both languages (default).
func (s TenantSettings) QuestionLang() string {
	if s.QuestionLanguages == QuestionLangsDe || s.QuestionLanguages == QuestionLangsEn {
		return s.QuestionLanguages
	}
	return ""
}

// auth modes of a tenant
const (
	AuthEntra  = "entra"
	AuthManual = "manual"
)

// IsManual: tenant without Entra – login via email code/password, directory via XLSX import.
func (s TenantSettings) IsManual() bool { return s.AuthMode == AuthManual }

type Tenant struct {
	ID             uuid.UUID       `db:"id" json:"id"`
	Name           string          `db:"name" json:"name"`
	Slug           string          `db:"slug" json:"slug"`
	EntraTenantID  *string         `db:"entra_tenant_id" json:"entraTenantId"`
	EmailDomains   []string        `db:"email_domains" json:"emailDomains"`
	GraphClientID  *string         `db:"graph_client_id" json:"graphClientId"`
	GraphSecretEnc *string         `db:"graph_client_secret_enc" json:"-"`
	AISettings     json.RawMessage `db:"ai_settings" json:"-"`
	Settings       TenantSettings  `db:"settings" json:"settings"`
	Status         string          `db:"status" json:"status"`
	LastSyncAt     *time.Time      `db:"last_sync_at" json:"lastSyncAt"`
	LastSyncStatus *string         `db:"last_sync_status" json:"lastSyncStatus"`
	CreatedAt      time.Time       `db:"created_at" json:"createdAt"`
	// plan (free | basic | pro | unlimited, see internal/plans) and the super admin override of the plan's
	// monthly AI requests (nil = plan default)
	Plan              string `db:"plan" json:"plan"`
	AIMonthlyOverride *int   `db:"ai_monthly_override" json:"aiMonthlyOverride"`
	// edition: company (default) | family – immutable after create (see internal/family)
	Edition string `db:"edition" json:"edition"`
	// company skin package (tenant_brands; nil = none): version hash + validated skin.json, see internal/brand
	Brand *TenantBrand `db:"brand" json:"-"`
}

// TenantBrand: the tenant's brand package as loaded with the tenant (the archive itself stays in the DB).
type TenantBrand struct {
	Version  string          `json:"version"`
	Manifest json.RawMessage `json:"manifest"`
}

// tenant editions
const (
	EditionCompany = "company"
	EditionFamily  = "family"
)

// ValidEdition reports a known edition value.
func ValidEdition(e string) bool { return e == EditionCompany || e == EditionFamily }

// IsFamily: family edition tenant (manual auth only, family persons instead of a company directory).
func (t Tenant) IsFamily() bool { return t.Edition == EditionFamily }

func (t Tenant) Location() *time.Location {
	name := t.Settings.Timezone
	if name == "" {
		name = "Europe/Berlin"
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.UTC
}

type User struct {
	ID                uuid.UUID   `db:"id" json:"id"`
	TenantID          uuid.UUID   `db:"tenant_id" json:"tenantId"`
	EntraOID          *string     `db:"entra_oid" json:"-"`
	Email             string      `db:"email" json:"email"`
	DisplayName       string      `db:"display_name" json:"displayName"`
	GivenName         *string     `db:"given_name" json:"givenName"`
	Surname           *string     `db:"surname" json:"surname"`
	DepartmentID      *uuid.UUID  `db:"department_id" json:"departmentId"`
	DepartmentName    *string     `db:"department_name" json:"departmentName"` // primary department
	ExtraDeptIDs      []uuid.UUID `db:"extra_department_ids" json:"-"`
	Departments       []string    `db:"department_names" json:"departments"` // all departments, primary first
	JobTitle          *string     `db:"job_title" json:"jobTitle"`
	ManagerID         *uuid.UUID  `db:"manager_id" json:"managerId"`
	ManagerName       *string     `db:"manager_name" json:"managerName"`
	PhotoKey          *string     `db:"photo_key" json:"-"`
	UPN               *string     `db:"upn" json:"upn"`
	Location          *string     `db:"location" json:"location"`
	Groups            []string    `db:"groups" json:"groups"`
	HireDate          *time.Time  `db:"hire_date" json:"hireDate"`
	AccountEnabled    bool        `db:"account_enabled" json:"accountEnabled"`
	Role              string      `db:"role" json:"role"`
	UserOptOut        bool        `db:"user_opt_out" json:"userOptOut"`
	AdminOptOut       bool        `db:"admin_opt_out" json:"adminOptOut"`
	LeaderboardHidden bool        `db:"leaderboard_hidden" json:"leaderboardHidden"` // hidden from leaderboards (bot detection/admin)
	Guest             bool        `db:"guest" json:"guest"`                          // anonymous demo guest (demo tenants), never in questions
	LastActiveAt      *time.Time  `db:"last_active_at" json:"lastActiveAt"`
	CreatedAt         time.Time   `db:"created_at" json:"createdAt"`
	// soft delete (migration 00040): deleted accounts are disabled and purged after store.DeletedRetention
	DeletedAt           *time.Time `db:"deleted_at" json:"deletedAt,omitempty"`
	DeletedBy           *uuid.UUID `db:"deleted_by" json:"-"`
	EnabledBeforeDelete *bool      `db:"enabled_before_delete" json:"-"` // account_enabled to apply on restore
	// admin overrides and the last imported values (see migration 00018 / overrides.go)
	Overrides map[string]json.RawMessage `db:"overrides" json:"-"`
	Imported  map[string]json.RawMessage `db:"imported" json:"-"`
}

type Department struct {
	ID       uuid.UUID `db:"id" json:"id"`
	TenantID uuid.UUID `db:"tenant_id" json:"-"`
	Name     string    `db:"name" json:"name"`
}

type UserSettings struct {
	UserID        uuid.UUID `db:"user_id" json:"-"`
	TenantID      uuid.UUID `db:"tenant_id" json:"-"`
	Locale        string    `db:"locale" json:"locale"`
	Theme         string    `db:"theme" json:"theme"`
	Notifications bool      `db:"notifications" json:"notifications"`
	Audio         string    `db:"audio" json:"audio"`                // all | sfx | off
	LearnTrainer  bool      `db:"learn_trainer" json:"learnTrainer"` // learning trainer (only effective if the tenant allows it)
	Skin          string    `db:"skin" json:"skin"`                  // chosen skin ("" = tenant default; only effective if allowed)
	FamilyRadius  *int      `db:"family_radius" json:"familyRadius"` // family visibility radius (nil = tenant default)
	KidsMode      bool      `db:"kids_mode" json:"kidsMode"`         // kids mode switch (family; effective only while under 14, game/kids.go)
	ChatPush      bool      `db:"chat_push" json:"chatPush"`         // Web Push for new chat messages (also needs a subscribed device, api/push.go)
	ChatMail      bool      `db:"chat_mail" json:"chatMail"`         // daily email about unread chat messages (api/chat_mail.go)
	UpdatedAt     time.Time `db:"updated_at" json:"-"`
}

type PlayerStats struct {
	UserID         uuid.UUID  `db:"user_id" json:"-"`
	TenantID       uuid.UUID  `db:"tenant_id" json:"-"`
	XP             int64      `db:"xp" json:"xp"`
	Level          int        `db:"level" json:"level"`
	Points         int64      `db:"points" json:"points"`
	Answered       int        `db:"answered" json:"answered"`
	Correct        int        `db:"correct" json:"correct"`
	Skipped        int        `db:"skipped" json:"skipped"`
	Combo          int        `db:"combo" json:"combo"`
	BestCombo      int        `db:"best_combo" json:"bestCombo"`
	StreakDays     int        `db:"streak_days" json:"streakDays"`
	BestStreak     int        `db:"best_streak" json:"bestStreak"`
	LastPlayedDate *time.Time `db:"last_played_date" json:"lastPlayedDate"`
	Credits        int        `db:"credits" json:"credits"`
	CreditProgress int        `db:"credit_progress" json:"creditProgress"`
	CreditsEarned  int        `db:"credits_earned" json:"creditsEarned"`
	CreditNeeded   int        `db:"-" json:"creditNeeded"` // correct answers until the next credit (computed)
	DailyBonusDate *time.Time `db:"daily_bonus_date" json:"dailyBonusDate"`
	UpdatedAt      time.Time  `db:"updated_at" json:"-"`
}

// Option of a personalized question. Index 0 is always the correct answer.
type Option struct {
	Kind  string     `json:"kind"` // self | user | department | random | text | location | image (location/image company questions only)
	Ref   *uuid.UUID `json:"ref,omitempty"`
	De    string     `json:"de,omitempty"` // text: answer; location: location; image: caption
	En    string     `json:"en,omitempty"`
	Media string     `json:"media,omitempty"` // image: media key of the uploaded image
}

type Question struct {
	ID            uuid.UUID  `db:"id" json:"id"`
	TenantID      uuid.UUID  `db:"tenant_id" json:"-"`
	CreatorID     uuid.UUID  `db:"creator_id" json:"creatorId"`
	CreatorName   *string    `db:"creator_name" json:"creatorName,omitempty"`
	Category      string     `db:"category" json:"category"`
	Target        string     `db:"target" json:"target"`
	SourceLang    string     `db:"source_lang" json:"sourceLang"`
	TextDe        *string    `db:"text_de" json:"textDe"`
	TextEn        *string    `db:"text_en" json:"textEn"`
	ImageKey      *string    `db:"image_key" json:"-"`
	Options       []Option   `db:"options" json:"options"`
	Status        string     `db:"status" json:"status"`
	StatusReason  *string    `db:"status_reason" json:"statusReason"`
	Plays         int        `db:"plays" json:"plays"`
	Correct       int        `db:"correct" json:"correct"`
	Skips         int        `db:"skips" json:"skips"`
	RankScore     float64    `db:"rank_score" json:"rankScore"`
	LastShownAt   *time.Time `db:"last_shown_at" json:"lastShownAt"`
	ActivatedAt   *time.Time `db:"activated_at" json:"activatedAt"`
	DeactivatedAt *time.Time `db:"deactivated_at" json:"deactivatedAt"`
	CreatedAt     time.Time  `db:"created_at" json:"createdAt"`
	// player's company question suggestion (otherwise NULL); suggested_by is NULL if the account was deleted.
	SuggestedByID    *uuid.UUID `db:"suggested_by" json:"-"`
	SuggestedByName  *string    `db:"suggested_by_name" json:"-"`
	SuggestionStatus *string    `db:"suggestion_status" json:"suggestionStatus"` // pending | accepted | rejected
	SuggestionPoints int        `db:"suggestion_points" json:"-"`
	// company questions: admin who created it (nil for suggestions, generated questions or deleted accounts)
	CreatedByID   *uuid.UUID `db:"created_by" json:"-"`
	CreatedByName *string    `db:"created_by_name" json:"-"`
	// answer type of a company question (person_name | person_photo | person_title | person_code | department | location |
	// image | text; "mixed" = legacy with mixed free-text/person answers). NULL for other categories.
	AnswerType *string `db:"answer_type" json:"answerType,omitempty"`
	// soft delete of company/family questions (status "deleted"; purged after DeletedRetention)
	DeletedAt *time.Time `db:"deleted_at" json:"deletedAt,omitempty"`
	// Mature (family edition): only for players aged 14+ ("E" badge; set by the AI moderation or staff)
	Mature bool `db:"mature" json:"mature"`
	// family "about someone else" (category other, migration 00078): the subject person (= correct answer) and the
	// subject's decision (open | accepted | rejected; nil for subjects without login)
	SubjectPersonID  *uuid.UUID `db:"subject_person_id" json:"subjectPersonId,omitempty"`
	SubjectStatus    *string    `db:"subject_status" json:"subjectStatus,omitempty"`
	SubjectDecidedAt *time.Time `db:"subject_decided_at" json:"subjectDecidedAt,omitempty"`
	// last content edit by the creator/suggester (nil = never edited)
	UpdatedAt *time.Time `db:"updated_at" json:"updatedAt,omitempty"`
	// status "converted": the family question was turned into this own player question (game.ConvertFamilyQuestion)
	ConvertedTo *uuid.UUID `db:"converted_to" json:"convertedTo,omitempty"`
}

// Suggester: suggesting person for admin lists.
type Suggester struct {
	ID   uuid.UUID `json:"id"`
	Name *string   `json:"name"`
}

// Suggester returns the suggesting person (nil if no suggestion or account deleted).
func (q Question) Suggester() *Suggester {
	if q.SuggestedByID == nil {
		return nil
	}
	return &Suggester{ID: *q.SuggestedByID, Name: q.SuggestedByName}
}

// Creator returns the admin who created a company question (nil if unknown or account deleted).
func (q Question) Creator() *Suggester {
	if q.CreatedByID == nil {
		return nil
	}
	return &Suggester{ID: *q.CreatedByID, Name: q.CreatedByName}
}

// Text returns the question text in the requested language with fallback to the source language.
func (q Question) Text(lang string) string {
	de, en := deref(q.TextDe), deref(q.TextEn)
	if lang == "en" && en != "" || de == "" {
		return en
	}
	return de
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// InstancePayload is what the client sees of a served question.
type InstancePayload struct {
	Kind        string          `json:"kind"`               // auto | personalized
	Template    string          `json:"template,omitempty"` // for auto
	Category    string          `json:"category,omitempty"` // personal | general (personalized) | special (auto)
	TextDe      string          `json:"textDe"`
	TextEn      string          `json:"textEn"`
	Image       string          `json:"image,omitempty"` // media key
	Options     []PayloadOption `json:"options"`
	CreatorName string          `json:"creatorName,omitempty"`
	Difficulty  int             `json:"difficulty"`
	PhotoOnly   bool            `json:"photoOnly,omitempty"` // answers as photos only
	// PointsFactor (family edition): multiplier of the answer points for the number of persons in play (game.PeopleFactor)
	PointsFactor float64 `json:"pointsFactor,omitempty"`
	// Mature: the question is only for players aged 14+ (client: "E" badge)
	Mature bool `json:"mature,omitempty"`
}

type PayloadOption struct {
	De    string     `json:"de"`
	En    string     `json:"en"`
	Image string     `json:"image,omitempty"`
	Ref   *uuid.UUID `json:"-"` // person behind the answer (server-side only, e.g. for the QotD repair)
	// Person: the answer is a person (client: initials when there is no photo); set from Ref when serialized
	Person bool `json:"person,omitempty"`
}

// MarshalJSON marks person answers (Ref set) without exposing the reference.
func (o PayloadOption) MarshalJSON() ([]byte, error) {
	type plain PayloadOption
	p := plain(o)
	p.Person = p.Person || o.Ref != nil
	return json.Marshal(p)
}

// Reveal: learning effect after the answer ("This is Anna, Sales, Key Account Manager").
type Reveal struct {
	UserID      *uuid.UUID `json:"userId,omitempty"`
	Name        string     `json:"name,omitempty"`
	Department  string     `json:"department,omitempty"`  // primary department
	Departments []string   `json:"departments,omitempty"` // all departments, primary first
	Title       string     `json:"title,omitempty"`
	Image       string     `json:"image,omitempty"`
	Location    string     `json:"location,omitempty"`
	Since       string     `json:"since,omitempty"`  // "2019-03" – at the company since
	Newbie      bool       `json:"newbie,omitempty"` // < 6 weeks on board
	Code        string     `json:"code,omitempty"`   // short code (only if enabled for the tenant)
	// Manager: wrongly chosen person ("reports to …"); manager questions ("Who is X's manager?"): the card shows X
	// and the manager (the answer) as the highlighted fact, with ManagerID/ManagerImage for link and avatar
	Manager      string     `json:"manager,omitempty"`
	ManagerID    *uuid.UUID `json:"managerId,omitempty"`
	ManagerImage string     `json:"managerImage,omitempty"`
	// only for the wrongly chosen person: direct reports (up to 3 names + total) – "leads A, B and 2 more"
	Reports      []string     `json:"reports,omitempty"`
	ReportsCount int          `json:"reportsCount,omitempty"`
	Facts        []RevealFact `json:"facts,omitempty"`   // "most frequent" special questions: count per answer
	FactsBy      string       `json:"factsBy,omitempty"` // what the facts count: "" = answer options, "department" = per department
	// Proof for count questions: everyone who matches (sorted by name), so the answer can be checked
	People []RevealPerson `json:"people,omitempty"`

	// Family edition (all empty for company tenants; private fields are never filled):
	PersonID *uuid.UUID `json:"personId,omitempty"` // family_persons.id → link /family/{personId}
	// Subject person of the question ("Wie viele Kinder hat X?" → X; may differ from PersonID, e.g. "Wer ist ein Kind
	// von X?"): the report dialog's "is someone missing?" check shows their relatives. Visible persons only.
	SubjectID   *uuid.UUID `json:"subjectId,omitempty"`
	SubjectName string     `json:"subjectName,omitempty"`
	Kinship     string     `json:"kinship,omitempty"`    // relative to the answering player: "deine Großtante"
	KinshipEn   string     `json:"kinshipEn,omitempty"`  // "your great-aunt"
	Relation    string     `json:"relation,omitempty"`   // relative to the question's subject: "Tante von Lena Weber"
	RelationEn  string     `json:"relationEn,omitempty"` // "Lena Weber's aunt"
	// complex relationships only (Schwippschwager, cousin of the 2nd degree …): how the two are connected, step by
	// step – "Max Weber → Ehefrau Anna Weber → Schwester Berta Krause → Ehemann Udo Krause"
	Path      string `json:"path,omitempty"`
	PathEn    string `json:"pathEn,omitempty"`
	Born      string `json:"born,omitempty"`      // birth year "1952"
	BirthDate string `json:"birthDate,omitempty"` // public birth date "1952-03-10" | "--03-10" | "1952" (formatted by the client)
	// BirthPrecision of BirthDate: full | day_month | year (set together with BirthDate)
	BirthPrecision string   `json:"birthPrecision,omitempty"`
	Age            *int     `json:"age,omitempty"`  // current age (living persons with a full birth date; age questions: also the would-be age)
	Died           string   `json:"died,omitempty"` // "† 2019" ("†" without a known death year)
	Residence      string   `json:"residence,omitempty"`
	Profession     string   `json:"profession,omitempty"`
	MaidenName     string   `json:"maidenName,omitempty"`
	Partner        string   `json:"partner,omitempty"` // "⚭ Klaus Hoffmann, 1978" (married) or "♡ Felix Neumann"
	Parents        []string `json:"parents,omitempty"` // names of the parents
	Species        string   `json:"species,omitempty"` // pets: "Hund"
	SpeciesEn      string   `json:"speciesEn,omitempty"`
	Owners         []string `json:"owners,omitempty"` // pets: names of the owners
	Pet            bool     `json:"pet,omitempty"`
	// Family, only for the question types asking about them (otherwise empty):
	MiddleName   string `json:"middleName,omitempty"`   // fam_middle_name: the public middle name
	Nickname     string `json:"nickname,omitempty"`     // fam_nickname_who / fam_nickname_of / fam_real_name: the nickname
	GivenName    string `json:"givenName,omitempty"`    // fam_real_name: the real given name (the display name shows the nickname)
	Generation   string `json:"generation,omitempty"`   // fam_generation / fam_same_generation: "Generation der Eltern"
	GenerationEn string `json:"generationEn,omitempty"` // "parents' generation"
	Wedding      string `json:"wedding,omitempty"`      // wedding questions: "civil" | "church" | "both" – Partner then names the asked couple + year
	MarriedYears int    `json:"marriedYears,omitempty"` // fam_married_years: full years married
	Household    string `json:"household,omitempty"`    // fam_household: "Familie Weber" (the subject's household)
	HouseholdEn  string `json:"householdEn,omitempty"`  // "The Weber family"
	// "Deine Wahl" card (wrongly chosen person/pet): explanation matching the question, ready to render
	ExplainDe string `json:"explainDe,omitempty"` // "Anna Weber ist Tante von Lena Weber."
	ExplainEn string `json:"explainEn,omitempty"`
	// Highlight: the fact of the card the question asked about, highlighted in the result sheet. Company: name |
	// department | title | since | code; family: name | relation | born | age | died | residence | profession |
	// maiden | middle | nickname | givenName | partner | species | generation | household. Empty = nothing special (all facts equal).
	Highlight string `json:"highlight,omitempty"`
}

// RevealPerson: one person in the proof list of a count question.
type RevealPerson struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Image string    `json:"image,omitempty"`
	Dept  string    `json:"department,omitempty"`
	// family: label of the counted person relative to the question's subject ("Enkelin" / "granddaughter")
	Kinship   string `json:"kinship,omitempty"`
	KinshipEn string `json:"kinshipEn,omitempty"`
	// family age gap questions: the public birth date ("1980-03-14", formatted by the client) – both persons are listed
	// (always full: age gap questions need full dates)
	BirthDate      string `json:"birthDate,omitempty"`
	BirthPrecision string `json:"birthPrecision,omitempty"` // full (set together with BirthDate)
}

// RevealFact: answer option with its count (sorted by count descending).
type RevealFact struct {
	Label   string `json:"label"`
	Count   int    `json:"count"`
	Correct bool   `json:"correct,omitempty"`
}

type Instance struct {
	ID           uuid.UUID  `db:"id"`
	TenantID     uuid.UUID  `db:"tenant_id"`
	UserID       uuid.UUID  `db:"user_id"`
	Kind         string     `db:"kind"`
	QuestionID   *uuid.UUID `db:"question_id"`
	Template     *string    `db:"template"`
	SubjectID    *uuid.UUID `db:"subject_id"`
	Payload      []byte     `db:"payload"`
	CorrectIndex int        `db:"correct_index"`
	Difficulty   int        `db:"difficulty"`
	IsQotd       bool       `db:"is_qotd"`
	IssuedAt     time.Time  `db:"issued_at"`
	AnsweredAt   *time.Time `db:"answered_at"`
	ChosenIndex  *int       `db:"chosen_index"`
	Result       *string    `db:"result"`
	Points       int        `db:"points"`
	ShownAt      *time.Time `db:"shown_at"`          // client confirmed display (clock starts here)
	ClientMs     *int       `db:"client_elapsed_ms"` // answer time reported by the client
	ScoreMs      *int       `db:"score_ms"`          // answer time used for scoring
	AckMissing   bool       `db:"ack_missing"`       // answer without display confirmation
	MissedPoints int        `db:"missed_points"`     // wrong answer: points a correct answer would have earned
	Penalty      int        `db:"penalty"`           // wrong answer: deducted penalty
	AnswerTTLMs  *int       `db:"answer_ttl_ms"`     // answer time fixed at issue (nil = the normal 60 s; kids mode: 120 s)
}

// StoredPayload is the full payload incl. the reveal, which is only shown after the answer.
type StoredPayload struct {
	InstancePayload
	Reveal *Reveal `json:"reveal,omitempty"`
	// people behind the answer options (server-side only, never sent to the client; filled by InsertInstance) –
	// used by question reports ("does the reporter appear in the answer?")
	OptionRefs []uuid.UUID `json:"optionRefs,omitempty"`
}
