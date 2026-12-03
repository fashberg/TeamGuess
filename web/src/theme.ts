"use client";
import { createTheme } from "@mui/material/styles";
import { brandColors, type Brand } from "@/lib/brand";

type ThemeOptions = NonNullable<Parameters<typeof createTheme>[0]>;

// Skins. "default" is the TeamGuess look; other skins override palette, font, shapes, component styles
// and the CSS variables (--gw-*) that control the gradient, hero card, page background etc. Light/dark exists
// per skin. Registry shared with the backend (backend/internal/api/skins.go – same ids and "private" tag):
// private skins (company CI) are never part of "all skins" and only offered where a super admin allowed them.
// "company" has no fixed look: it is built at runtime from the tenant's brand package (lib/brand.ts) and only
// exists for tenants that have one.
export type Skin = "default" | "company" | "arcade" | "notebook" | "glass" | "rocket" | "slate";

export interface SkinDef {
  id: Skin;
  private?: boolean;
  /** preview colours for pickers: page background, bar, card, accent, button (light + dark) */
  preview: Record<"light" | "dark", { bg: string; bar: string; card: string; accent: string; btn: string; fg: string }>;
}

export const SKIN_DEFS: SkinDef[] = [
  { id: "default", preview: {
    light: { bg: "#f5f3ff", bar: "#ffffff", card: "#ffffff", accent: "#6c4dff", btn: "#ff4d8d", fg: "#1a1b33" },
    dark: { bg: "#0f1020", bar: "#1a1b33", card: "#1a1b33", accent: "#9b87ff", btn: "#ff6fa5", fg: "#ffffff" } } },
  // neutral placeholder – pickers show brandPreview(brand) instead
  { id: "company", private: true, preview: {
    light: { bg: "#f4f5f6", bar: "#ffffff", card: "#ffffff", accent: "#6b7785", btn: "#2b3138", fg: "#2b3138" },
    dark: { bg: "#15181b", bar: "#1f2327", card: "#1f2327", accent: "#9aa5b1", btn: "#e6e9ec", fg: "#e6e9ec" } } },
  { id: "arcade", preview: {
    light: { bg: "#f7f3ff", bar: "#1b0f3b", card: "#ffffff", accent: "#ff2e88", btn: "#ffe14d", fg: "#1b0f3b" },
    dark: { bg: "#0b0820", bar: "#130d36", card: "#130d36", accent: "#39ffd6", btn: "#ffe14d", fg: "#e9e4ff" } } },
  { id: "notebook", preview: {
    light: { bg: "#fbf6ea", bar: "#fbf6ea", card: "#fffdf6", accent: "#c0563b", btn: "#3b2f20", fg: "#3b2f20" },
    dark: { bg: "#1f1a14", bar: "#1f1a14", card: "#28221a", accent: "#e07a5f", btn: "#efe6d4", fg: "#efe6d4" } } },
  { id: "glass", preview: {
    light: { bg: "linear-gradient(135deg, #a5b4fc, #e0e7ff 55%, #f9a8d4)", bar: "rgba(255,255,255,.45)", card: "rgba(255,255,255,.6)", accent: "#6366f1", btn: "#1e1b4b", fg: "#1e1b4b" },
    dark: { bg: "linear-gradient(135deg, #4338ca, #0d0b26 55%, #9d174d)", bar: "rgba(255,255,255,.08)", card: "rgba(255,255,255,.12)", accent: "#a5b4fc", btn: "#eef0ff", fg: "#eef0ff" } } },
  { id: "rocket", preview: {
    light: { bg: "#edf1ff", bar: "#ffffff", card: "#ffffff", accent: "#3557f5", btn: "#ff8a1f", fg: "#111a4d" },
    dark: { bg: "#090e2c", bar: "#101744", card: "#141c4c", accent: "#8aa4ff", btn: "#ffa24d", fg: "#eef1ff" } } },
  { id: "slate", preview: {
    light: { bg: "#edefee", bar: "#edefee", card: "#fbfbfa", accent: "#35576a", btn: "#b46c55", fg: "#1e2327" },
    dark: { bg: "#131619", bar: "#131619", card: "#1b1f23", accent: "#a3c3d4", btn: "#e0a28d", fg: "#e5e8e6" } } },
];
export const SKINS: Skin[] = SKIN_DEFS.map((d) => d.id);
export const isPrivateSkin = (s: string) => !!SKIN_DEFS.find((d) => d.id === s)?.private;

const SERIF = "Georgia, 'Times New Roman', serif";

const base: ThemeOptions = {
  cssVariables: { colorSchemeSelector: "class" },
  typography: {
    h4: { fontWeight: 800, letterSpacing: "-0.02em" },
    h5: { fontWeight: 800, letterSpacing: "-0.01em" },
    h6: { fontWeight: 700 },
    button: { textTransform: "none", fontWeight: 700 },
  },
  components: {
    MuiButton: { defaultProps: { disableElevation: true } },
    MuiCard: { defaultProps: { elevation: 0 }, styleOverrides: { root: ({ theme }) => ({ border: `1px solid ${theme.vars.palette.divider}` }) } },
    MuiChip: { styleOverrides: { root: { fontWeight: 600 } } },
  },
};

const skinOptions: Record<Exclude<Skin, "company">, ThemeOptions> = {
  default: {
    colorSchemes: {
      light: { palette: { primary: { main: "#6c4dff" }, secondary: { main: "#ff4d8d" }, success: { main: "#16a34a" }, error: { main: "#e11d48" },
        warning: { main: "#f59e0b" }, background: { default: "#f5f3ff", paper: "#ffffff" } } },
      dark: { palette: { primary: { main: "#9b87ff" }, secondary: { main: "#ff6fa5" }, success: { main: "#22c55e" }, error: { main: "#fb7185" },
        warning: { main: "#fbbf24" }, background: { default: "#0f1020", paper: "#1a1b33" } } },
    },
    shape: { borderRadius: 16 },
    typography: { fontFamily: "var(--font-inter), system-ui, -apple-system, Segoe UI, Roboto, sans-serif" },
    components: {
      MuiButton: { styleOverrides: { root: { borderRadius: 14 }, sizeLarge: { padding: "12px 22px", fontSize: "1.05rem" } } },
      MuiPaper: { styleOverrides: { rounded: { borderRadius: 20 } } },
    },
  },
  // Retro Arcade: neon on dark / ink on lilac, monospace, pixel edges (2–4 px), hard offset shadows
  arcade: {
    colorSchemes: {
      light: { palette: { primary: { main: "#7b2cff", contrastText: "#ffffff" }, secondary: { main: "#ff2e88", contrastText: "#ffffff" },
        success: { main: "#00b894", dark: "#00866b", contrastText: "#ffffff" }, error: { main: "#ff2e88", dark: "#d01468", contrastText: "#ffffff" },
        warning: { main: "#f5b700", contrastText: "#1b0f3b" }, info: { main: "#7b2cff" },
        background: { default: "#f7f3ff", paper: "#ffffff" }, text: { primary: "#1b0f3b", secondary: "#6a5c8f" }, divider: "rgba(27,15,59,.28)" } },
      dark: { palette: { primary: { main: "#39ffd6", contrastText: "#0b0820" }, secondary: { main: "#ff2e88", contrastText: "#ffffff" },
        success: { main: "#39ffd6", contrastText: "#0b0820" }, error: { main: "#ff2e88", contrastText: "#ffffff" },
        warning: { main: "#ffe14d", contrastText: "#0b0820" }, info: { main: "#39ffd6" },
        background: { default: "#0b0820", paper: "#130d36" }, text: { primary: "#e9e4ff", secondary: "#8f86c2" }, divider: "#3d2f8a" } },
    },
    shape: { borderRadius: 2 },
    typography: {
      fontFamily: "ui-monospace, 'Cascadia Mono', Menlo, Consolas, 'Liberation Mono', monospace",
      h4: { fontWeight: 800, letterSpacing: ".02em" }, h5: { fontWeight: 800, letterSpacing: ".04em" }, h6: { fontWeight: 800, letterSpacing: ".04em" },
      button: { textTransform: "none", fontWeight: 800, letterSpacing: ".04em" },
    },
    components: {
      MuiCard: { styleOverrides: { root: ({ theme }) => ({ borderRadius: 4, border: "2px solid #1b0f3b",
        ...theme.applyStyles("dark", { border: "2px solid #3d2f8a" }) }) } },
      MuiPaper: { styleOverrides: { rounded: { borderRadius: 4 } } },
      MuiButton: { styleOverrides: {
        root: { borderRadius: 2, transition: "transform .08s, box-shadow .08s" },
        sizeLarge: { padding: "12px 22px", fontSize: "1.05rem" },
        contained: ({ theme }) => ({ border: "2px solid #1b0f3b", boxShadow: "4px 4px 0 #1b0f3b",
          "&:hover": { boxShadow: "5px 5px 0 #1b0f3b", transform: "translate(-1px,-1px)" },
          "&:active": { boxShadow: "1px 1px 0 #1b0f3b", transform: "translate(3px,3px)" },
          ...theme.applyStyles("dark", { borderColor: "#e9e4ff", boxShadow: "0 0 16px rgba(255,225,77,.45)",
            "&:hover": { boxShadow: "0 0 22px rgba(255,225,77,.6)", transform: "none" }, "&:active": { boxShadow: "none", transform: "none" } }) }),
        containedPrimary: ({ theme }) => ({ backgroundColor: "#ffe14d", color: "#1b0f3b", "&:hover": { backgroundColor: "#ffd60a" },
          ...theme.applyStyles("dark", { color: "#0b0820" }) }),
        outlined: { borderWidth: 2, "&:hover": { borderWidth: 2 } },
      } },
      MuiChip: { styleOverrides: { root: { borderRadius: 2, fontWeight: 700 } } },
      MuiOutlinedInput: { styleOverrides: { root: { borderRadius: 2 }, notchedOutline: { borderWidth: 2 } } },
      MuiLinearProgress: { styleOverrides: { root: { borderRadius: 0 }, bar: { borderRadius: 0 } } },
    },
  },
  // Notebook: paper look with ruled lines, serif headings, dashed lines, terracotta accent, ink buttons
  notebook: {
    colorSchemes: {
      light: { palette: { primary: { main: "#c0563b", contrastText: "#ffffff" }, secondary: { main: "#4f7a3a", contrastText: "#ffffff" },
        success: { main: "#4f7a3a", contrastText: "#ffffff" }, error: { main: "#c0563b", contrastText: "#ffffff" },
        warning: { main: "#b7791f", contrastText: "#ffffff" }, info: { main: "#5b7a99" },
        // page background is transparent: the ruled paper is painted on <body> (skinCss)
        background: { default: "rgba(251,246,234,0)", paper: "#fffdf6" }, text: { primary: "#3b2f20", secondary: "#86755c" }, divider: "#c9b994" } },
      dark: { palette: { primary: { main: "#e07a5f", contrastText: "#1f1a14" }, secondary: { main: "#8fbf6a", contrastText: "#1f1a14" },
        success: { main: "#8fbf6a", contrastText: "#1f1a14" }, error: { main: "#e07a5f", contrastText: "#1f1a14" },
        warning: { main: "#e0b050", contrastText: "#1f1a14" }, info: { main: "#9fb8d0" },
        background: { default: "rgba(31,26,20,0)", paper: "#28221a" }, text: { primary: "#efe6d4", secondary: "#a8987c" }, divider: "#5a4c36" } },
    },
    shape: { borderRadius: 8 },
    typography: {
      fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif",
      h1: { fontFamily: SERIF }, h2: { fontFamily: SERIF }, h3: { fontFamily: SERIF },
      h4: { fontFamily: SERIF, fontWeight: 700, letterSpacing: 0 }, h5: { fontFamily: SERIF, fontWeight: 700, letterSpacing: 0 },
      h6: { fontFamily: SERIF, fontWeight: 700 },
    },
    components: {
      MuiCard: { styleOverrides: { root: ({ theme }) => ({ borderRadius: 10, border: "1.5px dashed #c9b994", boxShadow: "2px 3px 0 rgba(59,47,32,.08)",
        ...theme.applyStyles("dark", { borderColor: "#5a4c36", boxShadow: "2px 3px 0 rgba(0,0,0,.25)" }) }) } },
      MuiPaper: { styleOverrides: { rounded: { borderRadius: 10 } } },
      MuiButton: { styleOverrides: {
        root: { borderRadius: 8 }, sizeLarge: { padding: "12px 22px", fontSize: "1.05rem" },
        containedPrimary: ({ theme }) => ({ backgroundColor: "#3b2f20", color: "#fbf6ea", fontFamily: SERIF, "&:hover": { backgroundColor: "#54442f" },
          ...theme.applyStyles("dark", { backgroundColor: "#efe6d4", color: "#1f1a14", "&:hover": { backgroundColor: "#ffffff" } }) }),
        outlined: { borderWidth: 1.5, borderStyle: "dashed" },
      } },
      MuiChip: { styleOverrides: { root: { borderRadius: 6 } } },
      MuiOutlinedInput: { styleOverrides: { root: { borderRadius: 8 } } },
    },
  },
  // Glass: frosted cards over a colourful gradient (glassmorphism)
  glass: {
    colorSchemes: {
      light: { palette: { primary: { main: "#6366f1", contrastText: "#ffffff" }, secondary: { main: "#db2777", contrastText: "#ffffff" },
        success: { main: "#16a34a", contrastText: "#ffffff" }, error: { main: "#e11d48", contrastText: "#ffffff" },
        warning: { main: "#f59e0b", contrastText: "#422006" }, info: { main: "#6366f1" },
        // page background transparent (gradient on <body>); generic paper (sheets, menus, dialogs) more opaque than cards
        background: { default: "rgba(224,231,255,0)", paper: "rgba(255,255,255,.78)" }, text: { primary: "#1e1b4b", secondary: "#4c4a7a" },
        divider: "rgba(30,27,75,.15)" } },
      dark: { palette: { primary: { main: "#a5b4fc", contrastText: "#0d0b26" }, secondary: { main: "#f9a8d4", contrastText: "#3a0718" },
        success: { main: "#22c55e", contrastText: "#052e16" }, error: { main: "#fb7185", contrastText: "#3a0718" },
        warning: { main: "#fbbf24", contrastText: "#422006" }, info: { main: "#a5b4fc" },
        background: { default: "rgba(13,11,38,0)", paper: "rgba(27,24,66,.86)" }, text: { primary: "#eef0ff", secondary: "#b3b5dd" },
        divider: "rgba(255,255,255,.14)" } },
    },
    shape: { borderRadius: 16 },
    typography: { fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif" },
    components: {
      MuiPaper: { styleOverrides: { root: { backdropFilter: "blur(18px)", WebkitBackdropFilter: "blur(18px)" }, rounded: { borderRadius: 22 } } },
      MuiCard: { styleOverrides: { root: ({ theme }) => ({ borderRadius: 22, backgroundColor: "rgba(255,255,255,.55)", border: "1px solid rgba(255,255,255,.35)",
        boxShadow: "0 8px 32px rgba(30,27,75,.15)", backdropFilter: "blur(14px)", WebkitBackdropFilter: "blur(14px)",
        ...theme.applyStyles("dark", { backgroundColor: "rgba(255,255,255,.09)", borderColor: "rgba(255,255,255,.14)", boxShadow: "0 8px 32px rgba(0,0,0,.35)" }) }) } },
      MuiButton: { styleOverrides: {
        root: { borderRadius: 16 }, sizeLarge: { padding: "12px 22px", fontSize: "1.05rem" },
        containedPrimary: ({ theme }) => ({ backgroundColor: "#1e1b4b", color: "#ffffff", "&:hover": { backgroundColor: "#312e81" },
          ...theme.applyStyles("dark", { backgroundColor: "#eef0ff", color: "#0d0b26", "&:hover": { backgroundColor: "#ffffff" } }) }),
      } },
      MuiOutlinedInput: { styleOverrides: { root: { borderRadius: 14 } } },
    },
  },
  // Rocket (meant for kids mode): pale sky with faint stars / starry night sky, ultramarine actions, orange rewards,
  // rounded Fredoka. Play screen: coloured stripe + shape per answer, thick timer with a rocket (skinCss)
  rocket: {
    colorSchemes: {
      light: { palette: { primary: { main: "#3557f5", contrastText: "#ffffff" }, secondary: { main: "#ff8a1f", contrastText: "#2b1300" },
        success: { main: "#15803d", contrastText: "#ffffff" }, error: { main: "#d92d5b", contrastText: "#ffffff" },
        warning: { main: "#ff8a1f", contrastText: "#2b1300" }, info: { main: "#3557f5" },
        // page background transparent: the star dots are painted on <body> (skinCss)
        background: { default: "rgba(237,241,255,0)", paper: "#ffffff" }, text: { primary: "#111a4d", secondary: "#56608f" }, divider: "#d3dbfa" } },
      dark: { palette: { primary: { main: "#8aa4ff", contrastText: "#090e2c" }, secondary: { main: "#ffa24d", contrastText: "#1b0f00" },
        success: { main: "#4ade80", contrastText: "#052e16" }, error: { main: "#ff7a90", contrastText: "#33041a" },
        warning: { main: "#ffa24d", contrastText: "#1b0f00" }, info: { main: "#8aa4ff" },
        background: { default: "rgba(9,14,44,0)", paper: "#141c4c" }, text: { primary: "#eef1ff", secondary: "#a3acdf" }, divider: "#29337a" } },
    },
    shape: { borderRadius: 12 },
    typography: {
      fontFamily: "var(--font-fredoka), system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif",
      h4: { fontWeight: 700, letterSpacing: 0 }, h5: { fontWeight: 600, letterSpacing: 0 }, h6: { fontWeight: 600 },
      button: { textTransform: "none", fontWeight: 600 },
    },
    components: {
      MuiCard: { styleOverrides: { root: ({ theme }) => ({ borderRadius: 20, border: "2.5px solid #d3dbfa",
        ...theme.applyStyles("dark", { borderColor: "#2c377f" }) }) } },
      MuiPaper: { styleOverrides: { rounded: { borderRadius: 20 } } },
      MuiButton: { styleOverrides: {
        root: { borderRadius: 14 }, sizeLarge: { padding: "14px 22px", fontSize: "1.15rem" },
        outlined: { borderWidth: 2, "&:hover": { borderWidth: 2 } },
      } },
      MuiChip: { styleOverrides: { root: { fontWeight: 600 } } },
      MuiOutlinedInput: { styleOverrides: { root: { borderRadius: 12 } } },
      // initials avatars: tinted primary instead of grey on the (transparent) page colour
      MuiAvatar: { styleOverrides: { colorDefault: ({ theme }) => ({ backgroundColor: "#dfe5ff", color: "#2a3fc9",
        ...theme.applyStyles("dark", { backgroundColor: "#29337a", color: "#eef1ff" }) }) } },
    },
  },
  // Slate (elegant): stone grey, slate blue, clay as the only warm accent; Manrope with tight headings and tabular
  // numerals; cards float on soft shadows instead of borders; thin timer line, left-aligned question (skinCss)
  slate: {
    colorSchemes: {
      light: { palette: { primary: { main: "#35576a", contrastText: "#ffffff" }, secondary: { main: "#a35d47", contrastText: "#ffffff" },
        success: { main: "#3f7d5a", contrastText: "#ffffff" }, error: { main: "#b4474a", contrastText: "#ffffff" },
        warning: { main: "#a35d47", contrastText: "#ffffff" }, info: { main: "#35576a" },
        background: { default: "#edefee", paper: "#fbfbfa" }, text: { primary: "#1e2327", secondary: "#626c76" }, divider: "#dfe3e3" } },
      dark: { palette: { primary: { main: "#a3c3d4", contrastText: "#131619" }, secondary: { main: "#e0a28d", contrastText: "#131619" },
        success: { main: "#7fbf95", contrastText: "#131619" }, error: { main: "#e88a8a", contrastText: "#131619" },
        warning: { main: "#e0a28d", contrastText: "#131619" }, info: { main: "#a3c3d4" },
        background: { default: "#131619", paper: "#1b1f23" }, text: { primary: "#e5e8e6", secondary: "#8e979f" }, divider: "#2a3036" } },
    },
    shape: { borderRadius: 10 },
    typography: {
      fontFamily: "var(--font-manrope), system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif",
      h4: { fontWeight: 800, letterSpacing: "-0.025em" }, h5: { fontWeight: 700, letterSpacing: "-0.02em" },
      h6: { fontWeight: 700, letterSpacing: "-0.01em" },
      button: { textTransform: "none", fontWeight: 700 },
    },
    components: {
      MuiCard: { styleOverrides: { root: ({ theme }) => ({ borderRadius: 16, border: "1px solid transparent",
        boxShadow: "0 1px 2px rgba(30,35,39,.05), 0 10px 30px rgba(30,35,39,.07)",
        ...theme.applyStyles("dark", { borderColor: "rgba(255,255,255,.04)", boxShadow: "0 1px 2px rgba(0,0,0,.3), 0 12px 32px rgba(0,0,0,.25)" }) }) } },
      MuiPaper: { styleOverrides: { rounded: { borderRadius: 16 } } },
      MuiButton: { styleOverrides: { root: { borderRadius: 10 }, sizeLarge: { padding: "12px 22px", fontSize: "1rem" } } },
      MuiChip: { styleOverrides: { root: { borderRadius: 10 } } },
      MuiOutlinedInput: { styleOverrides: { root: { borderRadius: 10 } } },
      MuiLinearProgress: { styleOverrides: { root: { borderRadius: 2 }, bar: { borderRadius: 2 } } },
      MuiAvatar: { styleOverrides: { colorDefault: ({ theme }) => ({ backgroundColor: "#c8d6de", color: "#21333d",
        ...theme.applyStyles("dark", { backgroundColor: "#3a4c57", color: "#d4e3ec" }) }) } },
    },
  },
};

const merge = (a: ThemeOptions, b: ThemeOptions): ThemeOptions => ({
  ...a, ...b,
  typography: Object.fromEntries(
    [...new Set([...Object.keys(a.typography ?? {}), ...Object.keys(b.typography ?? {})])].map((k) => {
      const ta = (a.typography as Record<string, unknown>)?.[k];
      const tb = (b.typography as Record<string, unknown>)?.[k];
      return [k, ta && tb && typeof ta === "object" && typeof tb === "object" ? { ...ta, ...tb } : tb ?? ta];
    }),
  ),
  components: Object.fromEntries(
    [...new Set([...Object.keys(a.components ?? {}), ...Object.keys(b.components ?? {})])].map((k) => {
      const ca = (a.components as Record<string, Record<string, unknown>>)?.[k] ?? {};
      const cb = (b.components as Record<string, Record<string, unknown>>)?.[k] ?? {};
      return [k, { ...ca, ...cb, styleOverrides: { ...(ca.styleOverrides as object), ...(cb.styleOverrides as object) } }];
    }),
  ),
});

/** Theme options of the company skin, built from the brand package (fallbacks: the default skin). */
function brandOptions(b: Brand): ThemeOptions {
  const r = b.radius ?? 12;
  const palette = (mode: "light" | "dark") => {
    const c = brandColors(b, mode);
    return { primary: { main: c.primary, ...(c.primaryText ? { contrastText: c.primaryText } : {}) }, secondary: { main: c.secondary },
      success: { main: c.success }, error: { main: c.error }, warning: { main: c.warning }, ...(c.info ? { info: { main: c.info } } : {}),
      background: { default: c.background, paper: c.paper },
      text: { primary: c.text, ...(c.textSecondary ? { secondary: c.textSecondary } : {}) }, ...(c.divider ? { divider: c.divider } : {}) };
  };
  const fonts = "var(--font-inter), system-ui, -apple-system, Segoe UI, Roboto, sans-serif";
  return {
    colorSchemes: { light: { palette: palette("light") }, dark: { palette: palette("dark") } },
    shape: { borderRadius: r },
    typography: { fontFamily: b.font ? `"${b.font.family}", ${fonts}` : fonts },
    components: {
      MuiButton: { styleOverrides: { root: { borderRadius: Math.round((r * 2) / 3) }, sizeLarge: { padding: "12px 22px", fontSize: "1.05rem" } } },
      MuiPaper: { styleOverrides: { rounded: { borderRadius: r } } },
    },
  };
}

/** The company skin without a brand package renders as the default skin. */
export const buildTheme = (skin: Skin, brand?: Brand | null) =>
  createTheme(merge(base, skin === "company" ? (brand ? brandOptions(brand) : skinOptions.default) : skinOptions[skin] ?? skinOptions.default));

/** Skin variables: html[data-skin] + class .light/.dark (set by MUI). */
export const skinCss = `
:root, html[data-skin="default"] {
  --gw-gradient: linear-gradient(135deg, #6c4dff 0%, #ff4d8d 100%);
  --gw-text-gradient: linear-gradient(135deg, #6c4dff 0%, #ff4d8d 100%);
  --gw-hero-bg: linear-gradient(135deg, #6c4dff 0%, #ff4d8d 100%); --gw-hero-fg: #fff; --gw-hero-border: none;
  --gw-hero-btn-bg: #fff; --gw-hero-btn-fg: #6c4dff; --gw-hero-chip: rgba(255,255,255,.2);
  --gw-chip-bg: linear-gradient(135deg, #6c4dff 0%, #ff4d8d 100%); --gw-chip-fg: #fff;
  --gw-panel-bg: linear-gradient(135deg, #6c4dff 0%, #ff4d8d 100%); --gw-panel-fg: #fff;
}
/* Company skin: variables come from the brand package (lib/brand.ts brandCss); active switches use the brand gradient */
html[data-skin="company"] .MuiSwitch-switchBase.Mui-checked:not(.Mui-disabled) + .MuiSwitch-track {
  background: var(--gw-gradient); opacity: 1;
}
html[data-skin="company"] .MuiSwitch-switchBase.Mui-checked:not(.Mui-disabled) .MuiSwitch-thumb { background: #fff; }
html[data-skin="company"] .MuiSwitch-switchBase.Mui-checked.Mui-disabled + .MuiSwitch-track { background: var(--gw-gradient); opacity: .35; }

/* ---- Retro Arcade ---- */
html[data-skin="arcade"] { --gw-hero-border: 5px solid transparent; }
html[data-skin="arcade"].light {
  --gw-gradient: linear-gradient(90deg, #7b2cff, #ff2e88);
  --gw-text-gradient: linear-gradient(90deg, #7b2cff, #ff2e88);
  --gw-hero-bg: #1b0f3b; --gw-hero-fg: #f7f3ff; --gw-hero-btn-bg: #ffe14d; --gw-hero-btn-fg: #1b0f3b; --gw-hero-chip: rgba(247,243,255,.16);
  --gw-chip-bg: #ff2e88; --gw-chip-fg: #fff;
  --gw-panel-bg: #1b0f3b; --gw-panel-fg: #f7f3ff;
  --gw-bar-bg: #1b0f3b; --gw-bar-fg: #f7f3ff; --gw-line: #1b0f3b; --gw-opt-shadow: 3px 3px 0 #1b0f3b;
}
html[data-skin="arcade"].dark {
  --gw-gradient: linear-gradient(90deg, #39ffd6, #ff2e88);
  --gw-text-gradient: linear-gradient(90deg, #39ffd6, #ffe14d);
  --gw-hero-bg: #130d36; --gw-hero-fg: #e9e4ff; --gw-hero-btn-bg: #ffe14d; --gw-hero-btn-fg: #0b0820; --gw-hero-chip: rgba(57,255,214,.14);
  --gw-chip-bg: #ff2e88; --gw-chip-fg: #fff;
  --gw-panel-bg: #130d36; --gw-panel-fg: #e9e4ff;
  --gw-bar-bg: #130d36; --gw-bar-fg: #39ffd6; --gw-line: #3d2f8a; --gw-opt-shadow: 0 0 0 1px #3d2f8a, 0 0 12px rgba(57,255,214,.15);
}
html[data-skin="arcade"] .MuiAppBar-root { background: var(--gw-bar-bg); color: var(--gw-bar-fg); border-bottom: 2px solid var(--gw-line); }
html[data-skin="arcade"] .MuiAppBar-root .MuiIconButton-root { color: inherit; }
html[data-skin="arcade"] .MuiAppBar-root .MuiLinearProgress-root { background: rgba(255,255,255,.18); }
html[data-skin="arcade"].light .MuiAppBar-root .MuiLinearProgress-bar { background: #ffe14d; }
html[data-skin="arcade"] .gw-option { border-radius: 2px; box-shadow: var(--gw-opt-shadow); }
html[data-skin="arcade"] .gw-option:not(.gw-option-revealed) { border-color: var(--gw-line); }
/* result sheet (RevealSheet): pixel edges instead of the rounded sheet */
html[data-skin="arcade"] [data-testid="result"] { border-radius: 4px 4px 0 0; border-top: 2px solid var(--gw-line); }
html[data-skin="arcade"] .gw-question-image { border-radius: 4px !important; border: 2px solid var(--gw-line); }

/* ---- Notebook ---- */
html[data-skin="notebook"] { --gw-hero-border: none; }
html[data-skin="notebook"].light {
  --gw-gradient: linear-gradient(135deg, #c0563b 0%, #d9a441 100%);
  --gw-text-gradient: linear-gradient(135deg, #a8452d 0%, #b7791f 100%);
  --gw-hero-bg: #fff1b8; --gw-hero-fg: #3b2f20; --gw-hero-btn-bg: #3b2f20; --gw-hero-btn-fg: #fbf6ea; --gw-hero-chip: rgba(59,47,32,.09);
  --gw-chip-bg: #c0563b; --gw-chip-fg: #fff;
  --gw-panel-bg: #fff1b8; --gw-panel-fg: #3b2f20;
  --gw-paper-lines: repeating-linear-gradient(#fbf6ea 0 27px, #ece3cc 27px 28px); --gw-page: #fbf6ea; --gw-line: #c9b994; --gw-photo-border: #fff;
}
html[data-skin="notebook"].dark {
  --gw-gradient: linear-gradient(135deg, #e07a5f 0%, #e0b050 100%);
  --gw-text-gradient: linear-gradient(135deg, #e07a5f 0%, #ffe9a3 100%);
  --gw-hero-bg: #4d4220; --gw-hero-fg: #ffe9a3; --gw-hero-btn-bg: #efe6d4; --gw-hero-btn-fg: #1f1a14; --gw-hero-chip: rgba(255,233,163,.12);
  --gw-chip-bg: #e07a5f; --gw-chip-fg: #1f1a14;
  --gw-panel-bg: #4d4220; --gw-panel-fg: #ffe9a3;
  --gw-paper-lines: repeating-linear-gradient(#1f1a14 0 27px, #2a241c 27px 28px); --gw-page: #1f1a14; --gw-line: #5a4c36; --gw-photo-border: #3a3226;
}
/* ruled paper on the page (scrolls with the content); page containers use a transparent background.default */
html[data-skin="notebook"] body { background: var(--gw-paper-lines), var(--gw-page); background-attachment: scroll; }
html[data-skin="notebook"] .MuiAppBar-root { background: var(--gw-page); border-bottom: 1.5px dashed var(--gw-line); }
html[data-skin="notebook"] .MuiPaper-root:has(> .MuiBottomNavigation-root) { background: var(--gw-page); border-top: 1.5px dashed var(--gw-line); }
html[data-skin="notebook"] .gw-option { border-radius: 8px; border-width: 1.5px; }
html[data-skin="notebook"] .gw-question-image { border-radius: 6px !important; border: 6px solid var(--gw-photo-border); box-shadow: 2px 3px 0 rgba(59,47,32,.12); }

/* ---- Glass ---- */
html[data-skin="glass"] { --gw-hero-border: none; }
html[data-skin="glass"].light {
  --gw-gradient: linear-gradient(135deg, #6366f1 0%, #ec4899 100%);
  --gw-text-gradient: linear-gradient(135deg, #4f46e5 0%, #db2777 100%);
  --gw-hero-bg: linear-gradient(135deg, rgba(99,102,241,.9) 0%, rgba(219,39,119,.8) 100%); --gw-hero-fg: #fff;
  --gw-hero-btn-bg: #fff; --gw-hero-btn-fg: #4338ca; --gw-hero-chip: rgba(255,255,255,.25);
  --gw-chip-bg: #6366f1; --gw-chip-fg: #fff;
  --gw-panel-bg: linear-gradient(135deg, rgba(99,102,241,.9) 0%, rgba(219,39,119,.8) 100%); --gw-panel-fg: #fff;
  --gw-page-bg: radial-gradient(circle at 20% 10%, #a5b4fc 0, transparent 45%), radial-gradient(circle at 90% 80%, #f9a8d4 0, transparent 45%), #e0e7ff;
  --gw-bar-bg: rgba(255,255,255,.7); --gw-nav-bg: rgba(238,240,255,.82); --gw-opt: rgba(255,255,255,.6); --gw-opt-border: rgba(255,255,255,.35);
}
html[data-skin="glass"].dark {
  --gw-gradient: linear-gradient(135deg, #818cf8 0%, #f472b6 100%);
  --gw-text-gradient: linear-gradient(135deg, #a5b4fc 0%, #f9a8d4 100%);
  --gw-hero-bg: linear-gradient(135deg, rgba(67,56,202,.75) 0%, rgba(157,23,77,.7) 100%); --gw-hero-fg: #fff;
  --gw-hero-btn-bg: #eef0ff; --gw-hero-btn-fg: #0d0b26; --gw-hero-chip: rgba(255,255,255,.16);
  --gw-chip-bg: #a5b4fc; --gw-chip-fg: #0d0b26;
  --gw-panel-bg: linear-gradient(135deg, rgba(67,56,202,.75) 0%, rgba(157,23,77,.7) 100%); --gw-panel-fg: #fff;
  --gw-page-bg: radial-gradient(circle at 20% 10%, #4338ca 0, transparent 45%), radial-gradient(circle at 90% 80%, #9d174d 0, transparent 45%), #0d0b26;
  --gw-bar-bg: rgba(22,19,58,.74); --gw-nav-bg: rgba(22,19,58,.86); --gw-opt: rgba(255,255,255,.08); --gw-opt-border: rgba(255,255,255,.14);
}
html[data-skin="glass"] body { background: var(--gw-page-bg); background-attachment: fixed; min-height: 100dvh; }
html[data-skin="glass"] .MuiAppBar-root { background: var(--gw-bar-bg); border-bottom-color: var(--gw-opt-border); backdrop-filter: blur(14px); }
html[data-skin="glass"] .MuiPaper-root:has(> .MuiBottomNavigation-root) { background: var(--gw-nav-bg); border-top-color: var(--gw-opt-border);
  backdrop-filter: blur(20px) saturate(1.4); -webkit-backdrop-filter: blur(20px) saturate(1.4); }
html[data-skin="glass"] .gw-option { border-radius: 16px; border-width: 1px; backdrop-filter: blur(14px); }
html[data-skin="glass"] .gw-option:not(.gw-option-revealed) { background-color: var(--gw-opt); border-color: var(--gw-opt-border); }
html[data-skin="glass"] .gw-question-image { border-radius: 18px !important; }
/* ---- Rocket ---- */
html[data-skin="rocket"] { --gw-hero-border: none; }
html[data-skin="rocket"].light {
  --gw-gradient: linear-gradient(135deg, #3557f5 0%, #ff8a1f 100%);
  --gw-text-gradient: linear-gradient(135deg, #2a3fc9 0%, #c25e00 100%);
  --gw-hero-bg: radial-gradient(circle at 62% 14%, rgba(255,255,255,.75) 0 1.2px, transparent 1.8px),
    radial-gradient(circle at 74% 38%, rgba(255,255,255,.55) 0 1px, transparent 1.5px),
    radial-gradient(circle at 52% 44%, rgba(255,255,255,.45) 0 .8px, transparent 1.3px),
    linear-gradient(160deg, #2a3fc9 0%, #1a2470 100%);
  --gw-hero-fg: #fff; --gw-hero-btn-bg: #ff8a1f; --gw-hero-btn-fg: #1b0f00; --gw-hero-chip: rgba(255,255,255,.18); --gw-hero-btn-shadow: 0 4px 0 #b65a05;
  --gw-chip-bg: #3557f5; --gw-chip-fg: #fff;
  --gw-panel-bg: linear-gradient(160deg, #2a3fc9 0%, #1a2470 100%); --gw-panel-fg: #fff;
  --gw-page: #edf1ff; --gw-stars: radial-gradient(#c9d3ff 1.2px, transparent 1.6px), radial-gradient(#d9e0ff 1px, transparent 1.4px);
  --gw-bar-bg: #ffffff; --gw-line: #d3dbfa; --gw-track: #dfe5ff; --gw-opt-press: #d3dbfa;
  --gw-opt-1: #3557f5; --gw-opt-2: #ff8a1f; --gw-opt-3: #0fa89a; --gw-opt-4: #e8458f;
  --gw-opt-on-1: #fff; --gw-opt-on-2: #1b0f00; --gw-opt-on-3: #fff; --gw-opt-on-4: #fff;
}
html[data-skin="rocket"].dark {
  --gw-gradient: linear-gradient(135deg, #8aa4ff 0%, #ffa24d 100%);
  --gw-text-gradient: linear-gradient(135deg, #8aa4ff 0%, #ffb066 100%);
  --gw-hero-bg: radial-gradient(circle at 62% 14%, rgba(255,255,255,.75) 0 1.2px, transparent 1.8px),
    radial-gradient(circle at 74% 38%, rgba(255,255,255,.55) 0 1px, transparent 1.5px),
    radial-gradient(circle at 52% 44%, rgba(255,255,255,.45) 0 .8px, transparent 1.3px),
    linear-gradient(160deg, #2c3a9e 0%, #151c55 100%);
  --gw-hero-fg: #fff; --gw-hero-btn-bg: #ffa24d; --gw-hero-btn-fg: #1b0f00; --gw-hero-chip: rgba(255,255,255,.14); --gw-hero-btn-shadow: 0 4px 0 #a85a12;
  --gw-chip-bg: #8aa4ff; --gw-chip-fg: #090e2c;
  --gw-panel-bg: linear-gradient(160deg, #2c3a9e 0%, #151c55 100%); --gw-panel-fg: #fff;
  --gw-page: #090e2c; --gw-stars: radial-gradient(rgba(255,255,255,.55) 1px, transparent 1.4px), radial-gradient(rgba(170,190,255,.35) 1px, transparent 1.4px);
  --gw-bar-bg: #101744; --gw-line: #2c377f; --gw-track: #222b6b; --gw-opt-press: #050822;
  --gw-opt-1: #8aa4ff; --gw-opt-2: #ffa24d; --gw-opt-3: #3fd6c4; --gw-opt-4: #ff7ab6;
  --gw-opt-on-1: #090e2c; --gw-opt-on-2: #1b0f00; --gw-opt-on-3: #032a26; --gw-opt-on-4: #33041a;
}
/* faint star dots on the page (stay in place while scrolling); page containers use a transparent background.default */
html[data-skin="rocket"] body { background: var(--gw-stars), var(--gw-page); background-size: 38px 38px, 23px 23px, auto;
  background-position: 0 0, 11px 17px, 0 0; background-attachment: fixed; min-height: 100dvh; }
html[data-skin="rocket"] .MuiAppBar-root { background: var(--gw-bar-bg); border-bottom: 2px solid var(--gw-line); }
html[data-skin="rocket"] .MuiPaper-root:has(> .MuiBottomNavigation-root) { border-top: 2px solid var(--gw-line); }
/* home hero: a ringed planet peeking in at the right edge, "press" shadow under the play button */
html[data-skin="rocket"] [data-testid="hero"] { position: relative; }
html[data-skin="rocket"] [data-testid="hero"] > .MuiCardContent-root { position: relative; z-index: 1; }
html[data-skin="rocket"] [data-testid="hero"]::before { content: ""; position: absolute; right: -20px; top: 44px; width: 64px; height: 64px;
  border-radius: 50%; background: radial-gradient(circle at 35% 35%, #ffb36b, #ff7a1a 60%, #d4560a); opacity: .9; pointer-events: none; }
html[data-skin="rocket"] [data-testid="hero"]::after { content: ""; position: absolute; right: -40px; top: 64px; width: 106px; height: 24px;
  border-radius: 50%; border: 4px solid rgba(255,255,255,.4); transform: rotate(-18deg); pointer-events: none; }
html[data-skin="rocket"] [data-testid="hero"] .MuiButton-sizeLarge { box-shadow: var(--gw-hero-btn-shadow); }
/* play: answers get a coloured stripe + a shape per position (star, circle, triangle, heart – never colour alone) */
html[data-skin="rocket"] .gw-option:not(.gw-option-photo) { border-radius: 14px; border-width: 2.5px; }
html[data-skin="rocket"] .gw-option:not(.gw-option-revealed) { border-color: var(--gw-line); }
@media (hover: hover) { html[data-skin="rocket"] .gw-option:not(.gw-option-revealed):not(.Mui-disabled):hover { border-color: var(--mui-palette-primary-main); } }
html[data-skin="rocket"] .gw-option:nth-child(1) { --gw-opt-c: var(--gw-opt-1); --gw-opt-on: var(--gw-opt-on-1); --gw-opt-shape: path("M13 1.5l3.3 7.4 8.2.7-6.2 5.4 1.9 8L13 18.8 5.8 23l1.9-8L1.5 9.6l8.2-.7z"); }
html[data-skin="rocket"] .gw-option:nth-child(2) { --gw-opt-c: var(--gw-opt-2); --gw-opt-on: var(--gw-opt-on-2); --gw-opt-shape: circle(10px at 50% 50%); }
html[data-skin="rocket"] .gw-option:nth-child(3) { --gw-opt-c: var(--gw-opt-3); --gw-opt-on: var(--gw-opt-on-3); --gw-opt-shape: polygon(50% 6%, 98% 90%, 2% 90%); }
html[data-skin="rocket"] .gw-option:nth-child(4) { --gw-opt-c: var(--gw-opt-4); --gw-opt-on: var(--gw-opt-on-4); --gw-opt-shape: path("M13 23s-9-5.7-9-12a4.9 4.9 0 0 1 9-3 4.9 4.9 0 0 1 9 3c0 6.3-9 12-9 12z"); }
html[data-skin="rocket"] .gw-option:not(.gw-option-photo):not(.Mui-disabled) { min-height: 80px; padding-left: 18px; padding-right: 50px;
  box-shadow: 0 3px 0 var(--gw-opt-press); }
html[data-skin="rocket"] .gw-option:not(.gw-option-photo):not(.Mui-disabled)::before { content: ""; position: absolute; left: -2.5px; top: -2.5px; bottom: -2.5px;
  width: 10.5px; background: var(--gw-opt-c); border-radius: 14px 0 0 14px; }
html[data-skin="rocket"] .gw-option:not(.gw-option-photo):not(.Mui-disabled)::after { content: ""; position: absolute; right: 14px; top: calc(50% - 13px);
  width: 26px; height: 26px; background: var(--gw-opt-c); clip-path: var(--gw-opt-shape); pointer-events: none; }
html[data-skin="rocket"] .gw-option:has([data-testid="hint-lamp"])::after { display: none; }
html[data-skin="rocket"] .gw-option:not(.gw-option-photo):not(.Mui-disabled) .MuiTypography-root { font-size: 1.15rem; line-height: 1.2; }
html[data-skin="rocket"] .gw-option:not(.Mui-disabled) .MuiAvatar-root { box-shadow: 0 0 0 3px var(--mui-palette-background-paper), 0 0 0 6px var(--gw-opt-c); }
html[data-skin="rocket"] .gw-option:not(.Mui-disabled) .MuiAvatar-colorDefault { background-color: var(--gw-opt-c); color: var(--gw-opt-on); }
/* larger question while answering (the compact revealed state keeps its size) */
html[data-skin="rocket"] .MuiCard-root:has(~ * > .gw-option:not(.Mui-disabled)) [data-testid="question-text"] { font-size: 1.45rem; line-height: 1.22; }
/* thick timer bar (12 px) with a rocket riding at its end; the bar width comes from --gw-progress (play page) */
html[data-skin="rocket"] [data-testid="rest-bar"] { display: flow-root; }
html[data-skin="rocket"] :is([data-testid="speed-bar"], [data-testid="rest-bar"] > .MuiLinearProgress-root) {
  height: 12px; margin: 16px 18px 0; border-radius: 6px; overflow: visible; background-color: var(--gw-track); }
html[data-skin="rocket"] [data-testid="rest-bar"] > .MuiLinearProgress-root::before { display: none; }
html[data-skin="rocket"] [data-testid="rest-bar"] > .MuiLinearProgress-colorInherit { color: var(--mui-palette-primary-main); }
html[data-skin="rocket"] :is([data-testid="speed-bar"], [data-testid="rest-bar"] > .MuiLinearProgress-root) .MuiLinearProgress-bar {
  transform: none !important; width: calc(var(--gw-progress, 100) * 1%); border-radius: 6px; }
html[data-skin="rocket"] :is([data-testid="speed-bar"], [data-testid="rest-bar"] > .MuiLinearProgress-root) .MuiLinearProgress-bar::after {
  content: "🚀"; position: absolute; right: -14px; top: 50%; font-size: 22px; line-height: 1; transform: translateY(-50%) rotate(45deg);
  filter: drop-shadow(0 1px 1px rgba(0,0,0,.2)); }
html[data-skin="rocket"] [data-testid="rest-label"] { top: 36px !important; font-size: 13px !important; font-weight: 600; }
html[data-skin="rocket"] [data-testid="rest-bar"] + .MuiCardContent-root { padding-top: 34px; }
html[data-skin="rocket"] [data-testid="speed-bar"] + .MuiCardContent-root { padding-top: 14px; }

/* ---- Slate ---- */
html[data-skin="slate"] { --gw-hero-border: none; }
html[data-skin="slate"].light {
  --gw-gradient: linear-gradient(135deg, #35576a 0%, #b46c55 100%);
  --gw-text-gradient: linear-gradient(135deg, #35576a 0%, #a35d47 100%);
  --gw-hero-bg: #1e2327; --gw-hero-fg: #fbfbfa; --gw-hero-btn-bg: #fbfbfa; --gw-hero-btn-fg: #1e2327; --gw-hero-chip: rgba(255,255,255,.12);
  --gw-chip-bg: #1e2327; --gw-chip-fg: #fbfbfa;
  --gw-panel-bg: #1e2327; --gw-panel-fg: #fbfbfa;
  --gw-page: #edefee; --gw-nav-bg: #fbfbfa;
  --gw-opt-border: rgba(30,35,39,.06); --gw-opt-shadow: 0 1px 2px rgba(30,35,39,.05), 0 4px 14px rgba(30,35,39,.05);
}
html[data-skin="slate"].dark {
  --gw-gradient: linear-gradient(135deg, #a3c3d4 0%, #e0a28d 100%);
  --gw-text-gradient: linear-gradient(135deg, #a3c3d4 0%, #e0a28d 100%);
  --gw-hero-bg: #232a30; --gw-hero-fg: #e5e8e6; --gw-hero-btn-bg: #a3c3d4; --gw-hero-btn-fg: #131619; --gw-hero-chip: rgba(255,255,255,.1);
  --gw-chip-bg: #e5e8e6; --gw-chip-fg: #131619;
  --gw-panel-bg: #232a30; --gw-panel-fg: #e5e8e6;
  --gw-page: #131619; --gw-nav-bg: #171a1d;
  --gw-opt-border: rgba(255,255,255,.05); --gw-opt-shadow: 0 1px 2px rgba(0,0,0,.3), 0 6px 18px rgba(0,0,0,.18);
}
/* Manrope's narrow word space opened up a little; tabular numerals where numbers update or line up (points, timer, ranks) */
html[data-skin="slate"] body { word-spacing: .08em; }
html[data-skin="slate"] :is(.MuiAppBar-root, [data-testid="rest-label"], [data-testid="leader-board"], [data-testid="week-top-row"]) { font-variant-numeric: tabular-nums; }
/* the header blends into the page; the bottom bar sits on paper */
html[data-skin="slate"] .MuiAppBar-root { background: var(--gw-page); border-bottom-color: transparent; }
html[data-skin="slate"] .MuiAppBar-root .MuiChip-root { border-radius: 6px; }
html[data-skin="slate"] .MuiPaper-root:has(> .MuiBottomNavigation-root) { background: var(--gw-nav-bg); }
/* play: floating answers (soft shadow, hairline), thin timer line, left-aligned question */
html[data-skin="slate"] .gw-option:not(.gw-option-photo) { border-radius: 12px; border-width: 1px; }
html[data-skin="slate"] .gw-option:not(.gw-option-revealed) { border-color: var(--gw-opt-border); box-shadow: var(--gw-opt-shadow); }
html[data-skin="slate"] .gw-option:not(.gw-option-photo):not(.Mui-disabled) { min-height: 72px; }
@media (hover: hover) { html[data-skin="slate"] .gw-option:not(.gw-option-revealed):not(.Mui-disabled):hover { border-color: var(--mui-palette-primary-main); } }
html[data-skin="slate"] :is([data-testid="speed-bar"], [data-testid="rest-bar"] > .MuiLinearProgress-root) { height: 3px; }
html[data-skin="slate"] [data-testid="rest-label"] { text-align: left !important; left: 12px !important; right: 12px !important; top: 12px !important; font-size: 12px !important; }
@media (min-width: 600px) { html[data-skin="slate"] [data-testid="rest-label"] { left: 20px !important; right: 20px !important; } }
html[data-skin="slate"] [data-testid="rest-bar"] + .MuiCardContent-root { padding-top: 36px; }
html[data-skin="slate"] [data-testid="question-text"] { text-align: left; }
html[data-skin="slate"] .gw-question-image { border-radius: 12px !important; }
/* Logo per mode (class .light/.dark on <html>) */
.light .gw-logo-dark-only, .dark .gw-logo-light-only { display: none !important; }
`;

// Tokens for components (resolve to the active skin + mode at runtime)
export const gradient = "var(--gw-gradient)";
export const textGradient = "var(--gw-text-gradient)";
/** Gradient text */
/** Slim scrollbar for scroll areas inside cards (chat): a rounded thumb in the text colour, no track or arrows. */
export const thinScrollbar = {
  scrollbarWidth: "thin",
  scrollbarColor: "rgb(var(--mui-palette-text-primaryChannel) / 0.22) transparent",
  "&::-webkit-scrollbar": { width: 6 },
  "&::-webkit-scrollbar-track": { background: "transparent" },
  "&::-webkit-scrollbar-thumb": { background: "rgb(var(--mui-palette-text-primaryChannel) / 0.22)", borderRadius: 3 },
  "&::-webkit-scrollbar-button": { display: "none" },
  "&:hover": { scrollbarColor: "rgb(var(--mui-palette-text-primaryChannel) / 0.4) transparent" },
} as const;
export const gradientText = { background: textGradient, WebkitBackgroundClip: "text", color: "transparent" } as const;
/** Hero card: a gradient by default, in skins with a "band" hero (e.g. a company skin) a card with a gradient band on top */
export const heroSx = {
  background: "var(--gw-hero-bg)", color: "var(--gw-hero-fg)", border: 0,
  borderTop: "var(--gw-hero-border)", borderImage: "var(--gw-gradient) 1", borderImageSlice: "6 0 0 0",
} as const;
