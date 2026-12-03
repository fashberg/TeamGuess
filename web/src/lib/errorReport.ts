// Reports errors that never reach the API to the server log (POST /api/client-errors → "client error" in the
// super admin log viewer): uncaught JavaScript errors, unhandled promise rejections, render crashes (error
// boundary) and network failures of API calls. API error responses are logged by the server itself.

type Kind = "js" | "rejection" | "render" | "network";

const MAX_PER_PAGE_LOAD = 10;
const seen = new Set<string>();

// Browser noise without a real defect behind it
const IGNORE = [/ResizeObserver loop/i, /^Script error\.?$/i, /AbortError/i, /The user aborted a request/i, /Load failed$/i];

export function reportClientError(kind: Kind, message: string, extra: { stack?: string; endpoint?: string } = {}) {
  if (typeof window === "undefined" || !message || IGNORE.some((re) => re.test(message))) return;
  if (kind === "network" && !navigator.onLine) return; // the device is offline – nothing the app can fix
  const key = `${kind}|${message}|${extra.endpoint ?? ""}`;
  if (seen.has(key) || seen.size >= MAX_PER_PAGE_LOAD) return;
  seen.add(key);
  const body = JSON.stringify({ kind, message: message.slice(0, 500), stack: extra.stack?.slice(0, 2000), endpoint: extra.endpoint,
    page: window.location.pathname, agent: navigator.userAgent });
  // keepalive: the report survives a navigation/reload triggered by the error
  fetch("/api/client-errors", { method: "POST", credentials: "include", keepalive: true, headers: { "Content-Type": "application/json" }, body })
    .catch(() => { /* reporting must never cause further errors */ });
}

let installed = false;

/** Global handlers for uncaught errors and unhandled promise rejections (once per page load). */
export function installErrorReporting() {
  if (installed || typeof window === "undefined") return;
  installed = true;
  window.addEventListener("error", (e) => {
    reportClientError("js", e.message || String(e.error), { stack: e.error instanceof Error ? e.error.stack : `${e.filename}:${e.lineno}:${e.colno}` });
  });
  window.addEventListener("unhandledrejection", (e) => {
    const r = e.reason;
    reportClientError("rejection", r instanceof Error ? r.message : typeof r === "string" ? r : JSON.stringify(r) ?? "unknown", { stack: r instanceof Error ? r.stack : undefined });
  });
}
