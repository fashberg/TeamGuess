// Profile photos: upload body (original + crop) and re-cropping of the kept original (backend photo_crop.go).
import { api, withTenant } from "./api";

/** Square cut out of the original, in original pixels. */
export interface PhotoCrop { x: number; y: number; size: number }
/** Upload: the (oriented, ≤ 2000 px) original plus the chosen crop; square = rendered 512 px preview (client only). */
export interface UploadPhoto { original: Blob; crop: PhotoCrop; square: Blob }
/** GET …/photo/crop */
export interface PhotoMeta { crop: PhotoCrop; width: number; height: number }
/** Photo endpoint base without /api and without ?tenant (e.g. "/me/photo", "/admin/users/<id>/photo"). */
export interface PhotoBase { base: string; tenant?: string }

/** Multipart body of all photo uploads: "file" = original, "crop" = JSON. */
export const photoForm = (p: UploadPhoto) => {
  const body = new FormData();
  body.append("file", p.original, "photo.jpg");
  body.append("crop", JSON.stringify(p.crop));
  return body;
};

export const photoUrl = ({ base, tenant }: PhotoBase, part: "crop" | "original") => `/api${withTenant(`${base}/${part}`, tenant)}`;

const photoApi = api.enhanceEndpoints({ addTagTypes: ["Family", "FamilyTodos"] }).injectEndpoints({
  endpoints: (b) => ({
    recropPhoto: b.mutation<{ photo: string; crop: PhotoCrop }, PhotoBase & { crop: PhotoCrop }>({
      query: ({ base, tenant, crop }) => ({ url: withTenant(`${base}/crop`, tenant), method: "PUT", body: crop }),
      invalidatesTags: ["Profile", "Me", "AdminUsers", "Family", "FamilyTodos", "Leaderboard"],
    }),
  }),
});

export const { useRecropPhotoMutation } = photoApi;
