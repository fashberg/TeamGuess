"use client";
// Cache buster for open tabs: after a deploy the app does a full reload on the next page change
// (new JS chunks, translations, assets). Never reloads in the middle of a question.
import { useEffect, useRef } from "react";
import { usePathname } from "next/navigation";

const BUILD = process.env.NEXT_PUBLIC_BUILD_ID ?? "dev";

export function useVersionCheck() {
  const pathname = usePathname();
  const outdated = useRef(false);
  const first = useRef(true);

  useEffect(() => {
    if (BUILD === "dev") return;
    const check = async () => {
      try {
        const r = await fetch("/version", { cache: "no-store" });
        const { build } = await r.json();
        if (build && build !== BUILD) outdated.current = true;
      } catch { /* offline → retry later */ }
    };
    void check();
    const id = setInterval(check, 5 * 60_000);
    const onVis = () => { if (document.visibilityState === "visible") void check(); };
    document.addEventListener("visibilitychange", onVis);
    return () => { clearInterval(id); document.removeEventListener("visibilitychange", onVis); };
  }, []);

  useEffect(() => {
    if (first.current) { first.current = false; return; }
    if (outdated.current) window.location.reload();
  }, [pathname]);
}
