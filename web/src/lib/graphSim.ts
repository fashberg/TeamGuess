// Shared spring simulation for interactive person graphs (org chart; the family tree has its own copy and can adopt
// this module later). The computed layout is the rest position; dragging a node pulls its neighbours along (edge
// springs), on release the node stays pinned where dropped. Every node springs towards a goal = layout slot + a share
// of every pin's offset (½ per hop, 3 hops, vertical only 40 % so rows stay readable), and box collisions push
// overlapping nodes apart (preferably sideways). Collisions use a spatial hash, so large charts stay cheap.

export interface Sim {
  n: number; idx: Map<string, number>; ids: string[];
  rest: Float64Array; goal: Float64Array; p: Float64Array; prev: Float64Array; v: Float64Array; acc: Float64Array;
  springs: [number, number][]; pinned: Uint8Array; pins: Map<string, [number, number]>; drag: number; dragX: number; dragY: number;
  cw: number; ch: number; // collision box of a node (centred on the node position)
}

export function emptySim(cw: number, ch: number): Sim {
  return {
    n: 0, idx: new Map(), ids: [], rest: new Float64Array(0), goal: new Float64Array(0), p: new Float64Array(0), prev: new Float64Array(0),
    v: new Float64Array(0), acc: new Float64Array(0), springs: [], pinned: new Uint8Array(0), pins: new Map(), drag: -1, dragX: 0, dragY: 0, cw, ch,
  };
}

/** (Re)initialises s for nodes at rest positions; adj = undirected neighbour lists (springs + pin propagation). */
export function initSim(s: Sim, nodes: { id: string; x: number; y: number }[], adj: Map<string, string[]>, pins: Record<string, [number, number]>) {
  s.n = nodes.length;
  s.ids = nodes.map((p) => p.id);
  s.idx = new Map(s.ids.map((id, i) => [id, i]));
  s.rest = new Float64Array(nodes.flatMap((p) => [p.x, p.y]));
  s.goal = Float64Array.from(s.rest);
  s.prev = new Float64Array(s.n * 2);
  s.acc = new Float64Array(s.n * 2);
  s.v = new Float64Array(s.n * 2);
  s.pinned = new Uint8Array(s.n);
  const springs: [number, number][] = [];
  for (const [a, list] of adj) for (const b of list) if (a < b && s.idx.has(a) && s.idx.has(b)) springs.push([s.idx.get(a)!, s.idx.get(b)!]);
  s.springs = springs;
  s.drag = -1;
  s.pins = new Map(Object.entries(pins).filter(([id]) => s.idx.has(id)));
  computeGoals(s, adj);
  s.p = Float64Array.from(s.goal);
  if (s.pins.size) { // resolve overlaps of a stored arrangement before the first paint (no animation on load)
    for (let i = 0; i < 400 && simStep(s) > 0.02; i++) { /* relax */ }
    s.v.fill(0);
  }
}

/** Goals: pinned nodes sit at their pin; everyone else at the layout slot plus a share of the offset of every pin within
 *  3 hops (½ per hop, vertical only 40 %). Several pins are averaged by weight. */
export function computeGoals(s: Sim, adj: Map<string, string[]>) {
  s.goal.set(s.rest);
  s.pinned.fill(0);
  const ax = new Float64Array(s.n), ay = new Float64Array(s.n), ws = new Float64Array(s.n);
  for (const [id, [px, py]] of s.pins) {
    const ip = s.idx.get(id);
    if (ip === undefined) continue;
    s.pinned[ip] = 1;
    const dx = px - s.rest[ip * 2], dy = py - s.rest[ip * 2 + 1];
    const hop = new Map([[id, 0]]);
    const q = [id];
    while (q.length) {
      const cur = q.shift()!;
      const h = hop.get(cur)!;
      if (h >= 3) continue;
      for (const nb of adj.get(cur) ?? []) {
        if (hop.has(nb)) continue;
        hop.set(nb, h + 1); q.push(nb);
        const j = s.idx.get(nb);
        if (j === undefined) continue;
        const w = Math.pow(0.5, h + 1);
        ax[j] += w * dx; ay[j] += w * dy * 0.4; ws[j] += w;
      }
    }
  }
  for (let i = 0; i < s.n; i++) {
    if (s.pinned[i]) { const pin = s.pins.get(s.ids[i])!; s.goal[i * 2] = pin[0]; s.goal[i * 2 + 1] = pin[1]; continue; }
    if (ws[i] > 0) { const d = Math.max(1, ws[i]); s.goal[i * 2] += ax[i] / d; s.goal[i * 2 + 1] += ay[i] / d; }
  }
}

function resolvePair(s: Sim, i: number, j: number) {
  const dx = s.p[j * 2] - s.p[i * 2], dy = s.p[j * 2 + 1] - s.p[i * 2 + 1];
  const adx = Math.abs(dx), ady = Math.abs(dy);
  if (adx >= s.cw || ady >= s.ch) return;
  const fi = s.pinned[i] || i === s.drag, fj = s.pinned[j] || j === s.drag;
  if (fi && fj) return;
  const wi = fi ? 0 : fj ? 1 : 0.5, wj = 1 - wi;
  const penX = s.cw - adx, penY = s.ch - ady;
  if (penX < penY * 1.6) {
    const sx = dx !== 0 ? Math.sign(dx) : Math.sign(s.rest[j * 2] - s.rest[i * 2]) || (j > i ? 1 : -1);
    const c = penX * 0.5;
    s.p[i * 2] -= sx * c * wi; s.p[j * 2] += sx * c * wj;
  } else {
    const sy = dy !== 0 ? Math.sign(dy) : Math.sign(s.rest[j * 2 + 1] - s.rest[i * 2 + 1]) || 1;
    const c = penY * 0.5;
    s.p[i * 2 + 1] -= sy * c * wi; s.p[j * 2 + 1] += sy * c * wj;
  }
}

/** Overlap removal (position based) over a spatial hash with cells of one collision box: only nodes in neighbouring
 *  cells are compared. Pinned/dragged nodes do not move. */
export function collide(s: Sim) {
  const cells = new Map<string, number[]>();
  const key = (cx: number, cy: number) => `${cx},${cy}`;
  for (let i = 0; i < s.n; i++) {
    const k = key(Math.floor(s.p[i * 2] / s.cw), Math.floor(s.p[i * 2 + 1] / s.ch));
    const list = cells.get(k);
    if (list) list.push(i); else cells.set(k, [i]);
  }
  for (let i = 0; i < s.n; i++) {
    const cx = Math.floor(s.p[i * 2] / s.cw), cy = Math.floor(s.p[i * 2 + 1] / s.ch);
    for (let ox = -1; ox <= 1; ox++) for (let oy = -1; oy <= 1; oy++) {
      const list = cells.get(key(cx + ox, cy + oy));
      if (!list) continue;
      for (const j of list) if (j > i) resolvePair(s, i, j);
    }
  }
}

/** One 60 Hz step: goal springs + edge springs (keep neighbours' relative offsets) + damping, then collisions; the
 *  velocity is the actual displacement (so collision contacts come to rest). Returns the max speed (∞ while dragging). */
export function simStep(s: Sim) {
  const KGOAL = 0.05, KEDGE = 0.03, DAMP = 0.82;
  const a = s.acc;
  for (let i = 0; i < s.n * 2; i++) a[i] = KGOAL * (s.goal[i] - s.p[i]);
  for (const [i, j] of s.springs) for (let o = 0; o < 2; o++) {
    const d = (s.p[j * 2 + o] - s.p[i * 2 + o]) - (s.goal[j * 2 + o] - s.goal[i * 2 + o]);
    a[i * 2 + o] += KEDGE * d; a[j * 2 + o] -= KEDGE * d;
  }
  s.prev.set(s.p);
  for (let i = 0; i < s.n; i++) for (let o = 0; o < 2; o++) {
    const k = i * 2 + o;
    if (i === s.drag) { const target = o ? s.dragY : s.dragX; s.p[k] += (target - s.p[k]) * 0.6; s.v[k] = 0; continue; }
    if (s.pinned[i]) { s.p[k] = s.goal[k]; s.v[k] = 0; continue; }
    s.v[k] = (s.v[k] + a[k]) * DAMP;
    s.p[k] += s.v[k];
  }
  collide(s);
  collide(s);
  let max = 0;
  for (let i = 0; i < s.n; i++) {
    if (i === s.drag || s.pinned[i]) continue;
    for (let o = 0; o < 2; o++) { const k = i * 2 + o; s.v[k] = s.p[k] - s.prev[k]; max = Math.max(max, Math.abs(s.v[k])); }
  }
  return s.drag >= 0 ? Infinity : max;
}

// ---- pin persistence (localStorage per scope, in-memory fallback for the session) ----
const memPins = new Map<string, Record<string, [number, number]>>();

export function loadPins(prefix: string, key?: string): Record<string, [number, number]> {
  if (!key) return {};
  try {
    const raw = localStorage.getItem(prefix + key);
    if (raw) {
      const v = JSON.parse(raw) as Record<string, unknown>;
      const out: Record<string, [number, number]> = {};
      for (const [id, xy] of Object.entries(v)) if (Array.isArray(xy) && xy.length === 2 && xy.every((n) => Number.isFinite(n))) out[id] = [xy[0], xy[1]];
      return out;
    }
  } catch { /* storage unavailable or broken → session fallback */ }
  return memPins.get(prefix + key) ?? {};
}

export function savePins(prefix: string, key: string | undefined, pins: Map<string, [number, number]>) {
  if (!key) return;
  const obj = Object.fromEntries([...pins].map(([id, [x, y]]) => [id, [Math.round(x), Math.round(y)] as [number, number]]));
  memPins.set(prefix + key, obj);
  try {
    if (pins.size) localStorage.setItem(prefix + key, JSON.stringify(obj));
    else localStorage.removeItem(prefix + key);
  } catch { /* ignore */ }
}

export const prefersReducedMotion = () => typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

// ---- overlap resolution after a drop ----
/** Rect of a node around its position: l/r/t/b distances (avatar, name, title …). */
export interface NodeExtent { l: number; t: number; r: number; b: number }
/** A block that moves as a whole (department box, family cluster, couple, single person); pad: box margins beyond the
 *  members' node rects. */
export interface DropUnit { ids: number[]; pad?: NodeExtent }

type Rc = { x0: number; y0: number; x1: number; y1: number };
const hits = (a: Rc, b: Rc, gap: number) => a.x0 < b.x1 + gap && b.x0 < a.x1 + gap && a.y0 < b.y1 + gap && b.y0 < a.y1 + gap;

/** After a drop: the fixed nodes (the dropped person or box) keep their positions; every unit that now overlaps them is
 *  pushed out of the way as a whole (smallest move away from the drop, sideways preferred), cascading to whatever the
 *  pushed units then overlap. Units that overlapped each other before are left alone. pos: positions (x,y interleaved).
 *  Returns the new positions of the moved nodes (empty when nothing overlaps). Pure. */
export function resolveDrop(pos: ArrayLike<number>, ext: NodeExtent, units: DropUnit[], fixed: Set<number>, gap = 10): Map<number, [number, number]> {
  const nodeRect = (i: number): Rc => ({ x0: pos[i * 2] - ext.l, y0: pos[i * 2 + 1] - ext.t, x1: pos[i * 2] + ext.r, y1: pos[i * 2 + 1] + ext.b });
  const rectOf = (ids: number[], pad?: NodeExtent): Rc => {
    const r = { x0: Infinity, y0: Infinity, x1: -Infinity, y1: -Infinity };
    for (const i of ids) { const n = nodeRect(i); r.x0 = Math.min(r.x0, n.x0); r.y0 = Math.min(r.y0, n.y0); r.x1 = Math.max(r.x1, n.x1); r.y1 = Math.max(r.y1, n.y1); }
    if (pad) { r.x0 -= pad.l; r.y0 -= pad.t; r.x1 += pad.r; r.y1 += pad.b; }
    return r;
  };
  // settled: the dropped item (a unit entirely fixed keeps its box, single fixed members count with their node rect)
  const settled: Rc[] = [];
  const movable: { ids: number[]; r: Rc; moved: boolean }[] = [];
  for (const u of units) {
    const free = u.ids.filter((i) => !fixed.has(i));
    if (!free.length) { if (u.ids.length) settled.push(rectOf(u.ids, u.pad)); continue; }
    for (const i of u.ids) if (fixed.has(i)) settled.push(nodeRect(i));
    movable.push({ ids: free, r: rectOf(free, u.pad), moved: false });
  }
  if (!settled.length) return new Map();
  const c = settled.reduce((s, r) => ({ x: s.x + (r.x0 + r.x1) / 2 / settled.length, y: s.y + (r.y0 + r.y1) / 2 / settled.length }), { x: 0, y: 0 });
  const out = new Map<number, [number, number]>();
  for (let changed = true, rounds = 0; changed && rounds < movable.length + 1; rounds++) {
    changed = false;
    for (const m of movable) {
      if (m.moved || !settled.some((s) => hits(m.r, s, gap))) continue;
      // push away from the drop until it is clear of everything settled (each step: the cheapest way out of one rect)
      const dirX = Math.sign((m.r.x0 + m.r.x1) / 2 - c.x), dirY = Math.sign((m.r.y0 + m.r.y1) / 2 - c.y);
      let dx = 0, dy = 0;
      for (let k = 0; k < 60; k++) {
        const r = { x0: m.r.x0 + dx, y0: m.r.y0 + dy, x1: m.r.x1 + dx, y1: m.r.y1 + dy };
        const s = settled.find((x) => hits(r, x, gap));
        if (!s) break;
        const opts: [number, number, number][] = []; // [dx, dy, cost]
        if (dirX >= 0) opts.push([s.x1 + gap - r.x0, 0, 0]);
        if (dirX <= 0) opts.push([s.x0 - gap - r.x1, 0, 0]);
        if (dirY >= 0) opts.push([0, s.y1 + gap - r.y0, 0]);
        if (dirY <= 0) opts.push([0, s.y0 - gap - r.y1, 0]);
        for (const o of opts) o[2] = Math.abs(o[0]) + Math.abs(o[1]) * 1.3;
        opts.sort((a, b) => a[2] - b[2]);
        dx += opts[0][0] + Math.sign(opts[0][0]) * 0.01; dy += opts[0][1] + Math.sign(opts[0][1]) * 0.01;
      }
      m.r = { x0: m.r.x0 + dx, y0: m.r.y0 + dy, x1: m.r.x1 + dx, y1: m.r.y1 + dy };
      m.moved = true; changed = true;
      settled.push(m.r);
      for (const i of m.ids) out.set(i, [pos[i * 2] + dx, pos[i * 2 + 1] + dy]);
    }
  }
  return out;
}

/** Drop handling shared by the trees: fixed ids keep their pins, everything overlapping is pushed away and pinned at
 *  its new place (a few rounds, because pins also pull neighbours along). Updates s.pins and s.goal. */
export function settleDrop(s: Pick<Sim, "n" | "ids" | "idx" | "goal" | "pins">, recompute: () => void, ext: NodeExtent, units: (goal: Float64Array) => DropUnit[], fixedIds: string[]) {
  const fixed = new Set(fixedIds.map((id) => s.idx.get(id)).filter((i): i is number => i !== undefined));
  for (let round = 0; round < 4; round++) {
    recompute();
    const moved = resolveDrop(s.goal, ext, units(s.goal), fixed);
    if (!moved.size) return;
    for (const [i, [x, y]] of moved) s.pins.set(s.ids[i], [x, y]);
  }
  recompute();
}
