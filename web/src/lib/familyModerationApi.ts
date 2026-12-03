// Family moderation queue (Admin → Moderation in family tenants): persons and relations entered by players plus
// disputed relations. Moderators + admins; ?tenant= for platform admins. Extends the API slice.
import { api, withTenant } from "./api";

export interface FamilyModPerson { id: string; name: string; kind: "person" | "pet"; deceased: boolean }
export interface FamilyModItem {
  /** claim: a login claimed an existing person ("Bist du …?") and waits for confirmation (approve = confirmed,
   *  reject = the login is unlinked from the person). */
  type: "person" | "relation" | "claim"; id: string;
  /** new = entered by a player, not yet moderated; disputed = a concerned person said "Stimmt nicht". */
  reason: "new" | "disputed";
  /** person: person | pet; relation: parent | partner | sibling | godparent | owner | friend | colleague | neighbor | boss */
  kind: string;
  text: string; textEn: string;
  /** relation: both sides in the order of the sentence; person: the person. */
  persons: FamilyModPerson[];
  createdBy: { id: string; name: string } | null; createdAt: string;
  disputedBy?: { id: string; name: string }; disputedAt?: string;
  confirmed: boolean; hasLogin?: boolean;
  /** claim: the login that claimed the person (falls back to createdBy). */
  user?: { id: string; name: string } | null;
}
export interface FamilyModTarget { type: FamilyModItem["type"]; id: string }
/** A rejected queue entry (with the required reason); restorable = can still be undone (back into the queue). */
export interface FamilyRejection {
  id: string; type: FamilyModItem["type"]; targetId: string; text: string; textEn: string; reason: string;
  rejectedBy: string | null; rejectedAt: string; restorable: boolean;
}

const mod = api.enhanceEndpoints({ addTagTypes: ["FamilyModeration", "Family", "FamilyTodos", "Overview"] });
// approving/rejecting changes the family data, the players' to-dos, the points and the tab badge
const TAGS = ["FamilyModeration", "Family", "FamilyTodos", "Overview", "Leaderboard", "Me"] as const;

export const familyModerationApi = mod.injectEndpoints({
  endpoints: (b) => ({
    familyModeration: b.query<{ count: number; items: FamilyModItem[] }, { tenant?: string }>({
      query: ({ tenant }) => withTenant("/admin/family-moderation", tenant), providesTags: ["FamilyModeration"],
    }),
    /** reject needs a reason (400 reason_required). */
    moderateFamily: b.mutation<{ ok: boolean }, FamilyModTarget & { tenant?: string; approve: boolean; reason?: string }>({
      query: ({ tenant, type, id, approve, reason }) => ({
        url: withTenant(`/admin/family-moderation/${type}/${id}/${approve ? "approve" : "reject"}`, tenant), method: "POST",
        ...(approve ? {} : { body: { reason } }),
      }),
      invalidatesTags: [...TAGS],
    }),
    /** Rejections not restored yet (moderators: their own). */
    familyRejections: b.query<{ items: FamilyRejection[] }, { tenant?: string }>({
      query: ({ tenant }) => withTenant("/admin/family-moderation/rejected", tenant), providesTags: ["FamilyModeration"],
    }),
    restoreFamilyRejection: b.mutation<{ ok: boolean }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/family-moderation/rejected/${id}/restore`, tenant), method: "POST" }),
      invalidatesTags: [...TAGS],
    }),
    approveAllFamily: b.mutation<{ ok: boolean; approved: number }, { tenant?: string; items: FamilyModTarget[] }>({
      query: ({ tenant, items }) => ({ url: withTenant("/admin/family-moderation/approve-all", tenant), method: "POST", body: { items } }),
      invalidatesTags: [...TAGS],
    }),
  }),
});

export const {
  useFamilyModerationQuery, useModerateFamilyMutation, useApproveAllFamilyMutation, useFamilyRejectionsQuery, useRestoreFamilyRejectionMutation,
} = familyModerationApi;
