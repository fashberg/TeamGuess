"use client";
// Keyboard-safe layouts on phones: the visual viewport shrinks (and may scroll) when the on-screen keyboard opens.
import { useEffect, useState, type RefObject } from "react";

/** Calls `fn` whenever the visual viewport changes (keyboard opens/closes, rotation, pinch zoom). */
export function useVisualViewportChange(fn: () => void) {
  useEffect(() => {
    const vv = window.visualViewport;
    vv?.addEventListener("resize", fn);
    vv?.addEventListener("scroll", fn);
    window.addEventListener("resize", fn);
    return () => {
      vv?.removeEventListener("resize", fn);
      vv?.removeEventListener("scroll", fn);
      window.removeEventListener("resize", fn);
    };
  }, [fn]);
}

/**
 * Height (px) that lets the element fill the visible area from its top edge down to the bottom of the visual viewport
 * (above the keyboard). null before the first measurement (use a CSS fallback such as 100dvh).
 */
export function useFillVisibleHeight(ref: RefObject<HTMLElement | null>, min = 240, ready = true): number | null {
  const [h, setH] = useState<number | null>(null);
  useEffect(() => {
    const measure = () => {
      const el = ref.current;
      if (!el) return;
      const vv = window.visualViewport;
      const bottom = vv ? vv.offsetTop + vv.height : window.innerHeight;
      const top = el.getBoundingClientRect().top;
      setH(Math.max(min, Math.floor(bottom - Math.max(0, top))));
    };
    measure();
    const vv = window.visualViewport;
    vv?.addEventListener("resize", measure);
    vv?.addEventListener("scroll", measure);
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, { passive: true });
    // content above the element changes (e.g. a banner appears) → its top moves
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(measure) : null;
    if (ref.current?.parentElement) ro?.observe(ref.current.parentElement);
    return () => {
      ro?.disconnect();
      vv?.removeEventListener("resize", measure);
      vv?.removeEventListener("scroll", measure);
      window.removeEventListener("resize", measure);
      window.removeEventListener("scroll", measure);
    };
  }, [ref, min, ready]);
  return h;
}

/**
 * The visible area above the on-screen keyboard in layout-viewport coordinates ({top, height}); null before the first
 * measurement. A `position: fixed` element placed at exactly this box stays fully visible while the browser pans or
 * shrinks the visual viewport (Android Chrome, iOS Safari).
 */
export function useVisualViewportBox(enabled = true): { top: number; height: number } | null {
  const [box, setBox] = useState<{ top: number; height: number } | null>(null);
  useEffect(() => {
    if (!enabled) { setBox(null); return; }
    const measure = () => {
      const vv = window.visualViewport;
      setBox(vv ? { top: Math.round(vv.offsetTop), height: Math.round(vv.height) } : { top: 0, height: window.innerHeight });
    };
    measure();
    const vv = window.visualViewport;
    vv?.addEventListener("resize", measure);
    vv?.addEventListener("scroll", measure);
    window.addEventListener("resize", measure);
    return () => {
      vv?.removeEventListener("resize", measure);
      vv?.removeEventListener("scroll", measure);
      window.removeEventListener("resize", measure);
    };
  }, [enabled]);
  return box;
}
