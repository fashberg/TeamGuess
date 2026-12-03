"use client";
// Web Push for chat messages on this device: support detection, service worker registration (public/sw.js),
// subscribing/unsubscribing and keeping the server's subscription current (backend: internal/api/push.go).
// "Enabled on this device" = notification permission granted, the browser holds a push subscription and the server
// knows it for the signed-in account (localStorage "tg-push" remembers which account subscribed this browser, so a
// different person signing in on a shared browser is never subscribed silently).
import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { detectPlatform, isStandalone } from "./pwaInstall";
import { pushApi, usePushDevicesQuery, usePushSubscribeMutation, usePushUnsubscribeMutation } from "./pushApi";
import { useAppDispatch } from "./hooks";

const STORE_KEY = "tg-push";
type Stored = { userId: string; id: string; key: string };

/** supported | ios-install (iPhone/iPad: only in the app installed to the home screen, iOS 16.4+) | unsupported */
export type PushSupport = "supported" | "ios-install" | "unsupported";

export function pushSupport(): PushSupport {
  if (typeof window === "undefined") return "unsupported";
  if (window.isSecureContext && "serviceWorker" in navigator && "PushManager" in window && "Notification" in window) return "supported";
  const p = detectPlatform();
  if ((p === "ios-safari" || p === "ios-other") && !isStandalone()) return "ios-install";
  return "unsupported";
}

function readStored(): Stored | null {
  try {
    const raw = window.localStorage.getItem(STORE_KEY);
    return raw ? (JSON.parse(raw) as Stored) : null;
  } catch {
    return null;
  }
}

function writeStored(v: Stored | null) {
  try {
    if (v) window.localStorage.setItem(STORE_KEY, JSON.stringify(v));
    else window.localStorage.removeItem(STORE_KEY);
  } catch {
    /* storage blocked: the device simply isn't remembered */
  }
}

function b64urlBytes(s: string) {
  const pad = "=".repeat((4 - (s.length % 4)) % 4);
  const bin = atob((s + pad).replace(/-/g, "+").replace(/_/g, "/"));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function sameKey(sub: PushSubscription, key: string) {
  const k = sub.options?.applicationServerKey;
  if (!k) return false;
  const a = new Uint8Array(k), b = b64urlBytes(key);
  return a.length === b.length && a.every((x, i) => x === b[i]);
}

async function fetchKey(): Promise<string> {
  const r = await fetch("/api/push/key", { credentials: "include" });
  if (!r.ok) throw new Error(`push key: ${r.status}`);
  return ((await r.json()) as { publicKey: string }).publicKey;
}

/** Registers the service worker and returns a push subscription for the server key (re-subscribes on a key change). */
async function subscribeBrowser(key: string): Promise<PushSubscription> {
  const reg = await navigator.serviceWorker.register("/sw.js", { scope: "/" });
  await navigator.serviceWorker.ready;
  let sub = await reg.pushManager.getSubscription();
  if (sub && !sameKey(sub, key)) {
    await sub.unsubscribe().catch(() => undefined);
    sub = null;
  }
  return sub ?? reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64urlBytes(key) });
}

async function currentSubscription(): Promise<PushSubscription | null> {
  const reg = await navigator.serviceWorker.getRegistration("/");
  return reg ? reg.pushManager.getSubscription() : null;
}

function subscriptionBody(sub: PushSubscription) {
  const j = sub.toJSON();
  return { endpoint: j.endpoint ?? sub.endpoint, keys: { p256dh: j.keys?.p256dh ?? "", auth: j.keys?.auth ?? "" } };
}

// change counter shared by all hook instances (hint + settings stay in sync after enabling/disabling)
let version = 0;
const listeners = new Set<() => void>();
const bump = () => { version++; listeners.forEach((l) => l()); };
const subscribeVersion = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l); }; };

/** Push state of this device for the signed-in account plus enable/disable. */
export function usePush(userId?: string) {
  const v = useSyncExternalStore(subscribeVersion, () => version, () => 0);
  const [support, setSupport] = useState<PushSupport | null>(null);
  const [permission, setPermission] = useState<NotificationPermission>("default");
  const [endpoint, setEndpoint] = useState<string | null | undefined>(undefined); // undefined = still checking
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const s = pushSupport();
    setSupport(s);
    if (s !== "supported") { setEndpoint(null); return; }
    setPermission(Notification.permission);
    currentSubscription().then((sub) => setEndpoint(sub?.endpoint ?? null)).catch(() => setEndpoint(null));
  }, [v]);
  const { data: devices } = usePushDevicesQuery(undefined, { skip: support !== "supported" || !userId });
  const [subscribe] = usePushSubscribeMutation();
  const [unsubscribe] = usePushUnsubscribeMutation();
  const stored = support === "supported" ? readStored() : null;
  const enabled = !!endpoint && permission === "granted" && !!userId && stored?.userId === userId
    && !!devices?.devices.some((d) => d.id === stored.id);
  const ready = support !== null && (support !== "supported" || (endpoint !== undefined && (!userId || devices !== undefined)));

  /** Asks for permission (must run in a click handler) and subscribes this device. */
  const enable = useCallback(async (): Promise<"ok" | "denied" | "error"> => {
    if (!userId || pushSupport() !== "supported") return "error";
    setBusy(true);
    try {
      const perm = Notification.permission === "granted" ? "granted" : await Notification.requestPermission();
      if (perm !== "granted") return "denied";
      const key = await fetchKey();
      const sub = await subscribeBrowser(key);
      const { id } = await subscribe(subscriptionBody(sub)).unwrap();
      writeStored({ userId, id, key });
      return "ok";
    } catch {
      return "error";
    } finally {
      setBusy(false);
      bump();
    }
  }, [userId, subscribe]);

  /** Unsubscribes this device (server and browser). */
  const disable = useCallback(async () => {
    setBusy(true);
    try {
      const sub = await currentSubscription();
      if (sub) {
        await unsubscribe(sub.endpoint).unwrap().catch(() => undefined);
        await sub.unsubscribe().catch(() => undefined);
      }
      writeStored(null);
    } finally {
      setBusy(false);
      bump();
    }
  }, [unsubscribe]);

  return { support, permission, enabled, ready, busy, enable, disable, devices: devices?.devices ?? [], currentId: stored?.id };
}

let syncedFor = ""; // once per page load and account

/**
 * App start: re-registers this device's subscription when this account enabled push here before (refreshes the
 * session it belongs to after a new sign-in, follows a rotated subscription or a new server key). Never prompts.
 */
export function usePushSync(userId?: string, skip?: boolean) {
  const dispatch = useAppDispatch();
  useEffect(() => {
    if (!userId || skip || syncedFor === userId || pushSupport() !== "supported" || Notification.permission !== "granted") return;
    const stored = readStored();
    if (stored?.userId !== userId) return;
    syncedFor = userId;
    (async () => {
      const key = await fetchKey();
      const sub = await subscribeBrowser(key);
      const r = await fetch("/api/push/subscriptions", {
        method: "POST", credentials: "include", headers: { "Content-Type": "application/json" }, body: JSON.stringify(subscriptionBody(sub)),
      });
      if (!r.ok) return;
      const { id } = (await r.json()) as { id: string };
      writeStored({ userId, id, key });
      dispatch(pushApi.util.invalidateTags(["PushDevices"]));
      bump();
    })().catch(() => undefined);
  }, [userId, skip, dispatch]);
}
