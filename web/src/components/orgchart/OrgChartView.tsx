"use client";
// Interactive SVG org chart of a company tenant – the same feel as the family tree (FamilyTreeView):
// - Layout (orgLayout.ts): reporting levels as rows, reports clustered by department in labelled boxes, large teams as
//   grids, wide teams wrapped into bands so the chart roughly takes the aspect ratio of the viewport (or twice its width
//   with the "double width" toggle, persisted per browser). Three layout variants (bands / stacked / packed, see
//   orgLayout.ts) are switchable with the "1/2/3" toolbar button, also persisted per browser. The layout is the rest position of the shared spring simulation (lib/graphSim.ts): dragging a person pulls
//   their manager/reports along, on release they stay pinned; pins persist per tenant/user (localStorage), the house
//   button resets them. Dragging a department box moves the whole cluster.
// - Camera: pan with momentum, pinch/wheel zoom around the pointer, rubber band at the edges; one requestAnimationFrame
//   loop writes SVG attributes directly (no React re-render per frame) and stops when settled. prefers-reduced-motion:
//   no momentum, no node springs, camera jumps.
// - Tap a person = select: their reporting line up to the top is highlighted (animated dashes), their direct reports
//   too, everyone else is dimmed; a card shows photo, name, title, department and "Open". Double-tap opens the profile.
import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Autocomplete, Box, Button, IconButton, Paper, Stack, TextField, Tooltip, Typography } from "@mui/material";
import ZoomInRoundedIcon from "@mui/icons-material/ZoomInRounded";
import ZoomOutRoundedIcon from "@mui/icons-material/ZoomOutRounded";
import MyLocationRoundedIcon from "@mui/icons-material/MyLocationRounded";
import FitScreenRoundedIcon from "@mui/icons-material/FitScreenRounded";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import ChevronRightRoundedIcon from "@mui/icons-material/ChevronRightRounded";
import HomeRoundedIcon from "@mui/icons-material/HomeRounded";
import WidthWideRoundedIcon from "@mui/icons-material/WidthWideRounded";
import { mediaUrl } from "@/lib/hooks";
import type { ChartPerson } from "@/lib/orgChartApi";
import { computeGoals, type DropUnit, emptySim, initSim, loadPins, type NodeExtent, prefersReducedMotion, savePins, settleDrop, simStep } from "@/lib/graphSim";
import PersonAvatar, { avatarFontScale, initialsOf } from "@/components/PersonAvatar";
import OrgEasterEgg, { type EggBody, type EggPhase } from "./OrgEasterEgg";
import { type EggGraph, orgEggGraph } from "./eggGraph";
import { whoosh, WHOOSH_S } from "./eggAudio";
import { useChartKeys } from "@/lib/useChartKeys";
import { flowGradStyle, SkinStrokeDefs, skinStrokeSx, syncFlowGrad } from "@/components/skinStroke";
import { BOX_BOTTOM, BOX_TOP, BOX_X, chainOf, ORG_VARIANTS, orgLayout, PAD, R, W, type OrgEdge, type OrgVariant } from "./orgLayout";

const MIN_K = 0.12, MAX_K = 2.5;
const EDGE = 64;     // px of content that always stays inside the viewport (rubber band beyond)
const CARD_H = 132;  // space the selection card takes at the bottom (centering)
const CW = W - 2, CH = 136; // collision box of a person (avatar + name + title, up to 2 lines each)
const NODE_EXT: NodeExtent = { l: W / 2, t: R + 6, r: W / 2, b: R + 70 }; // a person's slot incl. name + title
const BOX_PAD: NodeExtent = { l: BOX_X, t: BOX_TOP - R - 6, r: BOX_X, b: Math.max(0, BOX_BOTTOM - R - 70) }; // department box beyond the slots
const TEXT_W = W - 8;        // max width of a name/title line (box padding: BOX_X + 4)
const NAME_FONT = 12.5, NAME_LH = 15, TITLE_FONT = 10.5, TITLE_LH = 12.5;
const SETTLE_MS = 5000;
const PIN_PREFIX = "tg_org_pins:";
const WIDE_KEY = "tg_org_wide"; // "1" = layout for twice the viewport width
const VARIANT_KEY = "tg_org_variant"; // "1" | "2" | "3"
const R_TURN = 14; // corner radius of trunk connectors
const LABEL_FONT = 11.5, LABEL_LS = 0.3; // department label font size / letter spacing
const LABEL_PAD = 14;   // label padding inside its box
const LABEL_CLEAR = 7;  // label distance from a connector entering the box

let measureCtx: CanvasRenderingContext2D | null | undefined;
/** Rendered width of a text (canvas measurement, slightly rounded up; fallback: conservative estimate).
 *  Defaults: department label font. */
function textWidth(str: string, family: string, weight = 700, size = LABEL_FONT, ls = LABEL_LS) {
  if (measureCtx === undefined) measureCtx = typeof document !== "undefined" ? document.createElement("canvas").getContext("2d") : null;
  if (!measureCtx) return str.length * size * 0.65;
  measureCtx.font = `${weight} ${size}px ${family}`;
  return measureCtx.measureText(str).width * 1.03 + ls * str.length + 1;
}
/** str in at most maxLines lines of at most max px: breaks at spaces and after hyphens; only when a word doesn't fit
 *  (or more lines would be needed) the font shrinks down to minSize; the last resort is an ellipsis. */
function wrapText(str: string, max: number, maxLines: number, size: number, minSize: number, tw: (s: string, size: number) => number) {
  const tokens = str.trim().split(/(?<=[\s-])/).filter((x) => x.trim());
  const lay = (sz: number) => {
    const lines: string[] = [];
    let cur = "", wordTooWide = false;
    for (const tok of tokens) {
      if (!cur || tw((cur + tok).trimEnd(), sz) <= max) { cur += tok; } else { lines.push(cur.trimEnd()); cur = tok; }
      if (tw(cur.trimEnd(), sz) > max) wordTooWide = true;
    }
    if (cur.trim()) lines.push(cur.trimEnd());
    return { lines, ok: !wordTooWide && lines.length <= maxLines };
  };
  for (let sz = size; sz >= minSize - 0.01; sz -= 0.5) { const r = lay(sz); if (r.ok) return { lines: r.lines, size: sz }; }
  const r = lay(minSize), m = (x: string) => tw(x, minSize);
  const lines = r.lines.slice(0, maxLines);
  if (r.lines.length > maxLines) lines[maxLines - 1] = r.lines.slice(maxLines - 1).join(" ");
  return { lines: lines.map((l) => fitText(l, max, m)), size: minSize };
}
/** str cut with an ellipsis to at most max px. */
function fitText(str: string, max: number, tw: (s: string) => number) {
  if (tw(str) <= max) return str;
  let n = str.length;
  while (n > 1 && tw(`${str.slice(0, n).trimEnd()}…`) > max) n--;
  return `${str.slice(0, n).trimEnd()}…`;
}

type P2 = { x: number; y: number };

/** Connector from the manager to the report (follows drags): without a route a smooth S-curve from below the manager's
 *  title to the top of the report's avatar; with a route an orthogonal line with rounded corners through the waypoints
 *  (each coordinate relative to the manager or the report), leaving/entering at the bottom/top or the left side. */
function edgePath(a: P2, b: P2, e?: OrgEdge, stop?: number, startDy = BOX_BOTTOM - 2) {
  const f = (n: number) => n.toFixed(1);
  // stop: end at this y (the box top) instead of the avatar – the department label sits in between
  if (!e?.route) {
    // the curve ends above the report's box, inside the box the line runs straight down (crosses no label sideways)
    const sy = a.y + startDy, ey = stop ?? b.y - R - 4, ky = Math.min(ey, b.y - BOX_TOP - 4);
    const dy = Math.max(30, ky - sy) * 0.55;
    return `M${f(a.x)},${f(sy)} C${f(a.x)},${f(sy + dy)} ${f(b.x)},${f(ky - dy)} ${f(b.x)},${f(ky)} L${f(b.x)},${f(ey)}`;
  }
  const pts: P2[] = [e.start === "left" ? { x: a.x - R - 5, y: a.y } : { x: a.x, y: a.y + startDy }];
  for (const w of e.route) pts.push({ x: w.x + (w.xr === "a" ? a.x : b.x), y: w.y + (w.yr === "a" ? a.y : b.y) });
  pts.push(e.end === "left" ? { x: b.x - R - 5, y: b.y } : { x: b.x, y: stop ?? b.y - R - 4 });
  let d = `M${f(pts[0].x)},${f(pts[0].y)}`;
  for (let i = 1; i < pts.length - 1; i++) {
    const p = pts[i], q = pts[i - 1], n = pts[i + 1];
    const l1 = Math.hypot(p.x - q.x, p.y - q.y), l2 = Math.hypot(n.x - p.x, n.y - p.y);
    const r = Math.min(R_TURN, l1 / 2, l2 / 2);
    if (r < 0.5) { d += ` L${f(p.x)},${f(p.y)}`; continue; }
    const u = { x: p.x + ((q.x - p.x) / l1) * r, y: p.y + ((q.y - p.y) / l1) * r }, v = { x: p.x + ((n.x - p.x) / l2) * r, y: p.y + ((n.y - p.y) / l2) * r };
    d += ` L${f(u.x)},${f(u.y)} Q${f(p.x)},${f(p.y)} ${f(v.x)},${f(v.y)}`;
  }
  const z = pts[pts.length - 1];
  return `${d} L${f(z.x)},${f(z.y)}`;
}

/** fill: the view takes the remaining height of a flex parent (full-screen page).
 *  storageKey: scope for persisted pins ("<tenant>:<user>"). initialSelect: person selected + centred once ready. */
/** Virtual root above the top people: the company (logo, else its name); a tap opens the company page. */
export const COMPANY_ID = "__company";
const EMPTY = "\u0000empty"; // last tap on empty space (double tap → easter egg)
const COMPANY_H = 80;
const INTRO_PULL_MS = 240, INTRO_ZOOM_MS = 1250; // easter egg start: anticipation, then the spring out to "show all" // height of the company node (the skin logos are nearly square)
export interface ChartCompany { name: string; logo?: { light: string; dark: string } }

/** company: shown as the virtual root node connected to every person without a manager. onEgg: the easter egg runs
 *  (the page hides its header meanwhile). */
export default function OrgChartView({ people: realPeople, meId, storageKey, initialSelect, fill, company, onEgg }: {
  people: ChartPerson[]; meId?: string | null; storageKey?: string; initialSelect?: string; fill?: boolean; company?: ChartCompany;
  onEgg?: (active: boolean) => void;
}) {
  const people = realPeople;
  // layout input: the company node on top, every person without a (visible) manager reports to it
  const chartPeople = useMemo(() => {
    if (!company || !realPeople.length) return realPeople;
    const ids = new Set(realPeople.map((p) => p.id));
    const root: ChartPerson = { id: COMPANY_ID, name: company.name, title: null, department: null, departments: [], managerId: null, photo: null };
    return [root, ...realPeople.map((p) => (p.managerId && ids.has(p.managerId) ? p : { ...p, managerId: COMPANY_ID }))];
  }, [realPeople, company]);
  // hidden easter egg on the company logo or a double click / double tap on empty space (see OrgEasterEgg): fit
  // first, then the egg takes over the screen
  const [egg, setEgg] = useState<{ bodies: EggBody[]; graph: EggGraph } | null>(null);
  const [eggPhase, setEggPhase] = useState<EggPhase | null>(null);
  const audioRef = useRef<AudioContext | null>(null);
  const songAtRef = useRef(0);
  const [eggIntro, setEggIntro] = useState(false);
  const startEgg = () => {
    const s = S.current;
    if (s.reduced || egg) return;
    setSel(null); setSearchOpen(false);
    // the egg's sound needs an audio context created within this tap (autoplay rules)
    try {
      const AC = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
      audioRef.current = AC ? new AC() : null;
    } catch { audioRef.current = null; }
    // start: a warp "whoosh" right away, the song after it; the camera pulls in a little (anticipation), then zooms out
    // to "show all" with overshoot and settle, a vignette pulses meanwhile
    const ac = audioRef.current;
    songAtRef.current = ac ? ac.currentTime + WHOOSH_S : 0;
    if (ac) { ac.resume().catch(() => undefined); try { whoosh(ac); } catch { /* no sound */ } }
    setEggIntro(true);
    const c0 = s.cam, z = 1.07;
    animateTo({ x: s.vw / 2 - (s.vw / 2 - c0.x) * z, y: s.vh / 2 - (s.vh / 2 - c0.y) * z, k: c0.k * z }, INTRO_PULL_MS, (u) => 1 - Math.pow(1 - u, 2));
    window.setTimeout(() => { // from rest (the pull-in eases out): a damped spring to "show all" – no jumps, no abrupt stop
      const to = fitCam(s.vh), c = s.cam, cw = (v: { x: number; y: number; k: number }) => [Math.log(v.k), (s.vw / 2 - v.x) / v.k, (s.vh / 2 - v.y) / v.k];
      s.anim = null; s.spring = null; s.vel = { x: 0, y: 0 };
      s.spring = { p: cw(c), v: [0, 0, 0], t: cw(to) };
      kick();
    }, INTRO_PULL_MS);
    window.setTimeout(() => {
      setEggIntro(false);
      const box = boxRef.current?.getBoundingClientRect(), sim = S.current.sim, cam = S.current.cam;
      if (!box) return;
      const out: EggBody[] = [];
      for (let i = 0; i < sim.n; i++) {
        const id = sim.ids[i], x = box.left + cam.x + sim.p[i * 2] * cam.k, y = box.top + cam.y + sim.p[i * 2 + 1] * cam.k;
        if (id === COMPANY_ID) { out.push({ id, x, y, r: (COMPANY_H / 2) * cam.k, company: true, logo: company?.logo, name: company?.name }); continue; }
        const p = byId.get(id);
        if (p) out.push({ id, x, y, r: (R + 3.5) * cam.k, photo: p.photo, initials: p.code || initialsOf(p.name), name: p.name, creator: p.creator });
      }
      setEgg({ bodies: out, graph: orgEggGraph(people, out, out.some((b) => b.company) ? COMPANY_ID : null) });
    }, INTRO_PULL_MS + INTRO_ZOOM_MS + 60);
  };
  /** department boxes on screen (the egg draws and burns them) */
  const eggBoxes = useCallback(() => [...(boxRef.current?.querySelectorAll('[data-testid="org-group"]') ?? [])].map((g) => {
    const r = g.querySelector("rect")!.getBoundingClientRect();
    return { x: r.left, y: r.top, w: r.width, h: r.height, ids: (g.getAttribute("data-ids") ?? "").split(",").filter(Boolean) };
  }), []);
  // the egg's audio context belongs to the chart: closed only when the egg is really over (or the chart unmounts)
  const closeAudio = useCallback(() => { const a = audioRef.current; audioRef.current = null; a?.close().catch(() => undefined); }, []);
  const eggDone = useCallback(() => {
    setEgg(null); setEggPhase(null);
    const a = audioRef.current; // after the fade-out; a new egg meanwhile has its own context
    window.setTimeout(() => { if (audioRef.current === a) audioRef.current = null; a?.close().catch(() => undefined); }, 900);
  }, []);
  useEffect(() => closeAudio, [closeAudio]);
  const onEggRef = useRef(onEgg);
  onEggRef.current = onEgg;
  useEffect(() => { onEggRef.current?.(!!eggPhase && eggPhase !== "exit"); }, [eggPhase]);
  const t = useTranslations("orgchart");
  const router = useRouter();
  const uid = useId().replace(/:/g, "");
  // layout for the viewport's aspect ratio (null until measured; ×2 with double width)
  const [aspect, setAspect] = useState<number | null>(null);
  const [wide, setWide] = useState(false);
  const [variant, setVariant] = useState<OrgVariant>(1);
  useLayoutEffect(() => { // before the first camera
    try {
      setWide(localStorage.getItem(WIDE_KEY) === "1");
      const v = Number(localStorage.getItem(VARIANT_KEY));
      if (ORG_VARIANTS.includes(v as OrgVariant)) setVariant(v as OrgVariant);
    } catch { /* storage blocked */ }
  }, []);
  const L = useMemo(() => orgLayout(chartPeople, { aspect: (aspect ?? 16 / 9) * (wide ? 2 : 1), variant }), [chartPeople, aspect, wide, variant]);
  const byId = useMemo(() => new Map(people.map((p) => [p.id, p])), [people]);
  const me = meId && L.pos.has(meId) ? meId : null;
  const [sel, setSel] = useState<string | null>(null);
  const [searchOpen, setSearchOpen] = useState(false);

  // ---- highlight: reporting line of the selected person + their direct reports ----
  const hi = useMemo(() => {
    const chain = sel ? chainOf(byId, sel) : [];
    const chainSet = new Set(chain);
    const direct = new Set((sel ? L.reports.get(sel) ?? [] : []).map((p) => p.id));
    const edges = L.edges.map((e) => {
      if (!sel) return 0;
      if (e.to && chainSet.has(e.to) && chainSet.has(e.from)) return 2;
      if (e.from === sel) return 1;
      return 0;
    });
    return { chain: chainSet, direct, edges };
  }, [L, byId, sel]);
  // flowing edges (reporting line): their own skin gradient, pointed along the edge
  const flowIdx = useMemo(() => hi.edges.flatMap((v, i) => (v === 2 ? [i] : [])), [hi]);
  useLayoutEffect(() => {
    for (const i of flowIdx) syncFlowGrad(worldRef.current?.ownerSVGElement, uid, i, edgeHiEls.current[i]);
  }, [flowIdx, uid]);

  // ---- department labels: measured with the real font, kept inside their box (a one-column box may widen into the
  // gap, else the text is cut with an ellipsis) and placed beside the points where connectors enter the box ----
  const [fontsReady, setFontsReady] = useState(0);
  useEffect(() => {
    let live = true;
    document.fonts?.ready.then(() => { if (live) setFontsReady((n) => n + 1); }).catch(() => { /* measure with the fallback font */ });
    return () => { live = false; };
  }, []);
  const groupOf = useMemo(() => {
    const m = new Map<string, number>();
    L.groups.forEach((g, i) => g.ids.forEach((id) => m.set(id, i)));
    return m;
  }, [L]);
  const family = useMemo(() => { void fontsReady; return typeof document !== "undefined" ? getComputedStyle(document.body).fontFamily : "sans-serif"; }, [fontsReady]);
  // names and titles: up to 2 lines each (see wrapText), measured with the rendered font
  const nodeText = useMemo(() => {
    const nameW = (x: string, sz: number) => textWidth(x, family, 800, sz, 0);
    const titleW = (x: string, sz: number) => textWidth(x, family, 400, sz, 0);
    return new Map(people.map((p) => [p.id, {
      name: wrapText(p.name, TEXT_W, 2, NAME_FONT, 10.5, nameW),
      title: p.title ? wrapText(p.title, TEXT_W, 2, TITLE_FONT, 9, titleW) : null,
    }]));
  }, [people, family]);
  const groupDeco = useMemo(() => {
    const tw = (str: string) => textWidth(str, family);
    const entries: number[][] = L.groups.map(() => []); // x of connectors entering from above (NaN = box centre)
    for (const e of L.edges) {
      if (e.end === "left") continue;
      if (e.to !== undefined) { const gi = groupOf.get(e.to); if (gi !== undefined) entries[gi].push(L.pos.get(e.to)!.x); }
      else if (e.group !== undefined) entries[e.group].push(NaN);
    }
    return L.groups.map((g, i) => {
      const label = g.dept ?? t("noDepartment");
      const xs = g.ids.map((id) => L.pos.get(id)!.x);
      const x0 = Math.min(...xs), x1 = Math.max(...xs), span = x1 - x0 + W + 2 * BOX_X;
      const full = tw(label);
      const minW = span; // the box keeps its width (BOX_X padding); a longer label gets an ellipsis
      const left = (x0 + x1) / 2 - minW / 2;
      // free stretches of the label row between the entry points (±LABEL_CLEAR)
      const cuts = entries[i].map((x) => (Number.isNaN(x) ? (x0 + x1) / 2 : x) - left).sort((a, b) => a - b);
      const free: [number, number][] = [];
      let from = LABEL_PAD;
      for (const c of cuts) { if (c - LABEL_CLEAR > from) free.push([from, c - LABEL_CLEAR]); from = Math.max(from, c + LABEL_CLEAR); }
      if (minW - LABEL_PAD > from) free.push([from, minW - LABEL_PAD]);
      const fits = free.find(([a, b]) => b - a >= full);
      if (fits) return { text: label, off: fits[0], minW, w: full };
      // no room between the connectors: at the left, on a plate in the box colour that interrupts the lines below it
      const text = fitText(label, minW - 2 * LABEL_PAD, tw);
      return { text, off: LABEL_PAD, minW, w: tw(text), plate: true };
    });
  }, [L, t, family, groupOf]);

  // ---- simulation + camera (refs, mutated per frame) ----
  const boxRef = useRef<HTMLDivElement | null>(null);
  const worldRef = useRef<SVGGElement | null>(null);
  const nodeEls = useRef<(SVGGElement | null)[]>([]);
  const edgeEls = useRef<(SVGPathElement | null)[]>([]);
  const edgeHiEls = useRef<(SVGPathElement | null)[]>([]);
  const groupRectEls = useRef<(SVGRectElement | null)[]>([]);
  const groupTextEls = useRef<(SVGTextElement | null)[]>([]);
  const groupPlateEls = useRef<(SVGRectElement | null)[]>([]);
  const S = useRef({
    sim: emptySim(CW, CH), nodesActive: false, releasedAt: 0,
    cam: { x: 0, y: 0, k: 1 }, vel: { x: 0, y: 0 }, anim: null as null | { from: { x: number; y: number; k: number }; to: { x: number; y: number; k: number }; t0: number; dur: number; ease?: (u: number) => number },
    panning: false, vw: 0, vh: 0, raf: 0, last: 0, reduced: false, inited: false,
    /** damped spring of the camera (easter egg start): log zoom and the world point in the viewport centre */
    spring: null as null | { p: number[]; v: number[]; t: number[] },
  });
  // pins are absolute positions in one particular layout: kept per variant, width mode and aspect (a different layout
  // starts clean instead of applying positions from another arrangement)
  const pinKey = storageKey && aspect !== null ? `${storageKey}:v${variant}${wide ? "w" : ""}:a${Math.round(Math.log(aspect) * 4)}` : undefined;
  const keyRef = useRef(pinKey);
  keyRef.current = pinKey;

  useLayoutEffect(() => {
    const s = S.current;
    s.reduced = prefersReducedMotion();
    initSim(s.sim, L.nodes.map((n) => ({ id: n.p.id, x: n.x, y: n.y })), L.adj, loadPins(PIN_PREFIX, pinKey));
    s.nodesActive = false;
  }, [L, pinKey]);

  /** Group box from the members' current positions (label width respected). */
  const groupRect = useCallback((i: number) => {
    const sim = S.current.sim, g = L.groups[i];
    let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
    for (const id of g.ids) { const j = sim.idx.get(id); if (j === undefined) continue; const x = sim.p[j * 2], y = sim.p[j * 2 + 1]; x0 = Math.min(x0, x); x1 = Math.max(x1, x); y0 = Math.min(y0, y); y1 = Math.max(y1, y); }
    if (!Number.isFinite(x0)) return null;
    const w = Math.max(x1 - x0 + W + 2 * BOX_X, groupDeco[i]?.minW ?? 0); // texts + padding, room for the label
    const cx = (x0 + x1) / 2;
    return { x: cx - w / 2, y: y0 - BOX_TOP, w, h: y1 - y0 + BOX_TOP + BOX_BOTTOM };
  }, [L, groupDeco]);

  const extent = useCallback(() => {
    const sim = S.current.sim;
    let { x0, y0, x1, y1 } = L.box;
    for (let i = 0; i < sim.n; i++) {
      const x = sim.p[i * 2], y = sim.p[i * 2 + 1];
      x0 = Math.min(x0, x - W / 2 - PAD); x1 = Math.max(x1, x + W / 2 + PAD);
      y0 = Math.min(y0, y - BOX_TOP - PAD); y1 = Math.max(y1, y + BOX_BOTTOM + PAD);
    }
    return { x0, y0, x1, y1 };
  }, [L]);

  const bounds = useCallback((k: number) => {
    const s = S.current, e = extent();
    return { minX: EDGE - e.x1 * k, maxX: s.vw - EDGE - e.x0 * k, minY: EDGE - e.y1 * k, maxY: s.vh - EDGE - e.y0 * k };
  }, [extent]);

  const apply = useCallback(() => {
    const s = S.current;
    worldRef.current?.setAttribute("transform", `translate(${s.cam.x.toFixed(2)},${s.cam.y.toFixed(2)}) scale(${s.cam.k.toFixed(4)})`);
  }, []);

  const applyNodes = useCallback(() => {
    const sim = S.current.sim;
    if (!sim.n) return;
    const at = (id: string) => { const i = sim.idx.get(id)!; return { x: sim.p[i * 2], y: sim.p[i * 2 + 1] }; };
    for (let i = 0; i < sim.n; i++) nodeEls.current[i]?.setAttribute("transform", `translate(${sim.p[i * 2].toFixed(1)},${sim.p[i * 2 + 1].toFixed(1)})`);
    const rects = L.groups.map((_, i) => groupRect(i));
    L.groups.forEach((_, i) => {
      const b = rects[i];
      if (!b) return;
      const r = groupRectEls.current[i];
      if (r) { r.setAttribute("x", b.x.toFixed(1)); r.setAttribute("y", b.y.toFixed(1)); r.setAttribute("width", b.w.toFixed(1)); r.setAttribute("height", b.h.toFixed(1)); }
      groupTextEls.current[i]?.setAttribute("x", (b.x + (groupDeco[i]?.off ?? LABEL_PAD)).toFixed(1));
      const plate = groupPlateEls.current[i];
      if (plate) { plate.setAttribute("x", (b.x + (groupDeco[i]?.off ?? LABEL_PAD) - 4).toFixed(1)); plate.setAttribute("y", (b.y + 6).toFixed(1)); }
      groupTextEls.current[i]?.setAttribute("y", (b.y + 19).toFixed(1));
    });
    L.edges.forEach((e, i) => {
      if (!sim.idx.has(e.from)) return;
      let target: P2 | null = null;
      if (e.to && sim.idx.has(e.to)) target = at(e.to);
      else if (e.group !== undefined && rects[e.group]) { const b = rects[e.group]!; target = { x: b.x + b.w / 2, y: b.y + R + 4 }; }
      if (!target) return;
      // a label plate over the entry point: the line ends at the box top (never runs through the label row)
      let stop: number | undefined;
      const gi = e.to ? groupOf.get(e.to) : undefined, deco = gi !== undefined ? groupDeco[gi] : undefined, rb = gi !== undefined ? rects[gi] : null;
      if (e.end !== "left" && deco?.plate && rb) {
        const px0 = rb.x + deco.off - 4 - LABEL_CLEAR, px1 = rb.x + deco.off + deco.w + 4 + LABEL_CLEAR;
        if (target.x >= px0 && target.x <= px1) stop = rb.y;
      }
      const d = edgePath(at(e.from), target, e, stop, e.from === COMPANY_ID ? COMPANY_H / 2 + 6 : undefined);
      const el = edgeHiEls.current[i];
      edgeEls.current[i]?.setAttribute("d", d);
      el?.setAttribute("d", d);
      if (el?.classList.contains("tg-flow")) syncFlowGrad(worldRef.current?.ownerSVGElement, uid, i, el);
    });
  }, [L, groupRect, groupDeco, groupOf]);

  const tick = useCallback((now: number) => {
    const s = S.current, sim = s.sim;
    s.raf = 0;
    const dt = Math.min(64, now - (s.last || now - 16));
    s.last = now;
    let more = false;
    if (s.spring) { // ω = 10/s, ζ = 0.55: one clear zoom-out, a slight overshoot, a couple of soft bounces
      const sp = s.spring, W0 = 10, Z = 0.55, steps = 4, h = Math.min(0.05, dt / 1000) / steps;
      for (let st = 0; st < steps; st++) for (let k = 0; k < 3; k++) { const a = -W0 * W0 * (sp.p[k] - sp.t[k]) - 2 * Z * W0 * sp.v[k]; sp.v[k] += a * h; sp.p[k] += sp.v[k] * h; }
      const settled = sp.p.every((x, k) => Math.abs(x - sp.t[k]) < (k ? 0.3 : 0.002)) && sp.v.every((v, k) => Math.abs(v) < (k ? 1 : 0.01));
      if (settled) sp.p = [...sp.t];
      const k = Math.exp(sp.p[0]);
      s.cam = { x: s.vw / 2 - sp.p[1] * k, y: s.vh / 2 - sp.p[2] * k, k };
      if (settled) s.spring = null; else more = true;
    } else if (s.anim) {
      const u = Math.min(1, (now - s.anim.t0) / s.anim.dur);
      const e = s.anim.ease ? s.anim.ease(u) : 1 - Math.pow(1 - u, 3);
      const { from, to } = s.anim;
      s.cam = { x: from.x + (to.x - from.x) * e, y: from.y + (to.y - from.y) * e, k: from.k + (to.k - from.k) * e };
      if (u >= 1) s.anim = null; else more = true;
    } else if (!s.panning) {
      const f = Math.pow(0.94, dt / 16);
      s.cam.x += s.vel.x * dt; s.cam.y += s.vel.y * dt;
      s.vel.x *= f; s.vel.y *= f;
      const b = bounds(s.cam.k);
      const cx = Math.min(b.maxX, Math.max(b.minX, s.cam.x)), cy = Math.min(b.maxY, Math.max(b.minY, s.cam.y));
      const sp = 1 - Math.pow(1 - 0.16, dt / 16);
      if (cx !== s.cam.x) { s.cam.x += (cx - s.cam.x) * sp; s.vel.x *= 0.5; if (Math.abs(cx - s.cam.x) < 0.3) s.cam.x = cx; }
      if (cy !== s.cam.y) { s.cam.y += (cy - s.cam.y) * sp; s.vel.y *= 0.5; if (Math.abs(cy - s.cam.y) < 0.3) s.cam.y = cy; }
      if (Math.abs(s.vel.x) + Math.abs(s.vel.y) > 0.005 || cx !== s.cam.x || cy !== s.cam.y) more = true;
      else { s.vel.x = 0; s.vel.y = 0; }
    }
    apply();
    if (s.nodesActive) {
      const steps = Math.max(1, Math.min(4, Math.round(dt / 16.7)));
      let speed = 0;
      for (let st = 0; st < steps; st++) speed = simStep(sim);
      if (sim.drag < 0) {
        let off = 0;
        if (!sim.pins.size) for (let i = 0; i < sim.n * 2; i++) off = Math.max(off, Math.abs(sim.goal[i] - sim.p[i]));
        const settled = speed < 0.02 && (sim.pins.size > 0 || off < 0.5);
        if (settled || now - s.releasedAt > SETTLE_MS) {
          if (!sim.pins.size && off < 2) sim.p.set(sim.goal);
          sim.v.fill(0); s.nodesActive = false;
        }
      }
      applyNodes();
      if (s.nodesActive) more = true;
    }
    boxRef.current?.setAttribute("data-moving", s.nodesActive ? "true" : "false");
    if (more) s.raf = requestAnimationFrame(tick);
    else s.last = 0;
  }, [apply, applyNodes, bounds]);

  const kick = useCallback(() => { const s = S.current; if (!s.raf) s.raf = requestAnimationFrame(tick); }, [tick]);
  useEffect(() => () => { if (S.current.raf) cancelAnimationFrame(S.current.raf); S.current.raf = 0; }, []);

  const wake = useCallback(() => {
    const s = S.current;
    s.nodesActive = true; s.releasedAt = performance.now();
    boxRef.current?.setAttribute("data-moving", "true");
    kick();
  }, [kick]);

  /** After a drop: the dropped ids stay, overlapped boxes are pushed out of the way as a whole (pinned there too). */
  const settle = useCallback((fixedIds: string[]) => {
    const s = S.current, sim = s.sim;
    const units = (): DropUnit[] => {
      const inGroup = new Set<string>();
      const out: DropUnit[] = L.groups.map((g) => {
        g.ids.forEach((id) => inGroup.add(id));
        return { ids: g.ids.map((id) => sim.idx.get(id)).filter((j): j is number => j !== undefined), pad: BOX_PAD };
      });
      for (const id of sim.ids) if (!inGroup.has(id)) out.push({ ids: [sim.idx.get(id)!] });
      return out;
    };
    settleDrop(sim, () => computeGoals(sim, L.adj), NODE_EXT, units, fixedIds);
    savePins(PIN_PREFIX, keyRef.current, sim.pins);
    if (s.reduced) { sim.p.set(sim.goal); sim.v.fill(0); applyNodes(); } else wake();
  }, [L, wake, applyNodes]);

  const pinNode = useCallback((i: number) => {
    const sim = S.current.sim;
    if (i < 0 || i >= sim.n) return;
    sim.pins.set(sim.ids[i], [sim.p[i * 2], sim.p[i * 2 + 1]]);
    settle([sim.ids[i]]);
  }, [settle]);

  const animateTo = useCallback((to: { x: number; y: number; k: number }, dur = 480, ease?: (u: number) => number) => {
    const s = S.current;
    s.vel = { x: 0, y: 0 };
    if (s.reduced || dur === 0) { s.anim = null; s.cam = { ...to }; apply(); return; }
    s.anim = { from: { ...s.cam }, to, t0: performance.now(), dur, ease };
    kick();
  }, [apply, kick]);

  /** Camera with node id in the middle of the free area (above the card when one is shown). home: settled goal position. */
  const camFor = useCallback((id: string, k: number, withCard: boolean, home = false) => {
    const s = S.current, sim = s.sim;
    const i = sim.idx.get(id);
    if (i === undefined) return null;
    const src = home ? sim.goal : sim.p;
    const x = src[i * 2], y = src[i * 2 + 1];
    const freeH = s.vh - (withCard ? CARD_H : 0);
    return { x: s.vw / 2 - x * k, y: Math.max(56, freeH / 2) - (y + 10) * k, k };
  }, []);

  const fitCam = useCallback((vh: number) => {
    const s = S.current, e = extent();
    const k = Math.min(1, Math.max(MIN_K, Math.min((s.vw - 16) / (e.x1 - e.x0), (vh - 16) / (e.y1 - e.y0))));
    return { x: (s.vw - (e.x1 - e.x0) * k) / 2 - e.x0 * k, y: Math.max(8, (vh - (e.y1 - e.y0) * k) / 2) - e.y0 * k, k };
  }, [extent]);

  const startId = me ?? L.nodes[0]?.p.id ?? null;
  const homeK = () => (S.current.vw < 600 ? 0.8 : 1);

  // viewport aspect for the layout: measured once, then only re-laid out on a significant change (debounced)
  useLayoutEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    const read = () => (el.clientWidth > 0 && el.clientHeight > 0 ? el.clientWidth / el.clientHeight : 16 / 9);
    setAspect(read());
    let timer = 0;
    const ro = new ResizeObserver(() => {
      window.clearTimeout(timer);
      timer = window.setTimeout(() => setAspect((old) => (old && Math.abs(Math.log(read() / old)) < 0.25 ? old : read())), 400);
    });
    ro.observe(el);
    return () => { ro.disconnect(); window.clearTimeout(timer); };
  }, []);

  // viewport size + initial camera (centred on me, otherwise on the top person)
  useLayoutEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    const s = S.current;
    const measure = () => { s.vw = el.clientWidth; s.vh = el.clientHeight; };
    measure();
    if (!s.inited && s.vw > 0 && aspect !== null) {
      s.inited = true;
      s.cam = (startId && camFor(startId, homeK(), false)) || fitCam(s.vh);
      apply();
    }
    applyNodes();
    const ro = new ResizeObserver(() => { measure(); kick(); });
    ro.observe(el);
    return () => ro.disconnect();
  }, [L, aspect, startId, apply, applyNodes, camFor, fitCam, kick]);

  const zoomAt = useCallback((factor: number, sx: number, sy: number) => {
    const s = S.current;
    const k = Math.min(MAX_K, Math.max(MIN_K, s.cam.k * factor));
    const f = k / s.cam.k;
    s.anim = null; s.spring = null;
    s.cam = { x: sx - (sx - s.cam.x) * f, y: sy - (sy - s.cam.y) * f, k };
    apply();
    kick();
  }, [apply, kick]);

  const zoomBtn = (factor: number) => {
    const s = S.current;
    const k = Math.min(MAX_K, Math.max(MIN_K, s.cam.k * factor));
    const f = k / s.cam.k;
    animateTo({ x: s.vw / 2 - (s.vw / 2 - s.cam.x) * f, y: s.vh / 2 - (s.vh / 2 - s.cam.y) * f, k }, 260);
  };

  // ---- selection ----
  const select = useCallback((id: string | null, center = true) => {
    setSel(id);
    const s = S.current, sim = s.sim;
    if (!id) return;
    if (center) { const c = camFor(id, Math.min(1.4, Math.max(0.8, s.cam.k)), true); if (c) animateTo(c); }
    if (!s.reduced) { // little jelly wobble: manager and reports get a push away from the selected person
      const i = sim.idx.get(id);
      if (i !== undefined) {
        for (const nb of L.adj.get(id) ?? []) {
          const j = sim.idx.get(nb);
          if (j === undefined) continue;
          const dx = sim.p[j * 2] - sim.p[i * 2], dy = sim.p[j * 2 + 1] - sim.p[i * 2 + 1], d = Math.hypot(dx, dy) || 1;
          sim.v[j * 2] += (dx / d) * 3; sim.v[j * 2 + 1] += (dy / d) * 3;
        }
        wake();
      }
    }
  }, [L, animateTo, camFor, wake]);

  const openPerson = useCallback((id: string) => router.push(`/people/${id}`), [router]);

  // ---- gestures ----
  const G = useRef({
    pts: new Map<number, { x: number; y: number }>(),
    mode: "none" as "none" | "pending" | "pan" | "node" | "group" | "pinch",
    node: null as string | null, group: -1, gw: { x: 0, y: 0 }, gStart: [] as [number, number, number][],
    sx: 0, sy: 0, lx: 0, ly: 0, lt: 0, dist: 0, mx: 0, my: 0,
    lastTap: { id: "" as string | null, t: 0 },
  });
  const local = (e: { clientX: number; clientY: number }) => {
    const r = boxRef.current!.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };
  const pinchInfo = () => {
    const [a, b] = [...G.current.pts.values()];
    return { dist: Math.hypot(a.x - b.x, a.y - b.y), mx: (a.x + b.x) / 2, my: (a.y + b.y) / 2 };
  };

  const onPointerDown = (e: React.PointerEvent) => {
    if (!boxRef.current?.contains(e.target as Node) || (e.target as Element).closest("[data-tree-ui]")) return;
    if (e.pointerType === "mouse" && e.button !== 0) return;
    const g = G.current, s = S.current, sim = s.sim;
    const p = local(e);
    boxRef.current?.setPointerCapture(e.pointerId);
    g.pts.set(e.pointerId, p);
    s.anim = null; s.spring = null; s.vel = { x: 0, y: 0 };
    if (g.pts.size === 1) {
      const nodeEl = (e.target as Element).closest("[data-node-id]");
      g.node = nodeEl?.getAttribute("data-node-id") ?? null;
      const groupEl = nodeEl ? null : (e.target as Element).closest("[data-group]");
      g.group = groupEl ? Number(groupEl.getAttribute("data-group")) : -1;
      g.mode = "pending";
      g.sx = g.lx = p.x; g.sy = g.ly = p.y; g.lt = performance.now();
    } else if (g.pts.size === 2) {
      if (g.mode === "node") { const i = sim.drag; sim.drag = -1; pinNode(i); }
      if (g.mode === "group") settle(L.groups[g.group]?.ids ?? []);
      g.mode = "pinch";
      s.panning = true;
      Object.assign(g, pinchInfo());
    }
  };

  const onPointerMove = (e: React.PointerEvent) => {
    const g = G.current, s = S.current, sim = s.sim;
    if (!g.pts.has(e.pointerId)) return;
    const p = local(e);
    g.pts.set(e.pointerId, p);
    if (g.mode === "pinch" && g.pts.size >= 2) {
      const { dist, mx, my } = pinchInfo();
      const k = Math.min(MAX_K, Math.max(MIN_K, s.cam.k * (dist / (g.dist || dist))));
      const f = k / s.cam.k;
      s.cam = { x: mx - (g.mx - s.cam.x) * f, y: my - (g.my - s.cam.y) * f, k };
      g.dist = dist; g.mx = mx; g.my = my;
      apply();
      return;
    }
    if (g.mode === "pending" && Math.hypot(p.x - g.sx, p.y - g.sy) > 6) {
      g.mode = g.node && !s.reduced ? "node" : g.group >= 0 && L.groups[g.group] ? "group" : "pan";
      s.panning = g.mode === "pan";
      if (g.mode === "group") {
        g.gw = { x: (p.x - s.cam.x) / s.cam.k, y: (p.y - s.cam.y) / s.cam.k };
        g.gStart = L.groups[g.group].ids.flatMap((id) => { const j = sim.idx.get(id); return j === undefined ? [] : [[j, sim.p[j * 2], sim.p[j * 2 + 1]] as [number, number, number]]; });
      }
      if (g.mode === "node") { sim.drag = sim.idx.get(g.node!) ?? -1; s.nodesActive = true; sim.dragX = (p.x - s.cam.x) / s.cam.k; sim.dragY = (p.y - s.cam.y) / s.cam.k; }
    }
    const now = performance.now();
    const dx = p.x - g.lx, dy = p.y - g.ly, dt = Math.max(1, now - g.lt);
    if (g.mode === "pan") {
      const b = bounds(s.cam.k);
      const out = (v: number, lo: number, hi: number) => v < lo || v > hi;
      s.cam.x += out(s.cam.x, b.minX, b.maxX) ? dx * 0.35 : dx;
      s.cam.y += out(s.cam.y, b.minY, b.maxY) ? dy * 0.35 : dy;
      s.vel = { x: s.vel.x * 0.6 + (dx / dt) * 0.4, y: s.vel.y * 0.6 + (dy / dt) * 0.4 };
      apply();
    } else if (g.mode === "node") {
      sim.dragX = (p.x - s.cam.x) / s.cam.k;
      sim.dragY = (p.y - s.cam.y) / s.cam.k;
      kick();
    } else if (g.mode === "group") {
      const ox = (p.x - s.cam.x) / s.cam.k - g.gw.x, oy = (p.y - s.cam.y) / s.cam.k - g.gw.y;
      for (const [j, x, y] of g.gStart) sim.pins.set(sim.ids[j], [x + ox, y + oy]);
      computeGoals(sim, L.adj);
      if (s.reduced) { for (const [j] of g.gStart) { sim.p[j * 2] = sim.goal[j * 2]; sim.p[j * 2 + 1] = sim.goal[j * 2 + 1]; } applyNodes(); } else wake();
    }
    g.lx = p.x; g.ly = p.y; g.lt = now;
  };

  const onPointerUp = (e: React.PointerEvent) => {
    const g = G.current, s = S.current, sim = s.sim;
    if (!g.pts.has(e.pointerId)) return;
    g.pts.delete(e.pointerId);
    if (g.mode === "pinch") {
      if (g.pts.size === 1) {
        const [rest] = [...g.pts.values()];
        g.mode = "pan"; g.lx = rest.x; g.ly = rest.y; g.lt = performance.now(); s.vel = { x: 0, y: 0 };
        return;
      }
      if (g.pts.size === 0) { g.mode = "none"; s.panning = false; s.vel = { x: 0, y: 0 }; kick(); }
      return;
    }
    if (g.pts.size > 0) return;
    const mode = g.mode;
    g.mode = "none";
    s.panning = false;
    if (mode === "pending" && e.type === "pointerup") {
      const now = performance.now();
      if (g.node === COMPANY_ID) { startEgg(); return; }
      if (g.node) {
        if (g.lastTap.id === g.node && now - g.lastTap.t < 350) { openPerson(g.node); return; }
        g.lastTap = { id: g.node, t: now };
        select(g.node);
      } else if (g.group < 0) { // empty space: a double click / double tap starts the easter egg
        if (g.lastTap.id === EMPTY && now - g.lastTap.t < 350) { g.lastTap = { id: null, t: 0 }; startEgg(); return; }
        g.lastTap = { id: EMPTY, t: now };
        setSel(null);
      } else {
        g.lastTap = { id: null, t: now };
        setSel(null);
      }
      return;
    }
    if (mode === "pan") {
      if (s.reduced || performance.now() - g.lt > 80) s.vel = { x: 0, y: 0 };
      kick();
    }
    if (mode === "group") settle(L.groups[g.group]?.ids ?? []);
    if (mode === "node") {
      const i = sim.drag;
      sim.drag = -1;
      if (i >= 0) { sim.p[i * 2] = sim.dragX; sim.p[i * 2 + 1] = sim.dragY; }
      pinNode(i);
    }
  };

  // wheel zoom (non-passive, so the page does not scroll)
  useEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if ((e.target as Element).closest?.("[data-tree-ui]")) return;
      e.preventDefault();
      const p = local(e);
      const dy = e.deltaMode === 1 ? e.deltaY * 16 : e.deltaY;
      zoomAt(Math.exp(-dy * (e.ctrlKey ? 0.01 : 0.0015)), p.x, p.y);
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [zoomAt]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setSel(null); };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // ?select=<id>: after the simulation (incl. pins) and the initial camera are in place
  const initialDone = useRef(false);
  useEffect(() => {
    if (initialDone.current || !initialSelect) return;
    const s = S.current;
    if (!s.inited || !s.sim.idx.has(initialSelect)) return;
    initialDone.current = true;
    select(initialSelect);
  }, [L, initialSelect, select]);

  const centerMe = () => { setSel(null); if (startId) { const c = camFor(startId, Math.max(0.8, S.current.cam.k), false); if (c) animateTo(c); } };
  const fit = () => animateTo(fitCam(S.current.vh - (sel ? CARD_H : 0)));
  // keyboard: arrows pan (from the running animation's target, so held keys glide), +/- zoom, 0 home, 9 show all;
  // off during the easter egg
  useChartKeys({
    pan: (dx, dy) => { const s = S.current, c = s.anim ? s.anim.to : s.cam; animateTo({ x: c.x + dx, y: c.y + dy, k: c.k }, 220); },
    zoom: (f) => zoomBtn(f), home: () => reset(), fit, viewport: () => ({ w: S.current.vw, h: S.current.vh }),
    search: () => setSearchOpen(true), // the search field focuses itself (autoFocus)
  }, !egg);
  // double width: new layout, then show all of it
  const refit = useRef(false);
  const toggleWide = () => {
    const next = !wide;
    try { localStorage.setItem(WIDE_KEY, next ? "1" : "0"); } catch { /* storage blocked */ }
    refit.current = true;
    setWide(next);
  };
  const cycleVariant = () => {
    const next = ORG_VARIANTS[(ORG_VARIANTS.indexOf(variant) + 1) % ORG_VARIANTS.length];
    try { localStorage.setItem(VARIANT_KEY, String(next)); } catch { /* storage blocked */ }
    refit.current = true;
    setVariant(next);
  };
  const variantLabel = t("variant", { n: variant, name: t(`variant${variant}`) });
  useEffect(() => {
    if (!refit.current || !S.current.inited) return;
    refit.current = false;
    animateTo(fitCam(S.current.vh - (sel ? CARD_H : 0)));
  }, [L]); // eslint-disable-line react-hooks/exhaustive-deps
  const reset = () => {
    const s = S.current, sim = s.sim;
    setSel(null);
    sim.pins.clear();
    computeGoals(sim, L.adj);
    savePins(PIN_PREFIX, pinKey, sim.pins);
    if (s.reduced) { sim.p.set(sim.goal); sim.v.fill(0); applyNodes(); } else wake();
    const c = startId ? camFor(startId, homeK(), false, true) : null;
    if (c) animateTo(c, 560);
  };

  const selP = sel ? byId.get(sel) : null;
  const selManager = selP?.managerId ? byId.get(selP.managerId) : null;
  const selReports = sel ? L.reports.get(sel)?.length ?? 0 : 0;
  const sorted = useMemo(() => [...people].sort((a, b) => a.name.localeCompare(b.name)), [people]);
  const dimmed = !!sel;

  return (
    <Stack sx={fill ? { flex: 1, minHeight: 0 } : undefined}>
      {egg && <OrgEasterEgg bodies={egg.bodies} graph={egg.graph} boxes={eggBoxes} songAt={songAtRef.current} onPhase={setEggPhase} onDone={eggDone} audio={audioRef.current} />}
      {eggIntro && <Box aria-hidden sx={{ position: "fixed", inset: 0, zIndex: 1490, pointerEvents: "none",
        background: "radial-gradient(ellipse at center, transparent 45%, rgba(0,0,0,.45) 100%)",
        animation: `tgEggVignette ${INTRO_PULL_MS + INTRO_ZOOM_MS}ms ease-in-out forwards`,
        "@keyframes tgEggVignette": { "0%": { opacity: 0 }, "45%": { opacity: 1 }, "100%": { opacity: 0 } } }} />}
      <Box ref={boxRef} data-testid="org-chart" data-selected={sel ?? ""} data-moving="false" data-egg={eggPhase ?? ""}
        onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={onPointerUp} onPointerCancel={onPointerUp}
        sx={{
          position: "relative", overflow: "hidden", touchAction: "none",
          ...(fill ? { flex: 1, minHeight: 0, borderTop: 1, borderColor: "divider" }
            : { height: "calc(100dvh - 270px)", minHeight: 360, border: 1, borderColor: "divider", borderRadius: 3 }),
          userSelect: "none", WebkitUserSelect: "none", cursor: "grab", "&:active": { cursor: "grabbing" },
          bgcolor: "background.paper",
          backgroundImage: "radial-gradient(circle, color-mix(in srgb, var(--mui-palette-text-primary) 9%, transparent) 1px, transparent 1.2px)",
          backgroundSize: "22px 22px",
          "& .tg-node": { transition: "opacity .35s ease" },
          // easter egg: avatars live in the egg overlay; lines and boxes burst, labels and the toolbar go away
          "&[data-egg='explode'] .tg-node, &[data-egg='play'] .tg-node, &[data-egg='exit'] .tg-node": { opacity: "0 !important" },
          "&[data-egg='play'] svg": { visibility: "hidden" }, // covered by the egg's backdrop: nothing to composite
          // from the start of the egg its canvas draws (and burns) lines and boxes: the chart's own ones go at once
          "&[data-egg='grow'] [data-testid='org-edges'], &[data-egg='grow'] [data-testid='org-groups'], &[data-egg='grow'] [data-testid='org-group-labels']": { opacity: "0 !important", transition: "none !important" },
          "& [data-testid='org-groups'] > g": { transition: "opacity .45s ease-in, transform .45s ease-in", transformBox: "fill-box", transformOrigin: "center" },
          "&[data-egg='explode'] [data-testid='org-groups'] > g, &[data-egg='play'] [data-testid='org-groups'] > g, &[data-egg='exit'] [data-testid='org-groups'] > g": { opacity: 0, transform: "scale(1.35)" },
          "& [data-testid='org-edges'], & [data-testid='org-group-labels'], & [data-org-toolbar]": { transition: "opacity .4s ease, transform .4s ease" },
          "&[data-egg='explode'] [data-testid='org-edges'], &[data-egg='play'] [data-testid='org-edges'], &[data-egg='exit'] [data-testid='org-edges'], &[data-egg='explode'] [data-testid='org-group-labels'], &[data-egg='play'] [data-testid='org-group-labels'], &[data-egg='exit'] [data-testid='org-group-labels']": { opacity: 0 },
          "&[data-egg='explode'] [data-org-toolbar], &[data-egg='play'] [data-org-toolbar], &[data-egg='exit'] [data-org-toolbar], &[data-egg='grow'] [data-org-toolbar]": { transform: "translateX(160%)", opacity: 0 },
          "& .tg-pop": { transition: "transform .35s cubic-bezier(.34,1.56,.64,1)" },
          "& .tg-halo": { animation: "tgHalo 1.8s ease-out infinite", transformOrigin: "0 0" },
          "& .tg-flow": { animation: "tgFlow 1.1s linear infinite" },
          ...skinStrokeSx(uid, R),
          "@keyframes tgHalo": { "0%": { transform: "scale(1)", opacity: 0.55 }, "100%": { transform: "scale(1.7)", opacity: 0 } },
          "@keyframes tgFlow": { to: { strokeDashoffset: 18 } },
          "@media (prefers-reduced-motion: reduce)": { "& .tg-halo, & .tg-flow": { animation: "none" }, "& .tg-pop, & .tg-node": { transition: "none" } },
        }}>
        <svg width="100%" height="100%" role="img" aria-label={t("title")} style={{ display: "block", fontFamily: "inherit", textRendering: "geometricPrecision" }}>
          <defs><clipPath id={`${uid}-clip`}><circle r={R} /></clipPath><SkinStrokeDefs uid={uid} flows={flowIdx} /></defs>
          <g ref={worldRef}>
            <g data-testid="org-groups">
              {L.groups.map((g, i) => {
                const active = !!sel && g.ids.includes(sel);
                if (g.ids.includes(COMPANY_ID)) return null; // the company node has no department box
                return (
                  <g key={i} data-testid="org-group" data-group={i} data-dept={g.dept ?? ""} data-ids={g.ids.join(",")} style={{ cursor: "move" }}
                    opacity={dimmed && !active && !(g.manager === sel) ? 0.55 : 1}>
                    <rect ref={(el) => { groupRectEls.current[i] = el; }} rx={20}
                      fill={active ? "color-mix(in srgb, var(--mui-palette-primary-main) 7%, transparent)" : "color-mix(in srgb, var(--mui-palette-text-primary) 3.5%, transparent)"}
                      stroke={active ? "color-mix(in srgb, var(--mui-palette-primary-main) 30%, transparent)" : "color-mix(in srgb, var(--mui-palette-text-primary) 9%, transparent)"} strokeWidth={1} />
                  </g>
                );
              })}
            </g>
            <g fill="none" stroke="var(--mui-palette-text-secondary)" strokeWidth={1.5} strokeLinecap="round" data-testid="org-edges">
              {L.edges.map((e, i) => (
                <path key={i} ref={(el) => { edgeEls.current[i] = el; }} data-from={e.from} data-to={e.to}
                  data-group-ids={e.group !== undefined ? L.groups[e.group]?.ids.join(",") : undefined} strokeOpacity={hi.edges[i] ? 0 : dimmed ? 0.18 : 0.45} style={{ transition: "stroke-opacity .3s" }} />
              ))}
            </g>
            <g fill="none" strokeLinecap="round">
              {L.edges.map((e, i) => (
                <path key={i} ref={(el) => { edgeHiEls.current[i] = el; }} className={hi.edges[i] === 2 ? "tg-flow" : undefined}
                  stroke={hi.edges[i] === 2 ? "var(--mui-palette-primary-main)" : "var(--mui-palette-secondary-main)"}
                  strokeWidth={hi.edges[i] === 2 ? 3.2 : 2.4} strokeOpacity={hi.edges[i] ? 0.95 : 0}
                  strokeDasharray={hi.edges[i] === 2 ? "10 8" : undefined} data-testid={hi.edges[i] === 2 ? "org-path" : hi.edges[i] === 1 ? "org-report-edge" : undefined}
                  style={hi.edges[i] === 2 ? flowGradStyle(uid, i) : undefined} />
              ))}
            </g>
            {/* department labels above the connectors, with a halo in the box colour */}
            <g data-testid="org-group-labels" style={{ pointerEvents: "none" }}>
              {L.groups.map((g, i) => {
                const active = !!sel && g.ids.includes(sel);
                if (g.ids.includes(COMPANY_ID)) return null;
                const bg = active ? "color-mix(in srgb, var(--mui-palette-primary-main) 7%, var(--mui-palette-background-paper))" : "color-mix(in srgb, var(--mui-palette-text-primary) 3.5%, var(--mui-palette-background-paper))";
                return [
                  groupDeco[i].plate && <rect key={`p${i}`} ref={(el) => { groupPlateEls.current[i] = el; }} width={groupDeco[i].w + 8} height={18} rx={4} fill={bg}
                    opacity={dimmed && !active && !(g.manager === sel) ? 0.55 : 1} />,
                  <text key={i} ref={(el) => { groupTextEls.current[i] = el; }} fontSize={LABEL_FONT} fontWeight={700} letterSpacing={LABEL_LS}
                    opacity={dimmed && !active && !(g.manager === sel) ? 0.55 : 1} fill="var(--mui-palette-text-secondary)"
                    paintOrder="stroke" strokeWidth={5} strokeLinejoin="round" data-testid="org-group-label" data-group={i}
                    stroke={bg}>
                    {groupDeco[i].text}</text>,
                ];
              })}
            </g>
            {L.nodes.map((n, i) => {
              const p = n.p;
              if (p.id === COMPANY_ID) return (
                <g key={p.id} ref={(el) => { nodeEls.current[i] = el; }} transform={`translate(${n.x},${n.y})`} className="tg-node" opacity={dimmed ? 0.6 : 1}
                  data-node-id={p.id} data-testid="org-company" style={{ cursor: "pointer", outline: "none" }} tabIndex={0} role="link" aria-label={company?.name}
                  onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); startEgg(); } }}>
                  <title>{company?.name}</title>
                  <rect x={-W / 2 + 4} y={-COMPANY_H / 2} width={W - 8} height={COMPANY_H} rx={8}
                    fill={company?.logo ? "transparent" : "var(--mui-palette-background-paper)"} stroke={company?.logo ? "none" : "var(--mui-palette-divider)"} strokeWidth={1.5} />
                  {company?.logo ? (<>
                    <image href={company.logo.light} className="gw-logo-light-only" x={-W / 2 + 6} y={-COMPANY_H / 2 + 4} width={W - 12} height={COMPANY_H - 8} preserveAspectRatio="xMidYMid meet" />
                    <image href={company.logo.dark} className="gw-logo-dark-only" x={-W / 2 + 6} y={-COMPANY_H / 2 + 4} width={W - 12} height={COMPANY_H - 8} preserveAspectRatio="xMidYMid meet" />
                  </>) : (
                    <text y={5} textAnchor="middle" fontSize={13} fontWeight={800} fill="var(--mui-palette-text-primary)">
                      {fitText(company?.name ?? "", W - 20, (x) => textWidth(x, family, 800, 13, 0))}</text>
                  )}
                </g>
              );
              const isSel = p.id === sel, isMe = p.id === me;
              const onChain = hi.chain.has(p.id), isReport = hi.direct.has(p.id);
              const ring = isSel || onChain ? "var(--mui-palette-primary-main)" : isReport ? "var(--mui-palette-secondary-main)" : isMe ? "var(--mui-palette-primary-main)" : "var(--mui-palette-divider)";
              const opacity = !dimmed || isSel || onChain || isReport ? 1 : 0.38;
              const txt = nodeText.get(p.id) ?? { name: { lines: [p.name], size: NAME_FONT }, title: p.title ? { lines: [p.title], size: TITLE_FONT } : null };
              return (
                <g key={p.id} ref={(el) => { nodeEls.current[i] = el; }} transform={`translate(${n.x},${n.y})`} className="tg-node" opacity={opacity}
                  data-node-id={p.id} data-testid="org-node" data-selected={isSel ? "true" : undefined}
                  data-role={isSel ? "selected" : onChain ? "chain" : isReport ? "report" : undefined}
                  style={{ cursor: "pointer", outline: "none" }} tabIndex={0} role="button" aria-label={[p.name, p.title].filter(Boolean).join(" – ")}
                  onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); if (isSel) openPerson(p.id); else select(p.id); } }}>
                  <title>{[p.name, p.title, p.departments.join(", ")].filter(Boolean).join(" – ")}</title>
                  <rect x={-W / 2 + 4} y={-R - 6} width={W - 8} height={2 * R + 72} fill="transparent" />
                  <g className="tg-pop" style={{ transform: `scale(${isSel ? 1.1 : 1})` }}>
                    {isSel && <circle className="tg-halo" r={R + 4} fill="none" stroke="var(--mui-palette-primary-main)" strokeWidth={3} />}
                    <circle r={R + 3.5} fill="var(--mui-palette-background-paper)" stroke={ring} strokeWidth={isSel || onChain || isReport || isMe ? 3 : 1.5} />
                    <circle r={R} fill="color-mix(in srgb, var(--mui-palette-primary-main) 16%, var(--mui-palette-background-paper))" />
                    {(() => { // without photo: the short code (if the tenant uses them), else the initials
                      const label = p.code || initialsOf(p.name), fs = 2 * R * avatarFontScale(label);
                      return <text y={fs * 0.36} textAnchor="middle" fontSize={fs} fontWeight={700} fill="var(--mui-palette-text-primary)">{label}</text>;
                    })()}
                    {p.photo && <image href={mediaUrl(p.photo)} x={-R} y={-R} width={R * 2} height={R * 2} clipPath={`url(#${uid}-clip)`} preserveAspectRatio="xMidYMid slice" />}
                    {isMe && (
                      <g transform={`translate(${R - 4},${-R + 2})`}>
                        <circle r={9} fill="var(--mui-palette-primary-main)" stroke="var(--mui-palette-background-paper)" strokeWidth={2} />
                        <text y={3.5} textAnchor="middle" fontSize={9} fontWeight={800} fill="var(--mui-palette-primary-contrastText)">{t("meBadge")}</text>
                      </g>
                    )}
                  </g>
                  <text y={R + 19} textAnchor="middle" fontSize={txt.name.size} fontWeight={isSel || isMe ? 800 : 650} fill="var(--mui-palette-text-primary)"
                    paintOrder="stroke" stroke="var(--mui-palette-background-paper)" strokeWidth={3} strokeLinejoin="round" data-testid="org-node-name">
                    {txt.name.lines.map((l, k) => <tspan key={k} x={0} dy={k ? NAME_LH : 0}>{l}</tspan>)}</text>
                  {txt.title && <text y={R + 19 + NAME_LH * txt.name.lines.length} textAnchor="middle" fontSize={txt.title.size} fill="var(--mui-palette-text-secondary)"
                    paintOrder="stroke" stroke="var(--mui-palette-background-paper)" strokeWidth={3} strokeLinejoin="round" data-testid="org-node-title">
                    {txt.title.lines.map((l, k) => <tspan key={k} x={0} dy={k ? TITLE_LH : 0}>{l}</tspan>)}</text>}
                </g>
              );
            })}
          </g>
        </svg>

        {/* toolbar */}
        <Stack data-tree-ui data-org-toolbar spacing={0.25} sx={{ position: "absolute", right: 8, top: 8, bgcolor: "background.paper", borderRadius: 2.5, boxShadow: 2, p: 0.25 }}>
          <Tooltip title={t("search")} placement="left"><IconButton size="small" onClick={() => setSearchOpen((o) => !o)} aria-label={t("search")} data-testid="org-search-btn"><SearchRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("centerMe")} placement="left"><IconButton size="small" onClick={centerMe} aria-label={t("centerMe")} data-testid="org-center-me"><MyLocationRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("fit")} placement="left"><IconButton size="small" onClick={fit} aria-label={t("fit")} data-testid="org-fit"><FitScreenRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={variantLabel} placement="left"><IconButton size="small" onClick={cycleVariant} aria-label={variantLabel} data-testid="org-variant" data-variant={variant}
            sx={{ width: 34, height: 34, fontSize: 15, fontWeight: 800, lineHeight: 1, color: "text.primary" }}>{variant}</IconButton></Tooltip>
          <Tooltip title={t("doubleWidth")} placement="left"><IconButton size="small" onClick={toggleWide} aria-label={t("doubleWidth")} aria-pressed={wide}
            color={wide ? "primary" : "default"} data-testid="org-wide" data-active={wide ? "true" : "false"}><WidthWideRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("reset")} placement="left"><IconButton size="small" onClick={reset} aria-label={t("reset")} data-testid="org-reset"><HomeRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("zoomIn")} placement="left"><IconButton size="small" onClick={() => zoomBtn(1.3)} aria-label={t("zoomIn")}><ZoomInRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("zoomOut")} placement="left"><IconButton size="small" onClick={() => zoomBtn(1 / 1.3)} aria-label={t("zoomOut")}><ZoomOutRoundedIcon fontSize="small" /></IconButton></Tooltip>
        </Stack>

        {searchOpen && (
          <Paper data-tree-ui elevation={4} sx={{ position: "absolute", left: 8, top: 8, right: 56, maxWidth: 420, borderRadius: 2.5 }}>
            <Autocomplete size="small" openOnFocus autoHighlight options={sorted} getOptionLabel={(o) => o.name}
              filterOptions={(opts, st) => { const q = st.inputValue.trim().toLowerCase(); return q ? opts.filter((o) => [o.name, o.title, ...o.departments].some((x) => x?.toLowerCase().includes(q))).slice(0, 50) : opts.slice(0, 50); }}
              onChange={(_, v) => { if (v) { select(v.id); setSearchOpen(false); } }}
              renderOption={({ key, ...props }, o) => (
                <Box component="li" key={key} {...props} sx={{ display: "flex", gap: 1, alignItems: "center" }}>
                  <PersonAvatar name={o.name} photo={o.photo} code={o.code} size={28} />
                  <Box sx={{ minWidth: 0 }}>
                    <Typography variant="body2" noWrap>{o.name}</Typography>
                    <Typography variant="caption" color="text.secondary" noWrap component="div">{[o.title, o.departments.join(", ")].filter(Boolean).join(" · ")}</Typography>
                  </Box>
                </Box>
              )}
              renderInput={(p) => <TextField {...p} autoFocus placeholder={t("search")} slotProps={{ htmlInput: { ...p.inputProps, "data-testid": "org-search" } }} />} />
          </Paper>
        )}

        {/* selection card */}
        <Paper data-tree-ui elevation={8} data-testid="org-card" aria-hidden={!selP}
          sx={{ position: "absolute", left: 8, right: 8, bottom: 8, mx: "auto", maxWidth: 480, borderRadius: 3, p: 1.5,
            transform: selP ? "translateY(0)" : "translateY(calc(100% + 16px))", opacity: selP ? 1 : 0,
            transition: "transform .35s cubic-bezier(.2,.9,.3,1.15), opacity .25s", pointerEvents: selP ? "auto" : "none",
            "@media (prefers-reduced-motion: reduce)": { transition: "none" } }}>
          {selP && (
            <Stack direction="row" spacing={1.5} sx={{ alignItems: "center" }}>
              <PersonAvatar name={selP.name} photo={selP.photo} code={selP.code} size={56} sx={{ border: 3, borderColor: "primary.main" }} />
              <Box sx={{ flex: 1, minWidth: 0 }}>
                <Typography variant="subtitle1" sx={{ fontWeight: 800, lineHeight: 1.25 }} noWrap data-testid="org-card-name">{selP.name}</Typography>
                {selP.title && <Typography variant="body2" color="text.secondary" noWrap>{selP.title}</Typography>}
                <Typography variant="caption" color="text.secondary" component="div" noWrap>
                  {selP.departments.length > 0 && <span data-testid="org-card-dept">{selP.departments.join(", ")}</span>}
                  {selP.departments.length > 0 && selReports > 0 && " · "}{selReports > 0 && t("reports", { count: selReports })}
                </Typography>
                <Typography variant="caption" color="text.secondary" component="div" noWrap>{selManager ? t("reportsTo", { name: selManager.name }) : t("top")}</Typography>
              </Box>
              <Stack spacing={0.5} sx={{ alignItems: "flex-end" }}>
                <IconButton size="small" onClick={() => setSel(null)} aria-label={t("close")} sx={{ mt: -0.5, mr: -0.5 }}><CloseRoundedIcon fontSize="small" /></IconButton>
                <Button size="small" variant="contained" endIcon={<ChevronRightRoundedIcon />} onClick={() => openPerson(selP.id)}
                  data-testid="org-card-open" sx={{ whiteSpace: "nowrap" }}>{t("open")}</Button>
              </Stack>
            </Stack>
          )}
        </Paper>
      </Box>
    </Stack>
  );
}
