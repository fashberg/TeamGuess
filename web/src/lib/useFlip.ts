"use client";
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";

// FLIP animations for ranked lists (leaderboard, home "Top this week"): rows are keyed (user id); when the order
// changes, every row is first measured at its old place (render phase, before React touches the DOM), then
// measured again after the commit and animated from the old to the new place (Web Animations API, so an animation
// interrupted by the next update starts from wherever the row currently is). Rows that overtook others are marked
// "up", the overtaken ones "down" (for ~2 s, for highlights/arrows); new rows fade in, rows that left the list are
// returned as `leaving` for a short fade-out. Positions are relative to `containerRef`, so layout shifts above the
// list (cards loading) never animate. prefers-reduced-motion: instant update, no movement, no count-up.

export type FlipMove = "up" | "down";

const useIsoLayoutEffect = typeof window === "undefined" ? useEffect : useLayoutEffect;

export const prefersReducedMotion = () =>
  typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

interface Opts {
  /** Changing this value (e.g. the period) swaps the list without any animation. */
  reset?: unknown;
  /** Move duration in ms. */
  duration?: number;
  /** How long `moved` marks stay set (ms). */
  highlightMs?: number;
}

type Pos = { x: number; y: number };

/** Leaving rows stay in `leaving` this long (their fade-out). */
export const FLIP_LEAVE_MS = 450;
const running = new WeakMap<HTMLElement, Animation>();
const EASE = "cubic-bezier(.3,1.25,.55,1)"; // slight overshoot = spring feel

export function useFlip<T>(items: readonly T[], getKey: (item: T) => string, opts: Opts = {}) {
  const { reset, duration = 650, highlightMs = 2200 } = opts;
  const containerRef = useRef<HTMLDivElement | null>(null);
  const nodes = useRef(new Map<string, HTMLElement>());
  const refFns = useRef(new Map<string, (el: HTMLElement | null) => void>());
  const committed = useRef<{ order: string[]; sig: string; reset: unknown; items: Map<string, T> } | null>(null);
  const first = useRef<Map<string, Pos> | null>(null);
  const [moved, setMoved] = useState<ReadonlyMap<string, FlipMove>>(() => new Map());
  const [leaving, setLeaving] = useState<{ key: string; item: T }[]>([]);

  const order = items.map(getKey);
  const sig = order.join("|");

  const measure = useCallback(() => {
    const out = new Map<string, Pos>();
    const c = containerRef.current?.getBoundingClientRect();
    if (!c) return out;
    nodes.current.forEach((el, k) => {
      const r = el.getBoundingClientRect();
      out.set(k, { x: r.left + r.width / 2 - c.left, y: r.top + r.height / 2 - c.top });
    });
    return out;
  }, []);

  // "First": snapshot the current (possibly mid-animation) positions before the new order reaches the DOM.
  if (typeof window !== "undefined" && committed.current && committed.current.sig !== sig && !first.current) first.current = measure();

  useIsoLayoutEffect(() => {
    const prev = committed.current;
    const firstPos = first.current;
    first.current = null;
    committed.current = { order, sig, reset, items: new Map(items.map((i) => [getKey(i), i])) };
    if (!prev || prev.reset !== reset) {
      setMoved(new Map());
      setLeaving([]);
      return;
    }
    if (prev.sig === sig) return;

    const oldIdx = new Map(prev.order.map((k, i) => [k, i]));
    const newIdx = new Map(order.map((k, i) => [k, i]));
    // up = passed someone who was ahead before; down = was passed by someone who was behind before
    const mv = new Map<string, FlipMove>();
    for (const k of order) {
      const o = oldIdx.get(k);
      if (o === undefined) continue;
      const n = newIdx.get(k)!;
      let up = false, down = false;
      for (const j of order) {
        const oj = oldIdx.get(j);
        if (j === k || oj === undefined) continue;
        const nj = newIdx.get(j)!;
        if (oj < o && nj > n) up = true;
        if (oj > o && nj < n) down = true;
      }
      if (up) mv.set(k, "up");
      else if (down) mv.set(k, "down");
    }
    setMoved(mv);
    setLeaving(prev.order.filter((k) => !newIdx.has(k)).map((k) => ({ key: k, item: prev.items.get(k)! })));

    if (!prefersReducedMotion() && firstPos) {
      const last = measure();
      last.forEach((to, k) => {
        const el = nodes.current.get(k);
        if (!el || typeof el.animate !== "function") return;
        const from = firstPos.get(k);
        if (!from) { // new row: fade/slide in
          el.animate([{ opacity: 0, transform: "translateY(10px)" }, { opacity: 1, transform: "none" }], { duration: 400, easing: "ease-out" });
          return;
        }
        const dx = from.x - to.x, dy = from.y - to.y;
        if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5) return;
        const hop = Number(el.dataset.flipHop || 0); // podium: a little jump on the way
        const frames: Keyframe[] = hop
          ? [{ transform: `translate(${dx}px,${dy}px)` }, { transform: `translate(${dx / 2}px,${dy / 2 - hop}px)`, offset: 0.45 }, { transform: "none" }]
          : [{ transform: `translate(${dx}px,${dy}px)` }, { transform: "none" }];
        running.get(el)?.cancel(); // "first" already included where it was
        el.dataset.flip = "moving";
        el.style.zIndex = mv.get(k) === "up" ? "2" : "1"; // the climber passes in front
        const a = el.animate(frames, { duration, easing: hop ? "ease-in-out" : EASE });
        running.set(el, a);
        a.onfinish = () => { if (running.get(el) !== a) return; running.delete(el); delete el.dataset.flip; el.style.zIndex = ""; };
      });
    }
    const tMoved = setTimeout(() => setMoved(new Map()), highlightMs);
    const tLeave = setTimeout(() => setLeaving([]), FLIP_LEAVE_MS);
    return () => { clearTimeout(tMoved); clearTimeout(tLeave); };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- runs per order change (sig) and reset only
  }, [sig, reset]);

  /** Stable ref callback for the row of `key`. */
  const ref = useCallback((key: string) => {
    let fn = refFns.current.get(key);
    if (!fn) {
      fn = (el: HTMLElement | null) => { if (el) nodes.current.set(key, el); else nodes.current.delete(key); };
      refFns.current.set(key, fn);
    }
    return fn;
  }, []);

  return { containerRef, ref, moved, leaving };
}

/** Animated number: counts from the previous value to `value` (ease-out, ~700 ms); instant with reduced motion. */
export function useCountUp(value: number, duration = 700) {
  const [shown, setShown] = useState(value);
  const cur = useRef(value);
  useEffect(() => {
    if (cur.current === value) return;
    if (prefersReducedMotion()) { cur.current = value; setShown(value); return; }
    const start = performance.now(), from = cur.current;
    let raf = 0;
    const tick = (now: number) => {
      const p = Math.min(1, (now - start) / duration);
      const v = Math.round(from + (value - from) * (1 - (1 - p) ** 3));
      cur.current = v;
      setShown(v);
      if (p < 1) raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [value, duration]);
  return shown;
}
