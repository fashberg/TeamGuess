// Lobby screen: public loop data (fetched with the link's code, no session) and the admin link management.
import type { Brand } from "@/lib/brand";
import { api } from "./api";
import type { Edition, PayloadOption, Reveal } from "./types";
import type { Skin } from "@/theme";

export interface LobbyPerson { rank?: number; name: string; photo?: string; points?: number; department?: string }

export interface LobbyQuestion {
  /** general: about the company as a whole; perspective: generated as if a random player were playing (never shown) */
  kind: "general" | "perspective";
  template?: string; category?: string; textDe: string; textEn: string;
  /** image URLs are ready-made lobby media handles (/api/lobby/…) */
  image?: string; options: (PayloadOption & { newbie?: boolean })[]; correct: number; photoOnly?: boolean; reveal?: Reveal;
}

export interface LobbyData {
  tenant: { name: string; slug: string; edition: Edition; skin: Skin; brand?: Brand | null };
  joinUrl: string; qr: string;
  week: LobbyPerson[]; all: LobbyPerson[]; quiz: LobbyQuestion[];
}

/** Admin view of the link: the code itself is only returned right after creating/rotating (stored hashed). */
export interface LobbyLink {
  active: boolean; createdAt?: string; lastUsedAt?: string | null; link?: string;
  /** origin allowed to embed the dashboard in an iframe ("" = none) */
  embedOrigin?: string;
}

export const lobbyApi = api.enhanceEndpoints({ addTagTypes: ["LobbyLink"] }).injectEndpoints({
  endpoints: (b) => ({
    lobbyLink: b.query<LobbyLink, string>({ query: (tenantId) => `/admin/tenants/${tenantId}/lobby-link`, providesTags: ["LobbyLink"] }),
    createLobbyLink: b.mutation<LobbyLink, string>({
      query: (tenantId) => ({ url: `/admin/tenants/${tenantId}/lobby-link`, method: "POST" }), invalidatesTags: ["LobbyLink"],
    }),
    deleteLobbyLink: b.mutation<LobbyLink, string>({
      query: (tenantId) => ({ url: `/admin/tenants/${tenantId}/lobby-link`, method: "DELETE" }), invalidatesTags: ["LobbyLink"],
    }),
    setLobbyEmbed: b.mutation<{ embedOrigin: string }, { tenantId: string; origin: string }>({
      query: ({ tenantId, origin }) => ({ url: `/admin/tenants/${tenantId}/lobby-link/embed`, method: "PUT", body: { origin } }),
      invalidatesTags: ["LobbyLink"],
    }),
  }),
});

export const { useLobbyLinkQuery, useCreateLobbyLinkMutation, useDeleteLobbyLinkMutation, useSetLobbyEmbedMutation } = lobbyApi;

/** Header that carries the lobby link's code (never a cookie: the code authenticates only GET /api/lobby/{slug}). */
export const LOBBY_CODE_HEADER = "X-Lobby-Code";
