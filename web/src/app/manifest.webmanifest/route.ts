// Web app manifest per tenant (installable "TeamGuess" app on the home screen).
// The tenant comes from `?t=<slug>` (set by the app shell once /me is known, see InstallManifestLink) or else from
// the host: tenant subdomain (subdomain mode) or the fixed TENANT (single mode). Landing/admin hosts and unknown
// tenants get the generic manifest. Only public tenant info is used (/api/auth/tenant/<slug>, /api/auth/config).
import type { NextRequest } from "next/server";
import { brandColors, sanitizeBrand, type Brand } from "@/lib/brand";

export const dynamic = "force-dynamic";

const apiUrl = process.env.API_URL ?? "http://localhost:8080";

// Theme/background colour per skin (dark background = splash screen, matches the app's dark mode)
const SKIN_COLORS: Record<string, { theme: string; background: string }> = {
  default: { theme: "#6c4dff", background: "#0f1020" },
  arcade: { theme: "#7b2cff", background: "#0b0820" },
  notebook: { theme: "#c0563b", background: "#1f1a14" },
  glass: { theme: "#6366f1", background: "#0d0b26" },
  rocket: { theme: "#3557f5", background: "#090e2c" },
  slate: { theme: "#35576a", background: "#131619" },
};

type TenantInfo = { slug: string; name: string; skin?: string; edition?: string; brand?: Brand | null };

async function api<T>(path: string, req: NextRequest): Promise<T | null> {
  const host = (req.headers.get("x-forwarded-host") ?? req.headers.get("host") ?? "").split(",")[0].trim();
  try {
    const r = await fetch(`${apiUrl}${path}`, {
      headers: { "X-Forwarded-Host": host, "X-Forwarded-Proto": req.headers.get("x-forwarded-proto") ?? "https", "Accept-Language": req.headers.get("accept-language") ?? "" },
      cache: "no-store",
      signal: AbortSignal.timeout(3000),
    });
    return r.ok ? ((await r.json()) as T) : null;
  } catch {
    return null; // API unreachable → generic manifest
  }
}

async function resolveTenant(req: NextRequest): Promise<TenantInfo | null> {
  const slug = req.nextUrl.searchParams.get("t")?.trim().toLowerCase();
  if (slug && /^[a-z0-9-]{1,63}$/.test(slug)) {
    // On a tenant host the API only answers for that host's tenant
    const t = await api<TenantInfo>(`/api/auth/tenant/${slug}`, req);
    if (t?.name) return t;
  }
  const cfg = await api<{ host?: { tenant?: { slug: string } | null }; defaultTenant?: TenantInfo }>("/api/auth/config", req);
  const hostSlug = cfg?.host?.tenant?.slug;
  if (hostSlug) return api<TenantInfo>(`/api/auth/tenant/${encodeURIComponent(hostSlug)}`, req);
  return cfg?.defaultTenant ?? null;
}

export async function GET(req: NextRequest) {
  const tenant = await resolveTenant(req);
  const de = !(req.headers.get("accept-language") ?? "de").toLowerCase().startsWith("en");
  const family = tenant?.edition === "family";
  // company skin: colours (light primary, dark page background) and the app icon from the brand package
  const brand = tenant?.skin === "company" ? sanitizeBrand(tenant.brand) : null;
  const colors = brand ? { theme: brandColors(brand, "light").primary, background: brandColors(brand, "dark").background }
    : SKIN_COLORS[tenant?.skin ?? ""] ?? SKIN_COLORS.default;
  const description = family
    ? de ? "Lerne deine Familie spielerisch kennen." : "Get to know your family in a playful way."
    : de ? "Lerne deine Kolleginnen und Kollegen spielerisch kennen." : "Get to know your colleagues in a playful way.";
  const v = process.env.NEXT_PUBLIC_BUILD_ID ?? "dev";
  const manifest = {
    // Stable app identity per host (the tenant name may change without creating a "new" app)
    id: "/",
    name: tenant ? `${tenant.name} – TeamGuess` : "TeamGuess",
    short_name: tenant && tenant.name.length <= 15 ? tenant.name : "TeamGuess",
    description,
    lang: de ? "de" : "en",
    start_url: "/",
    scope: "/",
    display: "standalone",
    background_color: colors.background,
    theme_color: colors.theme,
    icons: [
      // brand app icon first ("any" size: it is a square PNG of at least 192 px); the TeamGuess icons stay as fallback
      ...(brand?.icon ? [{ src: brand.icon, sizes: "any", type: "image/png", purpose: "any" }] : []),
      { src: `/icons/icon-192.png?v=${v}`, sizes: "192x192", type: "image/png", purpose: "any" },
      { src: `/icons/icon-512.png?v=${v}`, sizes: "512x512", type: "image/png", purpose: "any" },
      { src: `/icons/maskable-192.png?v=${v}`, sizes: "192x192", type: "image/png", purpose: "maskable" },
      { src: `/icons/maskable-512.png?v=${v}`, sizes: "512x512", type: "image/png", purpose: "maskable" },
      { src: "/icon.svg", sizes: "any", type: "image/svg+xml", purpose: "any" },
    ],
  };
  return new Response(JSON.stringify(manifest), {
    headers: { "Content-Type": "application/manifest+json; charset=utf-8", "Cache-Control": "no-cache", Vary: "Accept-Language, Host, X-Forwarded-Host" },
  });
}
