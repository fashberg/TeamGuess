// Demo tenants: guest login ("Enter demo") and super admin actions (demo data, AI pool) – extends the API slice.
import { api } from "./api";
import type { AIQuota } from "./types";

const demoApi = api.injectEndpoints({
  endpoints: (b) => ({
    demoEnter: b.mutation<{ ok: boolean }, { tenant: string; lang: string }>({
      query: (body) => ({ url: "/auth/demo/enter", method: "POST", body }),
    }),
    generateDemoData: b.mutation<{ people: number }, string>({
      query: (id) => ({ url: `/admin/tenants/${id}/demo-data`, method: "POST" }),
      invalidatesTags: ["Tenants", "Overview", "AdminUsers"],
    }),
    resetDemoAI: b.mutation<AIQuota, string>({
      query: (id) => ({ url: `/admin/tenants/${id}/demo-ai/reset`, method: "POST" }),
      invalidatesTags: ["Tenants", "Me"],
    }),
  }),
});

export const { useDemoEnterMutation, useGenerateDemoDataMutation, useResetDemoAIMutation } = demoApi;
