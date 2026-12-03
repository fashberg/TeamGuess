// Sign-in levels ("easier login with the same security"): endpoint paths in one place plus the new endpoints
// (password login with an extra email code, live password strength, own password, sign out everywhere).
// Paths: authPaths.ts (shared with api.ts / manualApi.ts).
import { api } from "./api";
import { AUTH_PATHS, type PasswordStrength, type LoginStepResult } from "./authPaths";

export * from "./authPaths";

const authApi = api.injectEndpoints({
  endpoints: (b) => ({
    localLoginCode: b.mutation<LoginStepResult, { challenge: string; pin: string }>({
      query: (body) => ({ url: AUTH_PATHS.localLoginCode, method: "POST", body }),
    }),
    passwordCheck: b.mutation<{ strength: PasswordStrength; policy?: string | null; minLength?: number }, { password: string; invite?: string; setup?: string }>({
      query: ({ password, invite, setup }) => invite || setup
        ? { url: AUTH_PATHS.passwordCheckPublic, method: "POST", body: { password, invite, setup } }
        : { url: AUTH_PATHS.passwordCheck, method: "POST", body: { password } },
    }),
    /** `new` is sent as well for backends that still read the old field name. */
    setMyPassword: b.mutation<{ ok?: boolean; strength?: PasswordStrength; sessionExpiresAt?: string | null }, { current?: string; password: string; code?: string }>({
      query: ({ current, password, code }) => ({
        url: AUTH_PATHS.myPassword, method: AUTH_PATHS.myPasswordMethod, body: { current: current || undefined, password, new: password, code: code || undefined },
      }),
      invalidatesTags: ["Security", "Me"],
    }),
    logoutAll: b.mutation<{ ok: boolean }, void>({ query: () => ({ url: AUTH_PATHS.logoutAll, method: "POST" }) }),
    reauthStart: b.mutation<{ ok: boolean; expiresIn: number; codeLength: number }, void>({
      query: () => ({ url: AUTH_PATHS.reauthStart, method: "POST" }),
    }),
    reauthVerify: b.mutation<{ ok: boolean; validFor: number }, string>({
      query: (pin) => ({ url: AUTH_PATHS.reauthVerify, method: "POST", body: { pin } }), invalidatesTags: ["Security"],
    }),
    deleteAccountStart: b.mutation<{ code: string; expiresIn: number; retentionDays: number }, void>({
      query: () => ({ url: AUTH_PATHS.deleteAccountStart, method: "POST" }),
    }),
    deleteAccount: b.mutation<{ ok: boolean; purgeAt: string; retentionDays: number }, string>({
      query: (code) => ({ url: AUTH_PATHS.deleteAccount, method: "POST", body: { code } }),
    }),
  }),
});

export const {
  useLocalLoginCodeMutation, usePasswordCheckMutation, useSetMyPasswordMutation, useLogoutAllMutation, useReauthStartMutation, useReauthVerifyMutation,
  useDeleteAccountStartMutation, useDeleteAccountMutation,
} = authApi;
