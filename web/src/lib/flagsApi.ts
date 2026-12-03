// Bot-detection flags and leaderboard hiding (admin) – extends the API slice.
import { api, withTenant } from "./api";

export type FlagRule = "too_fast_accurate" | "robotic_cadence" | "no_render_ack" | "perfect_streak";

export interface PlayerFlag {
  id: string; userId: string; userName: string; photo: string | null; leaderboardHidden: boolean;
  rule: FlagRule; details: Record<string, number>; createdAt: string; resolvedAt: string | null; resolvedBy: string | null;
}
export interface HiddenUser { userId: string; name: string; photo: string | null; openFlags: number }

const flagsApi = api.enhanceEndpoints({ addTagTypes: ["Flags"] }).injectEndpoints({
  endpoints: (b) => ({
    adminFlags: b.query<{ flags: PlayerFlag[]; hidden: HiddenUser[] }, { tenant?: string; status: "open" | "resolved" }>({
      query: ({ tenant, status }) => withTenant(`/admin/flags?status=${status}`, tenant), providesTags: ["Flags"],
    }),
    resolveFlag: b.mutation<{ ok: boolean }, { tenant?: string; id: string; unhide: boolean }>({
      query: ({ tenant, id, unhide }) => ({ url: withTenant(`/admin/flags/${id}/resolve`, tenant), method: "POST", body: { unhide } }),
      invalidatesTags: ["Flags", "AdminUsers", "Leaderboard", "Overview"], // Overview: anomalies tab badge
    }),
    setLeaderboardHidden: b.mutation<{ ok: boolean }, { tenant?: string; id: string; hidden: boolean }>({
      query: ({ tenant, id, hidden }) => ({ url: withTenant(`/admin/users/${id}/leaderboard`, tenant), method: "PUT", body: { hidden } }),
      invalidatesTags: ["Flags", "AdminUsers", "Leaderboard"],
    }),
  }),
});

export const { useAdminFlagsQuery, useResolveFlagMutation, useSetLeaderboardHiddenMutation } = flagsApi;
