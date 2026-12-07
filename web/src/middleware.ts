// Content Security Policy with a per-request nonce: scripts only run with a matching nonce ('strict-dynamic'
// additionally trusts chunks loaded by them) – no more 'unsafe-inline' for scripts.
// Next.js reads the nonce from the request's CSP header and applies it to its own scripts;
// our own inline scripts (MUI InitColorSchemeScript) get it via x-nonce (see app/layout.tsx).
import { NextResponse, type NextRequest } from "next/server";

const isDev = process.env.NODE_ENV === "development";

function buildCsp(nonce: string, frameAncestors = "'none'") {
  return [
    "default-src 'self'",
    "img-src 'self' data: blob:",
    "media-src 'self' blob:",
    "font-src 'self' data:",
    // MUI/Emotion set inline styles (no nonce here – otherwise 'unsafe-inline' would be ignored)
    "style-src 'self' 'unsafe-inline'",
    // Dev server (React Refresh) needs eval
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${isDev ? " 'unsafe-eval'" : ""}`,
    // WebSocket: ws:/wss: (dev: directly :8080)
    "connect-src 'self' ws: wss:",
    "worker-src 'self' blob:",
    "manifest-src 'self'",
    "object-src 'none'",
    `frame-ancestors ${frameAncestors}`,
    "base-uri 'self'",
    "form-action 'self'",
  ].join("; ");
}

// Subdomain mode (BASE_DOMAIN set, read at runtime – Next.js passes the server's process.env into the middleware
// sandbox): <base> = product landing page, www.<base> → 301 to <base>, admin.<base> = local admin login + /admin,
// <slug>.<base> = tenant host with a fixed tenant (/login = that tenant's login). Empty = single mode (unchanged).
type HostKind = { kind: "single" } | { kind: "landing" } | { kind: "www" } | { kind: "admin" } | { kind: "tenant"; slug: string };

function baseDomain() {
  return (process.env.BASE_DOMAIN ?? "").trim().toLowerCase().replace(/^\.+|\.+$/g, "");
}

/** Request host (X-Forwarded-Host behind ingress-nginx, else Host) without port, lower case. */
function requestHost(req: NextRequest) {
  const raw = (req.headers.get("x-forwarded-host") ?? req.headers.get("host") ?? "").split(",")[0].trim();
  return { raw, name: raw.replace(/:\d+$/, "").toLowerCase() };
}

function classify(host: string, base: string): HostKind {
  if (!base) return { kind: "single" };
  if (host === base) return { kind: "landing" };
  if (!host.endsWith(`.${base}`)) return { kind: "single" }; // unknown host (pod IP, probes …): no routing
  const label = host.slice(0, -base.length - 1);
  if (label === "www") return { kind: "www" };
  if (label === "admin") return { kind: "admin" };
  if (/^[a-z0-9-]+$/.test(label)) return { kind: "tenant", slug: label };
  return { kind: "single" };
}

/** Routing decision for a host: rewrite (internal path), redirect (external path) or pass through. */
function route(kind: HostKind, path: string, hasRef = false): { rewrite?: string; redirect?: string } {
  switch (kind.kind) {
    case "landing":
      if (path === "/") return { rewrite: "/landing" };
      if (path === "/privacy-impress.html") return { rewrite: "/legal" }; // legal notice + privacy notices
      if (path === "/version") return {};
      return { redirect: "/" }; // no app/login on the product website
    case "admin":
      if (path === "/") return { redirect: "/admin" };
      if (path === "/login") return { rewrite: "/login/local" }; // admin host: local admin login only
      if (path === "/login/local") return { redirect: "/login" };
      if (path.startsWith("/login/") || path === "/landing" || path.startsWith("/landing/")) return { redirect: "/login" };
      return {};
    case "tenant":
      if (path === "/login") return { rewrite: `/login/${kind.slug}` };
      // Short invite/login links (https://<slug>.<base>/?ref=…) → the tenant login keeps the invite code
      if (path === "/" && hasRef) return { redirect: "/login" };
      if (path === "/landing" || path.startsWith("/landing/")) return { redirect: "/" };
      // /login/<other tenant> → this tenant's login; /login/local (admin login) and /login/verify stay
      if (/^\/login\/[^/]+\/?$/.test(path) && !/^\/login\/(local|verify)\/?$/.test(path)) return { redirect: "/login" };
      return {};
    default:
      // Single mode: the landing page only exists on the base domain
      if (path === "/landing" || path.startsWith("/landing/") || path === "/legal") return { redirect: "/" };
      return {};
  }
}

// Go API upstream for the same-origin proxy below, read per request from the web container's runtime environment
// (API_URL, image default http://teamguess-api:8080; local dev: http://localhost:8080). Not a next.config rewrite:
// those are frozen into the build output, so one image could not serve docker compose, Helm releases and k8s alike.
// Production reverse proxies (ingress, Caddy) route /api, /ws and /.well-known/oauth-* straight to the API; this
// proxy covers local dev, setups without such routing and the MCP aliases below. WebSockets (/ws) are not proxied.
function apiUpstream() {
  return (process.env.API_URL || "http://localhost:8080").trim().replace(/\/+$/, "");
}

/** Upstream URL for paths served by the Go API, or null for pages. */
function apiProxyTarget(pathname: string, search: string): string | null {
  const up = apiUpstream();
  if (pathname.startsWith("/api/")) return `${up}${pathname}${search}`;
  // The API serves music/sounds and the SBOM only to signed-in users; the old paths stay valid
  const audio = pathname.match(/^\/audio\/([^/]+)$/);
  if (audio) return `${up}/api/media/audio/${audio[1]}${search}`;
  if (pathname === "/sbom.json") return `${up}/api/about/sbom${search}`;
  // MCP server OAuth metadata (RFC 9728/8414) lives at the host root
  if (/^\/\.well-known\/oauth-(protected-resource|authorization-server)(\/|$)/.test(pathname)) return `${up}${pathname}${search}`;
  return null;
}

// Lobby screen /<slug>/dashboard: a tenant admin may allow one origin to frame it (API: GET /api/lobby/{slug}/embed,
// validated server-side). Cached briefly per slug; on errors the page stays unframeable.
const DASHBOARD_RE = /^\/([a-z0-9-]+)\/dashboard\/?$/i;
const EMBED_TTL_MS = 30_000;
const ORIGIN_RE = /^https?:\/\/(\*\.)?[a-z0-9.-]+(:\d{1,5})?$/;
const embedCache = new Map<string, { origin: string; at: number }>();

async function lobbyEmbedOrigin(slug: string, host: string, proto: string): Promise<string> {
  const key = `${host}|${slug.toLowerCase()}`;
  const hit = embedCache.get(key);
  if (hit && Date.now() - hit.at < EMBED_TTL_MS) return hit.origin;
  let origin = "";
  try {
    const r = await fetch(`${apiUpstream()}/api/lobby/${encodeURIComponent(slug)}/embed`, {
      headers: { "X-Forwarded-Host": host, "X-Forwarded-Proto": proto }, cache: "no-store", signal: AbortSignal.timeout(2000),
    });
    if (r.ok) {
      const o = String(((await r.json()) as { origin?: string }).origin ?? "");
      if (ORIGIN_RE.test(o)) origin = o;
    }
  } catch { /* API unreachable: not frameable */ }
  if (embedCache.size > 1000) embedCache.clear();
  embedCache.set(key, { origin, at: Date.now() });
  return origin;
}

function isMcpRequest(req: NextRequest) {
  const ct = req.headers.get("content-type") ?? "", accept = req.headers.get("accept") ?? "";
  if (req.headers.has("next-action")) return false; // server actions
  if (req.method === "POST") return ct.includes("application/json");
  if (req.method === "GET") return accept.includes("text/event-stream") && !accept.includes("text/html");
  return req.method === "DELETE" && req.headers.has("mcp-session-id");
}

export async function middleware(req: NextRequest) {
  // API paths: proxy to the Go backend (external rewrite = streamed by the Next.js server, honours proxyTimeout)
  const upstream = apiProxyTarget(req.nextUrl.pathname, req.nextUrl.search);
  if (upstream) return NextResponse.rewrite(upstream);

  const base = baseDomain();
  const host = requestHost(req);
  const kind = classify(host.name, base);
  const proto = (req.headers.get("x-forwarded-proto")?.split(",")[0].trim() || req.nextUrl.protocol.replace(/:$/, "")) || "https";
  const { pathname, search } = req.nextUrl;

  if (kind.kind === "www") {
    const port = isDev ? host.raw.match(/:\d+$/)?.[0] ?? "" : "";
    return NextResponse.redirect(`${isDev ? proto : "https"}://${base}${port}${pathname}${search}`, 301);
  }
  // MCP clients given just the host (https://<tenant host>) talk to "/": JSON-RPC POSTs, SSE GETs and session DELETEs
  // go to the MCP endpoint (?via=root: the API then points them at the root metadata; a header would not survive the
  // rewrite proxy); browsers keep the normal page
  if (pathname === "/" && (kind.kind === "tenant" || kind.kind === "single") && isMcpRequest(req)) {
    return NextResponse.rewrite(`${apiUpstream()}/api/mcp?via=root`);
  }
  // short alias https://<tenant host>/mcp (no page there): always the MCP endpoint
  if (pathname === "/mcp" && (kind.kind === "tenant" || kind.kind === "single")) {
    return NextResponse.rewrite(`${apiUpstream()}/api/mcp?via=mcp`);
  }
  const r = route(kind, pathname, req.nextUrl.searchParams.has("ref"));
  if (r.redirect) return NextResponse.redirect(new URL(`${r.redirect}${search}`, `${proto}://${host.raw}`));

  // Internal rewrite target: clone nextUrl (same origin as Next.js sees it) – an URL built from req.url with
  // X-Forwarded-Proto: https would be treated as an external proxy target behind ingress
  const target = () => { const u = req.nextUrl.clone(); u.pathname = r.rewrite!; return u; };

  // Prefetches (only matched for the host routing above) need no nonce
  const prefetch = req.headers.has("next-router-prefetch") || req.headers.get("purpose") === "prefetch";
  if (prefetch) {
    return r.rewrite ? NextResponse.rewrite(target()) : NextResponse.next();
  }

  const nonce = btoa(crypto.randomUUID());
  const dash = pathname.match(DASHBOARD_RE);
  const embed = dash ? await lobbyEmbedOrigin(dash[1], host.raw, proto) : "";
  const csp = buildCsp(nonce, embed ? `'self' ${embed}` : "'none'");
  const headers = new Headers(req.headers);
  headers.set("x-nonce", nonce);
  headers.set("Content-Security-Policy", csp);
  const res = r.rewrite
    ? NextResponse.rewrite(target(), { request: { headers } })
    : NextResponse.next({ request: { headers } });
  res.headers.set("Content-Security-Policy", csp);
  // legacy browsers: X-Frame-Options can't name an origin → only left out where a tenant allowed framing
  if (!embed) res.headers.set("X-Frame-Options", "DENY");
  return res;
}

export const config = {
  matcher: [
    {
      // Pages (HTML/RSC incl. prefetches – host routing must apply to them too); API proxy, static files and
      // images, the service worker (/sw.js, Web Push) and the OAuth metadata (/.well-known/oauth-*, MCP server) need
      // neither a nonce nor host routing
      source: "/((?!api/|\\.well-known/|audio/|sbom\\.json|_next/static|_next/image|icon\\.svg|icons/|screens/|manifest\\.webmanifest|sw\\.js|favicon\\.ico).*)",
    },
    // Same-origin proxy to the Go API (apiProxyTarget)
    "/api/:path*",
    "/audio/:file",
    "/sbom.json",
    "/.well-known/oauth-protected-resource/:path*",
    "/.well-known/oauth-authorization-server/:path*",
  ],
};
