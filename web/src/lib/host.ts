"use client";
// Host mode (subdomain routing) as reported by GET /api/auth/config. A backend without the `host` field
// is treated as single mode, so the UI keeps working unchanged.
import { useAuthConfigQuery } from "./api";
import type { HostInfo } from "./types";

export const SINGLE_HOST: HostInfo = { mode: "single", baseDomain: "", tenant: null, unknownTenant: false };

export function useHost(): { host: HostInfo; loading: boolean } {
  const { data, isLoading } = useAuthConfigQuery();
  return { host: data?.host ?? SINGLE_HOST, loading: isLoading };
}

/** Origin of a sibling host (`<label>.<base>` or the bare base) with the current protocol and port (dev: lvh.me:1337). */
export function siblingOrigin(baseDomain: string, label?: string) {
  if (typeof window === "undefined") return `https://${label ? `${label}.` : ""}${baseDomain}`;
  const { protocol, port } = window.location;
  return `${protocol}//${label ? `${label}.` : ""}${baseDomain}${port ? `:${port}` : ""}`;
}

/** Base domain derived from the current hostname on the landing host (fallback when the API does not report it). */
export function currentBaseDomain(host: HostInfo) {
  if (host.baseDomain) return host.baseDomain;
  return typeof window === "undefined" ? "" : window.location.hostname.replace(/^www\./, "");
}
