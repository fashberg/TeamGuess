"use client";
import { createContext, useCallback, useContext, useEffect, useMemo, useState } from "react";
import { Provider } from "react-redux";
import { AppRouterCacheProvider } from "@mui/material-nextjs/v15-appRouter";
import { ThemeProvider } from "@mui/material/styles";
import CssBaseline from "@mui/material/CssBaseline";
import GlobalStyles from "@mui/material/GlobalStyles";
import { buildTheme, SKINS, skinCss, type Skin } from "@/theme";
import { brandCss, sanitizeBrand, type Brand } from "@/lib/brand";
import { makeStore } from "@/lib/store";
import { setupListeners } from "@reduxjs/toolkit/query";
// Side effect: captures beforeinstallprompt from the very first page load (also /login), see lib/pwaInstall
import "@/lib/pwaInstall";
import { installErrorReporting } from "@/lib/errorReport";

const SKIN_KEY = "tg_skin";
const BRAND_KEY = "tg_brand";
/** skin = the rendered skin ("company" only while a brand is known); brand = the tenant's brand package (lib/brand.ts).
 *  setSkin(skin, brand): brand undefined keeps the current one, null clears it. */
const SkinContext = createContext<{ skin: Skin; brand: Brand | null; setSkin: (s: Skin, brand?: Brand | null) => void }>({
  skin: "default", brand: null, setSkin: () => {} });
export const useSkin = () => useContext(SkinContext);

export default function Providers({ children }: { children: React.ReactNode }) {
  const [store] = useState(makeStore);
  // Focus/online events for RTK Query (refetchOnFocus, e.g. admin question list)
  useEffect(() => setupListeners(store.dispatch), [store]);
  useEffect(installErrorReporting, []); // uncaught errors → server log (lib/errorReport)
  const [chosen, setChosen] = useState<Skin>("default");
  const [brand, setBrand] = useState<Brand | null>(null);
  // the company skin needs a brand package; without one it renders as the default skin
  const skin: Skin = chosen === "company" && !brand ? "default" : chosen;

  // Apply the last used skin (and brand) immediately (avoids a flash until /me has loaded)
  useEffect(() => {
    try {
      const saved = localStorage.getItem(SKIN_KEY) as Skin | null;
      if (saved && SKINS.includes(saved)) setChosen(saved);
      const b = localStorage.getItem(BRAND_KEY);
      if (b) setBrand(sanitizeBrand(JSON.parse(b)));
    } catch { /* localStorage blocked or invalid */ }
  }, []);

  const setSkin = useCallback((s: Skin, b?: Brand | null) => {
    const next = SKINS.includes(s) ? s : "default";
    setChosen(next);
    try { localStorage.setItem(SKIN_KEY, next); } catch { /* ignore */ }
    if (b !== undefined) {
      const clean = sanitizeBrand(b);
      setBrand((cur) => (cur && clean && cur.version === clean.version && cur.name === clean.name ? cur : clean));
      try {
        if (clean) localStorage.setItem(BRAND_KEY, JSON.stringify(clean));
        else localStorage.removeItem(BRAND_KEY);
      } catch { /* ignore */ }
    }
  }, []);

  useEffect(() => {
    document.documentElement.dataset.skin = skin;
    // Favicon matching the skin (company skin: the brand's favicon): our own <link> elements appended after
    // the metadata ones (the last icon wins). Never replace or remove the <head> links Next.js renders – React owns
    // them, and a removed node crashes the next navigation ("removeChild" of null → the first click does nothing).
    // ?v=<build>: browsers cache favicons stubbornly; a new <link> element forces a reload
    const v = process.env.NEXT_PUBLIC_BUILD_ID ?? "dev";
    const brandIcon = skin === "company" ? brand?.favicon : undefined; // versioned URL, no ?v needed
    const href = brandIcon ?? `/icon.svg?v=${v}`;
    document.querySelectorAll("link[data-skin-icon]").forEach((old) => old.remove());
    for (const rel of ["icon"]) { // the apple-touch-icon stays the PNG from the metadata
      const link = document.createElement("link");
      link.rel = rel;
      link.type = href.split("?")[0].endsWith(".png") ? "image/png" : "image/svg+xml";
      link.href = href;
      link.dataset.skinIcon = "";
      document.head.appendChild(link);
    }
  }, [skin, brand]);

  const theme = useMemo(() => buildTheme(skin, brand), [skin, brand]);
  const ctx = useMemo(() => ({ skin, brand, setSkin }), [skin, brand, setSkin]);
  const brandStyles = useMemo(() => (skin === "company" && brand ? brandCss(brand) : null), [skin, brand]);

  return (
    <AppRouterCacheProvider>
      <SkinContext.Provider value={ctx}>
        <ThemeProvider theme={theme} defaultMode="system">
          <CssBaseline enableColorScheme />
          <GlobalStyles styles={skinCss} />
          {brandStyles && <GlobalStyles styles={brandStyles} />}
          <Provider store={store}>{children}</Provider>
        </ThemeProvider>
      </SkinContext.Provider>
    </AppRouterCacheProvider>
  );
}
