"use client";
import { useCallback, useRef } from "react";

/** Callback ref for an input that gets the focus as soon as it appears (also after a loading state) – only with a fine
 *  pointer (mouse), so phones don't pop up the keyboard. Once per mounted page. */
export function useDesktopFocus<T extends HTMLElement = HTMLInputElement>() {
  const done = useRef(false);
  return useCallback((el: T | null) => {
    if (!el || done.current) return;
    done.current = true;
    if (window.matchMedia("(pointer: fine)").matches) el.focus({ preventScroll: true });
  }, []);
}
