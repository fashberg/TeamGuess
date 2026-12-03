"use client";
// "Install as app" (PWA): captures Chromium's beforeinstallprompt as early as possible (module is imported by the
// app shell, so the event is not missed before the profile page opens) and detects which install path the current
// device/browser offers, so the profile dialog can show matching, plain-language steps.
import { useEffect, useSyncExternalStore } from "react";

/** Chromium's install prompt event (not in lib.dom). */
export interface BeforeInstallPromptEvent extends Event {
  prompt(): Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed"; platform?: string }>;
}

type InstallState = { deferred: BeforeInstallPromptEvent | null; installed: boolean };
let state: InstallState = { deferred: null, installed: false };
const listeners = new Set<() => void>();
const emit = (next: Partial<InstallState>) => { state = { ...state, ...next }; listeners.forEach((l) => l()); };

if (typeof window !== "undefined") {
  window.addEventListener("beforeinstallprompt", (e) => {
    e.preventDefault(); // no mini-infobar – we offer the prompt on the profile page
    emit({ deferred: e as BeforeInstallPromptEvent });
  });
  window.addEventListener("appinstalled", () => emit({ deferred: null, installed: true }));
}

const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l); }; };
const SERVER_STATE: InstallState = { deferred: null, installed: false };

/** Captured install prompt + whether the app was just installed (appinstalled). */
export function useInstallPrompt() {
  const s = useSyncExternalStore(subscribe, () => state, () => SERVER_STATE);
  const install = async () => {
    const e = s.deferred;
    if (!e) return "unavailable" as const;
    await e.prompt();
    const { outcome } = await e.userChoice.catch(() => ({ outcome: "dismissed" as const }));
    emit({ deferred: null, ...(outcome === "accepted" ? { installed: true } : {}) }); // a prompt can be used only once
    return outcome;
  };
  return { canPrompt: !!s.deferred, installed: s.installed, install };
}

/** Running as an installed app (home screen / dock) – then the install entry is hidden. */
export function isStandalone() {
  if (typeof window === "undefined") return false;
  const mm = (q: string) => typeof window.matchMedia === "function" && window.matchMedia(q).matches;
  return mm("(display-mode: standalone)") || mm("(display-mode: fullscreen)") || mm("(display-mode: minimal-ui)")
    || (navigator as Navigator & { standalone?: boolean }).standalone === true;
}

/**
 * Install path of this device (prompt availability is checked separately):
 * - ios-safari: Share → "Add to Home Screen"; ios-other: Chrome/Firefox/… on iOS (easiest via Safari)
 * - android-firefox: menu ⋮ → "Install"; android-other: other Android browsers without a captured prompt
 * - mac-safari: File → "Add to Dock" (macOS Sonoma+); desktop-chromium: install icon in the address bar / menu
 * - unsupported: e.g. desktop Firefox
 */
export type InstallPlatform = "ios-safari" | "ios-other" | "android-firefox" | "android-other" | "mac-safari" | "desktop-chromium" | "unsupported";

export function detectPlatform(ua = typeof navigator === "undefined" ? "" : navigator.userAgent,
  touchPoints = typeof navigator === "undefined" ? 0 : navigator.maxTouchPoints ?? 0): InstallPlatform {
  // iPadOS reports itself as a Mac – but with a touch screen
  const ios = /iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && touchPoints > 1);
  if (ios) return /CriOS|FxiOS|EdgiOS|OPiOS|GSA\/|YaBrowser|DuckDuckGo|Instagram|FBAN|FBAV/.test(ua) ? "ios-other" : "ios-safari";
  if (/Android/.test(ua)) return /Firefox\//.test(ua) ? "android-firefox" : "android-other";
  if (/Chrome\/|Chromium\/|Edg\//.test(ua)) return "desktop-chromium";
  if (/Macintosh/.test(ua) && /Safari\//.test(ua) && /Version\//.test(ua)) return "mac-safari";
  return "unsupported";
}

/**
 * Points the manifest link at the tenant-specific manifest (name "<Tenant> – TeamGuess") and sets the iOS home
 * screen title, once the tenant is known. Works in single mode with several tenants too (host alone is ambiguous).
 */
export function useTenantManifest(tenant?: { slug: string; name: string } | null) {
  const slug = tenant?.slug;
  const name = tenant?.name;
  useEffect(() => {
    if (!slug || !name) return;
    const link = document.querySelector<HTMLLinkElement>('link[rel="manifest"]');
    const href = `/manifest.webmanifest?t=${encodeURIComponent(slug)}`;
    if (link && link.getAttribute("href") !== href) link.setAttribute("href", href);
    const title = document.querySelector<HTMLMetaElement>('meta[name="apple-mobile-web-app-title"]');
    if (title) title.content = name.length <= 15 ? name : "TeamGuess";
  }, [slug, name]);
}
