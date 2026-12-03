// Passkeys (WebAuthn, backend api/passkeys.go) – extends the API slice. Options come as go-webauthn's
// protocol.CredentialCreation / CredentialAssertion ({publicKey: {...}}); the browser part runs through
// @simplewebauthn/browser (see lib/passkey.ts).
import type {
  AuthenticationResponseJSON, PublicKeyCredentialCreationOptionsJSON, PublicKeyCredentialRequestOptionsJSON, RegistrationResponseJSON,
} from "@simplewebauthn/browser";
import { api } from "./api";

export interface Passkey { id: string; name: string; createdAt: string; lastUsedAt: string | null }

const passkeyApi = api.injectEndpoints({
  endpoints: (b) => ({
    myPasskeys: b.query<{ passkeys: Passkey[] }, void>({ query: () => "/me/passkeys", providesTags: ["Security"] }),
    passkeyRegisterStart: b.mutation<{ publicKey: PublicKeyCredentialCreationOptionsJSON }, void>({
      query: () => ({ url: "/me/passkeys/register/start", method: "POST" }),
    }),
    passkeyRegisterFinish: b.mutation<{ passkey: Passkey }, { name: string; response: RegistrationResponseJSON }>({
      query: ({ name, response }) => ({ url: `/me/passkeys/register/finish?name=${encodeURIComponent(name)}`, method: "POST", body: response }),
      invalidatesTags: ["Security"],
    }),
    passkeyRename: b.mutation<void, { id: string; name: string }>({
      query: ({ id, name }) => ({ url: `/me/passkeys/${id}`, method: "PUT", body: { name } }), invalidatesTags: ["Security"],
    }),
    passkeyDelete: b.mutation<void, string>({
      query: (id) => ({ url: `/me/passkeys/${id}`, method: "DELETE" }), invalidatesTags: ["Security"],
    }),
    /** Login: challenge id + options (empty allowCredentials → discoverable credential / conditional UI). */
    passkeyLoginStart: b.mutation<{ id: string; publicKey: PublicKeyCredentialRequestOptionsJSON }, void>({
      query: () => ({ url: "/auth/passkey/start", method: "POST" }),
    }),
    /** Same answer + session cookie as a finished local login. Errors: 401 passkey_invalid, 403 wrong_host/admin_only/tenant_inactive. */
    passkeyLoginFinish: b.mutation<{ ok: boolean }, { id: string; response: AuthenticationResponseJSON }>({
      query: ({ id, response }) => ({ url: `/auth/passkey/finish?id=${encodeURIComponent(id)}`, method: "POST", body: response }),
    }),
  }),
});

export const {
  useMyPasskeysQuery, usePasskeyRegisterStartMutation, usePasskeyRegisterFinishMutation, usePasskeyRenameMutation,
  usePasskeyDeleteMutation, usePasskeyLoginStartMutation, usePasskeyLoginFinishMutation,
} = passkeyApi;
