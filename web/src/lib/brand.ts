// Company skin ("brand package"): the tenant's own CI, uploaded by a super admin as a ZIP (skin.json + assets,
// format: examples/company-skin/README.md) and validated by the backend (internal/brand). The API sends it with
// /me, the public tenant info and the lobby as `brand` (file names replaced by asset URLs); theme.ts builds the
// "company" skin from it at runtime. Values are re-checked here before they reach CSS (defence in depth).

export interface BrandColors {
  primary?: string; primaryText?: string; secondary?: string; success?: string; error?: string; warning?: string; info?: string;
  background?: string; paper?: string; text?: string; textSecondary?: string; divider?: string; textGradient?: string[];
  heroBg?: string; heroFg?: string; heroButtonBg?: string; heroButtonFg?: string; heroChip?: string;
  chipBg?: string; chipFg?: string; panelBg?: string; panelFg?: string;
}

export interface Brand {
  name: string;
  version: string;
  logo?: { light: string; dark: string };
  favicon?: string;
  icon?: string;
  font?: { family: string; url: string; format: string };
  radius?: number;
  heroStyle?: "band" | "gradient";
  gradient?: string[];
  light?: BrandColors;
  dark?: BrandColors;
}

/** The TeamGuess default gradient (fallback wherever a brand gradient would be used). */
export const DEFAULT_GRADIENT = ["#6c4dff", "#ff4d8d"];

const COLOR_RE = /^(#(?:[0-9a-f]{3}|[0-9a-f]{4}|[0-9a-f]{6}|[0-9a-f]{8})|rgba?\(\s*\d{1,3}\s*,\s*\d{1,3}\s*,\s*\d{1,3}\s*(?:,\s*(?:0|1|0?\.\d{1,4}|1\.0+)\s*)?\))$/i;
const URL_RE = /^\/api\/brand\/[a-z0-9-]+\/[0-9a-f]{12}\/[A-Za-z0-9][A-Za-z0-9._-]*$/;
const FAMILY_RE = /^[\p{L}\p{N}][\p{L}\p{N} _-]{0,63}$/u;
const FORMATS = ["woff2", "woff", "truetype", "opentype"];

const color = (c: string | undefined) => (c && COLOR_RE.test(c) ? c : undefined);
const colors = (list: string[] | undefined) => {
  const ok = (list ?? []).filter((c) => COLOR_RE.test(c));
  return ok.length >= 2 ? ok : undefined;
};
const assetUrl = (u: string | undefined) => (u && URL_RE.test(u) ? u : undefined);

function cleanColors(c: BrandColors | undefined): BrandColors {
  if (!c || typeof c !== "object") return {};
  const out: BrandColors = {};
  for (const [k, v] of Object.entries(c)) {
    if (k === "textGradient") out.textGradient = colors(v as string[]);
    else if (typeof v === "string" && color(v)) (out as Record<string, string>)[k] = v;
  }
  return out;
}

/** Drops anything that isn't a plain colour, a brand asset URL or a valid font family (null = unusable). */
export function sanitizeBrand(b: unknown): Brand | null {
  if (!b || typeof b !== "object") return null;
  const x = b as Brand;
  if (typeof x.name !== "string" || !x.name || typeof x.version !== "string") return null;
  const light = assetUrl(x.logo?.light), dark = assetUrl(x.logo?.dark);
  const fontUrl = assetUrl(x.font?.url);
  return {
    name: x.name.slice(0, 60),
    version: x.version,
    logo: light || dark ? { light: (light ?? dark)!, dark: (dark ?? light)! } : undefined,
    favicon: assetUrl(x.favicon),
    icon: assetUrl(x.icon),
    font: fontUrl && x.font && FAMILY_RE.test(x.font.family) && FORMATS.includes(x.font.format)
      ? { family: x.font.family, url: fontUrl, format: x.font.format } : undefined,
    radius: typeof x.radius === "number" && x.radius >= 0 && x.radius <= 24 ? Math.round(x.radius) : undefined,
    heroStyle: x.heroStyle === "band" ? "band" : "gradient",
    gradient: colors(x.gradient),
    light: cleanColors(x.light),
    dark: cleanColors(x.dark),
  };
}

/** Fallback palette = the TeamGuess default skin. */
const FALLBACK: Record<"light" | "dark", Required<Pick<BrandColors, "primary" | "secondary" | "success" | "error" | "warning" | "background" | "paper" | "text">>> = {
  light: { primary: "#6c4dff", secondary: "#ff4d8d", success: "#16a34a", error: "#e11d48", warning: "#f59e0b", background: "#f5f3ff", paper: "#ffffff", text: "#1a1b33" },
  dark: { primary: "#9b87ff", secondary: "#ff6fa5", success: "#22c55e", error: "#fb7185", warning: "#fbbf24", background: "#0f1020", paper: "#1a1b33", text: "#ffffff" },
};

/** Colours of one mode with fallbacks filled in. */
export function brandColors(b: Brand, mode: "light" | "dark") {
  const c = b[mode] ?? {};
  const f = FALLBACK[mode];
  return { ...c, primary: c.primary ?? f.primary, secondary: c.secondary ?? f.secondary, success: c.success ?? f.success, error: c.error ?? f.error,
    warning: c.warning ?? f.warning, background: c.background ?? f.background, paper: c.paper ?? f.paper, text: c.text ?? f.text };
}

/** The brand gradient stops (fallback: the TeamGuess default gradient). */
export const brandGradient = (b: Brand | null | undefined) => b?.gradient ?? DEFAULT_GRADIENT;

const lin = (deg: number, stops: string[]) => `linear-gradient(${deg}deg, ${stops.join(", ")})`;

/** Preview colours for skin pickers (same shape as SKIN_DEFS[].preview). */
export function brandPreview(b: Brand) {
  const p = (mode: "light" | "dark") => {
    const c = brandColors(b, mode);
    return { bg: c.background, bar: c.paper, card: c.paper, accent: c.secondary, btn: c.primary, fg: c.text };
  };
  return { light: p("light"), dark: p("dark") };
}

/** CSS for html[data-skin="company"]: the --gw-* variables per mode and the @font-face of the house font. */
export function brandCss(b: Brand): string {
  const band = b.heroStyle === "band";
  const grad = brandGradient(b);
  const mode = (m: "light" | "dark") => {
    const c = brandColors(b, m);
    const onPrimary = c.primaryText ?? "#ffffff";
    const accent = lin(135, b.gradient ?? [c.primary, c.secondary]);
    const vars: Record<string, string> = {
      "--gw-text-gradient": lin(90, c.textGradient ?? b.gradient ?? [c.primary, c.secondary]),
      "--gw-hero-bg": c.heroBg ?? (band ? c.paper : accent),
      "--gw-hero-fg": c.heroFg ?? (band ? c.text : "#ffffff"),
      "--gw-hero-btn-bg": c.heroButtonBg ?? (band ? c.primary : "#ffffff"),
      "--gw-hero-btn-fg": c.heroButtonFg ?? (band ? onPrimary : c.primary),
      "--gw-hero-chip": c.heroChip ?? (band ? (m === "light" ? "rgba(0,0,0,.06)" : "rgba(255,255,255,.12)") : "rgba(255,255,255,.2)"),
      "--gw-chip-bg": c.chipBg ?? (band ? c.primary : accent),
      "--gw-chip-fg": c.chipFg ?? (band ? onPrimary : "#ffffff"),
      "--gw-panel-bg": c.panelBg ?? (band ? c.primary : accent),
      "--gw-panel-fg": c.panelFg ?? (band ? onPrimary : "#ffffff"),
    };
    return Object.entries(vars).map(([k, v]) => `${k}: ${v};`).join(" ");
  };
  let css = `html[data-skin="company"] { --gw-gradient: ${lin(90, grad)}; --gw-hero-border: ${band ? "6px solid transparent" : "none"}; }
html[data-skin="company"].light { ${mode("light")} }
html[data-skin="company"].dark { ${mode("dark")} }
`;
  if (b.font) {
    css += `@font-face { font-family: "${b.font.family}"; src: url("${b.font.url}") format("${b.font.format}"); font-weight: 100 900; font-display: swap; }\n`;
  }
  return css;
}
