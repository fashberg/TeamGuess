// The family tree's side of the easter egg (OrgEasterEgg, see orgchart/eggGraph.ts): the build-up wave runs from the
// 🌳 emblem down the generations (rows on screen), parent–child lines, couple links and sibling brackets burn, and the
// hidden game is won by complete families. Pets are no bodies and never count.
import type { EggGraph, EggPt } from "@/components/orgchart/eggGraph";
import { unionFind } from "@/components/orgchart/eggGraph";
import type { FamilyTree } from "@/lib/types";

const MIN_PEOPLE = 3; // game.EggMinPeople

/** Visible parents of every non-pet person: the tree's parent edges (a = parent, b = child) between non-pet persons,
 *  without duplicates and self-links. */
export function familyParents(tree: FamilyTree): Map<string, string[]> {
  const persons = new Set(tree.nodes.filter((n) => n.kind !== "pet").map((n) => n.id));
  const out = new Map<string, string[]>([...persons].map((id) => [id, []]));
  for (const e of tree.edges) {
    if (e.kind !== "parent" || !persons.has(e.a) || !persons.has(e.b) || e.a === e.b) continue;
    const list = out.get(e.b)!;
    if (!list.includes(e.a)) list.push(e.a);
  }
  return out;
}

/** Partners of every non-pet person from the tree's partner edges: current ones (default) or former ones (exes). */
export function familyPartners(tree: FamilyTree, former = false): Map<string, string[]> {
  const persons = new Set(tree.nodes.filter((n) => n.kind !== "pet").map((n) => n.id));
  const out = new Map<string, string[]>();
  for (const e of tree.edges) {
    if (e.kind !== "partner" || (e.status === "former") !== former || !persons.has(e.a) || !persons.has(e.b) || e.a === e.b) continue;
    for (const [x, y] of [[e.a, e.b], [e.b, e.a]]) { const l = out.get(x) ?? []; if (!l.includes(y)) l.push(y); out.set(x, l); }
  }
  return out;
}

/** former: the two parents are a former couple (one of them suffices, the other is optional). inlaws: [in-law, child]
 *  – current partners of the children without a family of their own (required); exInlaws: such former partners
 *  (optional). */
export type Fam = { parents: string[]; children: string[]; former: boolean; inlaws: [string, string][]; exInlaws: [string, string][] };
const famKey = (ps: string[]) => [...ps].sort().join("+");

/** The families: parent set P (the 1–2 visible parents of a child; more → no family) + all children whose visible
 *  parent set is exactly P + the children's in-laws: partners without a family of their own (no visible parents, no
 *  children) – current ones required, former ones optional. Keyed by the sorted parent ids. */
export function familiesOf(parents: Map<string, string[]>, partners = new Map<string, string[]>(), exes = new Map<string, string[]>()): Map<string, Fam> {
  const fams = new Map<string, Fam>();
  for (const [id, ps] of parents) {
    if (!ps.length || ps.length > 2) continue;
    const key = famKey(ps);
    let f = fams.get(key);
    if (!f) {
      f = { parents: ps, children: [], inlaws: [], exInlaws: [],
        former: ps.length === 2 && (exes.get(ps[0]) ?? []).includes(ps[1]) && !(partners.get(ps[0]) ?? []).includes(ps[1]) };
      fams.set(key, f);
    }
    f.children.push(id);
  }
  const isParent = new Set([...fams.values()].flatMap((f) => f.parents));
  const famOf = (q: string) => { const qs = parents.get(q) ?? []; return qs.length && qs.length <= 2 ? fams.get(famKey(qs)) : undefined; };
  for (const [id, ps] of parents) {
    if (ps.length || isParent.has(id)) continue; // has a family of their own
    for (const q of partners.get(id) ?? []) famOf(q)?.inlaws.push([id, q]);
    for (const q of exes.get(id) ?? []) if (!(partners.get(id) ?? []).includes(q)) famOf(q)?.exInlaws.push([id, q]);
  }
  return fams;
}

/** The hidden game in the family tree (mirrors the backend's game.ValidFamilyEggSelection): all ids are known non-pet
 *  persons, ≥ 3 distinct people; a family is complete when its children and (current) in-laws are selected and its
 *  parents too – a former couple needs only one of them; selected optional exes (the other parent of a former
 *  couple, a child's ex without a family of their own) are covered as well. The complete families must cover the
 *  selection and connect it (parent–child and partner links), and it must be closed downwards: every child of a
 *  required member (anyone covered other than as an optional ex) is selected too. */
export function isFamilyEggWin(sel: Set<string>, parents: Map<string, string[]>, fams = familiesOf(parents)): boolean {
  for (const id of sel) if (!parents.has(id)) return false;
  if (sel.size < MIN_PEOPLE) return false;
  const covered = new Set<string>(), required = new Set<string>(), adj = new Map<string, string[]>();
  const link = (a: string, b: string) => { adj.set(a, [...(adj.get(a) ?? []), b]); adj.set(b, [...(adj.get(b) ?? []), a]); };
  for (const f of fams.values()) {
    const complete = f.children.every((c) => sel.has(c)) && f.inlaws.every(([il]) => sel.has(il))
      && (f.former ? f.parents.some((p) => sel.has(p)) : f.parents.every((p) => sel.has(p)));
    if (!complete) continue;
    for (const c of f.children) {
      covered.add(c); required.add(c);
      for (const p of f.parents) if (sel.has(p)) { covered.add(p); if (!f.former) required.add(p); link(p, c); }
    }
    for (const [il, c] of f.inlaws) { covered.add(il); required.add(il); link(il, c); }
    for (const [ex, c] of f.exInlaws) if (sel.has(ex)) { covered.add(ex); link(ex, c); }
  }
  if (covered.size !== sel.size) return false;
  for (const [id, ps] of parents) if (!sel.has(id) && ps.some((q) => required.has(q))) return false; // closed downwards
  const start = sel.values().next().value!, seen = new Set([start]), stack = [start];
  while (stack.length) for (const nb of adj.get(stack.pop()!) ?? []) if (!seen.has(nb)) { seen.add(nb); stack.push(nb); }
  return seen.size === sel.size;
}

/** Evenly spaced points (by length) along a polyline: the burning front moves at a steady pace. */
function resample(pts: EggPt[], n: number): EggPt[] {
  const acc = [0];
  for (let i = 1; i < pts.length; i++) acc.push(acc[i - 1] + Math.hypot(pts[i].x - pts[i - 1].x, pts[i].y - pts[i - 1].y));
  const total = acc[acc.length - 1];
  if (total <= 0) return [pts[0], pts[pts.length - 1]];
  const out: EggPt[] = [];
  let j = 1;
  for (let k = 0; k <= n; k++) {
    const d = (k / n) * total;
    while (j < pts.length - 1 && acc[j] < d) j++;
    const u = (d - acc[j - 1]) / Math.max(1e-9, acc[j] - acc[j - 1]);
    out.push({ x: pts[j - 1].x + (pts[j].x - pts[j - 1].x) * u, y: pts[j - 1].y + (pts[j].y - pts[j - 1].y) * u });
  }
  return out;
}
const line = (a: EggPt, b: EggPt, n = 6) => Array.from({ length: n + 1 }, (_, k) => ({ x: a.x + ((b.x - a.x) * k) / n, y: a.y + ((b.y - a.y) * k) / n }));
const cubic = (a: EggPt, c1: EggPt, c2: EggPt, b: EggPt, n = 14) => Array.from({ length: n + 1 }, (_, k) => {
  const u = k / n, v = 1 - u;
  return { x: v * v * v * a.x + 3 * v * v * u * c1.x + 3 * v * u * u * c2.x + u * u * u * b.x, y: v * v * v * a.y + 3 * v * v * u * c1.y + 3 * v * u * u * c2.y + u * u * u * b.y };
});

export interface FamilyEggInput {
  tree: FamilyTree;
  /** screen position of a placed person (current, incl. dragged positions) */
  at: (id: string) => EggPt | null;
  /** camera scale (world → screen) and the tree's geometry (avatar radius, row height) in world units */
  k: number; R: number; row: number;
  lines: { child: string; parents: string[]; lane: number }[];
  couples: { a: string; b: string }[];
  sibs: { a: string; b: string }[];
  /** the 🌳 emblem's start position (screen) and radius: lines from it to the top generation (people without parents
   *  on the first wave level) */
  emblem?: EggPt & { r: number };
  /** the player's own person (IDDQD without selection: a small family of theirs) */
  me?: string | null;
  /** the winners' little tree: positions (world units) of the given persons laid out on their own + its lines */
  winLayout: (sel: Set<string>) => { pos: Map<string, EggPt>; lines: { child: string; parents: string[] }[] };
}

export function familyEggGraph(f: FamilyEggInput): EggGraph {
  const parents = familyParents(f.tree), fams = familiesOf(parents, familyPartners(f.tree), familyPartners(f.tree, true));
  // wave levels: the rows on screen from the top (oldest generation first; clusters below follow)
  const ys = [...parents.keys()].map((id) => f.at(id)?.y).filter((y): y is number => y !== undefined).sort((a, b) => a - b);
  const levels: number[] = [];
  for (const y of ys) if (!levels.length || y - levels[levels.length - 1] > f.row * f.k * 0.45) levels.push(y);
  const levelOf = (y: number) => { let d = 1; levels.forEach((l, i) => { if (y >= l - f.row * f.k * 0.45) d = i + 1; }); return d; };
  const depth = new Map<string, number>();
  for (const id of parents.keys()) { const p = f.at(id); if (p) depth.set(id, levelOf(p.y)); }
  const lvl = (id: string) => depth.get(id) ?? 1;
  const r = f.R * f.k;
  // connectors like the tree draws them (famPath, couplePath, siblingPath), in screen space
  const edges: EggGraph["edges"] = [];
  for (const l of f.lines) {
    const c = f.at(l.child), ps = l.parents.map(f.at).filter((p): p is EggPt => !!p);
    if (!c || !ps.length) continue;
    const sx = ps.reduce((s, p) => s + p.x, 0) / ps.length, sy = ps.reduce((s, p) => s + p.y, 0) / ps.length + (ps.length === 2 ? 0 : r);
    const ey = c.y - r - 3 * f.k, my = ey - (34 + l.lane * 6) * f.k;
    const pts = [...line({ x: sx, y: sy }, { x: sx, y: my - 12 * f.k }), ...cubic({ x: sx, y: my - 12 * f.k }, { x: sx, y: my + 10 * f.k }, { x: c.x, y: my - 4 * f.k }, { x: c.x, y: my + 16 * f.k }),
      ...line({ x: c.x, y: my + 16 * f.k }, { x: c.x, y: ey })];
    const from = Math.max(...l.parents.map(lvl));
    edges.push({ pts: resample(pts, 16), depth: from, toDepth: Math.max(from + 1, lvl(l.child)) });
  }
  if (f.emblem) for (const [id, ps] of parents) {
    const p = f.at(id);
    if (ps.length || !p || lvl(id) !== 1) continue;
    const sx = f.emblem.x, sy = f.emblem.y + f.emblem.r + 4, ex = p.x, ey = p.y - r - 4 * f.k, dy = Math.max(20, ey - sy) * 0.55;
    edges.push({ pts: cubic({ x: sx, y: sy }, { x: sx, y: sy + dy }, { x: ex, y: ey - dy }, { x: ex, y: ey }), depth: 0, toDepth: 1 });
  }
  for (const cp of f.couples) {
    const A = f.at(cp.a), B = f.at(cp.b);
    if (!A || !B) continue;
    const d = Math.hypot(B.x - A.x, B.y - A.y) || 1, ux = (B.x - A.x) / d, uy = (B.y - A.y) / d, o = r + 3 * f.k;
    edges.push({ pts: line({ x: A.x + ux * o, y: A.y + uy * o }, { x: B.x - ux * o, y: B.y - uy * o }, 14), depth: Math.max(lvl(cp.a), lvl(cp.b)), toDepth: Math.max(lvl(cp.a), lvl(cp.b)) });
  }
  for (const x of f.sibs) {
    const A = f.at(x.a), B = f.at(x.b);
    if (!A || !B) continue;
    const top = Math.min(A.y, B.y) - r - 26 * f.k;
    edges.push({ pts: resample([...line({ x: A.x, y: A.y - r - 4 * f.k }, { x: A.x, y: top }), ...line({ x: A.x, y: top }, { x: B.x, y: top }), ...line({ x: B.x, y: top }, { x: B.x, y: B.y - r - 4 * f.k })], 16),
      depth: Math.max(lvl(x.a), lvl(x.b)), toDepth: Math.max(lvl(x.a), lvl(x.b)) });
  }
  // hint: partners and explicit siblings of the tree (besides parent/child and shared parents)
  const partnerPairs = f.tree.edges.filter((e) => e.kind === "partner" || e.kind === "sibling");
  return {
    depth, edges,
    isWin: (sel) => isFamilyEggWin(sel, parents, fams),
    groups: (sel) => {
      const set = new Set(sel), uf = unionFind(sel), bySiblings = new Map<string, string>();
      for (const id of sel) {
        const ps = parents.get(id) ?? [];
        for (const p of ps) if (set.has(p)) uf.union(id, p);
        if (ps.length && ps.length <= 2) { // siblings: the same parents, selected or not
          const key = [...ps].sort().join("+"), sib = bySiblings.get(key);
          if (sib) uf.union(id, sib); else bySiblings.set(key, id);
        }
      }
      for (const e of partnerPairs) if (set.has(e.a) && set.has(e.b)) uf.union(e.a, e.b);
      return new Map(sel.map((id) => [id, uf.find(id)]));
    },
    winChart: (sel) => {
      const L = f.winLayout(sel);
      let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
      for (const p of L.pos.values()) { x0 = Math.min(x0, p.x); x1 = Math.max(x1, p.x); y0 = Math.min(y0, p.y); y1 = Math.max(y1, p.y); }
      if (!Number.isFinite(x0)) { x0 = y0 = 0; x1 = y1 = 1; }
      return { box: { x0: x0 - f.R * 2.2, y0: y0 - f.R - 12, x1: x1 + f.R * 2.2, y1: y1 + f.R + 40 }, at: L.pos, r: f.R + 3.5,
        lines: L.lines.flatMap((l) => l.parents.filter((p) => sel.has(p) && sel.has(l.child)).map((p) => [p, l.child] as [string, string])) };
    },
    complete: (sel) => familyComplete(sel, parents, fams, f.me ?? null),
    boardRoots: null,
  };
}

/** IDDQD in the family tree: as few additions as possible to make sel a win (never adds optional exes). Connect the
 *  selected people via shortest parent–child/partner paths (completing the families on the way), then repeatedly add
 *  the children of every required member (strict: closed downwards) and complete, for every member not yet covered,
 *  their cheapest family; checked with isFamilyEggWin. Empty selection: the smallest winning group around a family
 *  of the player, else any. */
export function familyComplete(sel: Set<string>, parents: Map<string, string[]>, fams = familiesOf(parents), me: string | null = null): string[] | null {
  const famArr = [...fams.values()];
  const kids = new Map<string, string[]>();
  for (const [c, ps] of parents) for (const p of ps) kids.set(p, [...(kids.get(p) ?? []), c]);
  const famOfChild = (c: string) => { const ps = parents.get(c) ?? []; return ps.length && ps.length <= 2 ? fams.get(famKey(ps)) : undefined; };
  // a former couple needs one parent: the one already there, else the one with parents of their own (the line)
  const pick = (f: Fam, T: Set<string>) => f.parents.find((p) => T.has(p)) ?? f.parents.find((p) => (parents.get(p) ?? []).length) ?? f.parents[0];
  const req = (f: Fam, T: Set<string>) => [...f.children, ...f.inlaws.map(([il]) => il), ...(f.former ? [pick(f, T)] : f.parents)];
  const roles = (f: Fam, x: string) => f.children.includes(x) || f.parents.includes(x) || f.inlaws.some(([il]) => il === x) || f.exInlaws.some(([e]) => e === x);
  const optional = (x: string) => sel.has(x) && famArr.some((f) => f.exInlaws.some(([e]) => e === x) || (f.former && f.parents.includes(x)));
  const ok = (T: Set<string>) => isFamilyEggWin(T, parents, fams);
  const missing = (f: Fam, T: Set<string>) => req(f, T).filter((x) => !T.has(x)).length;
  const grow = (T: Set<string>, strictAll: boolean): Set<string> | null => {
    for (let round = 0; round < 60; round++) {
      if (T.size >= MIN_PEOPLE && ok(T)) return T;
      const before = T.size;
      for (const x of [...T]) if (strictAll || !optional(x)) for (const c of kids.get(x) ?? []) T.add(c); // closed downwards
      const cov = new Set<string>();
      for (const f of famArr) if (req(f, T).every((x) => T.has(x))) for (const x of [...f.children, ...f.parents, ...f.inlaws.map(([il]) => il), ...f.exInlaws.map(([e]) => e)]) if (T.has(x)) cov.add(x);
      for (const x of [...T]) {
        if (cov.has(x)) continue;
        const best = famArr.filter((f) => roles(f, x)).sort((a, b) => missing(a, T) - missing(b, T))[0];
        if (!best) return null; // no family at all
        for (const y of req(best, T)) T.add(y);
      }
      if (T.size === before) { // nothing missing but still no win (too small): the cheapest family touching the group
        const near = famArr.filter((f) => f.children.some((x) => T.has(x)) || f.parents.some((x) => T.has(x))).filter((f) => missing(f, T) > 0)
          .sort((a, b) => missing(a, T) - missing(b, T))[0];
        if (!near) return null;
        for (const y of req(near, T)) T.add(y);
      }
    }
    return T.size >= MIN_PEOPLE && ok(T) ? T : null;
  };
  if (!sel.size) {
    const wins = famArr.map((f) => grow(new Set(req(f, new Set())), false)).filter((T): T is Set<string> => !!T).sort((a, b) => a.size - b.size);
    const pickT = (me ? wins.find((T) => T.has(me)) : undefined) ?? wins[0];
    return pickT ? [...pickT] : null;
  }
  // parent–child graph + in-law partnerships
  const adj = new Map<string, string[]>();
  const link = (a: string, b: string) => { adj.set(a, [...(adj.get(a) ?? []), b]); adj.set(b, [...(adj.get(b) ?? []), a]); };
  for (const [c, ps] of parents) for (const p of ps) link(c, p);
  for (const f of famArr) for (const [il, c] of [...f.inlaws, ...f.exInlaws]) link(il, c);
  const T = new Set<string>(sel), list = [...sel], reached = new Set([list[0]]);
  for (const s0 of list.slice(1)) { // BFS from s0 to the part connected so far
    if (reached.has(s0)) continue;
    const prev = new Map<string, string>([[s0, s0]]), q = [s0];
    let hit: string | null = null;
    while (q.length && !hit) {
      const cur = q.shift()!;
      for (const nb of adj.get(cur) ?? []) { if (prev.has(nb)) continue; prev.set(nb, cur); if (reached.has(nb)) { hit = nb; break; } q.push(nb); }
    }
    if (!hit) return null; // not connected: no single family group
    for (let x = hit; x !== s0;) {
      const p = prev.get(x)!;
      // the edge p–x: complete the family of whichever is the child (a partnership: the partner's family)
      const child = (parents.get(x) ?? []).includes(p) ? x : (parents.get(p) ?? []).includes(x) ? p : (parents.get(x) ?? []).length ? x : p;
      const f = famOfChild(child);
      T.add(p); T.add(x);
      if (f) for (const y of req(f, T)) T.add(y);
      reached.add(x); x = p;
    }
    reached.add(s0);
    for (const x of T) reached.add(x);
  }
  const res = grow(new Set(T), false) ?? grow(new Set(T), true);
  return res ? [...res].filter((x) => !sel.has(x)) : null;
}
