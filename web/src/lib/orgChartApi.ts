// Org chart of a company tenant (GET /directory/chart; separate file, extends the API slice).
import { api } from "./api";

/** Visible colleague with the nearest visible manager (opted-out people, guests and disabled accounts are never included). */
export interface ChartPerson { id: string; name: string; title: string | null; department: string | null; departments: string[]; managerId: string | null; photo: string | null; /** short code (only when the tenant uses short codes) */ code?: string;
  /** the app's creator (easter egg) */ creator?: boolean }

const orgChartApi = api.injectEndpoints({
  endpoints: (b) => ({
    orgChart: b.query<{ people: ChartPerson[] }, void>({ query: () => "/directory/chart", keepUnusedDataFor: 300 }),
    /** Solved easter egg game (hidden): points for the first 3 solves per day (round = today's solve count). */
    eggWin: b.mutation<{ points: number; people: number; round: number; capped: boolean }, { personIds: string[] }>({
      query: (body) => ({ url: "/game/egg-win", method: "POST", body }), invalidatesTags: ["Me", "Leaderboard"] }),
    /** Easter egg board meeting (all top people selected + the logo): 250 bonus points once per day. */
    eggBoard: b.mutation<{ points: number; capped: boolean }, { personIds: string[] }>({
      query: (body) => ({ url: "/game/egg-board", method: "POST", body }), invalidatesTags: ["Me", "Leaderboard"] }),
  }),
});

export const { useOrgChartQuery, useEggWinMutation, useEggBoardMutation } = orgChartApi;

/** Link to the org chart with a person selected and centred. */
export const chartHref = (userId?: string | null) => (userId ? `/people/chart?select=${encodeURIComponent(userId)}` : "/people/chart");
