// Platform log viewer (super admins only) – extends the API slice.
import { api } from "./api";

export type LogLevel = "debug" | "info" | "warn" | "error";
export type LogCategory = "system" | "request" | "auth" | "audit";
export type LogSort = "ts" | "level" | "tenant" | "action" | "user" | "ip" | "category";
export type LogGroupDim = "tenant" | "level" | "action" | "category";

export const LOG_LEVELS: LogLevel[] = ["debug", "info", "warn", "error"];
export const LOG_CATEGORIES: LogCategory[] = ["system", "request", "auth", "audit"];
export const LOG_GROUP_DIMS: LogGroupDim[] = ["tenant", "level", "action", "category"];
/** Tenant filter value for entries without a tenant (platform). */
export const LOG_TENANT_NONE = "none";

export interface LogEntry {
  id: number; ts: string; level: LogLevel; category: LogCategory; critical: boolean; action: string;
  tenantId: string | null; tenantSlug: string | null; tenantName: string | null;
  userId: string | null; userName: string | null; userEmail: string | null;
  ip: string | null; method: string | null; path: string | null; requestId: string | null;
  attrs: Record<string, unknown>;
}

/** Shared filters of all log endpoints (lists are sent comma separated). */
export interface LogFilters {
  from?: string; to?: string; tenant?: string[]; level?: string[]; category?: string[]; action?: string[];
  critical?: boolean; user?: string; ip?: string; q?: string;
}

export interface LogFacetValue { value: string; count: number }
export interface LogFacets {
  tenants: { id: string | null; slug: string | null; name: string | null; count: number }[];
  levels: LogFacetValue[]; categories: LogFacetValue[]; actions: LogFacetValue[];
}

export interface LogGroup {
  tenantId?: string | null; tenantSlug?: string | null; tenantName?: string | null;
  level?: LogLevel; action?: string; category?: LogCategory; count: number; first: string; last: string;
}

/** Builds the query string for the shared filters (without leading "?"). */
export function logFilterParams(f: LogFilters): URLSearchParams {
  const p = new URLSearchParams();
  if (f.from) p.set("from", f.from);
  if (f.to) p.set("to", f.to);
  for (const k of ["tenant", "level", "category", "action"] as const) {
    const v = f[k];
    if (v && v.length) p.set(k, v.join(","));
  }
  if (f.critical) p.set("critical", "true");
  if (f.user) p.set("user", f.user);
  if (f.ip) p.set("ip", f.ip);
  if (f.q) p.set("q", f.q);
  return p;
}

const logsApi = api.enhanceEndpoints({ addTagTypes: ["Logs"] }).injectEndpoints({
  endpoints: (b) => ({
    adminLogs: b.query<{ items: LogEntry[]; total: number }, LogFilters & { sort: LogSort; dir: "asc" | "desc"; limit: number; offset: number }>({
      query: ({ sort, dir, limit, offset, ...f }) => {
        const p = logFilterParams(f);
        p.set("sort", sort); p.set("dir", dir); p.set("limit", String(limit)); p.set("offset", String(offset));
        return `/admin/logs?${p}`;
      },
      providesTags: ["Logs"],
    }),
    adminLogFacets: b.query<LogFacets, LogFilters>({
      query: (f) => `/admin/logs/facets?${logFilterParams(f)}`, providesTags: ["Logs"],
    }),
    adminLogGroups: b.query<{ groups: LogGroup[] }, LogFilters & { by: LogGroupDim[] }>({
      query: ({ by, ...f }) => {
        const p = logFilterParams(f);
        p.set("by", by.join(","));
        return `/admin/logs/groups?${p}`;
      },
      providesTags: ["Logs"],
    }),
  }),
});

export const { useAdminLogsQuery, useAdminLogFacetsQuery, useAdminLogGroupsQuery } = logsApi;
/** Refetches all active log queries (refresh button / auto refresh with an absolute time range). */
export const invalidateLogs = () => logsApi.util.invalidateTags(["Logs"]);
