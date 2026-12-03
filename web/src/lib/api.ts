import type { Brand } from "@/lib/brand";
import { createApi, fetchBaseQuery } from "@reduxjs/toolkit/query/react";
import type {
  AdminUser, AIGlobalPolicy, Edition, HostInfo, AISettings, ConnectionInfo, ImportPreview, ImportRules, Invitation, SSOInfo, AIProviderInfo, AnswerResult, AutogenStat, Department, DeptRow, DirectoryPerson, DirectoryUser, Eligibility,
  LeaderRow, Me, ModerationEntry, AutogenOverview, SpecialsResponse, SpecialInput, Referral, ReferralRow, PublicProfile, QotDState, Question, QuestionOption, QuestionView, Tenant, TenantCounts, PlanDef, UserSettings, SettingsResponse, KnowledgeSummary,
} from "./types";
import type { Skin } from "@/theme";
import { reportClientError } from "./errorReport";
import { AUTH_PATHS, type LoginStepResult } from "./authPaths";

/** Admin question list (/admin/questions): status chips ("" = all; review includes pending with AI quota) and sorts. */
export type AdminQuestionFilter = "all" | "review" | "pending" | "active" | "rejected" | "deactivated" | "converted" | "deleted";
export const ADMIN_QUESTION_FILTERS: AdminQuestionFilter[] = ["all", "review", "pending", "active", "rejected", "deactivated", "converted", "deleted"];
export type AdminQuestionSort = "created" | "status" | "creator" | "category" | "plays" | "accuracy" | "skips";
export const ADMIN_QUESTION_SORTS: AdminQuestionSort[] = ["created", "status", "creator", "category", "plays", "accuracy", "skips"];
/** Default direction per sort (backend store.ListQuestionsPage); status: fixed group order. */
export const adminQuestionSortDefaultDir = (s: AdminQuestionSort): "asc" | "desc" =>
  s === "creator" || s === "category" || s === "status" ? "asc" : "desc";

export interface ApiError { status: number; data?: { error?: string } }

/** Leaderboard period (every board: players and groups). */
export type LeaderPeriod = "week" | "month" | "all";
/** Group boards: company department/location, family residence/surname. */
export type LeaderGroup = "department" | "location" | "residence" | "surname" | "family";

/** Live translation; translation refers to corrected (typo correction, changed = differs from the original). */
export interface TranslatePreview { detectedLang: "de" | "en"; targetLang: "de" | "en"; translation: string; corrected?: string; changed?: boolean }

/** 429 ai_quota: the person's daily AI limit has been reached. */
export interface AIQuotaError { error: "ai_quota"; limit: number; resetAt: string; /** "monthly": the team's monthly plan quota */ reason?: "monthly" }

export const errorCode = (e: unknown): string | undefined => (e as ApiError | undefined)?.data?.error;

/** 429 rate_limited (e.g. directory lookups are limited per hour). */
// Own question duplicates an automatic question type (422 auto_overlap / preflight): hard = refused, else a warning
// the creator may confirm (confirmOverlap). Example and suggestions come in both languages.
export type AutoOverlap = {
  hard: boolean;
  reason: "exists" | "missing_data" | "uncertain";
  topic: string;
  template: string;
  source: "family_tree" | "profile" | "org_chart";
  exampleDe: string;
  exampleEn: string;
  suggestionsDe: string[];
  suggestionsEn: string[];
};
/** Staff check of a possible auto duplicate (POST /admin/questions/{id}/overlap-check). facts: German, factsEn: English. */
export type OverlapCheck = {
  verdict: "duplicate" | "not_recorded" | "partly" | "unclear";
  explanationDe: string;
  explanationEn: string;
  facts: string[];
  factsEn: string[];
  aiUsed: boolean;
  aiNote?: "disabled" | "unavailable" | "quota" | "failed";
};
export const autoOverlapOf = (e: unknown): AutoOverlap | undefined =>
  errorCode(e) === "auto_overlap" ? ((e as ApiError).data as { overlap?: AutoOverlap } | undefined)?.overlap : undefined;

export const isRateLimited = (e: unknown) => errorCode(e) === "rate_limited";

export const withTenant = (url: string, tenant?: string) => (tenant ? `${url}${url.includes("?") ? "&" : "?"}tenant=${tenant}` : url);

const rawBaseQuery = fetchBaseQuery({ baseUrl: "/api", credentials: "include" });

/** Demo tenants (me.demoLimits): files above uploadMaxBytes are refused before sending (the server answers 413
 *  demo_upload_too_large as well); demo refusals are announced app-wide via DEMO_REFUSED_EVENT (AppShell toast). */
let demoUploadMax: number | null = null;
export const setDemoUploadMax = (n: number | null) => { demoUploadMax = n; };
export const DEMO_REFUSED_EVENT = "tg:demo-refused";
const announceDemoRefusal = (code: string, maxBytes?: number) => {
  if (typeof window !== "undefined") window.dispatchEvent(new CustomEvent(DEMO_REFUSED_EVENT, { detail: { code, maxBytes } }));
};
const demoFileTooLarge = (args: Parameters<typeof rawBaseQuery>[0]) => {
  if (!demoUploadMax || typeof args === "string" || typeof FormData === "undefined" || !(args.body instanceof FormData)) return false;
  for (const v of args.body.values()) if (typeof v !== "string" && v.size > demoUploadMax) return true;
  return false;
};

/** Account disabled (401 account_disabled on any call): session is gone → go to login with a notice. */
const baseQuery: typeof rawBaseQuery = async (args, apiCtx, extra) => {
  if (demoFileTooLarge(args)) {
    announceDemoRefusal("demo_upload_too_large", demoUploadMax ?? undefined);
    return { error: { status: 413, data: { error: "demo_upload_too_large", maxBytes: demoUploadMax } } };
  }
  const res = await rawBaseQuery(args, apiCtx, extra);
  const err = res.error as { status?: number | string; data?: { error?: string }; error?: string } | undefined;
  // no HTTP answer at all (network failure, timeout, broken JSON): the server never saw it → report it
  if (err && typeof err.status === "string" && err.status !== "CUSTOM_ERROR") {
    const url = typeof args === "string" ? args : args.url;
    reportClientError("network", `${err.status}: ${err.error ?? ""}`, { endpoint: `/api${url}` });
  }
  if (err?.data?.error === "demo_upload_too_large" || err?.data?.error === "demo_forbidden") {
    announceDemoRefusal(err.data.error, (err.data as { maxBytes?: number }).maxBytes);
  }
  if (err?.status === 401 && err.data?.error === "account_disabled" && typeof window !== "undefined"
    && !window.location.pathname.startsWith("/login")) {
    window.location.replace("/login?error=account_disabled");
  }
  return res;
};

export const api = createApi({
  reducerPath: "api",
  baseQuery,
  tagTypes: ["SSO", "Invites", "Me", "Settings", "Qotd", "Leaderboard", "MyQuestions", "Eligibility", "Tenants", "AdminUsers", "AdminQuestions", "Autogen", "AI", "Overview", "Specials", "Referral", "CompanyQuestions", "Profile", "Security", "Smtp", "CompanySuggestions", "Knowledge"],
  endpoints: (b) => ({
    // Auth
    authConfig: b.query<{ devAuth: boolean; entraEnabled: boolean; defaultSkin?: Skin; defaultTenant?: { slug: string; name: string; skin?: Skin; brand?: Brand | null; authMode?: "entra" | "manual"; demo?: boolean; edition?: Edition }; host?: HostInfo; passkeys?: boolean }, void>({ query: () => "/auth/config" }),
    tenantLogin: b.query<{ slug: string; name: string; sso: boolean; inactive?: boolean; skin?: Skin; brand?: Brand | null; authMode?: "entra" | "manual"; manual?: boolean; allowNewUsers?: boolean; demo?: boolean; edition?: Edition }, string>({ query: (slug) => `/auth/tenant/${encodeURIComponent(slug)}` }),
    discover: b.mutation<{ tenants: { slug: string; name: string; entra: boolean; inactive?: boolean; manual?: boolean }[] }, string>({
      query: (email) => ({ url: "/auth/discover", method: "POST", body: { email } }),
    }),
    devUsers: b.query<{ users: { id: string; name: string; department: string | null; title: string | null; role: string }[]; tenants: { slug: string; name: string }[] }, { tenant: string; q: string }>({
      query: ({ tenant, q }) => `/auth/dev/users?tenant=${tenant}&q=${encodeURIComponent(q)}`,
    }),
    devLogin: b.mutation<{ ok: boolean }, { tenant: string; userId: string }>({
      query: (body) => ({ url: "/auth/dev/login", method: "POST", body }),
    }),
    logout: b.mutation<{ ok: boolean }, void>({ query: () => ({ url: "/auth/logout", method: "POST" }) }),
    /** Staff: admin mode on/off – the caller resets the API state afterwards (role and data change). */
    setAdminMode: b.mutation<{ on: boolean }, boolean>({ query: (on) => ({ url: "/me/admin-mode", method: "PUT", body: { on } }) }),
    /** Session ({ok}), TOTP challenge, or {codeRequired, challenge} (weak password → email code, see authApi.ts). */
    localLogin: b.mutation<LoginStepResult, { login: string; password: string; tenant?: string }>({
      query: (body) => ({ url: AUTH_PATHS.localLogin, method: "POST", body }),
    }),
    localTotp: b.mutation<{ ok: boolean }, { challenge: string; code: string }>({
      query: (body) => ({ url: "/auth/local/totp", method: "POST", body }),
    }),
    /** Invite link (admin or personal player invitation). Errors: 404 invite_invalid, 410 invite_used/invite_expired (+ loginUrl), 403 wrong_host. */
    invite: b.query<{ email: string; displayName: string; tenantName: string; role: string; totpRequired: boolean; passwordMinLength: number; loginUrl: string;
      /** "play now" without a password allowed (never under admin rules); missing = older backend. */ playAvailable?: boolean }, string>({
      query: (token) => AUTH_PATHS.invite(token),
    }),
    /**
     * Admins: password → TOTP challenge; players: "play" (no password, email-only session) or "password" →
     * {ok: true} with the session already set.
     */
    acceptInvite: b.mutation<LoginStepResult, { token: string; mode: "play" | "password"; password?: string }>({
      query: ({ token, mode, password }) => ({ url: AUTH_PATHS.invite(token), method: "POST", body: { mode, password } }),
    }),

    // Players
    me: b.query<Me, void>({ query: () => "/me", providesTags: ["Me"] }),
    myAccounts: b.query<{ accounts: { userId: string; tenantId: string; tenantName: string; tenantSlug: string; role: string; current: boolean; url?: string }[] }, void>({
      query: () => "/me/accounts", providesTags: ["Me"],
    }),
    switchAccount: b.mutation<{ switched?: boolean; redirect?: string; url?: string }, string>({
      query: (tenantId) => ({ url: "/me/switch", method: "POST", body: { tenantId } }),
    }),
    /** Own settings plus the family visibility filter (familyVisibility: null = off / company tenant). */
    settings: b.query<SettingsResponse, void>({ query: () => "/settings", providesTags: ["Settings"] }),
    /** kidsMode: true → 400 kids_mode_unavailable (not eligible); kidsMode: false needs forfeitPoints: true (switching kids
     *  mode off forfeits all points), else 409 kids_mode_forfeit_required with { points }. */
    putSettings: b.mutation<UserSettings, Partial<UserSettings> & { userOptOut?: boolean; forfeitPoints?: boolean }>({
      query: (body) => ({ url: "/settings", method: "PUT", body }),
      // Leaderboard/Profile: kids mode changes the teddy next to the name (and switching it off forfeits the points)
      invalidatesTags: ["Me", "Settings", "Knowledge", "Leaderboard", "Profile"],
    }),
    myKnowledge: b.query<KnowledgeSummary, void>({ query: () => "/me/knowledge", providesTags: ["Knowledge"] }),
    nextQuestion: b.mutation<QuestionView, void>({ query: () => ({ url: "/game/next", timeout: 15_000 }) }),
    // Display confirmed (question + images loaded) → the clock starts here
    shown: b.mutation<{ set: boolean }, { id: string }>({
      query: (body) => ({ url: "/game/shown", method: "POST", body, timeout: 10_000 }),
    }),
    answer: b.mutation<AnswerResult, { id: string; choice: number; clientElapsedMs?: number; rttMs?: number }>({
      query: (body) => ({ url: "/game/answer", method: "POST", body, timeout: 15_000 }),
      invalidatesTags: ["Me", "Leaderboard", "Eligibility", "Qotd", "Knowledge"], // Qotd: home page shows "played today" immediately
    }),
    skip: b.mutation<AnswerResult, { id: string }>({
      query: (body) => ({ url: "/game/skip", method: "POST", body }),
      invalidatesTags: ["Me", "Qotd", "Knowledge"],
    }),
    // Result of an already answered question (after 409 already_answered on a retry)
    instanceResult: b.mutation<AnswerResult, string>({
      query: (id) => ({ url: `/game/instance/${id}`, timeout: 15_000 }),
      invalidatesTags: ["Me", "Leaderboard", "Eligibility", "Qotd", "Knowledge"],
    }),
    qotd: b.query<QotDState, void>({ query: () => "/game/qotd", providesTags: ["Qotd"] }),
    qotdStart: b.mutation<QotDState, void>({ query: () => ({ url: "/game/qotd/start", method: "POST" }), invalidatesTags: ["Qotd"] }),
    leaderboard: b.query<{ rows: LeaderRow[]; me: LeaderRow | null }, LeaderPeriod>({
      query: (period) => `/leaderboard?period=${period}`,
      providesTags: ["Leaderboard"],
    }),
    // Group ranking over the points of the period. company: by="department" (default) | "location";
    // family: by="residence" (default) | "surname" (group name in DeptRow.department) | "family" (households: name + key)
    deptLeaderboard: b.query<{ rows: DeptRow[] }, { period: LeaderPeriod; by?: LeaderGroup }>({
      query: (a) => `/leaderboard/departments?period=${a.period}${a.by ? `&by=${a.by}` : ""}`,
      providesTags: ["Leaderboard"],
    }),
    myQuestions: b.query<{ questions: Question[] }, void>({ query: () => "/questions/mine", providesTags: ["MyQuestions"] }),
    eligibility: b.query<Eligibility, void>({ query: () => "/questions/eligibility", providesTags: ["Eligibility"] }),
    createQuestion: b.mutation<{ id: string }, unknown>({
      query: (body) => ({ url: "/questions", method: "POST", body }),
      invalidatesTags: ["MyQuestions", "Eligibility", "Me"],
    }),
    ownQuestion: b.query<{ question: Question; options: (QuestionOption & { name?: string; photo?: string | null })[]; image?: string }, string>({
      query: (id) => `/questions/${id}`,
      providesTags: ["MyQuestions"],
    }),
    updateQuestion: b.mutation<{ id: string }, { id: string; body: unknown }>({
      query: ({ id, body }) => ({ url: `/questions/${id}`, method: "PUT", body }),
      invalidatesTags: ["MyQuestions", "Eligibility"],
    }),
    deleteQuestion: b.mutation<{ ok: boolean; creditRefunded: boolean }, string>({
      query: (id) => ({ url: `/questions/${id}`, method: "DELETE" }),
      invalidatesTags: ["MyQuestions", "Eligibility", "Me"],
    }),
    // preflight: does the own question duplicate an automatic question type? (backend autooverlap.go)
    questionOverlap: b.mutation<{ overlap: AutoOverlap | null }, { category: string; target?: string; text: string; subjectPersonId?: string }>({
      query: (body) => ({ url: "/questions/overlap", method: "POST", body }),
    }),
    translatePreview: b.mutation<TranslatePreview, string>({
      query: (text) => ({ url: "/questions/translate", method: "POST", body: { text } }),
      invalidatesTags: ["Me"], // refresh AI quota (me.ai.used) – also after 429
    }),
    /** Question image; from the image editor also the unedited original + editor state (kept for editing again). */
    upload: b.mutation<{ key: string }, File | { file: File; original?: File; edit?: unknown; tenant?: string }>({
      query: (arg) => {
        const { file, original, edit, tenant } = arg instanceof File ? { file: arg, original: undefined, edit: undefined, tenant: undefined } : arg;
        const body = new FormData();
        body.append("file", file);
        if (original) {
          body.append("original", original);
          if (edit) body.append("edit", JSON.stringify(edit));
        }
        return { url: withTenant("/uploads", tenant), method: "POST", body };
      },
    }),
    directoryUsers: b.query<{ users: DirectoryUser[] }, string>({ query: (q) => `/directory/users?q=${encodeURIComponent(q)}` }),
    /** Family tenants: persons as answers of own questions (family visibility filter applied). */
    directoryPersons: b.query<{ persons: DirectoryPerson[] }, string>({ query: (q) => `/directory/persons?q=${encodeURIComponent(q)}` }),
    directoryRandom: b.query<{ users: { id: string; name: string; photo: string | null }[] }, { n: number; exclude: string[] }>({
      query: ({ n, exclude }) => `/directory/random?n=${n}${exclude.map((e) => `&exclude=${e}`).join("")}`,
      keepUnusedDataFor: 0,
    }),
    directoryDepartments: b.query<{ departments: Department[] }, void>({ query: () => "/directory/departments" }),

    // Admin
    adminOverview: b.query<{ tenants: TenantCounts[]; superAdmin: boolean }, void>({ query: () => "/admin/overview", providesTags: ["Overview"] }),
    adminTenants: b.query<{ tenants: Tenant[]; plans?: PlanDef[] }, void>({ query: () => "/admin/tenants", providesTags: ["Tenants"] }),
    adminSaveTenant: b.mutation<Tenant, { id?: string; body: unknown }>({
      query: ({ id, body }) => ({ url: id ? `/admin/tenants/${id}` : "/admin/tenants", method: id ? "PUT" : "POST", body }),
      invalidatesTags: ["Tenants", "Overview", "Me", "Knowledge", "Settings"], // Settings: family visibility filter
    }),
    adminSyncTenant: b.mutation<{ queued: boolean }, string>({
      query: (id) => ({ url: `/admin/tenants/${id}/sync`, method: "POST" }),
      invalidatesTags: ["Tenants"],
    }),
    adminResetLogin: b.mutation<{ link?: string; expiresAt?: string; sent?: boolean; email?: string; expiresIn?: number }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/users/${id}/reset-login`, tenant), method: "POST" }),
    }),
    adminUsers: b.query<{ users: AdminUser[]; total: number; counts?: { employee: number; player: number; moderator?: number; admin: number; deleted?: number } },
      { tenant?: string; q: string; offset: number; role?: "employee" | "player" | "moderator" | "admin"; deleted?: boolean }>({
      query: ({ tenant, q, offset, role, deleted }) =>
        withTenant(`/admin/users?q=${encodeURIComponent(q)}&offset=${offset}&limit=25${role ? `&role=${role}` : ""}${deleted ? "&deleted=1" : ""}`, tenant),
      providesTags: ["AdminUsers"],
    }),
    /** Soft delete (restorable for 30 days, then purged automatically). */
    adminDeleteUser: b.mutation<{ ok: boolean; purgeAt: string }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/users/${id}`, tenant), method: "DELETE" }),
      invalidatesTags: ["AdminUsers", "Tenants", "Overview", "Leaderboard"],
    }),
    adminRestoreUser: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/users/${id}/restore`, tenant), method: "POST" }),
      invalidatesTags: ["AdminUsers", "Tenants", "Overview", "Leaderboard"],
    }),
    /** Final purge – only for soft-deleted accounts. */
    adminPurgeUser: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/users/${id}/purge`, tenant), method: "POST", body: { confirm: true } }),
      invalidatesTags: ["AdminUsers", "Tenants"],
    }),
    adminPatchUser: b.mutation<{ ok: boolean }, { tenant?: string; id: string; body: { role?: string; adminOptOut?: boolean } }>({
      query: ({ tenant, id, body }) => ({ url: withTenant(`/admin/users/${id}`, tenant), method: "PATCH", body }),
      invalidatesTags: ["AdminUsers"],
    }),
    adminQuestions: b.query<{ questions: Question[]; total: number; counts?: Record<AdminQuestionFilter, number> },
      { tenant?: string; status: string; q: string; offset: number; sort?: AdminQuestionSort; dir?: "asc" | "desc" }>({
      query: ({ tenant, status, q, offset, sort, dir }) =>
        withTenant(`/admin/questions?status=${status}&q=${encodeURIComponent(q)}&offset=${offset}&limit=25`
          + (sort ? `&sort=${sort}` : "") + (dir ? `&dir=${dir}` : ""), tenant),
      providesTags: ["AdminQuestions"],
    }),
    adminQuestion: b.query<{ question: Question; optionLabels?: string[]; moderation: ModerationEntry[] }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => withTenant(`/admin/questions/${id}`, tenant),
      providesTags: ["AdminQuestions"],
    }),
    adminQuestionStatus: b.mutation<{ ok: boolean }, { tenant?: string; id: string; status: string; reason?: string }>({
      query: ({ tenant, id, status, reason }) => ({ url: withTenant(`/admin/questions/${id}/status`, tenant), method: "POST", body: { status, reason } }),
      invalidatesTags: ["AdminQuestions", "Overview", "CompanyQuestions"],
    }),
    /** Family tenants: staff change the "from 14" flag (E) of any question (own, general, family question, suggestion);
     *  status call without a status = flag-only change. */
    adminQuestionMature: b.mutation<{ ok: boolean }, { tenant?: string; id: string; mature: boolean }>({
      query: ({ tenant, id, mature }) => ({ url: withTenant(`/admin/questions/${id}/status`, tenant), method: "POST", body: { mature } }),
      invalidatesTags: ["AdminQuestions", "CompanyQuestions"],
    }),
    /** A player's own question for the staff editor (the player's editor): options with names/photos from the
     *  creator's view, the creator as the correct answer of personal questions. */
    adminEditQuestion: b.query<{ question: Question; options: (QuestionOption & { name?: string; photo?: string | null })[]; image?: string;
      creator: { id: string; name: string; photo: string | null; department: string | null } }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => withTenant(`/admin/questions/${id}/edit`, tenant),
      providesTags: ["AdminQuestions"],
    }),
    /** Staff correct a player's own question in place (texts, free-text answers, wrong persons/departments, image –
     *  imageKey absent = keep, null = remove); status stays. */
    adminUpdateQuestion: b.mutation<{ ok: boolean }, { tenant?: string; id: string; body: {
      textDe: string; textEn: string; answers?: { de: string; en: string }[]; distractors?: { mode: "random" | "pick"; ref?: string }[];
      imageKey?: string | null } }>({
      query: ({ tenant, id, body }) => ({ url: withTenant(`/admin/questions/${id}`, tenant), method: "PUT", body }),
      invalidatesTags: ["AdminQuestions", "MyQuestions"],
    }),
    /** Staff soft-delete a question of the moderation list (status "deleted", restorable for 30 days). */
    adminDeleteQuestion: b.mutation<{ ok: boolean; purgeAt: string }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/questions/${id}`, tenant), method: "DELETE" }),
      invalidatesTags: ["AdminQuestions", "Overview", "MyQuestions", "CompanyQuestions"],
    }),
    adminRestoreQuestion: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/questions/${id}/restore`, tenant), method: "POST" }),
      invalidatesTags: ["AdminQuestions", "Overview", "MyQuestions", "CompanyQuestions"],
    }),
    adminQuestionRetry: b.mutation<{ queued: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/questions/${id}/retry`, tenant), method: "POST" }),
      invalidatesTags: ["AdminQuestions", "Overview"],
    }),
    adminQuestionOverlapCheck: b.mutation<OverlapCheck, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/questions/${id}/overlap-check`, tenant), method: "POST" }),
    }),
    adminAutogen: b.query<{ stats: AutogenStat[]; total: number; templates: { key: string; minTier: number; difficulty: number }[] }, { tenant?: string; template: string; offset: number }>({
      query: ({ tenant, template, offset }) => withTenant(`/admin/autogen?template=${template}&offset=${offset}&limit=25`, tenant),
      providesTags: ["Autogen"],
    }),
    adminAutogenToggle: b.mutation<{ ok: boolean }, { tenant?: string; template: string; subjectId: string; disabled: boolean }>({
      query: ({ tenant, ...body }) => ({ url: withTenant("/admin/autogen/toggle", tenant), method: "POST", body }),
      invalidatesTags: ["Autogen"],
    }),
    adminAutogenOverview: b.query<AutogenOverview, { tenant?: string }>({
      query: ({ tenant }) => withTenant("/admin/autogen/overview", tenant), providesTags: ["Autogen"],
    }),
    adminSpecials: b.query<SpecialsResponse, { tenant?: string }>({
      query: ({ tenant }) => withTenant("/admin/specials", tenant), providesTags: ["Specials"],
    }),
    adminCreateSpecial: b.mutation<{ id: string }, { tenant?: string; body: SpecialInput }>({
      query: ({ tenant, body }) => ({ url: withTenant("/admin/specials", tenant), method: "POST", body }), invalidatesTags: ["Specials"],
    }),
    adminPreviewSpecial: b.mutation<{ valid: boolean; playable?: boolean; error?: string; exampleDe?: string; exampleEn?: string; answer?: string; options?: string[] }, { tenant?: string; body: SpecialInput }>({
      query: ({ tenant, body }) => ({ url: withTenant("/admin/specials/preview", tenant), method: "POST", body }),
    }),
    adminToggleSpecial: b.mutation<{ ok: boolean }, { tenant?: string; id: string; enabled: boolean }>({
      query: ({ tenant, id, enabled }) => ({ url: withTenant(`/admin/specials/${id}`, tenant), method: "PATCH", body: { enabled } }),
      invalidatesTags: ["Specials", "Autogen"],
    }),
    adminDeleteSpecial: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/specials/${id}`, tenant), method: "DELETE" }), invalidatesTags: ["Specials"],
    }),
    adminGenerateSpecials: b.mutation<{ result: string }, { tenant?: string }>({
      query: ({ tenant }) => ({ url: withTenant("/admin/specials/generate", tenant), method: "POST" }), invalidatesTags: ["Specials"],
    }),
    myReferral: b.query<Referral, void>({ query: () => "/me/referral", providesTags: ["Referral"] }),
    myReferrals: b.query<{ referrals: ReferralRow[] }, void>({ query: () => "/me/referrals", providesTags: ["Referral"] }),
    person: b.query<PublicProfile, string>({ query: (id) => `/people/${id}` }),
    setRef: b.mutation<{ ok: boolean }, string>({ query: (code) => ({ url: "/auth/ref", method: "POST", body: { code } }) }),
    adminRunLifecycle: b.mutation<{ deactivated: number; rescored: number; autoDisabled: number }, { tenant?: string }>({
      query: ({ tenant }) => ({ url: withTenant("/admin/lifecycle/run", tenant), method: "POST" }),
      invalidatesTags: ["AdminQuestions", "Autogen", "Overview"],
    }),
    adminAI: b.query<{ scope: string; settings: AISettings; effective?: AISettings; global?: AIGlobalPolicy; providers: AIProviderInfo[] }, { scope: "global" | "tenant"; tenant?: string }>({
      query: ({ scope, tenant }) => withTenant(`/admin/ai?scope=${scope}`, tenant),
      providesTags: ["AI"],
    }),
    adminSaveAI: b.mutation<{ settings: AISettings }, { scope: "global" | "tenant"; tenant?: string; body: unknown }>({
      query: ({ scope, tenant, body }) => ({ url: withTenant(`/admin/ai?scope=${scope}`, tenant), method: "PUT", body }),
      invalidatesTags: ["AI"],
    }),
    adminTestAI: b.mutation<{ ok: boolean; error?: string; visionSupported?: boolean; result?: unknown; raw?: string; model?: string }, { scope: "global" | "tenant"; tenant?: string; kind: "text" | "vision" | "fast" }>({
      query: ({ scope, tenant, kind }) => ({ url: withTenant(`/admin/ai/test?scope=${scope}&kind=${kind}`, tenant), method: "POST" }),
      invalidatesTags: ["AI"],
    }),
    adminInvite: b.mutation<{ link: string; expiresAt: string }, { tenantId: string; email: string; displayName: string; role?: string }>({
      query: ({ tenantId, ...body }) => ({ url: `/admin/tenants/${tenantId}/invites`, method: "POST", body }),
      invalidatesTags: ["Invites", "AdminUsers"],
    }),
    adminInvitations: b.query<{ invitations: Invitation[] }, string>({ query: (id) => `/admin/tenants/${id}/invites`, providesTags: ["Invites"] }),
    ssoInfo: b.query<SSOInfo, { tenant?: string }>({ query: ({ tenant }) => withTenant("/admin/sso/info", tenant), providesTags: ["SSO"] }),
    ssoResolve: b.mutation<{ ok: boolean; tenantId?: string; error?: string }, string>({
      query: (domain) => ({ url: "/admin/sso/resolve", method: "POST", body: { domain } }),
    }),
    ssoSave: b.mutation<{ ok: boolean }, { tenantId: string; entraTenantId: string; graphClientId: string; graphClientSecret?: string; allowSelfSignup: boolean }>({
      query: ({ tenantId, ...body }) => ({ url: `/admin/tenants/${tenantId}/sso`, method: "PUT", body }),
      invalidatesTags: ["SSO", "Tenants"],
    }),
    ssoTest: b.mutation<ConnectionInfo, string>({ query: (id) => ({ url: `/admin/tenants/${id}/sso/test`, method: "POST" }), invalidatesTags: ["SSO", "Tenants"] }),
    importRules: b.query<{ rules: ImportRules; source: "entra" | "demo" }, string>({ query: (id) => `/admin/tenants/${id}/import-rules`, providesTags: ["SSO"] }),
    saveImportRules: b.mutation<{ rules: ImportRules }, { tenantId: string; rules: ImportRules }>({
      query: ({ tenantId, rules }) => ({ url: `/admin/tenants/${tenantId}/import-rules`, method: "PUT", body: rules }),
      invalidatesTags: ["SSO"],
    }),
    importPreview: b.mutation<ImportPreview, { tenantId: string; rules: ImportRules }>({
      query: ({ tenantId, rules }) => ({ url: `/admin/tenants/${tenantId}/import/preview`, method: "POST", body: rules }),
    }),
    importGroups: b.query<{ groups: string[]; error?: string }, { tenantId: string; q: string }>({
      query: ({ tenantId, q }) => `/admin/tenants/${tenantId}/import/groups?q=${encodeURIComponent(q)}`,
      keepUnusedDataFor: 300,
    }),
    importOverride: b.mutation<{ ok: boolean }, { tenantId: string; oid: string; adminOptOut?: boolean; readmit?: boolean }>({
      query: ({ tenantId, ...body }) => ({ url: `/admin/tenants/${tenantId}/import/override`, method: "POST", body }),
      invalidatesTags: ["AdminUsers"],
    }),
  }),
});

export const {
  useSetAdminModeMutation,
  useTenantLoginQuery, useMyAccountsQuery, useSwitchAccountMutation,
  useLazyDirectoryRandomQuery,
  useOwnQuestionQuery, useUpdateQuestionMutation, useDeleteQuestionMutation, useTranslatePreviewMutation, useQuestionOverlapMutation,
  useLocalLoginMutation, useLocalTotpMutation, useInviteQuery, useAcceptInviteMutation, useAdminInviteMutation,
  useAdminInvitationsQuery, useSsoInfoQuery, useSsoResolveMutation, useSsoSaveMutation, useSsoTestMutation,
  useImportRulesQuery, useSaveImportRulesMutation, useImportPreviewMutation, useImportOverrideMutation, useImportGroupsQuery,
  useAuthConfigQuery, useDiscoverMutation, useDevUsersQuery, useDevLoginMutation, useLogoutMutation,
  useMeQuery, useMyKnowledgeQuery, useSettingsQuery, usePutSettingsMutation, useNextQuestionMutation, useShownMutation, useAnswerMutation, useInstanceResultMutation, useSkipMutation,
  useQotdQuery, useQotdStartMutation, useLeaderboardQuery, useDeptLeaderboardQuery, useMyQuestionsQuery,
  useEligibilityQuery, useCreateQuestionMutation, useUploadMutation, useDirectoryUsersQuery, useDirectoryPersonsQuery, useDirectoryDepartmentsQuery,
  useAdminOverviewQuery, useAdminTenantsQuery, useAdminSaveTenantMutation, useAdminSyncTenantMutation,
  useAdminUsersQuery, useAdminPatchUserMutation, useAdminQuestionsQuery, useAdminQuestionQuery,
  useAdminQuestionStatusMutation, useAdminQuestionRetryMutation, useAdminQuestionOverlapCheckMutation, useAdminUpdateQuestionMutation, useAdminEditQuestionQuery, useAdminDeleteQuestionMutation, useAdminRestoreQuestionMutation, useAdminQuestionMatureMutation, useAdminAutogenQuery, useAdminAutogenToggleMutation,
  useAdminRunLifecycleMutation, useAdminAIQuery, useAdminSaveAIMutation, useAdminTestAIMutation,
  useAdminAutogenOverviewQuery, useAdminSpecialsQuery, useAdminCreateSpecialMutation, useAdminPreviewSpecialMutation,
  useAdminToggleSpecialMutation, useAdminDeleteSpecialMutation, useAdminGenerateSpecialsMutation,
  useAdminResetLoginMutation, useMyReferralQuery, useMyReferralsQuery, usePersonQuery, useSetRefMutation,
  useAdminDeleteUserMutation, useAdminRestoreUserMutation, useAdminPurgeUserMutation,
} = api;
