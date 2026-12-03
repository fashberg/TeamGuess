// Who may use the MCP server (AI connector): decided by the backend (`GET /api/me` → mcpAvailable; rules in
// internal/api/oauth.go: family tenants for every member except guests, company tenants for staff only, never demo
// tenants or visiting platform admins). The local fallback only covers an older API without the flag.
import { hasAdminAccess, type Me } from "./types";

export function mcpAvailable(me: Pick<Me, "tenant" | "user" | "adminMode" | "visitor" | "mcpAvailable"> | null | undefined): boolean {
  if (!me) return false;
  if (typeof me.mcpAvailable === "boolean") return me.mcpAvailable;
  if (me.tenant.demo || me.user.guest || me.visitor) return false;
  if (me.tenant.edition === "family") return true;
  return hasAdminAccess(me.user.role) || !!me.adminMode?.available;
}

/** Company tenant, not available only because the account isn't staff (consent page shows a specific hint). */
export function mcpStaffOnly(me: Pick<Me, "tenant" | "user" | "visitor" | "mcpAvailable"> | null | undefined): boolean {
  return !!me && !me.tenant.demo && !me.user.guest && !me.visitor && me.tenant.edition !== "family" && !mcpAvailable(me as Me);
}
