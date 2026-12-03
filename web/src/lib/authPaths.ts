// Sign-in endpoint paths in one place ("easier login with the same security") plus the shared types. No imports, so
// api.ts, manualApi.ts and authApi.ts can all use it without import cycles.
import type { ChallengeResponse } from "./types";

export const AUTH_PATHS = {
  /** POST {login, password, tenant?} → session, TOTP challenge, or 202 {codeRequired, challenge} (weak password). */
  localLogin: "/auth/local/login",
  /** POST {challenge, pin} → session (second step after a weak password). */
  localLoginCode: "/auth/local/login/code",
  /** GET → invitation info; POST {mode: "play"|"password", password?} → session or admin TOTP challenge. */
  invite: (token: string) => `/auth/invite/${token}`,
  /** POST {setup, mode: "play"} or {setup, password, code?} → session or admin TOTP challenge. */
  emailPassword: "/auth/email/password",
  /** POST {password} → {strength} (signed in; rate limited, never logged). */
  passwordCheck: "/me/password/check",
  /** POST {password, invite?|setup?} → {strength} before a session exists (invite page, after the email code). */
  passwordCheckPublic: "/auth/password/check",
  /** Set/change own password: {current?, password, code?} → {ok, strength, level, sessionExpiresAt} (403 reauth_required). */
  myPassword: "/me/password",
  myPasswordMethod: "PUT" as const,
  /** GET → SecurityInfo. */
  mySecurity: "/me/security",
  /** POST → ends all sessions of the account (this one included). */
  logoutAll: "/me/logout-everywhere",
  /** Email-only session older than 10 min: POST → mails a code; POST {pin} → may set the first password / add passkeys for 10 min. */
  reauthStart: "/me/reauth/start",
  reauthVerify: "/me/reauth/verify",
  /** Self-service account deletion: POST → {code, expiresIn, retentionDays} (code shown in the dialog); POST {code} → {ok, purgeAt}. */
  deleteAccountStart: "/me/delete/start",
  deleteAccount: "/me/delete",
};

export type PasswordStrength = "weak" | "medium" | "strong";
/** none = no password (email code only), weak/medium/strong = password class, secure = passkey or password + TOTP. */
export type SecurityLevel = "none" | PasswordStrength | "secure";

/**
 * Result of a sign-in step: session set ({ok}), admin TOTP setup/prompt (challenge + stage) or – password login with
 * a weak password – an email code is required (codeRequired + challenge).
 */
export type LoginStepResult = Partial<ChallengeResponse> & { ok?: boolean; codeRequired?: boolean; expiresIn?: number };

/** Error codes meaning "this needs a fresh confirmation" (email-only session) → reauth by email code first. */
export const REAUTH_ERRORS = ["reauth_required"];
