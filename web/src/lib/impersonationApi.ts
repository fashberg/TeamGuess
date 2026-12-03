// Impersonation ("sudo", backend api/impersonate.go) and entering a tenant from the platform console – extends the
// API slice. All calls answer with the URL to load next; the caller navigates there with a full page load (session,
// host and all cached data change).
import { api, withTenant } from "./api";

const impersonationApi = api.injectEndpoints({
  endpoints: (b) => ({
    adminImpersonate: b.mutation<{ url: string }, { tenant?: string; id: string }>({
      query: ({ tenant, id }) => ({ url: withTenant(`/admin/users/${id}/impersonate`, tenant), method: "POST" }),
    }),
    endImpersonation: b.mutation<{ url: string }, void>({ query: () => ({ url: "/me/impersonation/end", method: "POST" }) }),
    /** Super admin, subdomain mode: one-time handoff into the tenant's host (own account there or visitor session). */
    adminEnterTenant: b.mutation<{ url: string }, string>({ query: (id) => ({ url: `/admin/tenants/${id}/enter`, method: "POST" }) }),
  }),
});

export const { useAdminImpersonateMutation, useEndImpersonationMutation, useAdminEnterTenantMutation } = impersonationApi;
