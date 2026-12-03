import type { Brand } from "@/lib/brand";
import type { DatePrecision } from "./partialDate";
import type { AutoOverlap } from "./api";
import type { Skin } from "@/theme";

export type Role = "employee" | "player" | "moderator" | "tenant_admin" | "super_admin";
export type TenantStatus = "active" | "invite" | "beta" | "inactive"; // beta = closed beta: only admins invite
/** Tenant edition (immutable after create): company (default) or family. */
export type Edition = "company" | "family";

/** Admins (tenant or platform admin) – everyone else is an employee/player. */
export const isAdminRole = (role?: string | null) => role === "tenant_admin" || role === "super_admin";
/** Admin area access: admins plus moderators (moderators only see overview + question moderation). */
export const hasAdminAccess = (role?: string | null) => role === "moderator" || isAdminRole(role);

/** Host classification from GET /api/auth/config (missing = old backend → single mode). */
export type HostMode = "single" | "landing" | "admin" | "tenant";
export interface HostInfo { mode: HostMode; baseDomain: string; tenant: { slug: string; name: string; edition?: Edition } | null; unknownTenant: boolean; edition?: Edition }
/** Employees without release may not play (in closed mode). */
export const isEmployee = (me?: { user: { role: string } } | null) => me?.user.role === "employee";

export interface LevelInfo { level: number; xpInLevel: number; xpForNext: number }

export interface PlayerStats {
  xp: number; level: number; points: number; answered: number; correct: number; skipped: number;
  combo: number; bestCombo: number; streakDays: number; bestStreak: number; lastPlayedDate: string | null;
  credits: number; creditProgress: number; dailyBonusDate?: string | null;
  creditsEarned?: number; creditNeeded?: number; // rising curve: 10, 15, 20 … max. 50
}

export interface UserSettings { locale: "auto" | "de" | "en"; theme: "system" | "light" | "dark"; notifications: boolean; audio: "all" | "sfx" | "off";
  /** Learning trainer (only effective if the tenant allows it) */
  learnTrainer: boolean;
  /** Chosen skin ("" = tenant default; only effective if the tenant allows it) */
  skin?: Skin | "";
  /** Family visibility radius (PUT: 0 = tenant default, 1..max; GET: null = tenant default) */
  familyRadius?: number | null;
  /** Kids mode (family tenants, players under 14; GET: stored switch). PUT true → 400 kids_mode_unavailable when not eligible. */
  kidsMode?: boolean;
  /** Web Push for new chat messages (all devices; a device must also be subscribed, lib/push.ts). Default on. */
  chatPush?: boolean;
  /** Daily email about unread chat messages. Default on. */
  chatMail?: boolean }

/** Family visibility filter as configured by the tenant admin (family tenants only). */
export interface FamilyVisibilitySettings { enabled: boolean; default: number; max: number;
  /** Claiming an existing person ("Bist du …?") needs a confirmation (moderator/admin or whoever entered the person). */
  confirmClaims?: boolean }
/** GET /api/settings: the player's settings plus the family visibility filter (null = off / company tenant). */
export type SettingsResponse = UserSettings & { familyVisibility?: (FamilyVisibilitySettings & { radius: number }) | null }

/** Skins for the picker: allowed for the tenant, tenant default, the one in effect and the stored choice */
export interface SkinInfo { allowed: Skin[]; tenantDefault: Skin; effective: Skin; choice: Skin | "" }

/** Learning progress per attribute (learning trainer) */
export type KnowledgeFacet = "face" | "department" | "title" | "manager" | "tenure" | "code" | "spelling"
  // family edition
  | "parents" | "partner" | "kinship" | "dates" | "place" | "profession" | "pets" | "name";
export interface FacetProgress { total: number; seen: number; mastered: number }
export interface KnowledgeSummary { active: boolean; tenantEnabled: boolean; enabled: boolean; people: number; facets?: Partial<Record<KnowledgeFacet, FacetProgress>> }

export interface Me {
  /** Backend decision whether this account may connect an AI assistant (MCP): family members, company staff; never demo/guests/visitors. */
  mcpAvailable?: boolean;
  /** Staff only: admin mode (off = acting as an ordinary player; admin routes answer 403 admin_mode_off). */
  adminMode?: { available: boolean; on: boolean };
  /** An admin acts as this person ("sudo"): their name and whether they have a photo (/api/me/impersonator/photo). */
  impersonation?: { name: string; photo: boolean } | null;
  /** Platform admin visiting a tenant without an own account there (enter handoff): only /admin works. */
  visitor?: boolean;
  /** Super admins in subdomain mode: https://admin.<base> ("back to the platform console"), else null. */
  adminConsoleUrl?: string | null;
  /** Roles the current principal may impersonate ([] = none, e.g. while impersonating). Missing = older backend. */
  canImpersonate?: Role[];
  user: {
    id: string; email: string; displayName: string; givenName: string | null; surname: string | null;
    jobTitle: string | null; department: string | null; departments?: string[]; manager: string | null; photo: string | null;
    role: Role; userOptOut: boolean; adminOptOut: boolean; location: string | null; since: string | null; newbie?: boolean; code?: string;
    /** Anonymous demo guest (demo tenants): no email, profile or photo; never part of a question. */
    guest?: boolean;
  };
  tenant: { id: string; name: string; slug: string; skin?: Skin; status?: TenantStatus; demo?: boolean; edition?: Edition;
    /** Company skin package (lib/brand.ts); missing = none. */
    brand?: Brand | null;
    /** Question languages of the tenant (missing = both); the UI language stays per person. */
    questionLanguages?: QuestionLanguages };
  skins?: SkinInfo;
  /** Family tenants: linked person (null = "who are you?" step pending), open to-dos, may add persons/relations (not guests). */
  family?: { personId: string | null; todos: number; canContribute: boolean;
    /** Own claim of an existing person still awaits confirmation (visibility filter with confirmClaims). */
    claimPending?: boolean;
    /** Only while personId is null: the person of whoever invited this login ("Wer bist du?" preselects it). */
    inviter?: { personId: string; name: string; gender: FamilyGender } };
  profileEditUrl: string;
  stats: PlayerStats;
  level: LevelInfo;
  settings: UserSettings;
  /** tenant: tenant allows the learning trainer; active: in effect (tenant AND own switch) */
  learnTrainer?: { tenant: boolean; active: boolean };
  online: number;
  daily: DailyOffer;
  questionGate?: QuestionGate;
  questionsToday?: DailyUsage;
  /** The person's daily AI quota (translation/review); resetAt = the tenant's next local midnight. */
  ai?: AIQuota;
  /** Demo tenants: upload limit per file and (guests) the absolute end of the guest session; null elsewhere. */
  demoLimits?: { uploadMaxBytes: number; sessionEndsAt?: string | null } | null;
  /** Employee whose unlock is blocked because the plan's player limit is reached ("team is full"). */
  teamFull?: boolean;
  teamSetup?: { people: number; need: number; blocked: boolean; boostPlayers: number }; // < need people: play blocked
  /** Manual sign-in: the account's security level and – email-only sessions (7 days, absolute) – when this session ends. */
  security?: { level: "none" | "weak" | "medium" | "strong" | "secure"; sessionExpiresAt: string | null };
  /** Tenant's login mode; manual = email + password, profile self-maintained. */
  authMode?: "entra" | "manual"; profileEditable?: boolean; profileComplete?: boolean; photoUpload?: boolean;
  /** Own question reports with unread staff answers (message cards at the top of the home page). */
  reportMessages?: number;
  /** Own personal questions with unread moderation messages from staff (cards at the top of the home page). */
  questionMessages?: number;
  /** Family: open "about someone else" questions others asked about me, awaiting accept/reject (home page cards). */
  questionsAboutMe?: number;
  /** Unread chat messages over all conversations (family tenants; 0/omitted in company tenants). */
  chatUnread?: number;
  /** false: chat not available (family players under 14 – only the short chat after a 1:1 duel). Missing = available. */
  chatAvailable?: boolean;
  /** Kids mode (family tenants only, omitted otherwise): enabled = own switch, eligible = linked person under 14
   *  (birth date in the family tree), active = in effect (enabled && eligible). */
  kidsMode?: { enabled: boolean; eligible: boolean; active: boolean; hidden?: boolean; // hidden: 16 or older → no card
    /** kids mode ended at the 14th birthday: the kids-mode score was added to the normal score */
    endedAt14?: boolean };
}

/** pool = demo tenant: one shared pool for all guests, no reset (resetAt is meaningless). */
export interface AIQuota { used: number; limit: number; resetAt: string; pool?: boolean }

/** Daily streak bonus: from day 2, after 5 answered questions. */
export interface DailyOffer { streak: number; bonus: number; claimed: boolean; answeredToday: number; needed: number; /** bonus tomorrow if played today */ tomorrowBonus: number }

/** person: the answer is a person (avatar with initials when there is no photo). */
export interface PayloadOption { de: string; en: string; image?: string; person?: boolean }

export interface QuestionView {
  id: string; kind: "auto" | "personalized"; template?: string; category?: "personal" | "general" | "special" | "company"; photoOnly?: boolean;
  textDe: string; textEn: string; image?: string; options: PayloadOption[]; creatorName?: string;
  difficulty: number; isQotd: boolean; expiresAt: string; issuedAt?: string;
  remainingMs?: number;    // remaining time since issue, computed when the response is built (independent of the client clock)
  shownElapsedMs?: number; // already shown (e.g. after reload): ms since the display confirmation
  answerSeconds?: number;  // answer time of this instance (60 s, kids mode 120 s); missing = 60 s
  hint?: { index: number; afterMs: number }; // demo tenants only: hint lamp on the correct answer after afterMs
  /** family tenants: question/answers only shown from 14 ("E" badge); never served to players under 14 */
  mature?: boolean;
}

export interface Reveal { userId?: string; name?: string; department?: string; title?: string;
  image?: string; location?: string; since?: string; newbie?: boolean;
  departments?: string[]; // all departments, primary first (department = primary)
  code?: string; // short code (only if enabled for the tenant)
  /** wrongly chosen person: their manager; manager questions ("Who is X's manager?"): the card shows X, manager = answer */
  manager?: string; managerId?: string; managerImage?: string;
  reports?: string[]; reportsCount?: number; // only for the wrongly chosen person: direct reports (max 3 names + total)
  facts?: { label: string; count: number; correct?: boolean }[];
  factsBy?: "department"; // facts = head count per department (total question)
  /** proof for count questions; age gap questions: both persons with their birth date (may be year only) */
  people?: { id: string; name: string; image?: string; department?: string; kinship?: string; kinshipEn?: string; birthDate?: string }[];
  // Family tenants (department/title/since/code/manager stay empty)
  personId?: string; kinship?: string; kinshipEn?: string; relation?: string; relationEn?: string; path?: string; pathEn?: string; born?: string; birthDate?: string; age?: number; died?: string; residence?: string; profession?: string;
  maidenName?: string; partner?: string; parents?: string[]; pet?: boolean; species?: string; speciesEn?: string; owners?: string[];
  /** Family: subject person of the question ("Wie viele Kinder hat X?" → X; may differ from personId). */
  subjectId?: string; subjectName?: string;
  /** Household of the person ("Familie Neumann" / "The Neumann family"; answer of fam_household). */
  household?: string; householdEn?: string;
  /** Family tenants, wrongly chosen person: ready-to-render sentence in terms of the question ("Anna ist Lenas Tante"). */
  explain?: string; explainDe?: string; explainEn?: string;
  /** Family, only for the question types asking about them. */
  middleName?: string; nickname?: string; /** real given name (fam_real_name) */ givenName?: string; generation?: string; generationEn?: string; wedding?: "civil" | "church" | "both"; marriedYears?: number;
  /** The fact of the card the question asked about (company: name|department|title|since|code; family: name|relation|
   *  born|age|died|residence|profession|maiden|middle|partner|species|generation). */
  highlight?: string }

export interface AnswerResult {
  correct: boolean; skipped: boolean; correctIndex: number; chosenIndex: number | null; points: number;
  basePoints: number; /** family: multiplier for the persons in play (on base + speed) */ pointsFactor?: number; speedBonus?: number; timedOut?: boolean; penalty?: number; firstPenalty?: boolean; gate?: QuestionGate; dailyBonus: number; answeredToday: number; qotdBonus: number; combo: number; streakDays: number;
  level: LevelInfo; levelUp: boolean; creditEarned: boolean; credits: number; creditProgress: number; creditNeeded?: number;
  correctTotal: number; ownQuestions: number; createBlocked: boolean;
  totalPoints: number; reveal?: Reveal;
  chosen?: Reveal; // wrong answer naming a person: who that person really is
  recovered?: boolean; // reloaded after a connection drop (without points breakdown)
}

/** Question limit: used in the current period; limit 0 = off; hours 0 = calendar day, otherwise rolling window;
 *  resetAt (ISO) only once the limit is reached = when the next question becomes available. */
export interface DailyUsage { used: number; limit: number; hours?: number; resetAt?: string | null }

export interface QotDState { available: boolean; played: boolean; correct: boolean; question?: QuestionView; bonus: number;
  /** Family visibility filter on: everyone gets their own question of the day (created on the first call of the day). */
  personal?: boolean }

export interface LeaderRow { userId: string; name: string; department: string | null; photo?: string; level: number; points: number; rank: number;
  /** kids mode active (family tenants): teddy next to the name */
  kids?: boolean }
/** Group leaderboard row; by=family: name = household surname (may be ""), key = household id. */
export interface DeptRow { department: string; name?: string; key?: string; points: number; players: number; perPlayer: number }

/** Stored answer option: "user" = login (company tenants), "person" = family person (family tenants, incl. persons without login). */
export interface QuestionOption { kind: "self" | "user" | "person" | "department" | "random" | "text"; ref?: string; de?: string; en?: string }

export type QuestionStatus = "pending" | "review" | "active" | "rejected" | "deactivated" | "converted" | "deleted";

export interface Question {
  id: string; creatorId: string; creatorName?: string; category: "personal" | "general" | "company" | "other";
  target: "person" | "department" | "freetext" | "mixed"; sourceLang: "de" | "en"; textDe: string | null; textEn: string | null;
  options: QuestionOption[]; status: QuestionStatus; statusReason: string | null; plays: number; correct: number;
  /** soft-deleted by staff (status "deleted"): restorable for 30 days */
  deletedAt?: string | null;
  skips: number; rankScore: number; lastShownAt: string | null; activatedAt: string | null; createdAt: string;
  accuracy: number; skipRate: number; image?: string;
  /** Company suggestions from players (moderation list). */
  suggestedBy?: { id: string; name: string | null } | null; suggestionStatus?: "pending" | "accepted" | "rejected" | null;
  /** Admin lists: moderation conversation with the creator (null = no messages yet). */
  thread?: { messages: number; unreadFromPlayer?: number; state?: string } | null;
  /** Admin lists: the question repeats an automatic question type (backend game.QuestionOverlaps). */
  autoOverlap?: AutoOverlap | null;
  /** Family tenants: only shown from 14 ("E" badge); set by the AI check, staff can change it. */
  mature?: boolean;
  /** Family "about someone else" questions (category "other"): the family person who is the correct answer. */
  subject?: { personId: string; name: string; photo?: string | null } | null;
  /** The subject's decision (players only; persons without login stay "open" without a card). */
  subjectStatus?: "open" | "accepted" | "rejected" | null;
}

export interface Eligibility {
  credits: number; creditProgress: number; creditEvery: number; canCreate: boolean;
  reason?: "no_credits" | "questions_pending" | "opted_out"; generalAllowed: boolean; lastPlays: number; requiredPlays: number;
  maxOpen: number; openQuestions: { id: string; textDe: string | null; textEn: string | null; plays: number; status: QuestionStatus }[];
  totalQuestions: number; personalCount: number; generalCount: number; hasDepartment: boolean;
  ownDepartment?: string; ownName: string; ownPhotoPresent: boolean;
  /** Demo guest: general questions only (never part of a question themselves). */
  guest?: boolean;
  /** Level gate: the game pauses until own questions are submitted (they can be created without credit). */
  gateLocked?: boolean; gateFree?: boolean;
}

export interface DirectoryUser { id: string; name: string; department: string | null; photo: string | null }
/** Family person offered as an answer in the own-question editor (GET /directory/persons; visible persons, incl. persons without login). */
export interface DirectoryPerson {
  id: string; name: string; photo: string | null;
  /** kinship to the viewer ("Cousine" / "cousin"), missing if unrelated */
  relation?: string; relationEn?: string;
  /** public birth year only (null when only day and month are known) */
  birthYear?: number; deceased?: boolean; hasLogin: boolean;
  /** opted-out player: never offered as the subject of an "about someone else" question */
  optedOut?: boolean;
}
export interface Department { id: string; name: string }

export interface TenantSettings { dailyQuestionLimit?: number | null; dailyLimitHours?: number | null; profileEditUrl?: string; personalizedShare?: number; timezone?: string; skin?: Skin;
  /** Skins players may choose (empty/missing = all public skins; private ones only when listed or default) */
  allowedSkins?: Skin[]; authMode?: "entra" | "manual"; allowNewUsers?: boolean; shortcodes?: boolean;
  /** Multiple departments: split the value at this character ("" = off); the first is the primary. */
  departmentSeparator?: "" | ";" | "/" | "-" | "|";
  /** Learning trainer (null/missing = on, false = disabled for the tenant) */
  learnTrainer?: boolean | null;
  /** Gesichts-Match (local age/gender model): "" = inherit the platform default, "off" or "local". */
  faceMatch?: FaceMatchSetting;
  /** Family tenants: visibility filter (players see only relatives within their radius; admins see everyone). */
  familyVisibility?: FamilyVisibilitySettings | null;
  /** Question languages: both (default, AI-translated) or only de/en (no AI translation, everyone sees that language). */
  questionLanguages?: QuestionLanguages;
  /** Demo tenant (super admin only): guest login "Enter demo", shared AI pool, hint lamp. */
  demo?: boolean; }
/** Tenant question languages: "both" = German + English (AI translation), "de"/"en" = only that language. */
export type QuestionLanguages = "both" | "de" | "en";
export type PlanId = "free" | "basic" | "pro" | "unlimited";
/** Effective plan limits from the API (null = unlimited). */
export interface PlanLimits { players: number | null; moderators: number | null; admins: number | null; objects: number | null; aiMonthly: number; questionsPerDay: number | null; sso: boolean }
export interface PlanDef { id: PlanId; limits: PlanLimits }
export interface PlanUsage { players: number; moderators: number; admins: number; objects: number; aiMonth: number }
export interface TenantCounts { tenantId: string; users: number; activeUsers: number; questions: number; activeQuestions: number; pendingReview: number;
  /** Questions with open player reports. */
  openReports?: number; openFlags?: number; openSuggestions?: number;
  /** Family tenants: moderation queue (new player entries + disputed relations). */
  familyPending?: number }
export interface Tenant {
  id: string; name: string; slug: string; entraTenantId: string | null; emailDomains: string[]; graphClientId: string | null;
  settings: TenantSettings; status: TenantStatus; lastSyncAt: string | null; lastSyncStatus: string | null; createdAt: string;
  counts?: TenantCounts; hasGraphSecret?: boolean; aiOverride?: boolean;
  /** Company skin package (super admins upload/download/remove it, see BrandPackageFields). */
  brand?: Brand | null;
  /** Plan (super admin only changes it), monthly AI override (null = plan default), effective limits and usage. */
  plan?: PlanId; aiMonthlyOverride?: number | null; limits?: PlanLimits; usage?: PlanUsage;
  /** Demo tenants: shared AI pool (used/limit). */
  demoAi?: AIQuota;
  /** Missing = company (older backend). */
  edition?: Edition;
  /** Tenant app URL (https://<slug>.<base> or PUBLIC_URL) and login URL – built by the API. */
  url?: string; loginUrl?: string;
}

/** Gesichts-Match setting: tenant ("" = inherit) or effective/platform value. */
export type FaceMatchSetting = "" | "off" | "local";
export type FaceMatchMode = "off" | "local";
/** Gender of a colleague (company edition): only steers the choice of similar answer options, never shown to players. */
export type Gender = "m" | "f" | "x";
export type GenderSource = "override" | "photo" | "name" | "unknown";
export interface GenderInfo {
  /** Effective gender (x = unknown) and where it comes from (override > confident photo estimate > first name > unknown). */
  gender: Gender; genderSource: GenderSource;
  genderName: Gender; genderPhoto: "m" | "f" | ""; genderOverride: Gender | "";
}

export interface AdminUser {
  id: string; email: string; displayName: string; departmentName: string | null; departments?: string[]; jobTitle: string | null;
  managerName: string | null; photo: string | null; accountEnabled: boolean; role: Role; userOptOut: boolean; adminOptOut: boolean;
  location: string | null; leaderboardHidden?: boolean;
  lastActiveAt: string | null; level: number; points: number; answered: number;
  /** Soft-deleted accounts (GET /admin/users?deleted=1): deletion time and automatic final purge. */
  deletedAt?: string; purgeAt?: string;
  /** Company tenants: effective gender + source (admins/moderators only). */
  genderInfo?: GenderInfo;
  /** Family tenants: the family person linked to the login. */
  familyPerson?: { id: string; name: string };
}

export interface AutogenStat {
  template: string; subjectId: string; subjectName: string | null; plays: number; correct: number; skips: number;
  lastShownAt: string | null; disabled: boolean; disabledReason: string | null;
}

export interface ModerationEntry { id: number; provider: string; model: string; verdict: string; reasons: string | null; createdAt: string }

export interface AISettings {
  enabled: boolean; provider: "anthropic" | "openai" | "azure" | "local" | "fake"; model: string; fastModel?: string; endpoint: string;
  azureApiVersion?: string; vision: "auto" | "yes" | "no"; visionTested?: boolean | null; imagePolicy: "review" | "reject";
  strictness: "low" | "medium" | "high"; effort?: string; extraInstructions?: string; override?: boolean;
  hints?: string; dailyLimit?: number; version?: number;
  hasApiKey: boolean; visionSupported: boolean; visionSource: "manual" | "tested" | "known" | "unknown";
}

/** Global policy – placeholder for empty tenant fields (scope=tenant). */
export interface AIGlobalPolicy {
  enabled: boolean; strictness: AISettings["strictness"]; imagePolicy: AISettings["imagePolicy"];
  extraInstructions: string; hints: string; dailyLimit: number;
}

export interface AIProviderInfo {
  key: string; label: string; models: string[]; needsKey?: boolean; needsEndpoint?: boolean; vision: string;
  defaultEndpoint?: string; endpointExample?: string;
  /** suggested pairs: model (moderation, specials, documents) + fast model (translation preview) */
  presets?: { key: "quality" | "balanced"; model: string; fastModel: string }[];
}

export interface ChallengeResponse { ok?: boolean; challenge: string; stage: "totp" | "enroll"; otpauth?: string; qr?: string; secret?: string }

export type RuleField = "group" | "location" | "department" | "jobTitle" | "email" | "name";
export type RuleOp = "equals" | "startsWith" | "endsWith" | "contains";
export interface RuleCondition { field: RuleField; op: RuleOp; values: string[]; negate?: boolean }
export interface ImportRule { name?: string; conditions: RuleCondition[] }
export interface ImportRules {
  mode: "all" | "rules"; include: ImportRule[]; exclude: ImportRule[];
  includeDisabled?: boolean; includeUnlicensed?: boolean; includeWithoutName?: boolean;
}

export interface PreviewRow {
  oid: string; email: string; upn: string; /** Short code from the UPN ("" = no valid short code) */ shortCode?: string; displayName: string; givenName: string; surname: string; department: string; jobTitle: string; location: string;
  groups: string[] | null; enabled: boolean; hireDate?: string; import: boolean; reason?: string; adminOptOut: boolean;
  userOptOut: boolean; existing: boolean;
  /** Deleted by an admin: soft (restorable under Admin → Users) or purged for good (purged: tombstone, readmit possible). */
  deleted?: boolean; purged?: boolean;
}
export interface ImportPreview {
  source: "entra" | "demo"; total: number; import: number; rows: PreviewRow[]; truncated: boolean; error?: string;
  facets: { locations: string[]; departments: string[]; groups: string[]; jobTitles: string[] };
}
export interface SSOInfo {
  redirectUri: string; frontChannelLogout: string; globalClientId: string; globalAppConfigured: boolean; clientId: string;
  delegated: string[]; application: PermissionCheck[]; loginUrl: string; ssoReady: boolean; optionalClaims: string[]; adminConsentUrl: string;
  tenant: { entraTenantId: string | null; emailDomains: string[]; graphClientId: string | null; hasGraphSecret: boolean;
    lastSyncAt: string | null; lastSyncStatus: string | null; allowSelfSignup: boolean };
}
export interface PermissionCheck { permission: string; purpose: "users" | "groups" | "organization"; required: boolean; ok?: boolean; status?: number; error?: string }
export interface ConnectionInfo {
  ok: boolean; tokenOk: boolean; organization?: string; verifiedDomains?: string[]; unverifiedDomains?: string[];
  checks: PermissionCheck[]; error?: string; errorCode?: string;
}
export interface Invitation { id: string; email: string; displayName: string; role: Role; expiresAt: string; acceptedAt: string | null; createdAt: string }

export interface Referral { code: string; link: string; qr: string; points: number; earned: number; count: number }
export interface ReferralRow { userId: string; name: string; department: string | null; photo: string | null; points: number; createdAt: string }

export interface PublicProfile {
  user: {
    id: string; email: string; displayName: string; givenName: string | null; surname: string | null; jobTitle: string | null;
    department: string | null; manager: string | null; managerId: string | null; photo: string | null; location: string | null; since: string | null; newbie?: boolean;
    code?: string;
    familyPersonId?: string; // family tenants: the linked person (tree icon → family tree)
    guest?: boolean;
    kids?: boolean; // kids mode active (family tenants) → teddy next to the name
  };
  level: LevelInfo; stats: { points: number; streakDays: number; bestStreak: number }; self: boolean;
}

export interface TemplateStats { template: string; subjects: number; plays: number; correct: number; skips: number; disabled: number }
export interface TierTemplate extends TemplateStats {
  key: string; minTier: number; difficulty: number; condition: string; photoOnly: boolean; share: number; eligible: number;
  minLevel?: number; inactive?: boolean;
}
export interface AutogenOverview {
  tiers: { tier: number; fromLevel: number; toLevel: number; distance: { lo: number; hi: number; share: number }; templates: TierTemplate[] }[];
  total: TemplateStats; special: TemplateStats; specialsActive: number; specialShare: number; easierShare: number; people: number;
}

export type SpecialKind = "count" | "most" | "total";
export interface SpecialInput {
  kind: SpecialKind; field: string; op: string; valueMode: "sample" | "fixed"; value: string;
  minCount: number; minLevel: number; textDe: string; textEn: string;
}
export interface Special extends SpecialInput, TemplateStats {
  id: string; source: "builtin" | "ai" | "admin"; enabled: boolean; createdAt: string;
  exampleDe?: string; exampleEn?: string; answer?: string; options?: string[]; playable: boolean;
}
export interface SpecialsResponse {
  specials: Special[]; generatedAt: string | null; upToDate: boolean; aiEnabled: boolean; fields: string[]; kinds: SpecialKind[]; ops: string[];
}

/** Level gate for own questions (level 5 → 1, 7 → 2, 10 → 3, 15 → 5). */
export interface QuestionGate { locked: boolean; needed: number; have: number; level: number; nextLevel: number; nextNeed: number }

// ---- Family edition (§8.1 of the family design) ----
export type FamilyGender = "m" | "f" | "x";
export type FamilyPrivateField = "birth_date" | "residence" | "profession" | "photo" | "middle_name";
export interface FamilyKinship { label: string; labelEn?: string; short?: string; shortEn?: string; steps?: number; also?: string[]; alsoEn?: string[];
  /** Coarse category (tree colouring): blood | partner | affinal | godparent | godchild | pet | owner;
   *  not related but a direct social edge: friend | colleague | neighbor | boss | employee */
  class?: "blood" | "partner" | "affinal" | "godparent" | "godchild" | "pet" | "owner" | string }
export interface FamilyPersonRef { id: string; name: string }
/** Person row in lists (GET /family/persons). */
export interface FamilyPersonRow {
  id: string; kind: "person" | "pet"; displayName: string; givenName?: string; surname?: string; nickname?: string; gender: FamilyGender;
  birthYear?: number | null; deathYear?: number | null; deceased?: boolean; photo: string | null; species?: string;
  kinship?: FamilyKinship | null; hasLogin: boolean; confirmed?: boolean; generation?: number | null;
  userId?: string | null; // admins only
  /** admins only: the linked login was used already (the person signs in themselves) */
  loginUsed?: boolean;
  /** Fields that are still empty (missing-data dots). */
  missing?: string[];
  /** Admin list extras */
  source?: "manual" | "xlsx" | "demo"; relationCount?: number; createdBy?: FamilyPersonRef | null; excluded?: boolean; email?: string | null;
  owners?: FamilyPersonRef[];
  household?: FamilyHousehold | null;
}
/** Household ("Familie <surname>"): a couple (or single parent) plus their children without an own household; pets belong
 *  to their owner's household. head = the person whose surname names it. */
export interface FamilyHousehold { id: string; surname: string; head: boolean }
export interface FamilyPerson {
  id: string; kind: "person" | "pet"; userId: string | null; hasLogin: boolean;
  /** the linked login has kids mode active → teddy next to the name (optional, may be missing) */
  kids?: boolean;
  givenName: string; middleName: string; showMiddleName?: boolean; surname: string; maidenName: string; displayName: string; gender: FamilyGender;
  /** Optional nickname ("" = none); showNickname: displayName uses it instead of the given name ("Willi Habelt"). */
  nickname?: string; showNickname?: boolean;
  /** birthDate/deathDate: "YYYY-MM-DD" | "--MM-DD" (day and month) | "YYYY" (year only), see src/lib/partialDate.ts */
  residence: string; birthDate: string | null; deathDate: string | null; deceased: boolean;
  birthPrecision?: DatePrecision | null; deathPrecision?: DatePrecision | null;
  profession: string; species: string; photo: string | null;
  privateFields: FamilyPrivateField[]; excluded: boolean; confirmed: boolean;
  createdBy?: FamilyPersonRef | null; createdAt?: string;
  kinship?: FamilyKinship | null;
  /** Aspects deliberately not part of the game ("Vater: nicht erfasst"); canUndo: admin, the person, guardian or setter. */
  notRecorded?: FamilyNotRecorded[];
  /** Gender was prefilled from the photo (Gesichts-Match) and not confirmed yet (only for the person and staff). */
  genderSuggested?: boolean;
}
export type FamilyNotRecordedAspect = "mother" | "father" | "parents" | "partner" | "birthday" | "photo" | "owner" | "relations" | "invite" | "wedding" | "pets";
export interface FamilyNotRecorded { aspect: FamilyNotRecordedAspect; by?: FamilyPersonRef | null; at?: string; canUndo: boolean }
/** Canonical edge kinds; friend/colleague/neighbor/boss are social edges (no kinship; boss: a = boss, b = employee). */
export type FamilyRelationKind = "parent" | "partner" | "godparent" | "owner" | "sibling" | "friend" | "colleague" | "neighbor" | "boss";
export interface FamilyRelation {
  id: string; kind: FamilyRelationKind; aId: string; bId: string; status?: "current" | "former"; married?: boolean;
  civilDate?: string | null; churchDate?: string | null; half?: boolean;
  /** marriages: no civil / church wedding (or not known) – the wedding to-dos stop asking */
  noCivil?: boolean; noChurch?: boolean;
  label?: { de: string; en: string }; createdBy?: FamilyPersonRef | null; confirmed?: boolean; points?: number;
  /** Convenience: the other person relative to the requested person (person detail). */
  other?: FamilyPersonRef & { photo?: string | null; gender?: FamilyGender; kind?: "person" | "pet" };
  canDelete?: boolean; canEdit?: boolean; canConfirm?: boolean;
  /** Wedding witnesses of a marriage (married partner relation, ≤ 4; only persons the viewer sees). */
  witnesses?: FamilyWitness[];
}
export interface FamilyWitness { id: string; name: string; photo: string | null; gender?: FamilyGender }
/** Inferred relative in the person detail. */
export interface FamilyRelative { id: string; name: string; photo: string | null; label: string; deceased?: boolean; kind?: "person" | "pet" }
export type FamilyRelativeGroup = "parents" | "siblings" | "partners" | "children" | "grandparents" | "grandchildren" | "auntsUncles"
  | "niecesNephews" | "cousins" | "inLaws" | "godparents" | "godchildren" | "pets" | "owners"
  | "bosses" | "employees" | "colleagues" | "friends" | "neighbors" | "other";
export interface FamilyPersonDetail {
  person: FamilyPerson; relations: FamilyRelation[]; relatives: Partial<Record<FamilyRelativeGroup, FamilyRelative[]>>;
  canEdit: boolean; canDelete: boolean; canPhoto?: boolean; canConfirm?: boolean; canPrivacy?: boolean;
  /** Date of death / deceased editable: staff, or the viewer is the person's child, grandchild, niece/nephew or cousin. */
  canSetDeath?: boolean;
  /** "Sind das alle?" marks (PUT/DELETE /family/persons/{id}/complete); missing on older backends. */
  completeness?: { children: FamilyCompleteness };
}
/** Completeness of one aspect of a person. complete: valid mark or implicit; stale: a child was added after the mark;
 *  implicit: complete without a mark (minor); childIds: the current children (the PUT body). */
export interface FamilyCompleteness {
  complete: boolean; stale: boolean; implicit: boolean; childIds: string[];
  by: { id: string; name: string } | null; at: string | null; canUndo: boolean; canSet: boolean;
}
/** preset of the "complete_children" to-do: the known children of the person and who is asked. */
export interface FamilyCompletePreset {
  childIds: string[]; children: { id: string; name: string; photo: string | null }[];
  viewer: "self" | "child" | "other"; stale: boolean; childless: boolean; parentGender?: FamilyGender;
}
/** UI vocabulary for POST /family/relations (the server maps it to canonical edges). */
export type FamilyRelationUi = "mother" | "father" | "parent" | "child" | "daughter" | "son" | "brother" | "sister" | "sibling" | "married" | "wasMarried"
  | "partner" | "wasPartner" | "godmother" | "godfather" | "godparent" | "pet" | "owner"
  | "friend" | "colleague" | "neighbor" | "boss" | "employee";
export interface FamilyTodo {
  kind: "confirm_self" | "self_missing_field" | "missing_parents" | "missing_father" | "missing_mother" | "missing_parent" | "missing_partner" | "missing_birthday" | "missing_photo"
    | "wedding_dates" | "isolated_person" | "unconfirmed_fact" | "invite" | "add_pets" | string;
  personId?: string; personName?: string; kinship?: FamilyKinship | string | null; points?: number; relationId?: string; text?: string; textEn?: string;
  field?: string; fields?: string[];
  action?: "add_relation" | "add_person" | "edit_person" | "confirm_relation" | "confirm_person" | "confirm_claim" | "invite" | "photo" | string;
  /** kinds: the relation kinds the to-do asks for (the relation dialog offers only these). */
  preset?: { kind?: string; kinds?: string[]; ofPersonId?: string; personId?: string; otherId?: string; /** wedding_civil / wedding_church: which question, dates already known */ which?: "civil" | "church"; civilDate?: string | null; churchDate?: string | null };
  /** Aspect for "Diese Beziehung nicht erfassen" / "Ich habe keine" (POST /family/persons/{personId}/not-recorded). */
  notRecord?: FamilyNotRecordedAspect;
  /** Stable identity (POST /family/todos/skip); pinned: always on top, no "Später". */
  key?: string; pinned?: boolean;
}
export interface FamilyTreeNode { id: string; name: string; photo: string | null; gender: FamilyGender; kind: "person" | "pet";
  deceased?: boolean; birthYear?: number | null; deathYear?: number | null; generation: number | null; kinship?: FamilyKinship | null;
  /** Only with ?ref=<personId>: how this node is related to the reference person (null: the reference itself or unrelated). */
  rel?: FamilyKinship | null; household?: FamilyHousehold | null;
  /** linked to a tenant admin / super admin (the easter egg's creator flag) */ creator?: boolean;
  /** the person has a login (player) */ hasLogin?: boolean }
/** sibling: explicit sibling edge (siblings without stored parents; half = half-siblings). */
export interface FamilyTreeEdge { kind: "parent" | "partner" | "owner" | "sibling"; a: string; b: string; status?: "current" | "former"; married?: boolean; half?: boolean }
/** Social edge of the tree (not part of the generation layout): friend/colleague/neighbor unordered, boss: a = boss, b = employee. */
/** Non-family links of the tree: social edges (boss: a = boss, b = employee), godparent (a = godparent, b = godchild)
 *  and witness (a = wedding witness, b = spouse; one edge per spouse). */
export interface FamilyTreeSocialEdge { kind: "friend" | "colleague" | "neighbor" | "boss" | "godparent" | "witness"; a: string; b: string }
export interface FamilyTree { root: string; ref?: string; nodes: FamilyTreeNode[]; edges: FamilyTreeEdge[]; socialEdges?: FamilyTreeSocialEdge[];
  /** Persons hidden by the family visibility filter (0 = unfiltered). */
  hiddenCount?: number;
  /** Hidden persons per radius the player may choose ("5": 22 …); still hidden at the max = not connected at all. */
  hiddenByRadius?: Record<string, number> }
/** Relation guess (GET /family/persons/{id}/suggestions): "person is <kind> of other". */
export interface FamilySuggestion {
  kind: FamilyRelationUi; personId: string; otherId: string; reason: "parent_partner" | "sibling_parent" | "partner_child" | string;
  person: { id: string; name: string; photo: string | null }; other: { id: string; name: string };
}
/** GET /family/persons/{id}/sees: of the persons in the viewer's maximum range, the ones player id sees at their
 *  current range (seen) and the ones only a larger range would show them (hidden; empty when atMax); extra = persons
 *  they see that are outside the viewer's maximum range. */
export interface FamilySees { radius: number; max: number; atMax: boolean; seen: string[]; hidden: string[]; extra: number }
/** Admin visibility filter test (GET /admin/family/visibility/{id}): who the person would see within the radius. */
export interface FamilyVisibility {
  id: string; radius: number; metric: "kinship" | "hops"; hidden: number;
  persons: { id: string; name: string; kind: "person" | "pet"; deceased: boolean; dist: number | null; rel: FamilyKinship | null; anchored: boolean }[];
  /** "Created by"/"invited by" anchors of the person; direction by = the person was created/invited by the other side. */
  anchors: { id: string; kind: "created" | "invited"; direction: "by" | "of"; personId: string | null; name: string; removed: boolean }[];
}
export interface FamilyOptions { professions: string[]; species: string[]; residences: string[]; surnames: string[] }
