// Family edition: persons, relations, to-dos, tree (§8.1 of the family design). Extends the API slice.
// All endpoints answer 403 "edition" on company tenants; callers only use them when useEdition() === "family".
import { api, withTenant } from "./api";
import { photoForm, type UploadPhoto } from "./photoApi";
import type {
  FamilyKinship, FamilyNotRecorded, FamilyNotRecordedAspect, FamilyOptions, FamilyPerson, FamilyPersonDetail, FamilyPersonRow, FamilyPrivateField, FamilyRelation, FamilyRelationUi, FamilySees, FamilySuggestion, FamilyTodo, FamilyTree, FamilyVisibility,
} from "./types";

/** Editable person fields (POST/PUT body). */
export interface FamilyPersonInput {
  kind?: "person" | "pet"; givenName: string; middleName?: string; showMiddleName?: boolean; surname?: string; maidenName?: string;
  nickname?: string; showNickname?: boolean; gender?: "m" | "f" | "x";
  residence?: string; birthDate?: string | null; deathDate?: string | null; profession?: string; species?: string;
  privateFields?: FamilyPrivateField[]; excluded?: boolean;
  /** Confirm a gender prefilled from the photo unchanged (PUT only). */
  confirmGender?: boolean;
}
/** First relation of a new person (required for players): "<new person> is <kind> of <otherId>". */
export interface FamilyRelationInput {
  kind: FamilyRelationUi; personId: string; otherId: string; married?: boolean; status?: "current" | "former";
  civilDate?: string | null; churchDate?: string | null; half?: boolean; force?: boolean;
}
/** "Bist du …?" candidate (private fields already removed by the server). */
export interface FamilyClaimCandidate {
  id: string; displayName: string; givenName: string; surname: string; photo: string | null; birthYear: number | null;
  residence: string; hint: string; hasLogin: boolean; exact: boolean;
}
/** Write results carry the booked contribution points (0 + reason "already_rewarded"/"daily_cap" when nothing was paid). */
export interface FamilyWriteResult { points?: number; reason?: string; warnings?: string[] }
/** Soft-deleted family person (admin list). */
export interface DeletedFamilyPerson {
  id: string; name: string; kind: "person" | "pet"; photo: string | null; birthDate: string | null; hasLogin: boolean;
  deletedAt: string; purgeAt: string; deletedBy: string | null;
}
/** Admin panel: tenant-scoped admin routes /api/admin/family/… (?tenant= for platform admins); players: /api/family/…. */
/** Relative the caller may invite by email (GET /family/invitable); relation = label relative to the caller. */
export interface FamilyInvitable {
  personId: string; name: string; photo: string | null; relation: FamilyKinship | string;
  /** Pending invitation (ISO time); a new invitation replaces it. */
  invitedAt?: string | null;
}
export interface FamScope { tenant?: string; admin?: boolean }
const fam$ = (path: string, a?: FamScope) => withTenant(`${a?.admin ? "/admin/family" : "/family"}${path}`, a?.tenant);
/** UI kind → API vocabulary (snake case for the "former" partner kinds). */
export const apiKind = (k: FamilyRelationUi) => (k === "wasMarried" ? "was_married" : k === "wasPartner" ? "was_partner" : k);

/** Today's anniversaries of the family (GET /family/today; home page card). */
export interface FamilyTodayPerson { id: string; name: string; photo?: string | null; gender?: "m" | "f" | "x" }
export interface FamilyTodayEvent {
  kind: "birthday" | "wedding" | "death"; persons: FamilyTodayPerson[];
  /** Age / years married / years since death (0 or missing when unknown). */
  years?: number | null;
  /** The logged-in user is one of the persons (own birthday / own wedding anniversary). */
  self?: boolean;
  /** Death day with known birth date: age at death and the age they would be today. */
  ageAtDeath?: number; ageToday?: number;
}
export interface FamilyToday { date: string; events: FamilyTodayEvent[] }

/** Person that can't take part in the chosen relation (same rules as POST /relations); soft = plausibility only (admins may force). */
export interface FamilyBlockedCandidate { id: string; code: string; soft: boolean }
/** Relation candidates: of = "candidate is <kind> of <of>"; subject = "<subject> is <kind> of candidate" ("new" = person being created). */
export interface FamilyCandidatesArgs extends FamScope { kind: FamilyRelationUi; of?: string; subject?: string; gender?: "m" | "f" | "x"; half?: boolean }

const fam = api.enhanceEndpoints({ addTagTypes: ["Family", "FamilyTodos", "FamilyInvitable"] });
const TAGS = ["Family", "FamilyTodos", "FamilyInvitable", "Me", "Leaderboard"] as const;

export const familyApi = fam.injectEndpoints({
  endpoints: (b) => ({
    familyPersons: b.query<{ persons: FamilyPersonRow[] }, (FamScope & { q?: string; withoutLogin?: boolean; kind?: "person" | "pet" }) | void>({
      query: (a) => {
        const p = new URLSearchParams();
        if (a?.q) p.set("q", a.q);
        if (a?.withoutLogin) p.set("withoutLogin", "true");
        if (a?.kind) p.set("kind", a.kind);
        return fam$(`/persons${p.size ? `?${p}` : ""}`, a ?? undefined);
      },
      providesTags: ["Family"],
    }),
    familyPerson: b.query<FamilyPersonDetail, FamScope & { id: string; lang?: string }>({
      query: ({ id, lang, ...a }) => fam$(`/persons/${id}${lang ? `?lang=${lang}` : ""}`, a), providesTags: ["Family"],
    }),
    createFamilyPerson: b.mutation<{ person: FamilyPerson; relation?: FamilyRelation } & FamilyWriteResult,
      FamScope & { body: FamilyPersonInput & { relation?: Omit<FamilyRelationInput, "personId" | "kind"> & { kind: string; personId?: string }; self?: boolean; force?: boolean } }>({
      query: ({ body, ...a }) => ({ url: fam$("/persons", a), method: "POST", body }),
      invalidatesTags: [...TAGS],
    }),
    updateFamilyPerson: b.mutation<{ person: FamilyPerson }, FamScope & { id: string; body: Partial<FamilyPersonInput> }>({
      query: ({ id, body, ...a }) => ({ url: fam$(`/persons/${id}`, a), method: "PUT", body }),
      invalidatesTags: [...TAGS],
    }),
    /** Soft delete (person + relations hidden; admins restore within 30 days, then purged automatically). */
    deleteFamilyPerson: b.mutation<{ deleted: boolean; purgeAt?: string }, FamScope & { id: string }>({
      query: ({ id, ...a }) => ({ url: fam$(`/persons/${id}`, a), method: "DELETE" }), invalidatesTags: [...TAGS, "AdminUsers"],
    }),
    /** Admin: soft-deleted persons ("Deleted persons" in Admin → Family). */
    deletedFamilyPersons: b.query<{ persons: DeletedFamilyPerson[]; retentionDays: number }, { tenant?: string }>({
      query: ({ tenant }) => fam$("/deleted", { tenant, admin: true }), providesTags: ["Family"],
    }),
    restoreFamilyPerson: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: fam$(`/persons/${id}/restore`, { tenant, admin: true }), method: "POST" }),
      invalidatesTags: [...TAGS, "AdminUsers"],
    }),
    purgeFamilyPerson: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: fam$(`/persons/${id}/purge`, { tenant, admin: true }), method: "POST", body: { confirm: true } }),
      invalidatesTags: [...TAGS, "AdminUsers"],
    }),
    putFamilyPhoto: b.mutation<{ person: FamilyPerson }, FamScope & { id: string; photo: UploadPhoto }>({
      query: ({ id, photo, ...a }) => ({ url: fam$(`/persons/${id}/photo`, a), method: "PUT", body: photoForm(photo) }),
      invalidatesTags: [...TAGS],
    }),
    deleteFamilyPhoto: b.mutation<{ ok: boolean }, FamScope & { id: string }>({
      query: ({ id, ...a }) => ({ url: fam$(`/persons/${id}/photo`, a), method: "DELETE" }), invalidatesTags: [...TAGS],
    }),
    confirmFamilyPerson: b.mutation<{ ok: boolean }, string>({
      query: (id) => ({ url: `/family/persons/${id}/confirm`, method: "POST" }), invalidatesTags: [...TAGS],
    }),
    /** "Who are you?": link the current login to an existing person without login. */
    /** "Bist du …?": claimable persons matching the entered name (max 3; rate-limited server-side). */
    familyClaimCandidates: b.query<{ candidates: FamilyClaimCandidate[] }, { given: string; surname: string; lang?: string }>({
      query: ({ given, surname, lang }) => `/family/claim-candidates?${new URLSearchParams({ given, surname, ...(lang ? { lang } : {}) })}`,
      keepUnusedDataFor: 600,
    }),
    claimFamilyPerson: b.mutation<{ person?: FamilyPerson; merged?: boolean }, string>({
      query: (id) => ({ url: `/family/persons/${id}/claim`, method: "POST" }), invalidatesTags: [...TAGS],
    }),
    linkFamilyPerson: b.mutation<{ ok: boolean; userId?: string; link?: string }, { tenant?: string; id: string; userId?: string; email?: string }>({
      query: ({ tenant, id, ...body }) => ({ url: fam$(`/persons/${id}/link`, { tenant, admin: true }), method: "POST", body }),
      invalidatesTags: [...TAGS, "AdminUsers"],
    }),
    mergeFamilyPerson: b.mutation<{ ok: boolean }, { tenant?: string; id: string; into: string }>({
      query: ({ tenant, id, into }) => ({ url: fam$(`/persons/${id}/merge`, { tenant, admin: true }), method: "POST", body: { into } }),
      invalidatesTags: [...TAGS],
    }),
    createFamilyRelation: b.mutation<{ relation: FamilyRelation } & FamilyWriteResult, FamilyRelationInput & FamScope>({
      query: ({ tenant, admin, kind, ...body }) => ({ url: fam$("/relations", { tenant, admin }), method: "POST", body: { ...body, kind: apiKind(kind) } }),
      invalidatesTags: [...TAGS],
    }),
    updateFamilyRelation: b.mutation<{ relation: FamilyRelation; warnings?: string[] }, FamScope & { id: string; body: Partial<Pick<FamilyRelation, "status" | "married" | "civilDate" | "churchDate" | "noCivil" | "noChurch" | "half">> & { kind?: string; personId?: string; otherId?: string; force?: boolean; witnesses?: string[] } }>({
      query: ({ id, body, ...a }) => ({ url: fam$(`/relations/${id}`, a), method: "PUT", body }), invalidatesTags: [...TAGS],
    }),
    deleteFamilyRelation: b.mutation<{ deleted: boolean }, string | (FamScope & { id: string })>({
      query: (x) => { const { id, ...a } = typeof x === "string" ? { id: x } : x; return { url: fam$(`/relations/${id}`, a), method: "DELETE" }; },
      invalidatesTags: [...TAGS],
    }),
    confirmFamilyRelation: b.mutation<{ ok: boolean }, string>({
      query: (id) => ({ url: `/family/relations/${id}/confirm`, method: "POST" }), invalidatesTags: [...TAGS],
    }),
    disputeFamilyRelation: b.mutation<{ ok: boolean }, string>({
      query: (id) => ({ url: `/family/relations/${id}/dispute`, method: "POST" }), invalidatesTags: [...TAGS],
    }),
    /** "Diese Beziehung nicht erfassen": the aspect is not part of the game (to-do disappears for everyone). */
    setFamilyNotRecorded: b.mutation<{ notRecorded: FamilyNotRecorded[] }, { id: string; aspect: FamilyNotRecordedAspect }>({
      query: ({ id, aspect }) => ({ url: `/family/persons/${id}/not-recorded`, method: "POST", body: { aspect } }), invalidatesTags: [...TAGS],
    }),
    deleteFamilyNotRecorded: b.mutation<{ notRecorded: FamilyNotRecorded[] }, { id: string; aspect: FamilyNotRecordedAspect }>({
      query: ({ id, aspect }) => ({ url: `/family/persons/${id}/not-recorded/${aspect}`, method: "DELETE" }), invalidatesTags: [...TAGS],
    }),
    /** "Ja, das sind alle": snapshot of the shown children (409 "changed" when the children changed meanwhile); points once per person. */
    setFamilyComplete: b.mutation<FamilyWriteResult, { id: string; aspect: "children"; childIds: string[] }>({
      query: ({ id, ...body }) => ({ url: `/family/persons/${id}/complete`, method: "PUT", body }), invalidatesTags: [...TAGS],
    }),
    deleteFamilyComplete: b.mutation<void, { id: string; aspect: "children" }>({
      query: ({ id, aspect }) => ({ url: `/family/persons/${id}/complete?aspect=${aspect}`, method: "DELETE" }), invalidatesTags: [...TAGS],
    }),
    familyRelationCandidates: b.query<{ blocked: FamilyBlockedCandidate[] }, FamilyCandidatesArgs>({
      query: ({ kind, of, subject, gender, half, ...a }) => {
        const p = new URLSearchParams({ kind: apiKind(kind) });
        if (of) p.set("of", of);
        if (subject) p.set("subject", subject);
        if (gender) p.set("gender", gender);
        if (half) p.set("half", "true");
        return fam$(`/relation-candidates?${p}`, a);
      },
      providesTags: ["Family"],
    }),
    /** Confirm that the login which claimed this person ("Bist du …?") really is them (visibility filter, confirmClaims). */
    confirmFamilyClaim: b.mutation<{ ok: boolean }, string>({
      query: (id) => ({ url: `/family/persons/${id}/confirm-claim`, method: "POST" }), invalidatesTags: [...TAGS],
    }),
    familyTodos: b.query<{ count: number; items: FamilyTodo[] }, void>({ query: () => "/family/todos", providesTags: ["FamilyTodos"] }),
    /** "Später": the to-do moves to the back of the viewer's (rotating) list for a few days. */
    skipFamilyTodo: b.mutation<{ ok: boolean }, string>({
      query: (key) => ({ url: "/family/todos/skip", method: "POST", body: { key } }), invalidatesTags: ["FamilyTodos"],
    }),
    familyOptions: b.query<FamilyOptions, { tenant?: string } | void>({
      query: () => "/family/options", providesTags: ["Family"], // own tenant (no admin variant)
    }),
    /** root: layout root (default: own person); ref: adds node.rel = kinship relative to that person (tree selection);
     *  radius: the viewer's range for this request only (visibility filter; the saved setting stays). */
    familyTree: b.query<FamilyTree, string | void | { root?: string; ref?: string; radius?: number }>({
      query: (arg) => {
        const { root, ref, radius } = typeof arg === "string" ? { root: arg, ref: undefined, radius: undefined } : arg ?? {};
        const q = new URLSearchParams();
        if (root) q.set("root", root);
        if (ref) q.set("ref", ref);
        if (radius) q.set("radius", String(radius));
        const qs = q.toString();
        return `/family/tree${qs ? `?${qs}` : ""}`;
      },
      providesTags: ["Family"],
    }),
    /** "Stimmt?" relation guesses around a person (missing second parent …); refetched after every family change. */
    familySuggestions: b.query<{ suggestions: FamilySuggestion[] }, string>({
      query: (id) => `/family/persons/${id}/suggestions`, providesTags: ["Family"],
    }),
    /** "Stimmt nicht"/"Falsch": the guess is not offered again (until a relation between the two is added); +25 once. */
    rejectFamilySuggestion: b.mutation<FamilyWriteResult & { rejected: boolean }, { subject: string; kind: string; personId: string; otherId: string }>({
      query: ({ subject, ...body }) => ({ url: `/family/persons/${subject}/suggestions/reject`, method: "POST", body }), invalidatesTags: [...TAGS],
    }),
    /** Missing gender (to-dos): {gender} sets it, {none} = "Nichts davon" (+25 once). */
    genderAnswer: b.mutation<FamilyWriteResult & { ok: boolean }, { id: string; gender?: "m" | "f"; none?: boolean }>({
      query: ({ id, ...body }) => ({ url: `/family/persons/${id}/gender-answer`, method: "POST", body }), invalidatesTags: [...TAGS],
    }),
    /** Residence guess (to-dos): {value} sets the residence, {reject} stores "Stimmt nicht" / "Nichts davon" (+25 each). */
    residenceGuess: b.mutation<FamilyWriteResult & { ok: boolean }, { id: string; value?: string; reject?: string[] }>({
      query: ({ id, ...body }) => ({ url: `/family/persons/${id}/residence-guess`, method: "POST", body }), invalidatesTags: [...TAGS],
    }),
    /** "Stimmt (so)": creates the suggested relation (+25). */
    acceptFamilySuggestion: b.mutation<FamilyWriteResult & { relations: FamilyRelation[] }, { subject: string; kind: string; personId: string; otherId: string }>({
      query: ({ subject, ...body }) => ({ url: `/family/persons/${subject}/suggestions/accept`, method: "POST", body }), invalidatesTags: [...TAGS],
    }),
    /** Today's birthdays, wedding anniversaries and death days of the visible family. */
    familyToday: b.query<FamilyToday, void>({ query: () => "/family/today", providesTags: ["Family"] }),
    /** "Wen meiner Kontakte sieht …?": which persons of the viewer's maximum range player id sees (visibility filter on). */
    familySees: b.query<FamilySees, string>({ query: (id) => `/family/persons/${id}/sees`, providesTags: ["Family"] }),
    /** Admins: visibility filter test for one person; radius 1..10. */
    familyVisibility: b.query<FamilyVisibility, FamScope & { id: string; radius: number; metric: "kinship" | "hops" }>({
      query: ({ id, radius, metric, tenant }) => fam$(`/visibility/${id}?radius=${radius}&metric=${metric}`, { tenant, admin: true }),
      providesTags: ["Family"],
    }),
    /** Players: relatives within 2 kinship steps without a login yet that the caller may invite by email. */
    familyInvitable: b.query<{ persons: FamilyInvitable[] }, string | void>({
      query: (lang) => `/family/invitable${lang ? `?lang=${lang}` : ""}`, providesTags: ["FamilyInvitable"],
      // the API answers with a plain array
      transformResponse: (r: FamilyInvitable[] | { persons: FamilyInvitable[] }) => (Array.isArray(r) ? { persons: r } : r),
    }),
    /** Players: send a personal invitation link by mail (the link is never returned to the inviter). */
    inviteFamilyPerson: b.mutation<{ ok: boolean; invitedAt: string; link?: string }, { id: string; email: string; lang?: string; tenant?: string; copyLink?: boolean }>({
      query: ({ id, tenant, ...body }) => ({ url: withTenant(`/family/persons/${id}/invite`, tenant), method: "POST", body }),
      invalidatesTags: ["FamilyInvitable", "FamilyTodos"],
    }),
    /** Admins: remove (or restore) a "created by"/"invited by" anchor. */
    setFamilyAnchor: b.mutation<{ removed: boolean }, FamScope & { id: string; removed: boolean }>({
      query: ({ id, removed, tenant }) => ({ url: fam$(`/anchors/${id}${removed ? "" : "/restore"}`, { tenant, admin: true }), method: removed ? "DELETE" : "POST" }),
      invalidatesTags: ["Family"],
    }),
  }),
});

export const {
  useFamilyPersonsQuery, useFamilyPersonQuery, useCreateFamilyPersonMutation, useUpdateFamilyPersonMutation, useDeleteFamilyPersonMutation,
  usePutFamilyPhotoMutation, useDeleteFamilyPhotoMutation, useConfirmFamilyPersonMutation, useClaimFamilyPersonMutation, useLazyFamilyClaimCandidatesQuery,
  useLinkFamilyPersonMutation, useMergeFamilyPersonMutation, useCreateFamilyRelationMutation, useUpdateFamilyRelationMutation,
  useDeleteFamilyRelationMutation, useConfirmFamilyRelationMutation, useDisputeFamilyRelationMutation, useFamilyTodosQuery, useSkipFamilyTodoMutation,
  useFamilyOptionsQuery, useFamilyTreeQuery, useFamilySeesQuery, useFamilyRelationCandidatesQuery, useSetFamilyNotRecordedMutation, useDeleteFamilyNotRecordedMutation,
  useDeletedFamilyPersonsQuery, useRestoreFamilyPersonMutation, usePurgeFamilyPersonMutation, useFamilyVisibilityQuery, useSetFamilyAnchorMutation, useFamilySuggestionsQuery, useRejectFamilySuggestionMutation, useAcceptFamilySuggestionMutation, useResidenceGuessMutation, useGenderAnswerMutation,
  useConfirmFamilyClaimMutation, useFamilyTodayQuery, useSetFamilyCompleteMutation, useDeleteFamilyCompleteMutation,
  useFamilyInvitableQuery, useInviteFamilyPersonMutation,
} = familyApi;
