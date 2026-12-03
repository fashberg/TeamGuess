// Admin: user data per tenant + manual overrides of directory data; tenant-wide invite link.
import { api, withTenant } from "./api";
import { photoForm, type UploadPhoto } from "./photoApi";
import type { Gender, GenderInfo, GenderSource } from "./types";

/** Fields an admin can override (photo via its own endpoints). */
export type OverrideField = "displayName" | "givenName" | "surname" | "departments" | "jobTitle" | "managerId" | "location" | "hireDate" | "shortCode" | "photo" | "gender";

export interface UserDataRow {
  id: string; email: string; upn: string | null; displayName: string; givenName: string | null; surname: string | null;
  departments: string[]; jobTitle: string | null; managerId: string | null; managerName: string | null; location: string | null;
  hireDate: string | null; shortCode?: string; role: string; accountEnabled: boolean; userOptOut: boolean; adminOptOut: boolean;
  leaderboardHidden: boolean; newbie: boolean; lastActiveAt: string | null; createdAt: string; photo: string | null;
  source: "entra" | "seed" | "xlsx" | "manual"; overridden: OverrideField[];
  /** Company tenants: effective gender + source. */
  genderInfo?: GenderInfo;
}

/** Resolved values (imported snapshot or overrides); missing = empty. */
export interface OverrideValues {
  displayName?: string; givenName?: string; surname?: string; departments?: string[]; jobTitle?: string;
  managerId?: string; managerName?: string; location?: string; hireDate?: string; shortCode?: string; photo?: string; gender?: Gender;
}

export interface OverrideDetail {
  user: UserDataRow; imported: OverrideValues; overrides: OverrideValues; overridden: OverrideField[];
  shortcodes: boolean; departmentSeparator: string;
  /** Company tenants: the automatic gender without the override (photo estimate > first name > unknown). */
  genderAuto?: { gender: Gender; source: GenderSource };
}

/** Sent fields = overridden (null/"" = overridden to empty); missing fields = imported value. */
export type OverrideInput = Partial<Record<Exclude<OverrideField, "photo">, string | string[] | null>>;

/** XLSX import of overrides (dry run or applied). action: set = override to `to`, clear = override removed. */
export interface UserDataImportChange {
  userId: string; name: string; email: string; row: number; field: string; from: string; to: string; action: "set" | "clear";
}
export interface UserDataImportError { row: number; field?: string; code: string; value?: string }
export interface UserDataImportResult { changes: UserDataImportChange[]; errors: UserDataImportError[]; users: number; applied?: boolean }

/** Download URLs (plain links with `download`, like the manual XLSX import template). */
export const userDataXlsxUrl = (tenantId: string, lang: string) => `/api/admin/tenants/${tenantId}/userdata.xlsx?lang=${lang}`;
export const userDataTemplateUrl = (tenantId: string, lang: string) => `/api/admin/tenants/${tenantId}/userdata/template.xlsx?lang=${lang}`;

export interface InviteLink { code: string | null; link: string | null; qr?: string }

export const userDataApi = api.injectEndpoints({
  endpoints: (b) => ({
    userData: b.query<{ users: UserDataRow[]; shortcodes: boolean; authMode: "entra" | "manual" }, string>({
      query: (tenantId) => `/admin/tenants/${tenantId}/userdata`, providesTags: ["AdminUsers"],
    }),
    userOverrides: b.query<OverrideDetail, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => withTenant(`/admin/users/${id}/overrides`, tenant), providesTags: ["AdminUsers"],
    }),
    putUserOverrides: b.mutation<OverrideDetail, { tenant?: string; id: string; fields: OverrideInput }>({
      query: ({ tenant, id, fields }) => ({ url: withTenant(`/admin/users/${id}/overrides`, tenant), method: "PUT", body: { fields } }),
      invalidatesTags: ["AdminUsers", "Profile", "Me"],
    }),
    uploadOverridePhoto: b.mutation<OverrideDetail, { tenant?: string; id: string; photo: UploadPhoto }>({
      query: ({ tenant, id, photo }) => ({ url: withTenant(`/admin/users/${id}/overrides/photo`, tenant), method: "POST", body: photoForm(photo) }),
      invalidatesTags: ["AdminUsers", "Profile", "Me"],
    }),
    setOverridePhoto: b.mutation<OverrideDetail, { tenant?: string; id: string; mode: "pin" | "none" | "imported" }>({
      query: ({ tenant, id, mode }) => ({ url: withTenant(`/admin/users/${id}/overrides/photo`, tenant), method: "PUT", body: { mode } }),
      invalidatesTags: ["AdminUsers", "Profile", "Me"],
    }),

    importUserData: b.mutation<UserDataImportResult, { tenantId: string; file: File; dryRun: boolean }>({
      query: ({ tenantId, file, dryRun }) => {
        const body = new FormData();
        body.append("file", file, file.name);
        return { url: `/admin/tenants/${tenantId}/userdata/import${dryRun ? "?dryRun=1" : ""}`, method: "POST", body };
      },
      // the dry run changes nothing; only the real import refreshes the table
      invalidatesTags: (res) => (res?.applied ? ["AdminUsers", "Profile", "Me"] : []),
    }),

    inviteLink: b.query<InviteLink, string>({ query: (tenantId) => `/admin/tenants/${tenantId}/invite-link`, providesTags: ["Invites"] }),
    createInviteLink: b.mutation<InviteLink, string>({
      query: (tenantId) => ({ url: `/admin/tenants/${tenantId}/invite-link`, method: "POST" }), invalidatesTags: ["Invites"],
    }),
    deleteInviteLink: b.mutation<InviteLink, string>({
      query: (tenantId) => ({ url: `/admin/tenants/${tenantId}/invite-link`, method: "DELETE" }), invalidatesTags: ["Invites"],
    }),
  }),
});

export const {
  useUserDataQuery, useUserOverridesQuery, usePutUserOverridesMutation, useUploadOverridePhotoMutation, useSetOverridePhotoMutation, useImportUserDataMutation,
  useInviteLinkQuery, useCreateInviteLinkMutation, useDeleteInviteLinkMutation,
} = userDataApi;
