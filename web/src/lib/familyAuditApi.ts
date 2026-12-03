// Family edition: per-person change history (admins only; GET /api/admin/family/persons/{id}/audit).
// Paginated newest first via `before` (the `at` of the last loaded entry). Tagged "Family" so edits refresh it.
import { api, withTenant } from "./api";

export type FamilyAuditSource = "app" | "admin" | "mcp" | "import" | "moderation" | "system";
export type FamilyAuditAction =
  | "person_created" | "field_changed" | "photo_set" | "photo_removed" | "person_deleted" | "person_restored" | "person_merged"
  | "person_linked" | "person_claimed" | "relation_added" | "relation_changed" | "relation_deleted" | "moderation_approved" | "moderation_rejected";

export interface FamilyAuditEntry {
  id: string;
  /** RFC3339 */
  at: string;
  actor: { userId: string | null; name: string; superAdmin: boolean };
  source: FamilyAuditSource;
  action: FamilyAuditAction;
  /** camelCase field name (birthDate, surname, …) or "relation.<field>" for relation entries */
  field: string | null;
  /** Dates as YYYY-MM-DD, booleans as "true"/"false" */
  old: string | null;
  new: string | null;
  otherPerson: { id: string; name: string } | null;
  relationId: string | null;
  note: string | null;
}
export interface FamilyAuditPage { entries: FamilyAuditEntry[]; hasMore: boolean }

const fam = api.enhanceEndpoints({ addTagTypes: ["Family"] });

export const familyAuditApi = fam.injectEndpoints({
  endpoints: (b) => ({
    familyPersonAudit: b.query<FamilyAuditPage, { tenant?: string; id: string; before?: string; limit?: number }>({
      query: ({ tenant, id, before, limit = 100 }) => {
        const p = new URLSearchParams({ limit: String(limit) });
        if (before) p.set("before", before);
        return withTenant(`/admin/family/persons/${id}/audit?${p}`, tenant);
      },
      providesTags: ["Family"],
    }),
  }),
});

export const { useFamilyPersonAuditQuery } = familyAuditApi;
