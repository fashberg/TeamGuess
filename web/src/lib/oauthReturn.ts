// MCP OAuth consent (/oauth/authorize): a user who isn't signed in goes through the normal login first and comes
// back to the consent page afterwards. localStorage (not sessionStorage): email login links may open a new tab.
const KEY = "tg_oauth_return";
const MAX_AGE_MS = 15 * 60_000;

export function saveOAuthReturn(url: string) {
  try { localStorage.setItem(KEY, JSON.stringify({ url, at: Date.now() })); } catch { /* storage blocked */ }
}

/** The pending consent URL (same-origin path only), removed when read; null if none or expired. */
export function takeOAuthReturn(): string | null {
  try {
    const raw = localStorage.getItem(KEY);
    if (!raw) return null;
    localStorage.removeItem(KEY);
    const { url, at } = JSON.parse(raw) as { url?: string; at?: number };
    if (typeof url !== "string" || !url.startsWith("/oauth/authorize?") || !at || Date.now() - at > MAX_AGE_MS) return null;
    return url;
  } catch { return null; }
}
