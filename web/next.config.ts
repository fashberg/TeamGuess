import type { NextConfig } from "next";
import createNextIntlPlugin from "next-intl/plugin";

const isDev = process.env.NODE_ENV === "development";

// Content Security Policy and X-Frame-Options: set by src/middleware.ts (per-request nonce; the lobby screen may be
// framed by one origin per tenant) so there is exactly one CSP.
const securityHeaders = [
  { key: "X-Content-Type-Options", value: "nosniff" },
  { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
  // Camera: take profile photo (manual tenants)
  { key: "Permissions-Policy", value: "camera=(self), microphone=(), geolocation=(), payment=(), usb=()" },
  ...(isDev ? [] : [{ key: "Strict-Transport-Security", value: "max-age=31536000" }]),
];

const nextConfig: NextConfig = {
  // E2E against a production build (pnpm e2e:prod) builds into its own directory, next to the dev server's .next
  distDir: process.env.NEXT_DIST_DIR || ".next",
  // The /api proxy (middleware rewrite to API_URL) must not abort long requests: AI translations take up to ~1 min,
  // a tenant restore uploads and imports up to TENANT_IMPORT_MAX_MB for up to 30 min (production routes /api past
  // Next.js via the ingress/reverse proxy) and the proxied request body may be that large too (Next.js cuts it at
  // 10 MB by default and the upload stalls)
  experimental: { proxyTimeout: 30 * 60_000, middlewareClientMaxBodySize: "1100mb" },
  output: "standalone",
  poweredByHeader: false,
  // /api, /audio, /sbom.json and /.well-known/oauth-* are proxied to the Go backend by src/middleware.ts, which reads
  // API_URL at request time (rewrites here would freeze the upstream into the build output).
  async headers() {
    return [
      { source: "/:path*", headers: securityHeaders },
      // Invite/login links contain tokens in the URL → never pass them on as referrer
      { source: "/invite/:path*", headers: [{ key: "Referrer-Policy", value: "no-referrer" }] },
      { source: "/login/verify/:path*", headers: [{ key: "Referrer-Policy", value: "no-referrer" }] },
      // lobby screen links carry their access code in the URL (?authcode=)
      { source: "/:slug/dashboard", headers: [{ key: "Referrer-Policy", value: "no-referrer" }] },
      // Web Push service worker (public/sw.js): always revalidated so updates reach the devices, scope = whole app
      { source: "/sw.js", headers: [{ key: "Cache-Control", value: "no-cache" }, { key: "Service-Worker-Allowed", value: "/" }] },
    ];
  },
};

export default createNextIntlPlugin("./src/i18n/request.ts")(nextConfig);
