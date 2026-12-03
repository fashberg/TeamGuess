"use client";
// Platform console (admin host): open a tenant as super admin – one-time handoff into the tenant's host
// (POST /api/admin/tenants/{id}/enter → {url}), then a full page load there (other host, other session).
import { useAdminEnterTenantMutation } from "@/lib/impersonationApi";
import { useSafe } from "@/lib/useSafe";

export function useEnterTenant() {
  const [enter] = useAdminEnterTenantMutation();
  const safe = useSafe();
  // to: optional admin tab to land on there ("/admin/<tab>", checked by the API)
  return safe(async (tenantId: string, to?: string) => {
    const url = (await enter(tenantId).unwrap()).url;
    window.location.href = to ? `${url}${url.includes("?") ? "&" : "?"}to=${encodeURIComponent(to)}` : url;
  });
}
