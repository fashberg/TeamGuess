// Endpoints for company questions, manual tenants (email login, profile maintenance, XLSX import) and SMTP.
import { api, withTenant, type AutoOverlap } from "./api";
import { photoForm, type UploadPhoto } from "./photoApi";
import type { AdminUser, Role } from "./types";
import { AUTH_PATHS, type LoginStepResult, type PasswordStrength, type SecurityLevel } from "./authPaths";

/** Answer type of a company question (applies to all 4 answers); "mixed" = legacy (free text + people mixed). */
export type CompanyAnswerType = "person_name" | "person_photo" | "person_title" | "person_code" | "department" | "location" | "image" | "text";
export const COMPANY_ANSWER_TYPES: CompanyAnswerType[] = ["person_name", "person_photo", "person_title", "person_code", "department", "location", "image", "text"];
export const isPersonType = (t: string) => t.startsWith("person_");

/** Stored answer incl. resolved display (index 0 = correct). */
export interface CompanyOption {
  kind: "text" | "user" | "person" | "random" | "department" | "location" | "image"; mode: "fixed" | "random";
  ref?: string; de?: string; en?: string; media?: string;
  name?: string; photo?: string | null; title?: string; code?: string; department?: string; available: boolean;
}
/** Category of the own question a family question converts into. */
export type ConvertCategory = "personal" | "other" | "general";
/** POST /admin/company-questions/{id}/convert?preview=1 – the resulting question (answers: index 0 = correct). */
export interface ConvertPreview {
  category: ConvertCategory; target: "person" | "freetext"; answerType: string; ownerId: string; ownerName: string;
  textDe: string | null; textEn: string | null;
  answers: { kind: "self" | "person" | "random" | "text" | "image"; de?: string; en?: string; personId?: string; photo?: string | null; media?: string; correct: boolean }[];
  subjectPersonId?: string | null; subjectName?: string | null;
  /** non-person answers: the one family person named in the question text */
  suggestedSubject?: { personId: string; name: string; photo?: string | null } | null;
}
export interface CompanyQuestion {
  id: string; category: "company"; target: "freetext" | "person" | "department" | "mixed"; answerType: CompanyAnswerType | "mixed"; sourceLang: "de" | "en";
  textDe: string | null; textEn: string | null; status: CompanyQuestionStatus; statusReason: string | null;
  plays: number; correct: number; skips: number; rankScore: number; lastShownAt: string | null; activatedAt: string | null;
  deactivatedAt: string | null; createdAt: string; accuracy: number; skipRate: number; image?: string; options: CompanyOption[];
  /** Suggested by a player (null = created by admins or account deleted). */
  suggestedBy?: { id: string; name: string | null } | null;
  /** Admin who created it (null for suggestions, generated questions or deleted accounts). */
  createdBy?: { id: string; name: string | null } | null; suggestionStatus?: "pending" | "accepted" | "rejected" | null;
  /** Player suggestion that repeats an automatic question type; moderation thread with the suggester. */
  autoOverlap?: AutoOverlap | null; thread?: { messages: number; unreadFromPlayer?: number; state?: string } | null;
  /** Soft delete ("deleted"): when it was deleted and when it is purged for good (30 days later). */
  deletedAt?: string | null; purgeAt?: string | null;
  /** Family tenants: only shown from 14 ("E" badge); set by the AI check, staff can change it. */
  mature?: boolean;
  /** status "converted": id of the own question it was turned into */
  convertedTo?: string | null;
}
/** converted: staff turned it into an own question (convertedTo = the new question's id) – read-only. */
export type CompanyQuestionStatus = "pending" | "review" | "ai_error" | "active" | "rejected" | "deactivated" | "deleted" | "converted";
/** Status filter of the admin list (moderate = open suggestions or pending/review/ai_error; inactive = deactivated/rejected). */
export type CompanyQuestionFilter = "all" | "moderate" | "active" | "inactive" | "deleted";
export const COMPANY_QUESTION_FILTERS: CompanyQuestionFilter[] = ["all", "moderate", "active", "inactive", "deleted"];
export type CompanyQuestionSort = "status" | "created" | "creator" | "type" | "plays" | "accuracy" | "skips";
export const COMPANY_QUESTION_SORTS: CompanyQuestionSort[] = ["status", "created", "creator", "type", "plays", "accuracy", "skips"];
/** Default direction per sort when none is given (status: fixed group order, the direction is ignored). */
export const companySortDefaultDir = (s: CompanyQuestionSort): "asc" | "desc" => (s === "creator" || s === "type" ? "asc" : "desc");
export const COMPANY_QUESTIONS_PAGE = 25;
export interface CompanyQuestionsArgs {
  tenant?: string; status?: CompanyQuestionFilter; q?: string; sort?: CompanyQuestionSort; dir?: "asc" | "desc"; offset?: number; limit?: number;
}
export interface CompanyQuestionsPage {
  questions: CompanyQuestion[]; total: number; counts: Record<CompanyQuestionFilter, number>;
}
export interface SuggestionSummary {
  submitted: number; accepted: number; pending: number; rejected: number; points: number;
  /** Family tenants: the person's own suggestions (my-questions page, "family questions" group; editable). */
  questions?: CompanyQuestion[];
}
/** Answer in the editor: fixed (value matching the answer type) or random (not for image/text, never the correct one). */
export interface CompanyAnswerInput { mode: "fixed" | "random"; ref?: string; de?: string; en?: string; location?: string; media?: string }
export interface CompanyInput {
  lang: "de" | "en"; text: string; imageKey: string | null; answerType: CompanyAnswerType; answers: CompanyAnswerInput[]; correctIndex: number;
  /** suggestions: the suggester confirmed a soft auto-question overlap warning */ confirmOverlap?: boolean;
}
export interface CompanyEditorOptions {
  departments: { id: string; name: string; people: number }[]; locations: { name: string; people: number }[];
  shortcodes: boolean; answerTypes: CompanyAnswerType[];
  /** The tenant's single question language ("" / missing = both: language choice + optional translations). */
  questionLang?: "" | "de" | "en";
}
export interface CompanyPerson { id: string; name: string; photo: string | null; title?: string; code?: string; department?: string }

export interface EmailStartResult { ok: boolean; expiresIn: number; codeLength: number }
export interface EmailVerifyResult {
  setup: string; email: string; tenant: string; hasPassword: boolean; totpRequired: boolean; passwordMinLength: number;
  /** Sign-in levels: "play now" without a password is allowed (missing → allowed unless TOTP is required). */
  playAvailable?: boolean;
}
/** Session set ({ok:true}) or admin TOTP setup (challenge). */
export type LoginResult = LoginStepResult;

export interface ProfileData {
  email: string; givenName: string; surname: string; jobTitle: string; department: string; location: string;
  hireDate: string | null; managerId: string | null; managerName: string | null; managerEmail: string | null; photo: string | null; complete: boolean;
}
export interface ProfileInput {
  givenName: string; surname: string; jobTitle: string; department: string; location: string; hireDate: string;
  managerId?: string; managerEmail?: string; email?: string;
}
/** Admin: add a person (manual tenants) – profile fields plus role and optional invitation. */
export interface NewPersonInput extends Partial<ProfileInput> {
  role: Role; invite: boolean; lang: string; email?: string;
  /** copyLink: return the personal invitation link instead of mailing it. */
  copyLink?: boolean;
  /** Family tenants: link the login to this existing family person (no new person; email required). */
  familyPersonId?: string;
  /** Family tenants, new person: gender + first relation ("the new person is <kind> of otherId"). */
  familyGender?: "m" | "f" | "x";
  familyRelation?: { kind: string; otherId: string; married?: boolean; status?: string; half?: boolean; force?: boolean };
}
/** inviteError: smtp_not_configured | mail_failed | rate_limited; loginUrl: tenant login (only with email) to share. */
export interface InviteResult { invited: boolean; inviteError?: string; loginUrl?: string;
  /** copyLink: the personal invitation link (14 days, once); warnings: family relation warnings */
  link?: string; warnings?: string[] }
export interface Security {
  hasPassword: boolean; totpEnabled: boolean; totpRequired: boolean; authMode: "entra" | "manual";
  /** account may register passkeys (local sign-in possible) */
  passkeys?: boolean;
  /** Sign-in levels (missing on older backends → derived in the UI). */
  level?: SecurityLevel; passwordStrength?: PasswordStrength | null; passkeyCount?: number; totp?: boolean;
  /** Session: "email" (email-only, 7 days absolute), "long" or "standard" (admins); absolute end of email-only sessions. */
  sessionLevel?: string; sessionExpiresAt?: string | null; passwordMinLength?: number;
  /** Email-only session older than 10 minutes: first password / new passkey need an email code first (/me/reauth/*). */
  reauthRequired?: boolean;
  /** Self-service account deletion: "" = allowed, otherwise why it is refused (sso, last_admin, super_admin, demo, guest, not_available). */
  accountDeletion?: string;
  /** SSO company tenant, non-admin: credentials are managed by the identity provider – no password, passkeys or TOTP. */
  ssoManaged?: boolean;
}

export interface ImportRow { row: number; email: string; displayName: string; status: "new" | "updated" | "unchanged" | "error" | "skipped_plan" | "deleted"; errors?: string[]; warnings?: string[] }
export interface ImportResult {
  dryRun: boolean; deactivateMissing: boolean; rows: ImportRow[];
  summary: { rows: number; valid: number; errors: number; warnings: number; created: number; updated: number; unchanged: number; deactivated: number;
    /** New people not created because the plan's object limit is reached. */
    skippedPlan?: number };
}

export interface SmtpSettings { enabled: boolean; host: string; port: number; user: string; from: string; tls: "starttls" | "tls" | "none"; hasPassword: boolean }

const form = (file: Blob, name = "photo.jpg") => {
  const body = new FormData();
  body.append("file", file, name);
  return body;
};

export const manualApi = api.injectEndpoints({
  endpoints: (b) => ({
    // Company questions (admin)
    // paged admin list with status filter, full-text search and sorting
    companyQuestions: b.query<CompanyQuestionsPage, CompanyQuestionsArgs>({
      query: ({ tenant, status, q, sort, dir, offset, limit }) => {
        const qs = new URLSearchParams();
        if (status && status !== "all") qs.set("status", status);
        if (q?.trim()) qs.set("q", q.trim());
        if (sort) qs.set("sort", sort);
        if (dir) qs.set("dir", dir);
        qs.set("offset", String(offset ?? 0));
        qs.set("limit", String(limit ?? COMPANY_QUESTIONS_PAGE));
        return withTenant(`/admin/company-questions?${qs}`, tenant);
      },
      providesTags: ["CompanyQuestions"],
    }),
    // single question (any status, incl. deleted) – e.g. for the editor opened from a report
    companyQuestion: b.query<{ question: CompanyQuestion }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => withTenant(`/admin/company-questions/${id}`, tenant), providesTags: ["CompanyQuestions"],
    }),
    createCompanyQuestion: b.mutation<{ id: string; status: string }, { tenant?: string; body: CompanyInput }>({
      query: ({ tenant, body }) => ({ url: withTenant("/admin/company-questions", tenant), method: "POST", body }),
      invalidatesTags: ["CompanyQuestions", "AdminQuestions"],
    }),
    updateCompanyQuestion: b.mutation<{ ok: boolean; retranslate: boolean }, { tenant?: string; id: string; body: CompanyInput }>({
      query: ({ tenant, id, body }) => ({ url: withTenant(`/admin/company-questions/${id}`, tenant), method: "PUT", body }),
      invalidatesTags: ["CompanyQuestions", "AdminQuestions", "Overview"],
    }),
    toggleCompanyQuestion: b.mutation<{ ok: boolean }, { tenant?: string; id: string; active: boolean }>({
      query: ({ tenant, id, active }) => ({ url: withTenant(`/admin/company-questions/${id}`, tenant), method: "PATCH", body: { active } }),
      invalidatesTags: ["CompanyQuestions", "AdminQuestions", "Overview"],
    }),
    /** Soft delete: restorable for 30 days, then purged automatically. */
    deleteCompanyQuestion: b.mutation<{ ok: boolean; purgeAt?: string }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/company-questions/${id}`, tenant), method: "DELETE" }),
      invalidatesTags: ["CompanyQuestions", "AdminQuestions", "Overview"],
    }),
    /** Restore a soft-deleted question (comes back inactive). */
    restoreCompanyQuestion: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/company-questions/${id}/restore`, tenant), method: "POST" }),
      invalidatesTags: ["CompanyQuestions", "AdminQuestions", "Overview"],
    }),
    /** Delete a soft-deleted question for good (409 not_deleted otherwise). */
    purgeCompanyQuestion: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/company-questions/${id}/purge`, tenant), method: "POST" }),
      invalidatesTags: ["CompanyQuestions", "AdminQuestions", "Overview"],
    }),

    /** Family staff: turn a family question (suggestion) into an own question of the suggester (else the staff member),
     *  keeping its answers and the correct one: person answers → personal / "about someone else" with the correct person;
     *  other answers → "about someone else" as a question about subjectPersonId (optional), else general. No credits. */
    convertCompanyQuestion: b.mutation<{ questionId: string; category: ConvertCategory; subjectName?: string }, { tenant?: string; id: string; subjectPersonId?: string | null }>({
      query: ({ tenant, id, subjectPersonId }) => ({ url: withTenant(`/admin/company-questions/${id}/convert`, tenant), method: "POST", body: subjectPersonId ? { subjectPersonId } : {} }),
      invalidatesTags: ["CompanyQuestions", "AdminQuestions", "Overview", "CompanySuggestions"],
    }),
    /** The same conversion as a preview – nothing is written. */
    previewConvertCompanyQuestion: b.mutation<ConvertPreview, { tenant?: string; id: string; subjectPersonId?: string | null }>({
      query: ({ tenant, id, subjectPersonId }) => ({ url: withTenant(`/admin/company-questions/${id}/convert?preview=1`, tenant), method: "POST", body: subjectPersonId ? { subjectPersonId } : {} }),
    }),
    approveCompanySuggestion: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/company-questions/${id}`, tenant), method: "PATCH", body: { active: true } }),
      invalidatesTags: ["CompanyQuestions", "AdminQuestions", "Overview"],
    }),
    // every rejection needs a reason (400 reason_required); it reaches the suggester as a message
    rejectCompanySuggestion: b.mutation<{ ok: boolean }, { tenant?: string; id: string; reason: string }>({
      query: ({ tenant, id, reason }) => ({ url: withTenant(`/admin/questions/${id}/status`, tenant), method: "POST", body: { status: "rejected", reason } }),
      invalidatesTags: ["CompanyQuestions", "AdminQuestions", "Overview"],
    }),

    // Editor: option lists and person search (suggest = player variant without admin rights)
    companyEditorOptions: b.query<CompanyEditorOptions, { tenant?: string; suggest?: boolean }>({
      query: ({ tenant, suggest }) => (suggest ? "/company-questions/options" : withTenant("/admin/company-questions/options", tenant)),
      providesTags: ["Tenants"], // carries tenant settings (question language, short codes) → refetch after saving the tenant
    }),
    companyPeople: b.query<{ people: CompanyPerson[] }, { tenant?: string; suggest?: boolean; q: string; answerType: CompanyAnswerType }>({
      query: ({ tenant, suggest, q, answerType }) => {
        const qs = `q=${encodeURIComponent(q)}&answerType=${answerType}`;
        return suggest ? `/company-questions/people?${qs}` : withTenant(`/admin/company-questions/people?${qs}`, tenant);
      },
    }),
    // Suggest company questions (players)
    suggestCompanyQuestion: b.mutation<{ id: string; status: string }, CompanyInput>({
      query: (body) => ({ url: "/company-questions/suggest", method: "POST", body }),
      invalidatesTags: ["CompanySuggestions", "Me"], // Me: AI quota
    }),
    myCompanySuggestions: b.query<SuggestionSummary, void>({ query: () => "/company-questions/mine", providesTags: ["CompanySuggestions"] }),
    /** Edit an own suggestion (also accepted ones) – re-checked by the AI, the new status comes back. */
    updateMyCompanySuggestion: b.mutation<{ id: string; status: string }, { id: string; body: CompanyInput }>({
      query: ({ id, body }) => ({ url: `/company-questions/mine/${id}`, method: "PUT", body }),
      invalidatesTags: ["CompanySuggestions", "Me"],
    }),

    // Manual login (public)
    emailStart: b.mutation<EmailStartResult, { tenant: string; email: string; lang: string }>({
      query: (body) => ({ url: "/auth/email/start", method: "POST", body }),
    }),
    emailVerify: b.mutation<EmailVerifyResult, { tenant: string; email: string; pin: string } | { token: string }>({
      query: (body) => ({ url: "/auth/email/verify", method: "POST", body }),
    }),
    /** Set a password ({setup, password, code?}) or continue without one ({setup, mode: "play"} → email-only session). */
    emailPassword: b.mutation<LoginResult, { setup: string; password: string; code?: string } | { setup: string; mode: "play" }>({
      query: (body) => ({ url: AUTH_PATHS.emailPassword, method: "POST", body }),
    }),

    // Own profile / security
    myProfile: b.query<{ profile: ProfileData; editable: boolean; photoUpload: boolean }, void>({ query: () => "/me/profile", providesTags: ["Profile"] }),
    profileOptions: b.query<{ departments: string[]; jobTitles: string[]; locations: string[]; departmentSeparator?: string }, { tenant?: string } | void>({
      // Admin editing (arg set): option lists of the managed tenant (?tenant=), otherwise of one's own
      query: (arg) => (arg ? withTenant("/admin/profile-options", arg.tenant) : "/me/profile/options"),
    }),
    putMyProfile: b.mutation<{ profile: ProfileData }, ProfileInput>({
      query: (body) => ({ url: "/me/profile", method: "PUT", body }), invalidatesTags: ["Profile", "Me"],
    }),
    putMyPhoto: b.mutation<{ photo: string }, UploadPhoto>({
      query: (photo) => ({ url: "/me/photo", method: "POST", body: photoForm(photo) }), invalidatesTags: ["Profile", "Me"],
    }),
    deleteMyPhoto: b.mutation<{ photo: null }, void>({
      query: () => ({ url: "/me/photo", method: "DELETE" }), invalidatesTags: ["Profile", "Me"],
    }),
    mySecurity: b.query<Security, void>({ query: () => AUTH_PATHS.mySecurity, providesTags: ["Security"] }),
    totpSetup: b.mutation<{ secret: string; otpauth: string; qr: string }, void>({ query: () => ({ url: "/me/totp/setup", method: "POST" }) }),
    totpEnable: b.mutation<{ ok: boolean }, string>({
      query: (code) => ({ url: "/me/totp/enable", method: "POST", body: { code } }), invalidatesTags: ["Security"],
    }),
    totpDisable: b.mutation<{ ok: boolean }, string>({
      query: (code) => ({ url: "/me/totp/disable", method: "POST", body: { code } }), invalidatesTags: ["Security"],
    }),
    // own password: setMyPassword (authApi.ts)

    // Admin: user profiles (manual tenants)
    adminUserProfile: b.query<{ profile: ProfileData }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => withTenant(`/admin/users/${id}/profile`, tenant), providesTags: ["Profile"],
    }),
    adminPutUserProfile: b.mutation<{ profile: ProfileData }, { tenant?: string; id: string; body: ProfileInput }>({
      query: ({ tenant, id, body }) => ({ url: withTenant(`/admin/users/${id}/profile`, tenant), method: "PUT", body }),
      invalidatesTags: ["Profile", "AdminUsers"],
    }),
    adminPutUserPhoto: b.mutation<{ photo: string }, { tenant?: string; id: string; photo: UploadPhoto }>({
      query: ({ tenant, id, photo }) => ({ url: withTenant(`/admin/users/${id}/photo`, tenant), method: "POST", body: photoForm(photo) }),
      invalidatesTags: ["Profile", "AdminUsers"],
    }),
    adminDeleteUserPhoto: b.mutation<{ photo: null }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/users/${id}/photo`, tenant), method: "DELETE" }),
      invalidatesTags: ["Profile", "AdminUsers"],
    }),
    adminCreateUser: b.mutation<InviteResult & { user: AdminUser }, { tenant?: string; body: NewPersonInput }>({
      query: ({ tenant, body }) => ({ url: withTenant("/admin/users", tenant), method: "POST", body }),
      invalidatesTags: ["AdminUsers", "Tenants", "Overview"],
    }),
    adminInviteUser: b.mutation<InviteResult & { email: string }, { tenant?: string; id: string; lang: string }>({
      query: ({ tenant, id, lang }) => ({ url: withTenant(`/admin/users/${id}/invite`, tenant), method: "POST", body: { lang } }),
    }),
    adminSendReset: b.mutation<{ sent: boolean; email: string; expiresIn: number }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/users/${id}/send-reset`, tenant), method: "POST" }),
    }),

    // Admin: XLSX import
    importXlsx: b.mutation<ImportResult, { tenant?: string; file: File; dryRun: boolean; deactivateMissing: boolean }>({
      query: ({ tenant, file, dryRun, deactivateMissing }) => {
        const qs = [dryRun && "dryRun=1", deactivateMissing && "deactivateMissing=1"].filter(Boolean).join("&");
        return { url: withTenant(`/admin/import/xlsx${qs ? `?${qs}` : ""}`, tenant), method: "POST", body: form(file, file.name) };
      },
      invalidatesTags: (_r, _e, arg) => (arg.dryRun ? [] : ["AdminUsers", "Tenants", "Overview"]),
    }),

    // Super-Admin: SMTP
    smtp: b.query<{ settings: SmtpSettings; source: "db" | "env" | "none" }, void>({ query: () => "/admin/smtp", providesTags: ["Smtp"] }),
    saveSmtp: b.mutation<{ settings: SmtpSettings }, Omit<SmtpSettings, "hasPassword"> & { password?: string }>({
      query: (body) => ({ url: "/admin/smtp", method: "PUT", body }), invalidatesTags: ["Smtp"],
    }),
    testSmtp: b.mutation<{ ok: boolean; error?: string }, { to?: string }>({
      query: (body) => ({ url: "/admin/smtp/test", method: "POST", body }),
    }),
  }),
});

export const {
  useCompanyQuestionsQuery, useCreateCompanyQuestionMutation, useUpdateCompanyQuestionMutation, useToggleCompanyQuestionMutation,
  useDeleteCompanyQuestionMutation, useRestoreCompanyQuestionMutation, usePurgeCompanyQuestionMutation, useCompanyQuestionQuery,
  useApproveCompanySuggestionMutation, useRejectCompanySuggestionMutation,
  useConvertCompanyQuestionMutation, usePreviewConvertCompanyQuestionMutation, useSuggestCompanyQuestionMutation, useMyCompanySuggestionsQuery, useUpdateMyCompanySuggestionMutation, useCompanyEditorOptionsQuery, useCompanyPeopleQuery, useEmailStartMutation, useEmailVerifyMutation, useEmailPasswordMutation,
  useMyProfileQuery, useProfileOptionsQuery, usePutMyProfileMutation, usePutMyPhotoMutation, useDeleteMyPhotoMutation,
  useMySecurityQuery, useTotpSetupMutation, useTotpEnableMutation, useTotpDisableMutation,
  useAdminUserProfileQuery, useAdminPutUserProfileMutation, useAdminPutUserPhotoMutation, useAdminDeleteUserPhotoMutation,
  useAdminSendResetMutation, useAdminCreateUserMutation, useAdminInviteUserMutation, useImportXlsxMutation, useSmtpQuery, useSaveSmtpMutation, useTestSmtpMutation,
} = manualApi;
