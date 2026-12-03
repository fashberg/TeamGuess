// MCP server: OAuth consent + the user's connected AI assistants (backend: internal/api/oauth.go).
import { api } from "./api";

export interface AIConnection { id: string; clientName: string; scope: string; createdAt: string; lastUsedAt: string | null }

export interface OAuthAuthorizeInput {
  clientId: string; redirectUri: string; responseType: string; codeChallenge: string; codeChallengeMethod: string;
  state?: string; resource?: string; scope?: string; approve: boolean;
}

const aiConnectionsApi = api.enhanceEndpoints({ addTagTypes: ["AIConnections"] }).injectEndpoints({
  endpoints: (b) => ({
    /** available: family tenant or company staff (no demo, no guest); mcpUrl: the URL to enter in the AI assistant. */
    aiConnections: b.query<{ available: boolean; mcpUrl?: string; connections: AIConnection[] }, void>({
      query: () => "/me/ai-connections", providesTags: ["AIConnections"],
    }),
    revokeAIConnection: b.mutation<{ ok: boolean }, string>({
      query: (id) => ({ url: `/me/ai-connections/${id}`, method: "DELETE" }), invalidatesTags: ["AIConnections"],
    }),
    /** Consent page: 400 invalid_client / invalid_redirect_uri, 404 mcp_unavailable. */
    oauthClient: b.query<{ clientName: string; redirectHost: string }, { clientId: string; redirectUri: string }>({
      query: ({ clientId, redirectUri }) => `/oauth/client?client_id=${encodeURIComponent(clientId)}&redirect_uri=${encodeURIComponent(redirectUri)}`,
    }),
    /** Allow/Deny → the URL to send the browser back to the client. */
    oauthAuthorize: b.mutation<{ redirect: string }, OAuthAuthorizeInput>({
      query: (body) => ({ url: "/oauth/authorize", method: "POST", body }), invalidatesTags: ["AIConnections"],
    }),
  }),
});

export const { useAiConnectionsQuery, useRevokeAIConnectionMutation, useOauthClientQuery, useOauthAuthorizeMutation } = aiConnectionsApi;
