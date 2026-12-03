// Org chart layout (pure, no React): three variants, all aimed at a target aspect ratio (opts.aspect, e.g. the
// screen's w/h) – the parameters are chosen so that the whole chart fits such a viewport at the largest possible zoom.
// Common to all: the reports of a manager are clustered by (primary) department, every cluster gets a subtle labelled
// box around the reports' own nodes; people without a manager and without reports are grouped by department into grids
// below the trees; nodes and boxes never overlap.
//
// Variant 1 "bands" (default): reporting levels as rows, multiple top people side by side.
// - Within a cluster, people with reports come first (each with its subtree width), people without reports follow.
//   Large teams (> 6 reports) put the people of one department into a compact grid (2–6 columns) with tighter rows and
//   a single connector to the box instead of one line per person. Managers with a wide team get a box of their own.
// - Every row of clusters is capped at a width limit. A manager whose clusters don't fit wraps them into several bands
//   stacked below him; the connectors to the lower bands run down a trunk in a reserved margin left of the bands and
//   turn in above their band. Grids get fewer columns when the limit is narrow; top-level trees flow in bands too.
// Variant 2 "stacked": like 1, but people without reports are stacked vertically in columns under their manager
//   (classic "vertical" org chart children: a spine down the left of every column with an elbow into each person), so
//   the tree gets narrow and tall; the column height is part of the aspect search.
// Variant 3 "packed": every manager is a cell (him + his reports without reports, in department boxes below him); the
//   cells are packed in tree order into a grid of equally wide columns with gutters between them. Connectors between
//   managers are orthogonal: out of the manager's left side into the gutter, along the gutter, along the channel above
//   the report's row and down into the report – so a manager may sit below or beside others, not on his level row.
import type { ChartPerson } from "@/lib/orgChartApi";

export const W = 120;        // node slot width (text up to W − 8 wide, see the view)
export const GAP = 14;       // gap between slots
export const BOX_X = 10;     // box edge beyond the outermost slots (padding between the texts and the border)
export const GROUP_GAP = 30 + 2 * BOX_X; // gap between department clusters (room for the box borders)
export const GRID_ROW = 150; // row height inside a grid (name and title up to 2 lines each)
export const R = 26;         // avatar radius
export const PAD = 48;
export const BOX_TOP = R + 30;    // box edge above the node centre (label room)
export const BOX_BOTTOM = R + 72; // box edge below the node centre (name + title, up to 2 lines each)
export const ROW = BOX_TOP + BOX_BOTTOM + 60; // level height (also the distance between stacked bands)
export const TRUNK = 48;          // margin left of wrapped bands for the trunk connector
const STACK_ROW = 140;            // pitch inside a stacked column (variant 2; > the drag simulation's collision box)
const SEG_PITCH = BOX_TOP + BOX_BOTTOM + 8; // node distance across two department boxes in a stacked column
const SPINE = 2 * BOX_X + 16;     // margin left of a stacked column for its spine
const GUTTER = 2 * BOX_X + 44;    // gutter between the cells of variant 3
const V3_TOP = 64;                // room for the channel above the first row of cells (variant 3)
const LANE = 7;                   // offset between connector lanes in a gutter/channel (variant 3)
const TOP_Y = PAD + BOX_TOP;
const MAX_COLS = 6;
const BUS = 86;                   // connector bus above a band: band row y − BUS (in the gap between the boxes)

export type OrgVariant = 1 | 2 | 3;
export const ORG_VARIANTS: OrgVariant[] = [1, 2, 3];
export interface OrgNode { p: ChartPerson; x: number; y: number }
/** A department cluster: the reports of one manager (null = top level) in one department. */
export interface OrgGroup { dept: string | null; manager: string | null; ids: string[]; grid: boolean }
/** Waypoint of a routed connector; x and y each relative to the source ("a") or the target ("b") position, so the
 *  route follows drags. */
export interface Wp { x: number; xr: "a" | "b"; y: number; yr: "a" | "b" }
/** A connector: manager → person, or manager → grid cluster (group index). Without route: a smooth S-curve from below
 *  the manager to the top of the report. route: orthogonal line with rounded corners through the waypoints; start/end:
 *  where it leaves the manager / enters the report (default bottom/top). */
export interface OrgEdge { from: string; to?: string; group?: number; route?: Wp[]; start?: "bottom" | "left"; end?: "top" | "left" }
export interface OrgLayoutOpts { /** target width/height ratio of the whole chart (default 16:9) */ aspect?: number; variant?: OrgVariant }

type Item = { kind: "tree"; id: string; w: number; h: number }
  | { kind: "grid"; ids: string[]; cols: number; w: number; h: number }
  | { kind: "stack"; cols: Seg[][]; w: number; h: number };
/** Part of a stacked column: consecutive people of one department (one box). */
interface Seg { dept: string | null; ids: string[] }
/** One department box: items in one row. h = depth of the deepest node below the row. */
interface Unit { dept: string | null; items: Item[]; w: number; h: number }
interface Band { units: Unit[]; w: number; h: number }
/** Children of a manager: bands stacked below each other; trunk = reserved left margin (0 = a single band). */
interface Plan { bands: Band[]; trunk: number; w: number; h: number }

const byName = (a: ChartPerson, b: ChartPerson) => a.name.localeCompare(b.name);
const gridCols = (n: number) => (n <= 3 ? n : Math.min(MAX_COLS, Math.max(2, Math.ceil(Math.sqrt(n)))));
const gridW = (cols: number) => cols * W + (cols - 1) * GAP;
const rowW = (ws: number[], gap: number) => ws.reduce((s, w) => s + w, 0) + gap * Math.max(0, ws.length - 1);
/** Gap between two items of a box: subtrees keep the cluster gap (the boxes of their reports reach beyond the slots). */
const itemGap = (a: Item, b: Item) => (a.kind === "tree" || b.kind === "tree" ? GROUP_GAP : GAP);
const itemsW = (items: Item[]) => items.reduce((s, it, i) => s + it.w + (i ? itemGap(items[i - 1], it) : 0), 0);
const mkUnit = (dept: string | null, items: Item[]): Unit => ({ dept, items, w: itemsW(items), h: Math.max(0, ...items.map((i) => i.h)) });
const gridItem = (ids: string[], cols: number): Item => ({ kind: "grid", ids, cols, w: gridW(cols), h: (Math.ceil(ids.length / cols) - 1) * GRID_ROW });
const segH = (col: Seg[]) => col.reduce((s, g) => s + (g.ids.length - 1) * STACK_ROW, 0) + SEG_PITCH * (col.length - 1);
/** Stacked columns (variant 2): the departments one below the other, filled into cols columns of balanced height. */
const stackItem = (depts: [string | null, string[]][], cols: number): Item => {
  const total = depts.reduce((s, [, ids]) => s + ids.length, 0);
  const per = Math.ceil(total / cols);
  const out: Seg[][] = [[]];
  let n = 0;
  for (const [dept, ids] of depts) for (const id of ids) {
    if (n === per) { out.push([]); n = 0; }
    const col = out[out.length - 1];
    const last = col[col.length - 1];
    if (last && last.dept === dept) last.ids.push(id); else col.push({ dept, ids: [id] });
    n++;
  }
  return { kind: "stack", cols: out, w: out.length * (W + SPINE) + (out.length - 1) * GAP, h: Math.max(...out.map(segH)) };
};
const wp = (x: number, xr: "a" | "b", y: number, yr: "a" | "b"): Wp => ({ x, xr, y, yr });

/** First-fit packing of units into bands of at most cap width (order kept within a band). */
function pack(units: Unit[], cap: number): Band[] {
  const bands: Band[] = [];
  for (const u of units) {
    // a unit wider than the cap with several items is split into several boxes of the same department
    const parts: Unit[] = [];
    if (u.w > cap && u.items.length > 1) {
      let cur: Item[] = [];
      for (const it of u.items) {
        if (cur.length && itemsW([...cur, it]) > cap) { parts.push(mkUnit(u.dept, cur)); cur = []; }
        cur.push(it);
      }
      if (cur.length) parts.push(mkUnit(u.dept, cur));
    } else parts.push(u);
    for (const p of parts) {
      const b = bands.find((x) => x.w + GROUP_GAP + p.w <= cap);
      if (b) { b.units.push(p); b.w += GROUP_GAP + p.w; b.h = Math.max(b.h, p.h); } else bands.push({ units: [p], w: p.w, h: p.h });
    }
  }
  return bands;
}
const bandsH = (bands: Band[]) => bands.reduce((s, b) => s + b.h, 0) + ROW * Math.max(0, bands.length - 1);

export function orgLayout(people: ChartPerson[], opts: OrgLayoutOpts = {}) {
  const aspect = opts.aspect && Number.isFinite(opts.aspect) && opts.aspect > 0 ? opts.aspect : 16 / 9;
  const variant: OrgVariant = opts.variant === 2 || opts.variant === 3 ? opts.variant : 1;
  const byId = new Map(people.map((p) => [p.id, p]));
  const reports = new Map<string, ChartPerson[]>();
  const roots: ChartPerson[] = [];
  for (const p of people) {
    if (p.managerId && byId.has(p.managerId)) reports.set(p.managerId, [...(reports.get(p.managerId) ?? []), p]);
    else roots.push(p);
  }
  const hasReports = (id: string) => (reports.get(id)?.length ?? 0) > 0;
  const clusters = (list: ChartPerson[]) => {
    const m = new Map<string | null, ChartPerson[]>();
    for (const p of list) { const d = p.department ?? null; m.set(d, [...(m.get(d) ?? []), p]); }
    // larger clusters first, then by name; people without department last
    return [...m].sort(([da, a], [db, b]) => (da === null ? 1 : 0) - (db === null ? 1 : 0) || b.length - a.length || (da ?? "").localeCompare(db ?? ""));
  };
  const treeRoots = roots.filter((p) => hasReports(p.id));
  const loose = clusters(roots.filter((p) => !hasReports(p.id))).map(([d, m]) => [d, [...m].sort(byName)] as const);
  const score = (a: { w: number; h: number }) => Math.max(a.w / aspect, a.h);

  // ---- measure: subtree sizes + the band plan of every manager for a given width cap ----
  // stack: max people per stacked column (0 = grids, variant 1); cells: plans only hold the reports without reports
  const arrange = (cap: number, local: number, stack: number, cells = false) => {
    const size = new Map<string, { w: number; h: number }>();
    const plans = new Map<string, Plan>();
    const fitCols = Math.max(1, Math.floor((cap + GAP) / (W + GAP)));
    const fitStacks = Math.max(1, Math.floor((cap + GAP) / (W + SPINE + GAP)));
    const measure = (id: string): { w: number; h: number } => {
      const known = size.get(id);
      if (known) return known;
      size.set(id, { w: W, h: 0 }); // guard (the server already cuts cycles)
      const kids = (reports.get(id) ?? []).filter((k) => !cells || !hasReports(k.id));
      let res = { w: W, h: 0 };
      if (kids.length) {
        const pl = plan(kids);
        plans.set(id, pl);
        res = { w: Math.max(W, pl.w), h: ROW + pl.h };
      }
      size.set(id, res);
      return res;
    };
    const plan = (kids: ChartPerson[]): Plan => {
      const wide = kids.length > 6;
      const units = clusters(kids).flatMap(([dept, members]) => {
        const own: Unit[] = [], narrow: Item[] = []; // managers with a wide team get a box of their own
        for (const p of members.filter((x) => hasReports(x.id)).sort(byName)) {
          const s = measure(p.id);
          const it: Item = { kind: "tree", id: p.id, w: s.w, h: s.h };
          if (it.w > W * 1.5) own.push(mkUnit(dept, [it])); else narrow.push(it);
        }
        if (stack > 0) return [...own, ...(narrow.length ? [mkUnit(dept, narrow)] : [])]; // leaves: stacked below
        const leaves = members.filter((x) => !hasReports(x.id)).sort(byName).map((x) => x.id);
        const grid = !leaves.length ? null : gridItem(leaves, Math.min(wide ? gridCols(leaves.length) : leaves.length, fitCols));
        // a multi-row grid would reach down into the subtrees of its neighbours in the same box → separate boxes
        const rest = grid && grid.h > 0 && narrow.length ? [mkUnit(dept, narrow), mkUnit(dept, [grid])]
          : narrow.length || grid ? [mkUnit(dept, [...narrow, ...(grid ? [grid] : [])])] : [];
        return [...own, ...rest];
      });
      if (stack > 0) { // variant 2: all people without reports in stacked columns (departments one below the other)
        const depts = clusters(kids.filter((x) => !hasReports(x.id))).map(([d, m]) => [d, [...m].sort(byName).map((x) => x.id)] as [string | null, string[]]);
        const n = depts.reduce((s2, [, ids]) => s2 + ids.length, 0);
        if (n) units.push(mkUnit(null, [stackItem(depts, Math.min(fitStacks, Math.ceil(n / stack)))]));
      }
      const single = rowW(units.map((u) => u.w), GROUP_GAP);
      const oneBand: Plan = { bands: [{ units, w: single, h: Math.max(0, ...units.map((u) => u.h)) }], trunk: 0, w: single, h: Math.max(0, ...units.map((u) => u.h)) };
      if (units.length < 2) return oneBand;
      const sorted = [...units].sort((a, b) => b.h - a.h); // tall units first: the bands below get shallower
      const packed = (c: number): Plan => {
        const bands = pack(sorted, Math.max(W, c - TRUNK));
        if (bands.length === 1) return { bands, trunk: 0, w: bands[0].w, h: bands[0].h };
        return { bands, trunk: TRUNK, w: TRUNK + Math.max(...bands.map((b) => b.w)), h: bandsH(bands) };
      };
      let best = single <= cap ? oneBand : packed(cap);
      if (local < Infinity) { // also wrap below the cap when that brings this subtree closer to the local aspect
        const sc = (p: Plan) => Math.max(Math.max(W, p.w) / local, ROW + p.h);
        const maxU = Math.max(...units.map((u) => u.w));
        let bs = sc(best);
        for (let k = 2; k <= units.length; k++) {
          const c = Math.min(cap, single / k + TRUNK + GROUP_GAP);
          if (c < maxU + TRUNK) break;
          const p = packed(c), s2 = sc(p);
          if (s2 < bs * 0.995) { best = p; bs = s2; }
        }
      }
      return best;
    };

    for (const p of cells ? people.filter((x) => hasReports(x.id)) : treeRoots) measure(p.id);
    const topUnits = clusters(treeRoots).flatMap(([dept, members]) => [...members]
      .sort((a, b) => (size.get(b.id)!.w - size.get(a.id)!.w) || byName(a, b))
      .map((p) => mkUnit(dept, [{ kind: "tree", id: p.id, w: size.get(p.id)!.w, h: size.get(p.id)!.h }])));
    const looseUnits = loose.map(([dept, members]) => mkUnit(dept, [gridItem(members.map((x) => x.id), Math.min(gridCols(members.length), fitCols))]));
    const top = pack(topUnits, cap), low = pack(looseUnits, cap);
    const all = [...top, ...low];
    const w = PAD * 2 + Math.max(0, ...all.map((b) => b.w));
    const h = TOP_Y + bandsH(all) + BOX_BOTTOM + PAD;
    return { plans, size, top, low, w, h, fitCols };
  };

  // ---- place (shared) ----
  const nodes: OrgNode[] = [];
  const groups: OrgGroup[] = [];
  const edges: OrgEdge[] = [];
  let maxY = TOP_Y, right = PAD;
  const put = (p: ChartPerson, x: number, y: number) => { nodes.push({ p, x, y }); maxY = Math.max(maxY, y); right = Math.max(right, x + W / 2); };
  let plans = new Map<string, Plan>();
  /** Bands below each other from y; manager: connectors (bands after the first via the trunk at manager.x + trunk). */
  const placeBands = (bands: Band[], left: number, y: number, manager: string | null, trunk: number | null) => {
    bands.forEach((band, bi) => {
      const via = manager !== null && bi > 0 && trunk !== null;
      // route prefix to the bus above this band: down from the manager, sideways to the trunk, down the trunk
      const lead = (busRel: number): Wp[] => via
        ? [wp(0, "a", BOX_BOTTOM + 28, "a"), wp(trunk!, "a", BOX_BOTTOM + 28, "a"), wp(trunk!, "a", busRel, "b")]
        : [wp(0, "a", busRel, "b")];
      let cursor = left;
      for (const u of band.units) {
        const gi = groups.length;
        const group: OrgGroup = { dept: u.dept, manager, ids: [], grid: false };
        if (u.items.some((it) => it.kind !== "stack")) groups.push(group); // stacked columns: one box per segment
        for (const it of u.items) {
          if (it.kind === "tree") {
            place(it.id, cursor, y, it.w);
            group.ids.push(it.id);
            if (manager) edges.push(via ? { from: manager, to: it.id, route: [...lead(-BUS), wp(0, "b", -BUS, "b")] } : { from: manager, to: it.id });
          } else if (it.kind === "grid") {
            const rows = Math.ceil(it.ids.length / it.cols);
            it.ids.forEach((id, k) => {
              put(byId.get(id)!, cursor + (k % it.cols) * (W + GAP) + W / 2, y + Math.floor(k / it.cols) * GRID_ROW);
              group.ids.push(id);
              if (manager && rows === 1) edges.push(via ? { from: manager, to: id, route: [...lead(-BUS), wp(0, "b", -BUS, "b")] } : { from: manager, to: id });
            });
            if (rows > 1) {
              group.grid = true;
              // group target: box top + R + 4 (see the view), i.e. 26 px above a member row → bus relative to it
              if (manager) edges.push(via ? { from: manager, group: gi, route: [...lead(26 - BUS), wp(0, "b", 26 - BUS, "b")] } : { from: manager, group: gi });
            }
          } else {
            // stacked columns: bus above the band, spine down the left of each column, elbow into the person's left side
            it.cols.forEach((col, c) => {
              let ny = y;
              for (const seg of col) {
                const g: OrgGroup = { dept: seg.dept, manager, ids: [], grid: false };
                groups.push(g);
                for (const id of seg.ids) {
                  put(byId.get(id)!, cursor + c * (W + SPINE + GAP) + SPINE + W / 2, ny);
                  g.ids.push(id);
                  if (manager) {
                    const sx = -(W / 2 + SPINE / 2), bus = y - BUS - ny;
                    edges.push({ from: manager, to: id, end: "left", route: [...lead(bus), wp(sx, "b", bus, "b"), wp(sx, "b", 0, "b")] });
                  }
                  ny += STACK_ROW;
                }
                ny += SEG_PITCH - STACK_ROW;
              }
            });
          }
          const next = u.items[u.items.indexOf(it) + 1];
          cursor += it.w + (next ? itemGap(it, next) : GROUP_GAP);
        }
      }
      y += band.h + ROW;
    });
  };
  function place(id: string, left: number, y: number, w: number) {
    const x = left + w / 2;
    put(byId.get(id)!, x, y);
    const pl = plans.get(id);
    if (!pl) return;
    const area = left + (w - pl.w) / 2 + pl.trunk;
    placeBands(pl.bands, area, y + ROW, id, pl.trunk ? area - pl.trunk / 2 - x : null);
  }

  if (variant !== 3) {
    // ---- choose the cap (and local aspect / column height): the chart should fit the viewport at the largest zoom ----
    // local: target aspect of every subtree (wraps teams that are wide compared to their depth); Infinity = only the cap
    let best = arrange(Infinity, Infinity, variant === 2 ? 6 : 0);
    let bestScore = score(best);
    for (const stack of variant === 2 ? [4, 6, 9] : [0]) {
      for (const local of [Infinity, aspect * 4, aspect * 2, aspect]) {
        const full = arrange(Infinity, local, stack);
        for (let cap = full.w; cap >= 3 * (W + GAP); cap /= 1.08) {
          const a = cap === full.w ? full : arrange(cap, local, stack), sc = score(a);
          if (sc < bestScore * 0.995) { best = a; bestScore = sc; }
        }
      }
    }
    plans = best.plans;
    // top people with reports (their trees, clustered by department), then loose people in grids below
    placeBands(best.top, PAD, TOP_Y, null, null);
    if (best.low.length) placeBands(best.low, PAD, best.top.length ? maxY + ROW : TOP_Y, null, null);
  } else {
    // ---- variant 3: cells (manager + his reports without reports) in tree order, packed into a grid of equally wide
    // columns; a cell may span several columns when its team is large (keeps rows shallow) ----
    type Cell = { id: string | null; dept: string | null; ids: string[]; span: number; w: number; h: number };
    const order: string[] = [];
    const seen = new Set<string>();
    const visit = (p: ChartPerson) => {
      if (seen.has(p.id)) return;
      seen.add(p.id); order.push(p.id);
      for (const [, members] of clusters((reports.get(p.id) ?? []).filter((k) => hasReports(k.id)))) for (const k of [...members].sort(byName)) visit(k);
    };
    for (const [, members] of clusters(treeRoots)) for (const p of [...members].sort(byName)) visit(p);
    const MAX_SPAN = 3;
    const spanW = (k: number, span: number) => span * gridW(k) + (span - 1) * GUTTER;
    // per column width k (slots) and span: the cell plans of all managers
    const byK = new Map<number, ReturnType<typeof arrange>[]>();
    const arrK = (k: number) => {
      let list = byK.get(k);
      if (!list) { list = [1, 2, 3].map((sp) => arrange(spanW(k, sp), Infinity, 0, true)); byK.set(k, list); }
      return list;
    };
    const cellsFor = (k: number, maxH: number) => {
      const list = arrK(k);
      const cells: Cell[] = order.map((id) => {
        let span = 1;
        while (span < MAX_SPAN && list[span - 1].size.get(id)!.h > maxH) span++;
        const a = list[span - 1], pl = a.plans.get(id);
        const w = Math.max(W, pl ? pl.w : W);
        while (span < MAX_SPAN && spanW(k, span) < w) span++;
        return { id, dept: null, ids: [], span, w, h: a.size.get(id)!.h };
      });
      for (const [dept, members] of loose) {
        const g = gridItem(members.map((x) => x.id), Math.min(gridCols(members.length), k));
        cells.push({ id: null, dept, ids: members.map((x) => x.id), span: 1, w: g.w, h: g.h });
      }
      return cells;
    };
    const ROWGAP = ROW + 24; // channel between cell rows: room for a few lanes
    /** Row-major placement: cells keep their order, a cell that doesn't fit the rest of the row starts a new one. */
    const rowsOf = (cells: Cell[], cols: number) => {
      const rows: { cells: { c: Cell; col: number }[]; h: number }[] = [];
      let used = cols;
      // a single top person (e.g. the company as virtual root) gets the first row alone, centred
      const solo = treeRoots.length === 1 && cells.length > 1 && cells[0].id === treeRoots[0].id;
      if (solo) { const span = Math.min(cells[0].span, cols); rows.push({ cells: [{ c: cells[0], col: Math.floor((cols - span) / 2) }], h: cells[0].h }); }
      for (const c of solo ? cells.slice(1) : cells) {
        const span = Math.min(c.span, cols);
        if (used + span > cols) { rows.push({ cells: [], h: 0 }); used = 0; }
        const row = rows[rows.length - 1];
        row.cells.push({ c, col: used }); row.h = Math.max(row.h, c.h);
        used += span;
      }
      return rows;
    };
    const dims = (k: number, cells: Cell[], cols: number) => {
      const rows = rowsOf(cells, cols);
      const h = rows.reduce((s2, r) => s2 + r.h, 0) + ROWGAP * Math.max(0, rows.length - 1);
      const usedCols = Math.max(...rows.map((r) => r.cells.reduce((s2, x) => s2 + Math.min(x.c.span, cols), 0)));
      return { w: PAD * 2 + GUTTER + usedCols * (gridW(k) + GUTTER) - GUTTER, h: TOP_Y + V3_TOP + h + BOX_BOTTOM + PAD };
    };
    let best: { k: number; maxH: number; cols: number; sc: number } | null = null;
    for (let k = 2; k <= 6; k++) for (const maxH of [Infinity, ROW + 2 * GRID_ROW, ROW + GRID_ROW]) {
      const cells = cellsFor(k, maxH);
      const minCols = Math.max(1, ...cells.map((c) => c.span));
      const maxCols = Math.max(minCols, cells.reduce((s2, c) => s2 + c.span, 0));
      for (let cols = minCols; cols <= maxCols; cols++) {
        const sc = score(dims(k, cells, cols));
        if (!best || sc < best.sc * 0.995) best = { k, maxH, cols, sc };
      }
    }
    if (best) {
      const { k, cols } = best;
      const cells = cellsFor(k, best.maxH);
      const list = arrK(k);
      const colW = gridW(k);
      const rows = rowsOf(cells, cols);
      const gutterX = (b: number) => PAD + GUTTER / 2 + b * (colW + GUTTER); // gutter left of column b
      const where = new Map<string, { row: number; col: number; x: number }>();
      // blocked[row][b]: a cell of that row spans across the gutter left of column b
      const blocked = rows.map((r) => {
        const bl = new Array<boolean>(cols + 1).fill(false);
        for (const { c, col } of r.cells) for (let b = col + 1; b < col + Math.min(c.span, cols); b++) bl[b] = true;
        return bl;
      });
      let top = TOP_Y + V3_TOP;
      rows.forEach((r, ri) => {
        for (const { c, col } of r.cells) {
          const left = PAD + GUTTER + col * (colW + GUTTER);
          const w = spanW(k, Math.min(c.span, cols));
          if (c.id) {
            const p = byId.get(c.id)!;
            groups.push({ dept: p.department ?? null, manager: p.managerId && byId.has(p.managerId) ? p.managerId : null, ids: [c.id], grid: false });
            plans = list[c.span - 1].plans;
            place(c.id, left, top, w);
            where.set(c.id, { row: ri, col, x: left + w / 2 });
          } else {
            const g = gridItem(c.ids, Math.min(gridCols(c.ids.length), k));
            placeBands([{ units: [mkUnit(c.dept, [g])], w: g.w, h: g.h }], left + (colW - g.w) / 2, top, null, null);
          }
        }
        top += r.h + ROWGAP;
      });
      // connectors between managers: left side → gutter → (channel, other gutter) → channel above the report's row → down
      const lanes = new Map<string, number>(); // manager → lane offset (keeps the lines of different managers apart)
      for (const id of order) {
        const mid = byId.get(id)!.managerId;
        const m = mid ? where.get(mid) : undefined, t = where.get(id);
        if (!mid || !m || !t) continue;
        if (!lanes.has(mid)) lanes.set(mid, ((lanes.size % 3) - 1) * LANE);
        const lane = lanes.get(mid)!;
        const ch = -BUS - 20 + lane; // channel above a row, relative to a manager node in that row
        const free = (b: number, from: number) => { for (let ri = from; ri < t.row; ri++) if (blocked[ri][b]) return false; return true; };
        const own = gutterX(m.col) + lane - m.x;
        let route: Wp[];
        if (free(m.col, m.row + 1)) route = [wp(own, "a", 0, "a"), wp(own, "a", ch, "b"), wp(0, "b", ch, "b")];
        else {
          // the own gutter is blocked further down: up into the channel above the manager's row, over to a free gutter
          let b = 0;
          for (let d = 1; d <= cols; d++) {
            if (m.col - d >= 0 && free(m.col - d, m.row)) { b = m.col - d; break; }
            if (m.col + d <= cols && free(m.col + d, m.row)) { b = m.col + d; break; }
          }
          const gx = gutterX(b) + lane - m.x;
          route = [wp(own, "a", 0, "a"), wp(own, "a", ch, "a"), wp(gx, "a", ch, "a"), wp(gx, "a", ch, "b"), wp(0, "b", ch, "b")];
        }
        edges.push({ from: mid, to: id, start: "left", route });
      }
    }
  }

  const pos = new Map(nodes.map((n) => [n.p.id, n]));
  const adj = new Map<string, string[]>();
  for (const p of people) if (p.managerId && pos.has(p.managerId) && pos.has(p.id)) {
    adj.set(p.id, [...(adj.get(p.id) ?? []), p.managerId]);
    adj.set(p.managerId, [...(adj.get(p.managerId) ?? []), p.id]);
  }
  const box = { x0: 0, y0: 0, x1: Math.max(320, right + PAD), y1: maxY + BOX_BOTTOM + PAD };
  return { nodes, pos, groups, edges, adj, reports, roots, box, variant };
}
export type OrgLayout = ReturnType<typeof orgLayout>;

/** Reporting line of id up to the top (id first). */
export function chainOf(people: Map<string, ChartPerson>, id: string): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (let cur: string | null | undefined = id; cur && !seen.has(cur) && people.has(cur); cur = people.get(cur)!.managerId) { seen.add(cur); out.push(cur); }
  return out;
}
