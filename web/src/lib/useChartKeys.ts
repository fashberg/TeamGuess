"use client";
import { useEffect, useRef } from "react";

export interface ChartKeyActions {
  /** Screen pixels the content should move (positive dx = content moves right). */
  pan: (dx: number, dy: number) => void;
  /** Zoom by a factor around the viewport centre (> 1 = in). */
  zoom: (factor: number) => void;
  /** Home button (back to the start view). */
  home: () => void;
  /** Show everything. */
  fit: () => void;
  viewport: () => { w: number; h: number };
  /** "/" opens the chart's own search. */
  search?: () => void;
}

/**
 * Keyboard control of a chart view (org chart, family tree): arrow keys pan (Shift = farther, holding repeats),
 * + / - zoom, 0 = home, 9 = show all, / = search. Ignored while typing (inputs, textareas, contenteditable), with Ctrl/Alt/Meta
 * (browser zoom stays intact) or when `enabled` is false (e.g. during the easter egg).
 */
export function useChartKeys(actions: ChartKeyActions, enabled = true) {
  const cb = useRef({ actions, enabled });
  cb.current = { actions, enabled };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const { actions: a, enabled } = cb.current;
      if (!enabled || e.altKey || e.ctrlKey || e.metaKey || e.defaultPrevented) return;
      const t = e.target as HTMLElement | null;
      if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return;
      const dir = ({ ArrowLeft: [1, 0], ArrowRight: [-1, 0], ArrowUp: [0, 1], ArrowDown: [0, -1] } as Record<string, number[]>)[e.key];
      if (dir) {
        const { w, h } = a.viewport(), share = e.shiftKey ? 0.5 : 0.18;
        a.pan(dir[0] * w * share, dir[1] * h * share);
      } else if (e.key === "+" || e.key === "=") a.zoom(1.3);
      else if (e.key === "-" || e.key === "_") a.zoom(1 / 1.3);
      else if (e.key === "0") a.home();
      else if (e.key === "9") a.fit();
      else if (e.key === "/" && a.search) a.search();
      else return;
      e.preventDefault(); // no page scroll
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
}
