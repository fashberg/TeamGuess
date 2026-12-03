// Gender review (company edition, moderators + admins) and Gesichts-Match status – extends the API slice.
// The gender only steers the choice of similar answer options; players never see it.
import { api, withTenant } from "./api";
import type { FaceMatchMode, FaceMatchSetting, Gender, GenderInfo } from "./types";

/** Age groups of the photo estimate (store.PhotoTraits), youngest first; also the values of the manual age group. */
export const AGE_GROUPS = ["0-19", "20-29", "30-39", "40-49", "50-59", "60-69", "70+"] as const;
export type AgeGroup = (typeof AGE_GROUPS)[number];
/** Effective age group (override > photo estimate) with its inputs; "" = unknown/none. */
export interface AgeInfo { age: AgeGroup | ""; ageSource: "override" | "photo" | "unknown"; agePhoto: AgeGroup | ""; ageOverride: AgeGroup | "" }

export interface GenderPerson { id: string; displayName: string; photo: string | null; genderInfo: GenderInfo; ageInfo: AgeInfo }

/** GET /admin/face-match: effective mode, tenant + platform setting, model availability and progress. */
export interface FaceMatchStatus {
  mode: FaceMatchMode; tenant: FaceMatchSetting; global: FaceMatchMode; available: boolean; total: number; analyzed: number;
}

export const genderApi = api.enhanceEndpoints({ addTagTypes: ["FaceMatch"] }).injectEndpoints({
  endpoints: (b) => ({
    // shares the AdminUsers tag: an override here refreshes the users list / user data dialog and vice versa
    genders: b.query<{ people: GenderPerson[] }, { tenant?: string }>({
      query: ({ tenant }) => withTenant("/admin/genders", tenant), providesTags: ["AdminUsers"],
    }),
    /** gender null = back to the automatic value. */
    setGender: b.mutation<GenderPerson, { tenant?: string; id: string; gender: Gender | null }>({
      query: ({ tenant, id, gender }) => ({ url: withTenant(`/admin/users/${id}/gender`, tenant), method: "PUT", body: { gender } }),
      invalidatesTags: ["AdminUsers"],
    }),
    /** age null = back to the photo estimate. */
    setAge: b.mutation<GenderPerson, { tenant?: string; id: string; age: AgeGroup | null }>({
      query: ({ tenant, id, age }) => ({ url: withTenant(`/admin/users/${id}/age`, tenant), method: "PUT", body: { age } }),
      invalidatesTags: ["AdminUsers"],
    }),
    faceMatch: b.query<FaceMatchStatus, { tenant?: string }>({
      query: ({ tenant }) => withTenant("/admin/face-match", tenant), providesTags: ["FaceMatch", "Tenants"],
    }),
  }),
});

export const { useGendersQuery, useSetGenderMutation, useSetAgeMutation, useFaceMatchQuery } = genderApi;
