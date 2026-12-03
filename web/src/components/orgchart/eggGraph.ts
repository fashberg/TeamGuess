// What the easter egg (OrgEasterEgg) needs to know about the chart it runs on – the org chart (orgEggGraph below) or
// the family tree (components/family/familyEgg.ts): the build-up wave, the connectors that burn, the hidden game's win
// rule and green hint, the winners' little chart and whether the board meeting exists.
import type { ChartPerson } from "@/lib/orgChartApi";
import { eggTree, isEggWin } from "./eggGame";
import { BOX_BOTTOM, orgLayout, R } from "./orgLayout";

export type EggPt = { x: number; y: number };

export interface EggGraph {
  /** wave level of every person (1 = first after the logo); the heads grow and their lines burn level by level */
  depth: Map<string, number>;
  /** connectors on screen (polylines, ≈15 points, parent → child): the glowing front starts when the wave reaches
   *  `depth` (0 = the logo) and arrives at the child with `toDepth` (default depth + 1) */
  edges: { pts: EggPt[]; depth: number; toDepth?: number }[];
  /** the hidden game: does this selection of people win? (mirrors the backend's POST /game/egg-win check) */
  isWin: (sel: Set<string>) => boolean;
  /** hint: every selected id → the key of its connected group (groups of ≥ 3 get green rings) */
  groups: (sel: string[]) => Map<string, string>;
  /** the winners' little chart for a target aspect: positions in layout units, avatar radius, lines parent → child */
  winChart: (sel: Set<string>, aspect: number) => { box: { x0: number; y0: number; x1: number; y1: number }; at: Map<string, EggPt>; r: number; lines: [string, string][] };
  /** IDDQD: the people to add (in selection order) so that sel becomes a winning selection with as few additions as
   *  possible (burst people included – the egg revives them); sel empty: some small winning group; null = no way */
  complete: (sel: Set<string>) => string[] | null;
  /** board meeting (all of them selected + a tap on the logo; IDDQD without selection); null = no board meeting */
  boardRoots: string[] | null;
}

/** Union-find over ids (hint groups). */
export function unionFind(ids: string[]) {
  const parent = new Map(ids.map((id) => [id, id]));
  const find = (x: string): string => { const p = parent.get(x)!; if (p === x) return x; const r = find(p); parent.set(x, r); return r; };
  const union = (a: string, b: string) => { const ra = find(a), rb = find(b); if (ra !== rb) parent.set(ra, rb); };
  return { find, union, has: (x: string) => parent.has(x) };
}

/** Org chart: waves and lines along the reporting lines (the logo above the top people), complete teams win. bodies:
 *  the egg's bodies at their start positions (screen); logoId: the company body. */
export function orgEggGraph(people: ChartPerson[], bodies: { id: string; x: number; y: number; r: number }[], logoId: string | null): EggGraph {
  const byBody = new Map(bodies.map((b) => [b.id, b]));
  const mgrOf = new Map(people.map((p) => [p.id, p.managerId && byBody.has(p.managerId) ? p.managerId : null]));
  const depth = new Map<string, number>();
  const depthOf = (id: string, guard = 0): number => {
    const known = depth.get(id);
    if (known !== undefined) return known;
    const m = mgrOf.get(id);
    const d = m && guard < 60 ? depthOf(m, guard + 1) + 1 : 1;
    depth.set(id, d);
    return d;
  };
  const persons = bodies.filter((b) => b.id !== logoId);
  for (const b of persons) depthOf(b.id);
  const logo = logoId ? byBody.get(logoId) ?? null : null;
  const sc = persons.length ? persons[0].r / (R + 3.5) : 1; // camera scale of the chart
  const edges: EggGraph["edges"] = [];
  for (const b of persons) {
    const mid = mgrOf.get(b.id), parent = mid ? byBody.get(mid) : logo;
    if (!parent) continue;
    const isLogo = parent === logo;
    const sx = parent.x, sy = parent.y + (isLogo ? parent.r + 6 * sc : (BOX_BOTTOM - 2) * sc), ex = b.x, ey = b.y - (R + 4) * sc;
    const dy = Math.max(30 * sc, ey - sy) * 0.55, pts: EggPt[] = [];
    for (let k = 0; k <= 14; k++) { // cubic S-curve like the chart's connectors, as a polyline
      const u = k / 14, v = 1 - u;
      pts.push({ x: v * v * v * sx + 3 * v * v * u * sx + 3 * v * u * u * ex + u * u * u * ex, y: v * v * v * sy + 3 * v * v * u * (sy + dy) + 3 * v * u * u * (ey - dy) + u * u * u * ey });
    }
    edges.push({ pts, depth: isLogo ? 0 : depthOf(parent.id), toDepth: depthOf(b.id) });
  }
  const tree = eggTree(people);
  const byId = new Map(people.map((p) => [p.id, p]));
  return {
    depth, edges,
    isWin: (sel) => isEggWin(sel, tree),
    // selected people connected via selected managers/reports or as siblings (same manager, even unselected)
    groups: (sel) => {
      const set = new Set(sel), uf = unionFind(sel), bySibling = new Map<string, string>();
      for (const id of sel) {
        const m = tree.managerOf.get(id);
        if (m && set.has(m)) uf.union(id, m);
        if (m) { const sib = bySibling.get(m); if (sib) uf.union(id, sib); else bySibling.set(m, id); }
      }
      return new Map(sel.map((id) => [id, uf.find(id)]));
    },
    winChart: (sel, aspect) => {
      const team = [...sel].map((id) => byId.get(id)!).filter(Boolean).map((p) => ({ ...p, managerId: p.managerId && sel.has(p.managerId) ? p.managerId : null }));
      const L = orgLayout(team, { aspect, variant: 1 });
      return { box: L.box, at: new Map(L.nodes.map((n) => [n.p.id, { x: n.x, y: n.y }])), r: R + 3.5,
        lines: team.filter((p) => p.managerId).map((p) => [p.managerId!, p.id] as [string, string]) };
    },
    complete: (sel) => orgComplete(sel, tree, people.map((p) => p.id), depth),
    boardRoots: persons.filter((b) => !mgrOf.get(b.id)).map((b) => b.id),
  };
}

/** Minimal completion to complete teams forming one subtree: T = S + the manager chains up to the lowest common
 *  manager (top) + every member's whole team (all direct reports of its manager) + the top's own team; too small or
 *  invalid → one level higher, up to the whole company. Checked with isEggWin. */
export function orgComplete(sel: Set<string>, tree: ReturnType<typeof eggTree>, ids: string[], depth: Map<string, number>): string[] | null {
  const up = (x: string) => tree.managerOf.get(x) ?? null;
  const chain = (x: string) => { const out = [x]; for (let m = up(x), g = 0; m && g < 200; m = up(m), g++) out.push(m); return out; };
  const order = (T: Set<string>) => [...T].filter((x) => !sel.has(x)).sort((a, b) => (depth.get(a) ?? 0) - (depth.get(b) ?? 0));
  if (!sel.size) { // smallest team (manager + reports, ≥ 3 people) that can still be won
    let best: Set<string> | null = null;
    for (const m of ids) {
      const rs = tree.reports.get(m) ?? [];
      const T = new Set([m, ...rs]);
      if (T.size >= 3 && isEggWin(T, tree) && (!best || T.size < best.size)) best = T;
    }
    return best ? order(best) : null;
  }
  const chains = [...sel].map(chain), common = chains.slice(1).reduce((acc, c) => acc.filter((x) => c.includes(x)), chains[0]);
  let top: string | null = common[0] ?? null;
  for (let guard = 0; top && guard < 200; guard++, top = up(top)) {
    const T = new Set<string>(sel);
    for (const c of chains) for (const x of c) { T.add(x); if (x === top) break; }
    for (const x of [...T]) { const m = x === top ? null : up(x); if (m) for (const r of tree.reports.get(m) ?? []) T.add(r); }
    if (T.size === 1 || ![...T].some((x) => up(x) === top)) for (const r of tree.reports.get(top) ?? []) T.add(r);
    if (T.size >= 3 && isEggWin(T, tree)) return order(T);
  }
  return null;
}
