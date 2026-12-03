// Live 1:1 duel: waiting list, match state and answers (GET/POST /api/duel…). Every endpoint returns the full
// DuelState, so mutations write their response straight into the `duelState` cache; realtime `duel` events do the
// same with the pushed (personalized) Duel, `duel_queue` events trigger a refetch.
import { api, type LeaderPeriod } from "./api";
import type { PayloadOption, Reveal } from "./types";

export interface DuelQueuePlayer { userId: string; name: string; photo?: string | null; level?: number; /** kids mode active → teddy */ kids?: boolean }

export interface DuelPlayer {
  userId: string; name: string; photo?: string | null; ready: boolean;
  /** correct answers so far */
  correct: number;
  /** points from answers (without the winner bonus) */
  points: number;
  /** kids mode active (family tenants) → teddy next to the name */
  kids?: boolean;
}

export interface DuelQuestion {
  textDe: string; textEn: string;
  /** ready-to-use relative URL (/api/duel/{id}/media/{q}/0) or "" */
  image?: string; photoOnly?: boolean; difficulty?: number;
  options: PayloadOption[];
  /** family tenants: only shown from 14 ("E" badge) */
  mature?: boolean;
}

export interface DuelRoundSide { choice: number | null; correct: boolean; points: number; timedOut?: boolean }
export interface DuelRound { index: number; correctIndex: number; me: DuelRoundSide; opponent: DuelRoundSide; reveal?: Reveal }

export type DuelStatus = "pending" | "running" | "finished" | "cancelled";
export type DuelPhase = "ready" | "countdown" | "question" | "reveal" | "done";

export interface Duel {
  id: string;
  status: DuelStatus;
  phase: DuelPhase;
  me: DuelPlayer;
  opponent: DuelPlayer;
  total: number;
  index: number;
  /** shared clock per question: 30 s, 60 s when at least one player is in kids mode */
  questionSeconds?: number;
  readyDeadline?: string | null;
  startsAt?: string | null;
  deadline?: string | null;
  revealUntil?: string | null;
  question?: DuelQuestion | null;
  answered?: { me: boolean; opponent: boolean };
  myChoice?: number | null;
  rounds?: DuelRound[];
  winner?: string | null;
  bonus?: number;
  forfeitBy?: string | null;
  cancelledBy?: string | null;
  /** finished duels: the chat panel with the opponent may be shown (with a player under 14 only shortly after the duel) */
  chatAllowed?: boolean;
  /** a player under 14 takes part: the chat exists only in the result screen (no "open in chat") */
  chatMinor?: boolean;
  /** the opponent left the duel page (running duel or result screen): no rematch offer, "… has left the duel" */
  opponentLeft?: boolean;
  /** I left the duel page (POST /api/duel/{id}/leave) */
  meLeft?: boolean;
}

export interface DuelState {
  serverNow: string;
  queue: { joined: boolean; players: DuelQueuePlayer[] };
  duel: Duel | null;
  /** client-side: Date.now() when the response arrived (server clock offset = serverNow − receivedAt) */
  receivedAt?: number;
}

/** Winner bonus (server sends the actual value in Duel.bonus). */
export const DUEL_BONUS = 250;

/** Duel still needs the duel page (ready screen, countdown, questions). */
export const duelActive = (d?: Duel | null): d is Duel & { status: "pending" | "running" } => !!d && (d.status === "pending" || d.status === "running");

/** Server clock offset in ms (add to Date.now() to get server time). */
export const clockOffset = (s?: DuelState) =>
  s?.serverNow && s.receivedAt ? Date.parse(s.serverNow) - s.receivedAt : 0;

const stamp = (s: DuelState): DuelState => ({ ...s, receivedAt: Date.now() });

export const duelApi = api.enhanceEndpoints({ addTagTypes: ["Duel"] }).injectEndpoints({
  endpoints: (b) => {
    // Mutation responses replace the cached state (incl. a fresh clock offset)
    const writeBack = {
      async onQueryStarted(_: unknown, { dispatch, queryFulfilled }: { dispatch: (a: unknown) => unknown; queryFulfilled: Promise<{ data: DuelState }> }) {
        try {
          const { data } = await queryFulfilled;
          dispatch(duelApi.util.upsertQueryData("duelState", undefined, data));
        } catch { /* error handled by the caller */ }
      },
    };
    return {
      duelState: b.query<DuelState, void>({ query: () => "/duel", transformResponse: stamp, providesTags: ["Duel"] }),
      // "1:1" leaderboard: duels played / won per player in the period (reloads with the other boards)
      duelLeaderboard: b.query<{ rows: DuelBoardRow[]; me: DuelBoardRow | null }, LeaderPeriod>({
        query: (period) => `/leaderboard/duels?period=${period}`, providesTags: ["Leaderboard"],
      }),
      joinDuelQueue: b.mutation<DuelState, void>({
        query: () => ({ url: "/duel/queue", method: "POST" }), transformResponse: stamp, ...writeBack,
      }),
      leaveDuelQueue: b.mutation<DuelState, void>({
        query: () => ({ url: "/duel/queue", method: "DELETE" }), transformResponse: stamp, ...writeBack,
      }),
      /** 409 duel_unavailable: the other player is gone or already in a duel; 409 duel_no_questions: too little material. */
      challengeDuel: b.mutation<DuelState, string>({
        query: (userId) => ({ url: "/duel/challenge", method: "POST", body: { userId } }), transformResponse: stamp, ...writeBack,
      }),
      duelReady: b.mutation<DuelState, string>({
        query: (id) => ({ url: `/duel/${id}/ready`, method: "POST" }), transformResponse: stamp, ...writeBack,
      }),
      /** 409 duel_already_answered / duel_closed (deadline passed) */
      duelAnswer: b.mutation<DuelState, { id: string; index: number; choice: number }>({
        query: ({ id, index, choice }) => ({ url: `/duel/${id}/answer`, method: "POST", body: { index, choice } }),
        transformResponse: stamp, ...writeBack,
      }),
      /** pending: cancel; running: forfeit (the opponent wins) */
      duelCancel: b.mutation<DuelState, string>({
        query: (id) => ({ url: `/duel/${id}/cancel`, method: "POST" }), transformResponse: stamp, ...writeBack,
      }),
    };
  },
});

/**
 * POST /api/duel/{id}/leave: tell the opponent that I left the duel page (running duel or result screen; not a
 * forfeit). Idempotent; `keepalive` so it also goes out while the page unloads (tab closed, navigation away).
 */
export const leaveDuelMatch = (id: string) =>
  fetch(`/api/duel/${encodeURIComponent(id)}/leave`, { method: "POST", credentials: "include", keepalive: true })
    .then(() => undefined, () => undefined);

export const {
  useDuelStateQuery, useJoinDuelQueueMutation, useLeaveDuelQueueMutation, useChallengeDuelMutation,
  useDuelReadyMutation, useDuelAnswerMutation, useDuelCancelMutation, useDuelLeaderboardQuery,
} = duelApi;

export type DuelBoardRow = { userId: string; name: string; photo?: string; played: number; wins: number; rank: number; kids?: boolean };

const PHASE_RANK: Record<DuelPhase, number> = { ready: 0, countdown: 1, question: 2, reveal: 3, done: 9 };
/** Monotonic progress of a duel (question index + phase; finished/cancelled last). */
const progress = (d: Duel) => (d.status === "finished" || d.status === "cancelled" ? 1e6 : d.index * 10 + PHASE_RANK[d.phase]);

/**
 * Realtime `duel` event: write the pushed Duel into the cache (keeps the clock offset of the last fetch unless the
 * event carries its own serverNow). Without a cached state yet (no subscriber) nothing happens.
 */
export const applyDuelEvent = (duel: Duel & { serverNow?: string }) =>
  duelApi.util.updateQueryData("duelState", undefined, (s) => {
    const { serverNow, ...rest } = duel;
    // An older event must not roll back a newer state of the same duel (e.g. a late "answered" after the reveal)
    if (s.duel && s.duel.id === rest.id && progress(rest) < progress(s.duel)) return;
    s.duel = rest;
    if (serverNow) { s.serverNow = serverNow; s.receivedAt = Date.now(); }
    if (duelActive(rest)) s.queue.joined = false; // matched → off the waiting list
  });
