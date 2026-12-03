"use client";
// Passkey sign-in helpers: feature detection, the explicit "Sign in with passkey" ceremony, conditional UI
// (browser autofill on the username field) and the one-time "add a passkey" suggestion after a password login.
import { useCallback, useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { WebAuthnAbortService, browserSupportsWebAuthnAutofill, startAuthentication, startRegistration } from "@simplewebauthn/browser";
import { api, errorCode, useAuthConfigQuery } from "./api";
import { useAppDispatch } from "./hooks";
import { usePasskeyLoginFinishMutation, usePasskeyLoginStartMutation, usePasskeyRegisterFinishMutation, usePasskeyRegisterStartMutation } from "./passkeyApi";

/** The browser has WebAuthn at all (checked after mount → no hydration mismatch). */
export function useWebAuthnSupported() {
  const [ok, setOk] = useState(false);
  useEffect(() => { setOk(typeof window !== "undefined" && typeof window.PublicKeyCredential === "function"); }, []);
  return ok;
}

/** Passkeys offered: backend reports them (/api/auth/config passkeys) and the browser supports WebAuthn. */
export function usePasskeysAvailable() {
  const { data: cfg } = useAuthConfigQuery();
  return useWebAuthnSupported() && !!cfg?.passkeys;
}

/** User cancelled, timed out or another ceremony replaced this one → no error message. */
export function isSilentWebAuthnError(e: unknown) {
  const x = e as { name?: string; code?: string } | undefined;
  return x?.name === "NotAllowedError" || x?.name === "AbortError" || x?.code === "ERROR_CEREMONY_ABORTED";
}

/** Error code for the UI: API error code, "passkey_exists" (already registered) or "passkey_failed". */
export function passkeyErrorCode(e: unknown) {
  const api = errorCode(e);
  if (api) return api;
  if ((e as { code?: string } | undefined)?.code === "ERROR_AUTHENTICATOR_PREVIOUSLY_REGISTERED") return "passkey_exists";
  return "passkey_failed";
}

/** Default label for a new passkey: the device/browser family from the user agent ("iPhone", "Mac", …). */
export function defaultPasskeyName() {
  if (typeof navigator === "undefined") return "";
  const ua = navigator.userAgent;
  const device = /iPhone/.test(ua) ? "iPhone" : /iPad/.test(ua) ? "iPad" : /Android/.test(ua) ? "Android"
    : /Mac OS X/.test(ua) ? "Mac" : /Windows/.test(ua) ? "Windows" : /Linux/.test(ua) ? "Linux" : "";
  const browser = /Edg\//.test(ua) ? "Edge" : /Firefox\//.test(ua) ? "Firefox" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : "";
  return [device, browser].filter(Boolean).join(" · ");
}

/** Register a passkey for the signed-in account (e.g. right after "play now" on the invite page). */
export function usePasskeyRegister() {
  const [start] = usePasskeyRegisterStartMutation();
  const [finish] = usePasskeyRegisterFinishMutation();
  return useCallback(async (name: string) => {
    const opts = await start().unwrap();
    const response = await startRegistration({ optionsJSON: opts.publicKey });
    await finish({ name, response }).unwrap();
  }, [start, finish]);
}

/**
 * Passkey sign-in: `signIn()` for the button, plus conditional UI (autofill suggestions on the field with
 * autoComplete="username webauthn") while `autofill` is true. On success the API state is reset and the router moves on.
 */
export function usePasskeyLogin({ redirectTo = "/", autofill = false }: { redirectTo?: string; autofill?: boolean } = {}) {
  const available = usePasskeysAvailable();
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [start] = usePasskeyLoginStartMutation();
  const [finish] = usePasskeyLoginFinishMutation();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  /** onCredential: the browser returned a credential (autofill: from now on the form counts as busy). */
  const run = useCallback(async (browserAutofill: boolean, onCredential?: () => void) => {
    const opts = await start().unwrap();
    const response = await startAuthentication({ optionsJSON: opts.publicKey, useBrowserAutofill: browserAutofill });
    onCredential?.();
    await finish({ id: opts.id, response }).unwrap();
    dispatch(api.util.resetApiState());
    router.replace(redirectTo);
  }, [start, finish, dispatch, router, redirectTo]);

  const signIn = useCallback(async () => {
    setError(null);
    setBusy(true);
    try {
      await run(false);
    } catch (e) {
      if (alive.current && !isSilentWebAuthnError(e)) setError(passkeyErrorCode(e));
    } finally {
      if (alive.current) setBusy(false);
    }
  }, [run]);

  // Conditional UI: one pending autofill request while the form is shown (a button click replaces it)
  useEffect(() => {
    if (!available || !autofill) return;
    let cancelled = false;
    let picked = false; // only a picked credential marks the form busy (a button click aborts this request)
    void (async () => {
      try {
        if (!(await browserSupportsWebAuthnAutofill()) || cancelled) return;
        await run(true, () => { picked = true; if (alive.current) { setError(null); setBusy(true); } });
      } catch (e) {
        if (picked && alive.current && !isSilentWebAuthnError(e)) setError(passkeyErrorCode(e));
      } finally {
        if (picked && alive.current) setBusy(false);
      }
    })();
    return () => { cancelled = true; WebAuthnAbortService.cancelCeremony(); };
  }, [available, autofill, run]);

  return { available, signIn, busy, error, clearError: () => setError(null) };
}

const OFFER_PENDING = "tg_passkey_offer"; // sessionStorage: signed in with a password in this session
const OFFER_DISMISSED = "tg_passkey_offer_dismissed"; // localStorage: suggestion dismissed for good

/** Call after a successful password login: the app may then suggest adding a passkey once. */
export function markPasswordLogin() {
  try { sessionStorage.setItem(OFFER_PENDING, "1"); } catch { /* storage blocked */ }
}

/** Suggestion state (read after mount): pending password login in this session and not dismissed before. */
export function usePasskeyOfferState() {
  const [show, setShow] = useState(false);
  useEffect(() => {
    try { setShow(sessionStorage.getItem(OFFER_PENDING) === "1" && localStorage.getItem(OFFER_DISMISSED) !== "1"); } catch { setShow(false); }
  }, []);
  const dismiss = () => {
    setShow(false);
    try { localStorage.setItem(OFFER_DISMISSED, "1"); sessionStorage.removeItem(OFFER_PENDING); } catch { /* ignore */ }
  };
  return { show, dismiss };
}
