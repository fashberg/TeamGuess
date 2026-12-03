// Company skin packages (super admins): upload/remove per tenant; the download is a plain link – extends the API slice.
import { api } from "./api";
import type { Brand } from "./brand";

export const brandDownloadUrl = (tenantId: string) => `/api/admin/tenants/${tenantId}/brand`;

const brandApi = api.injectEndpoints({
  endpoints: (b) => ({
    uploadBrand: b.mutation<{ brand: Brand }, { id: string; file: File }>({
      query: ({ id, file }) => {
        const body = new FormData();
        body.append("file", file, file.name);
        return { url: `/admin/tenants/${id}/brand`, method: "PUT", body };
      },
      invalidatesTags: ["Tenants", "Me"],
    }),
    deleteBrand: b.mutation<{ brand: null }, string>({
      query: (id) => ({ url: `/admin/tenants/${id}/brand`, method: "DELETE" }),
      invalidatesTags: ["Tenants", "Me"],
    }),
  }),
});

export const { useUploadBrandMutation, useDeleteBrandMutation } = brandApi;
