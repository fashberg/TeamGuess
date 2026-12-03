// Admin → Auto crop (tenant admins): parameters of the automatic face crop, the tenant's profile photos with their
// crop state and the bulk re-crop (backend admin autocrop endpoints). Extends the API slice.
import { api, withTenant } from "./api";

export interface AutoCropParams { faceShare: number; eyeLine: number; maxPad: number }
export type AutoCropParamKey = keyof AutoCropParams;
export type AutoCropKind = "user" | "person";
/** Crop state of a photo: "auto" = automatic crop, "noface" = automatic without face (centred), "manual" = chosen by
 *  the person themselves, "" = unknown (no crop sidecar state). */
export type AutoCropState = "" | "auto" | "noface" | "manual";
export interface AutoCropPhoto { kind: AutoCropKind; id: string; name: string; photo: string; state: AutoCropState; hasOriginal: boolean }
export interface AutoCropOverview {
  params: AutoCropParams; defaults: AutoCropParams; ranges: Record<AutoCropParamKey, [number, number]>; photos: AutoCropPhoto[];
}
/** Detected face in pixels of the original (box + centre between the eyes). */
export interface FaceBox { x: number; y: number; w: number; h: number; eyeX: number; eyeY: number }
export interface FaceInfo { width: number; height: number; face: FaceBox | null }
export interface AutoCropTarget { kind: AutoCropKind; id: string }
export type AutoCropResultStatus = "cropped" | "unchanged" | "noface" | "no_original" | "error";
export interface AutoCropResult extends AutoCropTarget { status: AutoCropResultStatus; photo: string }

/** Max targets per apply call (backend limit). */
export const AUTOCROP_CHUNK = 20;

/** Same-origin URLs for direct fetches (face box, original image) – the preview loads them with limited concurrency. */
export const autoCropFaceUrl = (t: AutoCropTarget, tenant?: string) => `/api${withTenant(`/admin/autocrop/face/${t.kind}/${t.id}`, tenant)}`;
export const autoCropOriginalUrl = (t: AutoCropTarget, tenant?: string) =>
  `/api${withTenant(t.kind === "user" ? `/admin/users/${t.id}/photo/original` : `/admin/family/persons/${t.id}/photo/original`, tenant)}`;

/** Tags refreshed after photos changed (profile photos appear in user lists, family tree, leaderboard …). */
export const PHOTO_TAGS = ["Autocrop", "AdminUsers", "Profile", "Me", "Leaderboard", "Family", "FamilyTodos"] as const;

const autocropApi = api.enhanceEndpoints({ addTagTypes: ["Autocrop", "Family", "FamilyTodos"] }).injectEndpoints({
  endpoints: (b) => ({
    autoCrop: b.query<AutoCropOverview, { tenant?: string }>({
      query: ({ tenant }) => withTenant("/admin/autocrop", tenant), providesTags: ["Autocrop"],
    }),
    saveAutoCropParams: b.mutation<{ params: AutoCropParams }, { tenant?: string; params: AutoCropParams }>({
      query: ({ tenant, params }) => ({ url: withTenant("/admin/autocrop", tenant), method: "PUT", body: params }),
      invalidatesTags: ["Autocrop"],
    }),
    /** One chunk (≤ AUTOCROP_CHUNK targets); no invalidation here – the caller refreshes once after the last chunk. */
    applyAutoCrop: b.mutation<{ results: AutoCropResult[] }, { tenant?: string; targets: AutoCropTarget[]; params?: AutoCropParams }>({
      query: ({ tenant, targets, params }) => ({ url: withTenant("/admin/autocrop/apply", tenant), method: "POST", body: { targets, params } }),
    }),
  }),
});

export const invalidatePhotoTags = () => autocropApi.util.invalidateTags([...PHOTO_TAGS]);
export const { useAutoCropQuery, useSaveAutoCropParamsMutation, useApplyAutoCropMutation } = autocropApi;
