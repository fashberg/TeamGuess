/* TeamGuess service worker: Web Push notifications for chat messages (backend: internal/api/push.go).
 * No fetch handler – the app is not cached or served offline by this worker; it only shows notifications and opens
 * the chat on click. Payloads never contain message texts: {type: "chat", conversationId, sender, group?, photo,
 * lang?, url}. */
"use strict";

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => event.waitUntil(self.clients.claim()));

const TEXTS = {
  de: { message: "Neue Nachricht", photo: "📷 Foto", fallback: "Neue Chat-Nachricht" },
  en: { message: "New message", photo: "📷 Photo", fallback: "New chat message" },
};

function lang(data) {
  if (data && (data.lang === "de" || data.lang === "en")) return data.lang;
  return (self.navigator.language || "de").toLowerCase().startsWith("en") ? "en" : "de";
}

/** A visible window that already shows this path (then no notification is needed). */
async function visibleClientOn(path) {
  const list = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
  return list.some((c) => {
    try {
      return c.visibilityState === "visible" && new URL(c.url).pathname === path;
    } catch {
      return false;
    }
  });
}

self.addEventListener("push", (event) => {
  let data = null;
  try {
    data = event.data ? event.data.json() : null;
  } catch {
    data = null;
  }
  event.waitUntil((async () => {
    const t = TEXTS[lang(data)];
    if (!data || data.type !== "chat" || !data.conversationId) {
      await self.registration.showNotification("TeamGuess", { body: t.fallback, icon: "/icons/icon-192.png", data: { url: "/chat" } });
      return;
    }
    const url = typeof data.url === "string" && data.url.startsWith("/") ? data.url : "/chat";
    if (await visibleClientOn(url)) return; // the conversation is open and visible right now
    const sender = typeof data.sender === "string" ? data.sender : "";
    const what = data.photo ? t.photo : t.message;
    const group = typeof data.group === "string" && data.group ? data.group : null;
    await self.registration.showNotification(group || sender || "TeamGuess", {
      body: group ? `${sender}: ${what}` : what,
      icon: "/icons/icon-192.png",
      badge: "/icons/icon-192.png",
      tag: `chat-${data.conversationId}`, // newer messages of the same conversation replace the notification
      renotify: true,
      data: { url },
    });
  })());
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const raw = event.notification.data && event.notification.data.url;
  const url = typeof raw === "string" && raw.startsWith("/") ? raw : "/chat";
  event.waitUntil((async () => {
    const list = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const same = list.find((c) => {
      try {
        return new URL(c.url).pathname === url;
      } catch {
        return false;
      }
    });
    if (same) return same.focus();
    const any = list.find((c) => "focus" in c);
    if (any) {
      try {
        const focused = await any.focus();
        if ("navigate" in focused) return await focused.navigate(url);
      } catch {
        /* fall through: open a new window */
      }
    }
    return self.clients.openWindow(url);
  })());
});

// The browser rotated the subscription: register the new one with the same server key (best effort – the app also
// re-registers on its next start).
self.addEventListener("pushsubscriptionchange", (event) => {
  event.waitUntil((async () => {
    try {
      const old = event.oldSubscription;
      const key = old && old.options ? old.options.applicationServerKey : null;
      if (!key) return;
      const sub = event.newSubscription || await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
      const json = sub.toJSON();
      await fetch("/api/push/subscriptions", {
        method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ endpoint: json.endpoint, keys: json.keys }),
      });
      if (old) {
        await fetch("/api/push/unsubscribe", {
          method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ endpoint: old.endpoint }),
        });
      }
    } catch {
      /* ignored */
    }
  })());
});
