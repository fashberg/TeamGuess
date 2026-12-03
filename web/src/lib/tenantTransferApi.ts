// Tenant export/import (super admins): the export is a plain download link, the import uploads the ZIP and
// replaces all people and game data of the tenant; deleting removes the tenant entirely – extends the API slice.
import { api } from "./api";

export interface TenantImportResult {
  source: { id: string; slug: string; name: string; edition: string };
  counts: Record<string, number>;
  media: number;
  remapped: number;
  keptUsers: number;
}

export const tenantExportUrl = (id: string) => `/api/admin/tenants/${id}/backup`;

const tenantTransferApi = api.injectEndpoints({
  endpoints: (b) => ({
    importTenant: b.mutation<TenantImportResult, { id: string; slug: string; file: File }>({
      query: ({ id, slug, file }) => {
        const body = new FormData();
        body.append("confirm", slug); // checked server-side as well
        body.append("file", file, file.name);
        return { url: `/admin/tenants/${id}/restore`, method: "POST", body, timeout: 30 * 60_000 };
      },
      invalidatesTags: ["Tenants", "Overview", "AdminUsers", "AdminQuestions", "CompanyQuestions", "Leaderboard"],
    }),
    /** Deletes the tenant with all its data and photos (super admins; slug as typed confirmation, checked server-side). */
    deleteTenant: b.mutation<{ deleted: boolean; users: number; media: number }, { id: string; slug: string }>({
      query: ({ id, slug }) => ({ url: `/admin/tenants/${id}`, method: "DELETE", body: { confirm: slug } }),
      invalidatesTags: ["Tenants", "Overview"],
    }),
  }),
});

export const { useImportTenantMutation, useDeleteTenantMutation } = tenantTransferApi;
