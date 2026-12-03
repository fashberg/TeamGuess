"use client";
import { useEffect, useRef } from "react";

export interface SwipeHandlers { left?: () => void; right?: () => void; up?: () => void }

/**
 * Swipe gestures on touch devices (window-wide). Ignores multi-finger gestures, open dialogs and the
 * screen edge (native back gesture). "Up" only counts when the page is already scrolled to the bottom –
 * otherwise it's normal scrolling. Inside a fixed overlay marked `data-swipe-zone` (e.g. the result sheet) its
 * `data-swipe-scroll` container counts instead of the page.
 */
export function useSwipe(handlers: SwipeHandlers, enabled = true) {
  const ref = useRef(handlers);
  ref.current = handlers;
  useEffect(() => {
    if (!enabled) return;
    let sx = 0, sy = 0, st = 0, tracking = false, atBottom = false;
    const start = (e: TouchEvent) => {
      const p = e.touches[0];
      tracking = e.touches.length === 1 && p.clientX > 24 && p.clientX < window.innerWidth - 24 && !document.querySelector(".MuiDialog-root, [data-photo-peek]");
      const zone = (e.target as Element | null)?.closest?.("[data-swipe-zone]");
      const sc = zone ? zone.querySelector<HTMLElement>("[data-swipe-scroll]") ?? (zone as HTMLElement) : null;
      atBottom = sc ? sc.scrollTop + sc.clientHeight >= sc.scrollHeight - 4
        : window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 4;
      sx = p.clientX; sy = p.clientY; st = Date.now();
    };
    const end = (e: TouchEvent) => {
      if (!tracking) return;
      tracking = false;
      if (Date.now() - st > 800) return;
      const p = e.changedTouches[0];
      const dx = p.clientX - sx, dy = p.clientY - sy;
      const h = ref.current;
      if (Math.abs(dx) >= 70 && Math.abs(dx) >= Math.abs(dy) * 1.5) (dx < 0 ? h.left : h.right)?.();
      else if (dy <= -70 && Math.abs(dy) >= Math.abs(dx) * 1.5 && atBottom) h.up?.();
    };
    window.addEventListener("touchstart", start, { passive: true });
    window.addEventListener("touchend", end, { passive: true });
    return () => {
      window.removeEventListener("touchstart", start);
      window.removeEventListener("touchend", end);
    };
  }, [enabled]);
}
