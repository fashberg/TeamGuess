"use client";
// Interactive SVG family tree.
// - Layout: generations as rows, partner pairs side by side, curved lines from the couple to the children (small routine,
//   no library). The computed layout is the rest position of a hand-rolled spring simulation. Dragging a person pulls
//   them and their relatives along (edge springs); on release the person stays pinned where dropped. Each node then
//   springs towards a goal = layout slot + a share of every pin's offset (½ per hop, 3 hops, mostly horizontal, so the
//   rows stay readable), while box collisions push overlapping persons apart (preferably sideways). Pins persist per
//   tenant/user/root (localStorage, session fallback); "Reset" clears them and everything springs back to its slot.
// - Other families linked to the root's family only socially (friend/colleague/neighbor/boss, transitively) are separate
//   clusters with their own generational rows next to / below the main tree (aligned on its rows by birth year), with a
//   subtle label; single persons form a "friends & neighbours" grid, persons without any link a final "others" group.
//   Dragging a cluster's box moves the whole cluster (all members get pinned with the same offset; Reset undoes it);
//   the box always wraps its members' current positions.
// - Social edges never affect the layout within a family; they are drawn as dotted arcs with a small label only while
//   one of their persons is selected. A very faint dotted line shows how each cluster is connected (hidden on selection).
// - Camera: pan with momentum, pinch/wheel zoom around the pointer, rubber band at the edges. Everything per frame runs
//   in one requestAnimationFrame loop that writes SVG attributes directly (no React re-render per frame) and stops
//   when settled. prefers-reduced-motion: no momentum, no node springs, camera jumps.
// - Tap a person = select: kinship of everyone relative to that person (GET /family/tree?ref=…), colours by class
//   (blood / partner / in-law) and distance, the path to "me" is highlighted. Tap empty space = back to "me".
//   Double-tap or the card button opens the person page. Pets are paw labels below their owners.
// - Households ("Familie <surname>", from the API): a subtle caption centred above the head and their current partner
//   (single parents: above the head) for every household with ≥ 2 visible members in the same cluster; it follows
//   dragging like the couple lines.
// - Hidden easter egg (no hint in the UI): a triple click / triple tap on empty space starts the org chart's egg
//   (OrgEasterEgg) on the tree – a 🌳 emblem plays the logo, complete families win (familyEgg.ts).
import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import { skipToken } from "@reduxjs/toolkit/query";
import { Autocomplete, Box, Button, CircularProgress, IconButton, Paper, Stack, TextField, Tooltip, Typography } from "@mui/material";
import ZoomInRoundedIcon from "@mui/icons-material/ZoomInRounded";
import ZoomOutRoundedIcon from "@mui/icons-material/ZoomOutRounded";
import MyLocationRoundedIcon from "@mui/icons-material/MyLocationRounded";
import FitScreenRoundedIcon from "@mui/icons-material/FitScreenRounded";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import ChevronRightRoundedIcon from "@mui/icons-material/ChevronRightRounded";
import HomeRoundedIcon from "@mui/icons-material/HomeRounded";
import ScienceRoundedIcon from "@mui/icons-material/ScienceRounded";
import VisibilityRoundedIcon from "@mui/icons-material/VisibilityRounded";
import { mediaUrl } from "@/lib/hooks";
import { useFamilySeesQuery, useFamilyTreeQuery, useFamilyVisibilityQuery } from "@/lib/familyApi";
import { useSettingsQuery } from "@/lib/api";
import type { FamilyKinship, FamilySees, FamilyTree, FamilyTreeNode, FamilyTreeSocialEdge } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import { type DropUnit, type NodeExtent, settleDrop } from "@/lib/graphSim";
import { flowGradStyle, SkinStrokeDefs, skinStrokeSx, syncFlowGrad } from "@/components/skinStroke";
import { useChartKeys } from "@/lib/useChartKeys";
import { kinLabel, KinshipChip, lifeSpan, nameWithCross } from "./common";
import VisibilityTestPanel, { type VisibilityTestState } from "./VisibilityTestPanel";
import OrgEasterEgg, { type EggBody, type EggPhase } from "@/components/orgchart/OrgEasterEgg";
import type { EggGraph } from "@/components/orgchart/eggGraph";
import { whoosh, WHOOSH_S } from "@/components/orgchart/eggAudio";
import { familyEggGraph } from "./familyEgg";

const W = 104;       // node slot width
const GAP = 14;      // gap between slots
const ROW = 164;     // row height
const R = 26;        // avatar radius
const PAD = 48;
const MIN_K = 0.15, MAX_K = 2.5;
const EDGE = 64;     // px of content that always stays inside the viewport (rubber band beyond)
const CARD_H = 128;  // space the selection card takes at the bottom (centering)
const CW = 112, CH = 118; // collision box of a person (avatar + name + chip + years), centered on the avatar column
const NODE_EXT: NodeExtent = { l: CW / 2, t: R + 8, r: CW / 2, b: CH - R - 8 }; // a person's slot (drop overlap check)
const SETTLE_MS = 5000;   // hard stop of the node simulation after release (guards against endless micro jitter)
const INTRO_PULL_MS = 240, INTRO_ZOOM_MS = 1250; // easter egg start: anticipation, then the spring out to "show all"
const EMPTY = "\u0000empty"; // last tap on empty space (triple tap → easter egg)
const EMBLEM_ID = "__emblem";

interface Placed { n: FamilyTreeNode; x: number; y: number }
interface FamLine { child: string; parents: string[]; lane: number }
interface Couple { a: string; b: string; former: boolean }
/** Explicit siblings (no stored parents): a bracket above both heads. */
interface Sibs { a: string; b: string; half: boolean }

/** Household caption: above the head (a) and their partner (b) when they share a row. */
interface HouseLabel { id: string; surname: string; a: string; b: string | null; members: string[] }

interface Group { kind: "family" | "friends" | "others"; label: string | null; x0: number; y0: number; x1: number; y1: number; ids: string[] }
interface Hint { a: string; b: string }

const CGAP = 72;       // horizontal gap between clusters
const BAND_GAP = 84;   // vertical gap between bands of clusters
// non-family links that place clusters next to each other (social edges, godparents, wedding witnesses)
const SOCIAL_KINDS = new Set(["friend", "colleague", "neighbor", "boss", "godparent", "witness"]);

/** Layout of one connected family: one block per family apex (a couple/person without parents in the tree) with all
 *  descendants as a classic tree – each couple centred above its children – and the blocks side by side, families
 *  linked by marriage next to each other. A couple marrying across families sits in the block of the man's parents
 *  (else the first parent found); the line to the other parents goes over to the neighbouring block – unless those
 *  parents have no block of their own (no parents/other children in the tree): then they sit right next to the host
 *  unit above their child ("sidecar"). Two parents of a common child count as a couple for the placement.
 *  rowOf gives the row of a person (generations); x is relative to the cluster's left edge (first slot centre = W/2). */
function placeRows(persons: FamilyTreeNode[], rowOf: (n: FamilyTreeNode) => number, parents: Map<string, string[]>,
  partners: Map<string, { id: string; current: boolean }[]>, byId: Map<string, FamilyTreeNode>, siblings: Map<string, string[]> = new Map()) {
  const inSet = new Set(persons.map((n) => n.id));
  const row = (id: string) => rowOf(byId.get(id)!);
  const year = (id: string) => byId.get(id)?.birthYear ?? 3000;
  // ---- units: partners in the same row side by side (the most connected one in the middle) ----
  // Two parents of a common child without a partner edge form an implicit couple: they join one unit like partners
  // (side by side, centred above their child) – only for the placement, no partner line is drawn.
  const mates = new Map<string, Set<string>>();
  const mate = (a: string, b: string) => {
    if (a === b) return;
    for (const [x, y] of [[a, b], [b, a]]) { const m = mates.get(x) ?? new Set<string>(); m.add(y); mates.set(x, m); }
  };
  for (const [id, list] of partners) for (const p of list) mate(id, p.id);
  for (const [child, ps] of parents) {
    if (!inSet.has(child)) continue;
    const pp = ps.filter((p) => inSet.has(p));
    for (let i = 0; i < pp.length; i++) for (let j = i + 1; j < pp.length; j++) mate(pp[i], pp[j]);
  }
  const unitOf = new Map<string, number>();
  const units: string[][] = [];
  for (const n of [...persons].sort((a, b) => year(a.id) - year(b.id) || a.id.localeCompare(b.id))) {
    if (unitOf.has(n.id)) continue;
    const comp = [n.id];
    unitOf.set(n.id, units.length);
    for (let i = 0; i < comp.length; i++) {
      for (const p of mates.get(comp[i]) ?? []) {
        if (inSet.has(p) && !unitOf.has(p) && row(p) === row(n.id)) { unitOf.set(p, units.length); comp.push(p); }
      }
    }
    const deg = (id: string) => [...(mates.get(id) ?? [])].filter((p) => unitOf.get(p) === units.length).length;
    const byDeg = [...comp].sort((a, b) => deg(b) - deg(a) || (byId.get(a)!.gender === "m" ? -1 : 1));
    // the most connected member in the middle, men first among equals
    const ordered: string[] = [];
    byDeg.forEach((id, i) => (i % 2 === 0 ? ordered.push(id) : ordered.unshift(id)));
    units.push(comp.length === 2 ? byDeg : ordered);
  }
  // ---- host: each unit hangs under one parent unit (the man's parents first) ----
  const host = new Map<number, number>();
  const kids = new Map<number, number[]>();
  units.forEach((members, u) => {
    const cand = [...members].sort((a, b) => Number(byId.get(b)!.gender === "m") - Number(byId.get(a)!.gender === "m"));
    for (const m of cand) {
      const ps = (parents.get(m) ?? []).filter((p) => inSet.has(p) && unitOf.get(p) !== u);
      if (!ps.length) continue;
      // the unit holding both parents if there is one, else the father's
      const pu = ps.map((p) => unitOf.get(p)!);
      const both = pu.find((x) => pu.every((y) => y === x));
      const father = ps.find((p) => byId.get(p)!.gender === "m");
      const h = both ?? (father !== undefined ? unitOf.get(father)! : pu[0]);
      host.set(u, h);
      kids.set(h, [...(kids.get(h) ?? []), u]);
      break;
    }
  });
  // guard against cycles (inconsistent data): a unit that reaches itself via hosts becomes a root
  for (const u of host.keys()) {
    const seen = new Set<number>([u]);
    for (let x = host.get(u); x !== undefined; x = host.get(x)) {
      if (seen.has(x)) { const h = host.get(u)!; host.delete(u); kids.set(h, (kids.get(h) ?? []).filter((k) => k !== u)); break; }
      seen.add(x);
    }
  }
  const unitYear = (u: number) => Math.min(...units[u].map(year));
  for (const [h, list] of kids) list.sort((a, b) => unitYear(a) - unitYear(b));
  // ---- sidecars: in-law parents without a block of their own (no parents, no hosted children in the tree – their child
  // hangs under the partner's parents) sit in the same row right next to that host unit, above their child, instead of
  // forming a separate block at the end of the row (long lines across the whole tree) ----
  const sideOf = new Map<number, { h: number; child: string }>();
  const sidecars = new Map<number, number[]>();
  units.forEach((members, g) => {
    if (host.has(g) || (kids.get(g) ?? []).length) return;
    for (const m of members) {
      for (const id of inSet) {
        if (!(parents.get(id) ?? []).includes(m)) continue;
        const c = unitOf.get(id)!, h = host.get(c);
        if (c === g || h === undefined || h === g || sideOf.has(h) || row(units[h][0]) !== row(m)) continue;
        sideOf.set(g, { h, child: id });
        sidecars.set(h, [...(sidecars.get(h) ?? []), g]);
        return;
      }
    }
  });
  // ---- subtree widths ----
  const SIDE_GAP = GAP * 2; // between a unit and its sidecar
  const unitW = (u: number) => units[u].length * (W + GAP) - GAP;
  const sideW = (g: number) => SIDE_GAP + unitW(g);
  const groupW = (u: number) => unitW(u) + (sidecars.get(u) ?? []).reduce((sum, g) => sum + sideW(g), 0);
  const widthMemo = new Map<number, number>();
  const width = (u: number): number => {
    const m = widthMemo.get(u);
    if (m !== undefined) return m;
    const cs = kids.get(u) ?? [];
    const cw = cs.reduce((sum, c) => sum + width(c), 0) + Math.max(0, cs.length - 1) * GAP;
    const w = Math.max(groupW(u), cw);
    widthMemo.set(u, w);
    return w;
  };
  // ---- blocks: root units; order them so that families linked by marriage/siblings sit next to each other ----
  const roots = units.map((_, u) => u).filter((u) => !host.has(u) && !sideOf.has(u));
  const rootOf = (u: number) => { let x = sideOf.get(u)?.h ?? u; while (host.has(x)) x = host.get(x)!; return x; };
  const links = new Map<number, Map<number, number>>();
  const link = (a: number, b: number) => {
    if (a === b) return;
    for (const [x, y] of [[a, b], [b, a]]) { const m = links.get(x) ?? new Map<number, number>(); m.set(y, (m.get(y) ?? 0) + 1); links.set(x, m); }
  };
  for (const id of inSet) {
    for (const p of parents.get(id) ?? []) if (inSet.has(p)) link(rootOf(unitOf.get(id)!), rootOf(unitOf.get(p)!));
    for (const sb of siblings.get(id) ?? []) if (inSet.has(sb)) link(rootOf(unitOf.get(id)!), rootOf(unitOf.get(sb)!));
  }
  const order: number[] = [];
  const placed = new Set<number>();
  const bySize = [...roots].sort((a, b) => width(b) - width(a));
  while (order.length < roots.length) {
    // next: the block with the most links to the placed ones (a new chain starts with the widest remaining block)
    let best = -1, bestScore = -1;
    for (const r of bySize) {
      if (placed.has(r)) continue;
      let sc = 0;
      for (const [o, c] of links.get(r) ?? []) if (placed.has(o)) sc += c;
      if (sc > bestScore) { best = r; bestScore = sc; }
    }
    if (bestScore <= 0 || !order.length) { order.push(best); placed.add(best); continue; }
    // put it on the side where its strongest linked block is nearer
    let pos = 0, posScore = -1;
    order.forEach((o, i) => { const c = links.get(best)?.get(o) ?? 0; if (c > posScore) { posScore = c; pos = i; } });
    if (pos >= order.length / 2) order.push(best); else order.unshift(best);
    placed.add(best);
  }
  // ---- place: each unit centred above its children ----
  const out: { n: FamilyTreeNode; x: number; row: number }[] = [];
  const xOf = new Map<string, number>();
  const emit = (u: number, ux: number) => units[u].forEach((id, i) => {
    const x = ux + W / 2 + i * (W + GAP);
    xOf.set(id, x);
    out.push({ n: byId.get(id)!, x, row: row(id) });
  });
  const place = (u: number, left: number) => {
    const w = width(u);
    const cs = kids.get(u) ?? [];
    const cw = cs.reduce((sum, c) => sum + width(c), 0) + Math.max(0, cs.length - 1) * GAP;
    let cx = left + (w - cw) / 2;
    for (const c of cs) { place(c, cx); cx += width(c) + GAP; }
    const ux = left + (w - unitW(u)) / 2;
    const sc = sidecars.get(u) ?? [];
    if (!sc.length) { emit(u, ux); return; }
    // sidecars on the side of their child (ordered by the child's x); the unit stays centred above its children unless
    // the group would leave the subtree's width
    const mid = ux + unitW(u) / 2;
    const cxOf = (g: number) => xOf.get(sideOf.get(g)!.child) ?? mid;
    const sorted = [...sc].sort((a, b) => cxOf(a) - cxOf(b));
    const lefts = sorted.filter((g) => cxOf(g) < mid), rights = sorted.filter((g) => cxOf(g) >= mid);
    const lw = lefts.reduce((sum, g) => sum + sideW(g), 0);
    let x = Math.max(left, Math.min(ux - lw, left + w - groupW(u)));
    for (const g of lefts) { emit(g, x); x += sideW(g); }
    emit(u, x); x += unitW(u) + SIDE_GAP;
    for (const g of rights) { emit(g, x); x += sideW(g); }
  };
  let left = 0;
  for (const r of order) { place(r, left); left += width(r) + GAP * 3; }
  return out;
}

/** Most common family name of a cluster (last one or two words of the names, shared by ≥ 2 persons; longer wins ties). */
function familyName(persons: FamilyTreeNode[]): string | null {
  const count = new Map<string, number>();
  for (const p of persons) {
    const w = p.name.trim().split(/\s+/);
    for (let k = 1; k <= Math.min(2, w.length - 1); k++) { const c = w.slice(-k).join(" "); count.set(c, (count.get(c) ?? 0) + 1); }
  }
  let best: string | null = null, bc = 1;
  for (const [c, n] of count) if (n > bc || (n === bc && best && c.length > best.length)) { best = c; bc = n; }
  return best;
}

/** Layout of the whole tree. The root's family (connected via parent/partner) is the main tree in generational rows at its
 *  original position (stored pins stay valid). Other families reachable from it via social edges (transitively) become
 *  clusters with their own generational layout in bands below the main tree (one band per social distance, rows
 *  aligned by birth year), each one under the person it is linked to. Single persons
 *  linked into the network form a compact "friends & neighbours" grid; persons/families without any link to the root's
 *  network come last ("others"), so everybody stays findable. Pets are paw labels below their owners.
 *  narrow (phone): bands are about as wide as the main tree, so the whole picture is taller instead of very wide. */
function layout(tree: FamilyTree, narrow = false) {
  const persons = tree.nodes.filter((n) => n.kind !== "pet");
  const byId = new Map(persons.map((n) => [n.id, n]));
  const parents = new Map<string, string[]>();
  const partners = new Map<string, { id: string; current: boolean }[]>();
  const pets = new Map<string, FamilyTreeNode[]>();
  const petNodes = new Map(tree.nodes.filter((n) => n.kind === "pet").map((n) => [n.id, n]));
  const siblings = new Map<string, string[]>();
  const famAdj = new Map<string, string[]>();
  const famLink = (a: string, b: string) => { famAdj.set(a, [...(famAdj.get(a) ?? []), b]); famAdj.set(b, [...(famAdj.get(b) ?? []), a]); };
  for (const e of tree.edges) {
    if (e.kind === "parent" && byId.has(e.a) && byId.has(e.b)) { parents.set(e.b, [...(parents.get(e.b) ?? []), e.a]); famLink(e.a, e.b); }
    if (e.kind === "partner" && byId.has(e.a) && byId.has(e.b)) {
      const cur = e.status !== "former";
      partners.set(e.a, [...(partners.get(e.a) ?? []), { id: e.b, current: cur }]);
      partners.set(e.b, [...(partners.get(e.b) ?? []), { id: e.a, current: cur }]);
      famLink(e.a, e.b);
    }
    if (e.kind === "sibling" && byId.has(e.a) && byId.has(e.b)) {
      siblings.set(e.a, [...(siblings.get(e.a) ?? []), e.b]);
      siblings.set(e.b, [...(siblings.get(e.b) ?? []), e.a]);
      famLink(e.a, e.b);
    }
    if (e.kind === "owner") {
      const pet = petNodes.get(e.b) ?? petNodes.get(e.a);
      const owner = petNodes.has(e.b) ? e.a : e.b;
      if (pet && byId.has(owner) && !(pets.get(owner) ?? []).some((x) => x.id === pet.id)) pets.set(owner, [...(pets.get(owner) ?? []), pet]);
    }
  }
  // connected families (parent/partner components)
  const comp = new Map<string, number>();
  const comps: FamilyTreeNode[][] = [];
  for (const p of persons) {
    if (comp.has(p.id)) continue;
    const c = comps.length, list: FamilyTreeNode[] = [p];
    comp.set(p.id, c);
    for (let i = 0; i < list.length; i++) for (const nb of famAdj.get(list[i].id) ?? []) if (!comp.has(nb)) { comp.set(nb, c); list.push(byId.get(nb)!); }
    comps.push(list);
  }
  const mainC = comp.get(tree.root) ?? comps.reduce((best, c, i) => (c.length > comps[best].length ? i : best), 0);
  // social distance of the families from the main one (BFS over social edges); via = the edge that reached it
  const cAdj = new Map<number, { c: number; a: string; b: string }[]>();
  for (const e of tree.socialEdges ?? []) {
    if (!SOCIAL_KINDS.has(e.kind) || !byId.has(e.a) || !byId.has(e.b)) continue;
    const ca = comp.get(e.a)!, cb = comp.get(e.b)!;
    if (ca === cb) continue;
    cAdj.set(ca, [...(cAdj.get(ca) ?? []), { c: cb, a: e.b, b: e.a }]);
    cAdj.set(cb, [...(cAdj.get(cb) ?? []), { c: ca, a: e.a, b: e.b }]);
  }
  const dist = new Map<number, number>([[mainC, 0]]);
  const via = new Map<number, Hint>();
  const strength = new Map<number, number>(); // links to closer families (sort key within a distance)
  const q = [mainC];
  while (q.length) {
    const c = q.shift()!;
    for (const l of cAdj.get(c) ?? []) {
      if (!dist.has(l.c)) { dist.set(l.c, dist.get(c)! + 1); via.set(l.c, { a: l.a, b: l.b }); q.push(l.c); }
      if (dist.get(l.c) === dist.get(c)! + 1) strength.set(l.c, (strength.get(l.c) ?? 0) + 1);
    }
  }

  // ---- main tree: unchanged generational layout (unknown generation → top row) ----
  const gen = (n: FamilyTreeNode) => n.generation ?? 0;
  const mainPersons = comps[mainC] ?? [];
  const gens = [...new Set(mainPersons.map(gen))].sort((a, b) => a - b);
  const rowY = (row: number) => PAD + row * ROW + R + 4;
  const all: Placed[] = [];
  const mainPlaced = placeRows(mainPersons, (n) => gens.indexOf(gen(n)), parents, partners, byId, siblings);
  for (const p of mainPlaced) all.push({ n: p.n, x: PAD + p.x, y: rowY(p.row) });
  const mainW = Math.max(320 - 2 * PAD, ...mainPlaced.map((p) => p.x + W / 2));
  const width = Math.max(320, PAD + mainW + PAD);
  const height = PAD * 2 + gens.length * ROW - 40;

  // generation ↔ birth year of the main tree (least squares) → rows of the other families
  const yrs = mainPersons.filter((n) => n.birthYear && n.generation != null);
  let slope = 28, icpt: number | null = null;
  if (yrs.length) {
    const mg = yrs.reduce((s, n) => s + gen(n), 0) / yrs.length, my = yrs.reduce((s, n) => s + n.birthYear!, 0) / yrs.length;
    const sxx = yrs.reduce((s, n) => s + (gen(n) - mg) ** 2, 0), sxy = yrs.reduce((s, n) => s + (gen(n) - mg) * (n.birthYear! - my), 0);
    if (sxx > 0 && sxy / sxx >= 15 && sxy / sxx <= 45) slope = sxy / sxx;
    icpt = my - slope * mg;
  }
  const genToRow = (g: number) => {
    if (!gens.length) return g;
    const i = gens.indexOf(g);
    if (i >= 0) return i;
    if (g < gens[0]) return g - gens[0];
    if (g > gens[gens.length - 1]) return gens.length - 1 + g - gens[gens.length - 1];
    return gens.filter((x) => x < g).length - 1;
  };

  // ---- the other items: family clusters + singles grids ----
  interface Item { kind: Group["kind"]; label: string | null; order: number; tie: number; local: { n: FamilyTreeNode; x: number; row: number }[]; w: number; parentC: number | null; c: number | null;
    /** friends grid: the side of the main tree its persons are linked to */
    prefer?: "l" | "r" }
  const items: Item[] = [];
  const singles: FamilyTreeNode[] = [], strangers: FamilyTreeNode[] = [];
  let singleDist = Infinity;
  comps.forEach((list, c) => {
    if (c === mainC) return;
    const d = dist.get(c);
    if (list.length === 1) { if (d === undefined) strangers.push(list[0]); else { singles.push(list[0]); singleDist = Math.min(singleDist, d); } return; }
    const ys = list.filter((n) => n.birthYear);
    const minG = Math.min(...list.map(gen));
    const shift = icpt !== null && ys.length ? Math.round(ys.reduce((s, n) => s + (n.birthYear! - icpt!) / slope - gen(n), 0) / ys.length) : (gens[0] ?? 0) - minG;
    const local = placeRows(list, (n) => genToRow(gen(n) + shift), parents, partners, byId, siblings);
    const v = via.get(c);
    items.push({ kind: "family", label: familyName(list), order: d ?? 1e6, tie: -(strength.get(c) ?? 0) * 1000 - list.length, local,
      w: Math.max(...local.map((p) => p.x)) + W / 2, parentC: v ? comp.get(v.b)! : null, c });
  });
  const grid = (list: FamilyTreeNode[], kind: Group["kind"], order: number, prefer?: "l" | "r") => {
    if (!list.length) return;
    list.sort((a, b) => (a.birthYear ?? 3000) - (b.birthYear ?? 3000) || a.name.localeCompare(b.name));
    const cols = Math.ceil(list.length / Math.max(1, Math.min(gens.length || 1, list.length)));
    const top = genToRow(gens[0] ?? 0);
    const local = list.map((n, i) => ({ n, x: W / 2 + (i % cols) * (W + GAP), row: top + Math.floor(i / cols) }));
    items.push({ kind, label: null, order, tie: 0, local, w: cols * (W + GAP) - GAP, parentC: kind === "friends" ? mainC : null, c: null, prefer });
  };
  // friends & neighbours next to the persons they are linked to: one grid per side of the main tree
  const mainX = new Map(mainPlaced.map((p) => [p.n.id, PAD + p.x]));
  const linkX = (id: string) => {
    const xs = (tree.socialEdges ?? []).filter((e) => SOCIAL_KINDS.has(e.kind) && (e.a === id || e.b === id))
      .map((e) => mainX.get(e.a === id ? e.b : e.a)).filter((x): x is number => x !== undefined);
    return xs.length ? xs.reduce((a, b) => a + b, 0) / xs.length : null;
  };
  const leftSingles = singles.filter((n) => { const x = linkX(n.id); return x !== null && x < PAD + mainW / 2; });
  grid(leftSingles, "friends", singleDist + 0.5, "l");
  grid(singles.filter((n) => !leftSingles.includes(n)), "friends", singleDist + 0.5, "r");
  grid(strangers, "others", 1e6 + 1);
  items.sort((a, b) => a.order - b.order || a.tie - b.tie);

  // ---- flow: bands below the main tree, one per social distance; every cluster sits under the person it is linked
  // to (short links, no long lines across the tree), packed left to right without overlap; rows aligned per band ----
  const CAP = narrow ? Math.max(1000, PAD + mainW) : Infinity; // phones: wrap into further bands instead of very wide ones
  const groups: Group[] = [];
  let bandBottom = rowY(Math.max(0, ...mainPlaced.map((p) => p.row))) + ROW - R - 4; // world y below the main tree
  const emit = (item: Item, ox: number, oy: (row: number) => number) => {
    for (const p of item.local) all.push({ n: p.n, x: ox + p.x, y: oy(p.row) });
    const rs = item.local.map((p) => p.row);
    groups.push({ kind: item.kind, label: item.kind === "family" ? item.label : null, x0: ox - 16, x1: ox + item.w + 16, ids: item.local.map((p) => p.n.id),
      y0: oy(Math.min(...rs)) - R - 40, y1: oy(Math.max(...rs)) + R + 78 });
  };
  const placedX = new Map<string, number>();
  for (const p of all) placedX.set(p.n.id, p.x);
  const anchorOf = (item: Item): number | null => {
    if (item.kind === "family" && item.c !== null) { const v = via.get(item.c); return v ? placedX.get(v.b) ?? null : null; }
    if (item.kind === "friends") {
      const xs = item.local.map((p) => linkX(p.n.id)).filter((x): x is number => x !== null);
      return xs.length ? xs.reduce((a, b) => a + b, 0) / xs.length : null;
    }
    return null;
  };
  const layBand = (band: Item[]) => {
    const rs = band.flatMap((it) => it.local.map((p) => p.row));
    const minR = Math.min(...rs), maxR = Math.max(...rs);
    const top = bandBottom + BAND_GAP;
    const oy = (row: number) => top + (row - minR) * ROW + R + 4 + 40;
    // desired left edge: centred under the anchor (unanchored: under the middle of the main tree)
    const want = band.map((it) => ({ it, x: (anchorOf(it) ?? PAD + mainW / 2) - it.w / 2 })).sort((a, b) => a.x - b.x);
    let end = -Infinity;
    for (const w of want) { const x = Math.max(w.x, end + CGAP); end = x + w.it.w; (w as { at?: number }).at = x; }
    // the packing pushes to the right: shift the whole band back by the mean displacement (keeps the gaps)
    const drift = want.reduce((s, w) => s + ((w as { at?: number }).at! - w.x), 0) / want.length;
    for (const w of want) { const ox = (w as { at?: number }).at! - drift; emit(w.it, ox, oy); for (const p of w.it.local) placedX.set(p.n.id, ox + p.x); }
    bandBottom = top + 40 + (maxR - minR + 1) * ROW;
  };
  // one band per distance (friends with their distance, persons without any link last)
  const bands = new Map<number, Item[]>();
  for (const it of items) { const k = Math.floor(it.order); bands.set(k, [...(bands.get(k) ?? []), it]); }
  for (const k of [...bands.keys()].sort((a, b) => a - b)) {
    let cur: Item[] = [], w = 0;
    for (const it of bands.get(k)!) { // phones: wrap
      if (cur.length && w + CGAP + it.w > CAP) { layBand(cur); cur = []; w = 0; }
      cur.push(it); w += (cur.length > 1 ? CGAP : 0) + it.w;
    }
    if (cur.length) layBand(cur);
  }

  const pos = new Map(all.map((p) => [p.n.id, p]));
  const box = { x0: 0, y0: 0, x1: width, y1: height };
  for (const g of groups) { box.x0 = Math.min(box.x0, g.x0 - PAD / 2); box.y0 = Math.min(box.y0, g.y0 - PAD / 2); box.x1 = Math.max(box.x1, g.x1 + PAD / 2); box.y1 = Math.max(box.y1, g.y1 + PAD / 2); }
  // faint permanent hint: the social link through which each family cluster is connected
  const hints: Hint[] = [];
  for (const it of items) if (it.kind === "family" && it.c !== null) { const v = via.get(it.c); if (v && pos.has(v.a) && pos.has(v.b)) hints.push(v); }

  const lines: FamLine[] = [];
  const families = new Map<string, number>(); // couple → lane: staggers the curves of neighbouring families
  for (const [child, ps] of parents) {
    const pp = ps.filter((p) => pos.has(p));
    if (!pos.has(child) || !pp.length) continue;
    const fam = [...pp].sort().join("+");
    if (!families.has(fam)) families.set(fam, families.size);
    lines.push({ child, parents: pp, lane: families.get(fam)! % 4 });
  }
  const couples: Couple[] = [];
  for (const [a, list] of partners) for (const p of list) {
    if (a > p.id) continue;
    const A = pos.get(a), B = pos.get(p.id);
    if (A && B && A.y === B.y) couples.push({ a, b: p.id, former: !p.current });
  }
  const sibs: Sibs[] = [];
  for (const e of tree.edges) if (e.kind === "sibling" && pos.has(e.a) && pos.has(e.b)) sibs.push({ a: e.a, b: e.b, half: !!e.half });
  // adjacency for the springs, the path highlight and the blood heuristic
  const adj = new Map<string, string[]>();
  const link = (a: string, b: string) => { adj.set(a, [...(adj.get(a) ?? []), b]); adj.set(b, [...(adj.get(b) ?? []), a]); };
  for (const l of lines) for (const p of l.parents) link(p, l.child);
  for (const c of couples) link(c.a, c.b);
  for (const x of sibs) link(x.a, x.b);
  return { all, pos, pets, lines, couples, sibs, parents, adj, width, height, box, groups, hints, houses: householdLabels(persons, pos, couples, groups) };
}

/** Household captions: households with ≥ 2 placed members, a placed head and a surname, all members in the same
 *  cluster (main tree or one family cluster). Skipped in the top row of a labelled family cluster (the cluster label
 *  sits there already). The partner is the head's current partner within the household on the same row. */
function householdLabels(persons: FamilyTreeNode[], pos: Map<string, Placed>, couples: Couple[], groups: Group[]): HouseLabel[] {
  const groupOf = new Map<string, number>();
  groups.forEach((g, i) => g.ids.forEach((id) => groupOf.set(id, i)));
  const byHouse = new Map<string, FamilyTreeNode[]>();
  for (const n of persons) if (n.household && pos.has(n.id)) byHouse.set(n.household.id, [...(byHouse.get(n.household.id) ?? []), n]);
  const out: HouseLabel[] = [];
  for (const [id, list] of byHouse) {
    const head = list.find((n) => n.household!.head);
    const surname = head?.household?.surname.trim() ?? "";
    if (list.length < 2 || !head || !surname) continue;
    const g = groupOf.get(head.id) ?? -1;
    if (list.some((n) => (groupOf.get(n.id) ?? -1) !== g)) continue;
    const H = pos.get(head.id)!;
    if (g >= 0) {
      const grp = groups[g];
      if (grp.kind !== "family") continue;
      if (grp.label && H.y <= Math.min(...grp.ids.map((x) => pos.get(x)?.y ?? Infinity))) continue;
    }
    const ids = new Set(list.map((n) => n.id));
    const c = couples.find((x) => !x.former && (x.a === head.id ? ids.has(x.b) : x.b === head.id && ids.has(x.a)));
    const b = c ? (c.a === head.id ? c.b : c.a) : null;
    out.push({ id, surname, a: head.id, b: b && pos.get(b)!.y === H.y ? b : null, members: [...ids] });
  }
  return out;
}
type Layout = ReturnType<typeof layout>;

// ---- geometry of the lines (from current node positions) ----
type P2 = { x: number; y: number };
function famPath(l: FamLine, at: (id: string) => P2) {
  const c = at(l.child);
  const ps = l.parents.map(at);
  const sx = ps.reduce((s, p) => s + p.x, 0) / ps.length;
  const sy = ps.reduce((s, p) => s + p.y, 0) / ps.length + (ps.length === 2 ? 0 : R);
  const ey = c.y - R - 3;
  const my = ey - 34 - l.lane * 6; // the curves of one family meet in a "bus" height
  return `M${sx.toFixed(1)},${sy.toFixed(1)} L${sx.toFixed(1)},${(my - 12).toFixed(1)} C${sx.toFixed(1)},${(my + 10).toFixed(1)} ${c.x.toFixed(1)},${(my - 4).toFixed(1)} ${c.x.toFixed(1)},${(my + 16).toFixed(1)} L${c.x.toFixed(1)},${ey.toFixed(1)}`;
}
/** Anchor of a household caption (text baseline): centred above the head (and partner), just above the avatar ring. */
function houseAnchor(h: HouseLabel, at: (id: string) => P2) {
  const A = at(h.a), B = h.b ? at(h.b) : A;
  return { x: (A.x + B.x) / 2, y: Math.min(A.y, B.y) - R - 9 };
}
function couplePath(c: Couple, at: (id: string) => P2) {
  const A = at(c.a), B = at(c.b);
  const dx = B.x - A.x, dy = B.y - A.y, d = Math.hypot(dx, dy) || 1;
  const ux = dx / d, uy = dy / d;
  return `M${(A.x + ux * (R + 3)).toFixed(1)},${(A.y + uy * (R + 3)).toFixed(1)} L${(B.x - ux * (R + 3)).toFixed(1)},${(B.y - uy * (R + 3)).toFixed(1)}`;
}

/** Bracket above two explicit siblings: up from both heads, joined above the higher one. */
function siblingPath(x: Sibs, at: (id: string) => P2) {
  const A = at(x.a), B = at(x.b);
  const top = Math.min(A.y, B.y) - R - 26;
  return `M${A.x.toFixed(1)},${(A.y - R - 4).toFixed(1)} L${A.x.toFixed(1)},${top.toFixed(1)} L${B.x.toFixed(1)},${top.toFixed(1)} L${B.x.toFixed(1)},${(B.y - R - 4).toFixed(1)}`;
}

/** The tree restricted to the given persons (admin visibility test, "filtered"). */
function filterTree(tree: FamilyTree, keep: Set<string>): FamilyTree {
  return { ...tree, nodes: tree.nodes.filter((n) => keep.has(n.id)), edges: tree.edges.filter((e) => keep.has(e.a) && keep.has(e.b)),
    socialEdges: tree.socialEdges?.filter((e) => keep.has(e.a) && keep.has(e.b)) };
}

/** Shortest path a → b over parent/partner edges (ids incl. both ends; [] if not connected). */
function shortestPath(adj: Map<string, string[]>, a: string, b: string): string[] {
  if (a === b) return [a];
  const prev = new Map<string, string>([[a, a]]);
  const q = [a];
  while (q.length) {
    const cur = q.shift()!;
    for (const n of adj.get(cur) ?? []) {
      if (prev.has(n)) continue;
      prev.set(n, cur);
      if (n === b) { const out = [b]; let x = b; while (x !== a) { x = prev.get(x)!; out.push(x); } return out.reverse(); }
      q.push(n);
    }
  }
  return [];
}

/** Fallback classification when the server sends no class: blood = common ancestor, partner = direct partner edge. */
function ancestors(parents: Map<string, string[]>, id: string) {
  const out = new Set<string>([id]);
  const q = [id];
  while (q.length) for (const p of parents.get(q.shift()!) ?? []) if (!out.has(p)) { out.add(p); q.push(p); }
  return out;
}

type Cls = "self" | "blood" | "partner" | "affinal" | "other" | "none";
const CLS_COLOR: Record<Cls, string> = {
  self: "var(--mui-palette-primary-main)",
  blood: "var(--mui-palette-primary-main)",
  partner: "var(--mui-palette-secondary-main)",
  affinal: "var(--mui-palette-info-main)",
  other: "var(--mui-palette-success-main)",
  none: "var(--mui-palette-divider)",
};
const mix = (c: string, pct: number) => `color-mix(in srgb, ${c} ${pct}%, var(--mui-palette-background-paper))`;

const truncate = (s: string, n: number) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

const prefersReducedMotion = () => typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

// ---- node simulation (pure functions on the mutable state) ----
interface Sim {
  n: number; idx: Map<string, number>; ids: string[];
  rest: Float64Array; goal: Float64Array; p: Float64Array; prev: Float64Array; v: Float64Array; acc: Float64Array;
  springs: [number, number][]; pinned: Uint8Array; pins: Map<string, [number, number]>; drag: number; dragX: number; dragY: number;
}

/** Goals: pinned persons sit at their pin; everyone else at the layout slot plus a share of the offset of every pin within
 *  3 hops (½ per hop, vertical only 40 % so generations stay rows). Several pins are averaged by weight. */
function computeGoals(s: Sim, adj: Map<string, string[]>) {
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

/** Overlap removal (position based): overlapping boxes are pushed apart along the axis with the smaller penetration,
 *  preferring sideways moves; pinned/dragged persons do not move. */
function collide(s: Sim) {
  for (let i = 0; i < s.n; i++) for (let j = i + 1; j < s.n; j++) {
    const dx = s.p[j * 2] - s.p[i * 2], dy = s.p[j * 2 + 1] - s.p[i * 2 + 1];
    const adx = Math.abs(dx), ady = Math.abs(dy);
    if (adx >= CW || ady >= CH) continue;
    const fi = s.pinned[i] || i === s.drag, fj = s.pinned[j] || j === s.drag;
    if (fi && fj) continue;
    const wi = fi ? 0 : fj ? 1 : 0.5, wj = 1 - wi;
    const penX = CW - adx, penY = CH - ady;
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
}

/** One 60 Hz step: goal springs + edge springs (keep relatives' relative offsets) + damping, then collisions; the velocity
 *  is the actual displacement (so collision contacts come to rest instead of building up speed). Returns the max speed. */
function simStep(s: Sim) {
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

// ---- pin persistence (localStorage per tenant/user/root, in-memory fallback for the session) ----
const memPins = new Map<string, Record<string, [number, number]>>();
const PIN_PREFIX = "tg_tree_pins:";
function loadPins(key?: string): Record<string, [number, number]> {
  if (!key) return {};
  try {
    const raw = localStorage.getItem(PIN_PREFIX + key);
    if (raw) {
      const v = JSON.parse(raw) as Record<string, unknown>;
      const out: Record<string, [number, number]> = {};
      for (const [id, xy] of Object.entries(v)) if (Array.isArray(xy) && xy.length === 2 && xy.every((n) => Number.isFinite(n))) out[id] = [xy[0], xy[1]];
      return out;
    }
  } catch { /* storage unavailable or broken → session fallback */ }
  return memPins.get(key) ?? {};
}
function savePins(key: string | undefined, pins: Map<string, [number, number]>) {
  if (!key) return;
  const obj = Object.fromEntries([...pins].map(([id, [x, y]]) => [id, [Math.round(x), Math.round(y)] as [number, number]]));
  memPins.set(key, obj);
  try {
    if (pins.size) localStorage.setItem(PIN_PREFIX + key, JSON.stringify(obj));
    else localStorage.removeItem(PIN_PREFIX + key);
  } catch { /* ignore */ }
}

// ---- social edges (shown for the selected person only) ----
const SOCIAL_ICON: Record<FamilyTreeSocialEdge["kind"], string> = { friend: "🤝", colleague: "💼", neighbor: "🏡", boss: "👔", godparent: "🕯️", witness: "💍" };
/** label: what the other person is for the selected one (data-kind); text: the chip text. */
interface SocialLink { other: string; label: "friend" | "colleague" | "neighbor" | "boss" | "employee" | "godparent" | "godchild" | "witness" | "witnessOf"; text: string; icon: string }
const gendered = (g: string | undefined, key: string) => `${key}${g === "f" ? "F" : g === "m" ? "M" : ""}`;

// ---- "more relations" toggle (social/godparent/witness links on or off; localStorage per tree scope) ----
const MORE_PREFIX = "tg_tree_more:";
function loadMore(key?: string): boolean {
  try { return localStorage.getItem(MORE_PREFIX + (key ?? "default")) !== "0"; } catch { return true; }
}
function saveMore(key: string | undefined, on: boolean) {
  try { localStorage.setItem(MORE_PREFIX + (key ?? "default"), on ? "1" : "0"); } catch { /* ignore */ }
}
function socialArc(a: P2, b: P2) {
  const dx = b.x - a.x, dy = b.y - a.y, d = Math.hypot(dx, dy) || 1;
  const ux = dx / d, uy = dy / d;
  const bend = Math.min(80, d * 0.18);
  const cx = (a.x + b.x) / 2 - uy * bend, cy = (a.y + b.y) / 2 + ux * bend; // control point, bent to one side
  const sx = a.x + ux * (R + 6), sy = a.y + uy * (R + 6), ex = b.x - ux * (R + 6), ey = b.y - uy * (R + 6);
  return { d: `M${sx.toFixed(1)},${sy.toFixed(1)} Q${cx.toFixed(1)},${cy.toFixed(1)} ${ex.toFixed(1)},${ey.toFixed(1)}`, mx: (sx + 2 * cx + ex) / 4, my: (sy + 2 * cy + ey) / 4 };
}

/** fill: the view takes the remaining height of a flex parent (full-screen tree page) instead of a fixed height.
 *  onZoomIn: the user zoomed in (pinch, wheel, + button) – the tree page collapses its header on phones. */
/** storageKey: scope for persisting dragged (pinned) positions, e.g. "<tenant>:<user>:<root>" (none = session only). */
/** initialSelect: person selected once the layout + stored pins are in place (camera glides from "me" to them, above the card). */
/** fixed: read-only arrangement (e.g. in the report dialog) – persons and cluster boxes can't be dragged, only pan/zoom; a double click opens the person in a new tab (the dialog stays). */
/** visibilityTest: admins get the visibility filter test (radius slider, docs/multifamily.md) in the toolbar. */
/** visibilityDefault: the tenant's default range when the filter is on (the test starts enabled at that radius). */
/** onEgg: the easter egg runs (the page hides its header meanwhile). */
export default function FamilyTreeView({ tree, meId, root, fill, storageKey, initialSelect, visibilityTest, visibilityDefault, onZoomIn, onEgg, fixed }: { tree: FamilyTree; meId?: string | null; root?: string; fill?: boolean; storageKey?: string; initialSelect?: string; fixed?: boolean; visibilityTest?: boolean; visibilityDefault?: number; onZoomIn?: () => void; onEgg?: (active: boolean) => void }) {
  const zoomInRef = useRef(onZoomIn);
  zoomInRef.current = onZoomIn;
  const t = useTranslations("family");
  const locale = useLocale();
  const router = useRouter();
  const uid = useId().replace(/:/g, "");
  // phone-sized viewports get a taller arrangement of the other clusters (the main tree itself never moves)
  const [narrow, setNarrow] = useState(() => typeof window !== "undefined" && window.innerWidth < 600);
  const [sel, setSel] = useState<string | null>(null);
  const [searchOpen, setSearchOpen] = useState(false);
  // hidden easter egg (triple click / triple tap on empty space, see startEgg): fit first, then the egg takes over
  const [egg, setEgg] = useState<{ bodies: EggBody[]; graph: EggGraph } | null>(null);
  const [eggPhase, setEggPhase] = useState<EggPhase | null>(null);
  const [eggIntro, setEggIntro] = useState(false);
  const audioRef = useRef<AudioContext | null>(null);
  const songAtRef = useRef(0);
  const selRef = useRef(sel);
  selRef.current = sel;
  // Visibility filter test (admins): persons outside the radius of the selected person are faded out ("all") or
  // left out entirely with a fresh layout ("filtered": the tree as the selected person would see it)
  const [visOpen, setVisOpen] = useState(false);
  const [vis, setVis] = useState<VisibilityTestState>(() => ({ enabled: !!visibilityDefault, radius: visibilityDefault ?? 6, metric: "kinship", show: "all" }));
  // the tenant settings may arrive after the first render: adopt the default once (later changes are the admin's own)
  const visDefaultApplied = useRef(!!visibilityDefault);
  useEffect(() => {
    if (!visibilityDefault || visDefaultApplied.current) return;
    visDefaultApplied.current = true;
    setVis((v) => ({ ...v, enabled: true, radius: visibilityDefault }));
  }, [visibilityDefault]);
  const visOn = !!visibilityTest && visOpen && vis.enabled;
  const { currentData: visData, isFetching: visLoading } = useFamilyVisibilityQuery(visOn && sel ? { id: sel, radius: vis.radius, metric: vis.metric } : skipToken);
  const visSet = useMemo(() => (visOn && visData && visData.id === sel ? new Set([sel, ...visData.persons.map((p) => p.id)]) : null), [visOn, visData, sel]);
  // "Wen meiner Kontakte sieht …?" (players with a login, filter on): the tree switches to the viewer's largest range
  // for this check only (?radius=max, the saved range stays), the selected player's view is marked green (sees) and
  // orange (hidden by their smaller range). Off again when another person is selected or the card closes.
  const { data: settings } = useSettingsQuery();
  const fv = settings?.familyVisibility?.enabled ? settings.familyVisibility : null;
  const [seesId, setSeesId] = useState<string | null>(null);
  useEffect(() => { if (seesId && sel !== seesId) setSeesId(null); }, [sel, seesId]);
  const seesOn = !!fv && !!sel && seesId === sel;
  const seesRadius = seesOn && fv && fv.radius < fv.max ? fv.max : undefined;
  const { currentData: maxTree } = useFamilyTreeQuery(seesRadius ? { root, radius: seesRadius } : skipToken);
  const { currentData: seesData, isFetching: seesLoading, isError: seesError } = useFamilySeesQuery(seesOn && sel ? sel : skipToken);
  const seesMap = useMemo(() => {
    if (!seesOn || !seesData) return null;
    const m = new Map<string, "seen" | "hidden">();
    for (const id of seesData.seen) m.set(id, "seen");
    for (const id of seesData.hidden) m.set(id, "hidden");
    return m;
  }, [seesOn, seesData]);
  const baseTree = seesRadius && maxTree ? maxTree : tree;
  const shownTree = useMemo(() => (visSet && vis.show === "filtered" ? filterTree(baseTree, visSet) : baseTree), [baseTree, visSet, vis.show]);
  const L = useMemo(() => layout(shownTree, narrow), [shownTree, narrow]);
  const me = meId && L.pos.has(meId) ? meId : null;
  const refId = sel ?? me ?? null;
  const refIsMe = !!refId && refId === me;
  // Kinship relative to the selected person (the layout stays from the base tree → nothing jumps while loading)
  const { currentData: relTree, isFetching: relLoading } = useFamilyTreeQuery(sel && !refIsMe ? { root, ref: sel, radius: seesRadius } : skipToken);
  const relReady = refIsMe || (!!relTree && relTree.ref === sel);

  // ---- labels / classes relative to the reference person ----
  const view = useMemo(() => {
    const relMap = new Map<string, FamilyKinship | null | undefined>();
    if (refIsMe) for (const p of L.all) relMap.set(p.n.id, p.n.kinship);
    else if (relTree && relTree.ref === sel) for (const n of relTree.nodes) relMap.set(n.id, n.rel);
    const refAnc = refId ? ancestors(L.parents, refId) : new Set<string>();
    const out = new Map<string, { label: string; full: string; cls: Cls; steps: number }>();
    for (const p of L.all) {
      const id = p.n.id;
      if (id === refId) { out.set(id, { label: "", full: "", cls: "self", steps: 0 }); continue; }
      const k = relMap.get(id);
      if (!refId || !relReady) { out.set(id, { label: "", full: "", cls: "none", steps: 9 }); continue; }
      if (!k) { out.set(id, { label: "", full: "", cls: "none", steps: 9 }); continue; }
      let cls: Cls;
      if (typeof k === "object" && k.class) cls = k.class === "blood" ? "blood" : k.class === "partner" ? "partner" : k.class === "affinal" ? "affinal" : "other";
      else if (refId && L.couples.some((c) => (c.a === refId && c.b === id) || (c.b === refId && c.a === id))) cls = "partner";
      else cls = [...ancestors(L.parents, id)].some((a) => refAnc.has(a)) ? "blood" : "affinal";
      const steps = (typeof k === "object" && k.steps) || Math.max(1, shortestPath(L.adj, refId, id).length - 1);
      out.set(id, { label: kinLabel(k, locale, true), full: kinLabel(k, locale, true), cls, steps });
    }
    return out;
  }, [L, refId, refIsMe, relTree, relReady, sel, locale]);

  // Highlighted lines: the path selected person → me, and the selected person's direct lines
  const hi = useMemo(() => {
    const path = sel && me && sel !== me ? shortestPath(L.adj, sel, me) : [];
    const onPath = new Set<string>();
    for (let i = 1; i < path.length; i++) onPath.add([path[i - 1], path[i]].sort().join("|"));
    const pair = (a: string, b: string) => onPath.has([a, b].sort().join("|"));
    const lines = L.lines.map((l) => (l.parents.some((p) => pair(p, l.child)) ? 2 : refId && (l.child === refId || l.parents.includes(refId)) ? 1 : 0));
    const couples = L.couples.map((c) => (pair(c.a, c.b) ? 2 : refId && (c.a === refId || c.b === refId) ? 1 : 0));
    return { lines, couples, path: new Set(path) };
  }, [L, sel, me, refId]);
  // flowing lines (path to "me"): their own skin gradient, pointed along the line
  const flowIdx = useMemo(() => hi.lines.flatMap((v, i) => (v === 2 ? [i] : [])), [hi]);
  useLayoutEffect(() => {
    for (const i of flowIdx) syncFlowGrad(worldRef.current?.ownerSVGElement, uid, i, lineHiEls.current[i]);
  }, [flowIdx, uid]);

  // "Weitere Beziehungen": social, godparent and witness links on/off (default on; only hides the dashed links, the
  // layout stays). Read after mount (localStorage is not available during SSR).
  const [more, setMore] = useState(true);
  useEffect(() => { setMore(loadMore(storageKey)); }, [storageKey]);
  const toggleMore = () => setMore((m) => { saveMore(storageKey, !m); return !m; });

  // Social links of the selected person (friend/colleague/neighbor/boss, godparents, wedding witnesses; unknown kinds
  // and persons outside the tree are ignored)
  const social = useMemo<SocialLink[]>(() => {
    if (!sel) return []; // the selected person's links (with labels) are always shown, "more relations" or not
    const out: SocialLink[] = [];
    const seen = new Set<string>();
    for (const e of tree.socialEdges ?? []) {
      if (!(e.kind in SOCIAL_ICON) || (e.a !== sel && e.b !== sel)) continue;
      const other: string = e.a === sel ? e.b : e.a;
      if (other === sel || !L.pos.has(other)) continue;
      const label: SocialLink["label"] = e.kind === "boss" ? (other === e.a ? "boss" : "employee")
        : e.kind === "godparent" ? (other === e.a ? "godparent" : "godchild")
          : e.kind === "witness" ? (other === e.a ? "witness" : "witnessOf") : e.kind;
      if (seen.has(other + label)) continue;
      seen.add(other + label);
      // godparent/witness: gendered by the person the chip describes (the other one; "Trauzeugin bei": the selected one)
      const g = L.pos.get(label === "witnessOf" ? sel : other)?.n.gender;
      const text = label === "godparent" || label === "witness" || label === "witnessOf" ? t(`treeSocial.${gendered(g, label)}`)
        : label === "godchild" ? t("treeSocial.godchild") : t(`rel.${label}`);
      out.push({ other, label, text, icon: SOCIAL_ICON[e.kind] });
    }
    return out;
  }, [tree.socialEdges, sel, L, more, t]);
  const socialIds = useMemo(() => new Set(social.map((x) => x.other)), [social]);
  // "Weitere Beziehungen" on: the dashed links (friends, godparents, witnesses …) of everybody, without labels;
  // the selected person's own links are drawn above with labels
  const allSocial = useMemo(() => {
    if (!more) return [] as { a: string; b: string; kind: string }[];
    const seen = new Set<string>();
    const out: { a: string; b: string; kind: string }[] = [];
    for (const e of tree.socialEdges ?? []) {
      if (!(e.kind in SOCIAL_ICON) || !L.pos.has(e.a) || !L.pos.has(e.b) || e.a === sel || e.b === sel) continue;
      const k = [e.a, e.b].sort().join("|") + e.kind;
      if (seen.has(k)) continue;
      seen.add(k);
      out.push({ a: e.a, b: e.b, kind: e.kind });
    }
    return out;
  }, [more, tree.socialEdges, L, sel]);

  // ---- simulation + camera (refs, mutated per frame) ----
  const boxRef = useRef<HTMLDivElement | null>(null);
  const worldRef = useRef<SVGGElement | null>(null);
  const nodeEls = useRef<(SVGGElement | null)[]>([]);
  const lineEls = useRef<(SVGPathElement | null)[]>([]);
  const lineHiEls = useRef<(SVGPathElement | null)[]>([]);
  const coupleEls = useRef<(SVGPathElement | null)[]>([]);
  const sibEls = useRef<(SVGPathElement | null)[]>([]);
  const houseEls = useRef<(SVGTextElement | null)[]>([]);
  const socialEls = useRef<(SVGPathElement | null)[]>([]);
  const socialLblEls = useRef<(SVGGElement | null)[]>([]);
  const hintEls = useRef<(SVGPathElement | null)[]>([]);
  const groupRectEls = useRef<(SVGRectElement | null)[]>([]);
  const groupTextEls = useRef<(SVGTextElement | null)[]>([]);
  // group labels + how far a narrow box widens into the gap to its neighbours (up to 56 px) so that the label fits
  const groupDeco = useMemo(() => L.groups.map((g) => {
    const label = g.kind === "friends" ? t("treeGroupFriends") : g.kind === "others" ? t("treeGroupOthers") : g.label ? t("treeGroupFamily", { name: g.label }) : "";
    const extra = Math.min(CGAP - 16, Math.max(0, label.length * 7.2 + 32 - (g.x1 - g.x0)));
    return { label: label ? truncate(label, Math.max(8, Math.floor((g.x1 - g.x0 + extra - 24) / 7.2))) : "", extra };
  }), [L, t]);
  const groupDecoRef = useRef(groupDeco);
  groupDecoRef.current = groupDeco;
  const socialRef = useRef<SocialLink[]>([]);
  const allSocialRef = useRef<{ a: string; b: string; kind: string }[]>([]);
  const allSocialEls = useRef<(SVGPathElement | null)[]>([]);
  const S = useRef({
    n: 0, idx: new Map<string, number>(), ids: [] as string[], rest: new Float64Array(0), goal: new Float64Array(0), p: new Float64Array(0),
    prev: new Float64Array(0), v: new Float64Array(0), acc: new Float64Array(0), springs: [] as [number, number][],
    pinned: new Uint8Array(0), pins: new Map<string, [number, number]>(),
    drag: -1, dragX: 0, dragY: 0, nodesActive: false, releasedAt: 0,
    cam: { x: 0, y: 0, k: 1 }, vel: { x: 0, y: 0 }, anim: null as null | { from: { x: number; y: number; k: number }; to: { x: number; y: number; k: number }; t0: number; dur: number; ease?: (u: number) => number },
    panning: false, vw: 0, vh: 0, raf: 0, last: 0, reduced: false, inited: false,
    /** damped spring of the camera (easter egg start): log zoom and the world point in the viewport centre */
    spring: null as null | { p: number[]; v: number[]; t: number[] },
  });
  const keyRef = useRef(storageKey);
  const fixedRef = useRef(fixed);
  fixedRef.current = fixed;
  keyRef.current = storageKey;

  // (Re)build the simulation when the layout changes; stored pins (of persons still in the tree) are applied right away
  useLayoutEffect(() => {
    const s = S.current;
    s.n = L.all.length;
    s.ids = L.all.map((p) => p.n.id);
    s.idx = new Map(s.ids.map((id, i) => [id, i]));
    s.rest = new Float64Array(L.all.flatMap((p) => [p.x, p.y]));
    s.goal = Float64Array.from(s.rest);
    s.prev = new Float64Array(s.n * 2);
    s.acc = new Float64Array(s.n * 2);
    s.v = new Float64Array(s.n * 2);
    s.pinned = new Uint8Array(s.n);
    const springs: [number, number][] = [];
    for (const [a, list] of L.adj) for (const b of list) if (a < b) springs.push([s.idx.get(a)!, s.idx.get(b)!]);
    s.springs = springs;
    s.drag = -1;
    s.reduced = prefersReducedMotion();
    s.pins = new Map(Object.entries(loadPins(storageKey)).filter(([id]) => s.idx.has(id)));
    computeGoals(s, L.adj);
    s.p = Float64Array.from(s.goal);
    if (s.pins.size) { // resolve overlaps of the stored arrangement before the first paint (no animation on load)
      for (let i = 0; i < 400 && simStep(s) > 0.02; i++) { /* relax */ }
      s.v.fill(0);
    }
    s.nodesActive = false;
  }, [L, storageKey]);

  /** Bounding box of the content in world coordinates (layout area, grown by persons dragged beyond it). */
  const extent = useCallback(() => {
    const s = S.current;
    let { x0, y0, x1, y1 } = L.box;
    for (let i = 0; i < s.n; i++) {
      const x = s.p[i * 2], y = s.p[i * 2 + 1];
      x0 = Math.min(x0, x - W / 2 - PAD); x1 = Math.max(x1, x + W / 2 + PAD);
      y0 = Math.min(y0, y - R - 4 - PAD); y1 = Math.max(y1, y + ROW - R - 22);
    }
    return { x0, y0, x1, y1 };
  }, [L]);

  const bounds = useCallback((k: number) => {
    const s = S.current;
    const e = extent();
    return { minX: EDGE - e.x1 * k, maxX: s.vw - EDGE - e.x0 * k, minY: EDGE - e.y1 * k, maxY: s.vh - EDGE - e.y0 * k };
  }, [extent]);

  const apply = useCallback(() => {
    const s = S.current;
    worldRef.current?.setAttribute("transform", `translate(${s.cam.x.toFixed(2)},${s.cam.y.toFixed(2)}) scale(${s.cam.k.toFixed(4)})`);
  }, []);

  const applyNodes = useCallback(() => {
    const s = S.current;
    const at = (id: string) => { const i = s.idx.get(id)!; return { x: s.p[i * 2], y: s.p[i * 2 + 1] }; };
    for (let i = 0; i < s.n; i++) nodeEls.current[i]?.setAttribute("transform", `translate(${s.p[i * 2].toFixed(1)},${s.p[i * 2 + 1].toFixed(1)})`);
    L.lines.forEach((l, i) => {
      const d = famPath(l, at), el = lineHiEls.current[i];
      lineEls.current[i]?.setAttribute("d", d); el?.setAttribute("d", d);
      if (el?.classList.contains("tg-flow")) syncFlowGrad(worldRef.current?.ownerSVGElement, uid, i, el);
    });
    L.couples.forEach((c, i) => coupleEls.current[i]?.setAttribute("d", couplePath(c, at)));
    L.sibs.forEach((x, i) => sibEls.current[i]?.setAttribute("d", siblingPath(x, at)));
    L.houses.forEach((h, i) => { const p = houseAnchor(h, at); houseEls.current[i]?.setAttribute("transform", `translate(${p.x.toFixed(1)},${p.y.toFixed(1)})`); });
    L.hints.forEach((h, i) => hintEls.current[i]?.setAttribute("d", socialArc(at(h.a), at(h.b)).d));
    L.groups.forEach((g, i) => { // the box wraps the members' current positions (same margins as in the layout)
      let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
      for (const id of g.ids) { const j = s.idx.get(id); if (j === undefined) continue; const x = s.p[j * 2], y = s.p[j * 2 + 1]; x0 = Math.min(x0, x); x1 = Math.max(x1, x); y0 = Math.min(y0, y); y1 = Math.max(y1, y); }
      if (!Number.isFinite(x0)) return;
      const extra = groupDecoRef.current[i]?.extra ?? 0;
      const bx = x0 - W / 2 - 16 - extra / 2, by = y0 - R - 40;
      const r = groupRectEls.current[i];
      if (r) { r.setAttribute("x", bx.toFixed(1)); r.setAttribute("y", by.toFixed(1)); r.setAttribute("width", (x1 - x0 + W + 32 + extra).toFixed(1)); r.setAttribute("height", (y1 - y0 + 2 * R + 118).toFixed(1)); }
      groupTextEls.current[i]?.setAttribute("x", (bx + 16).toFixed(1));
      groupTextEls.current[i]?.setAttribute("y", (by + 22).toFixed(1));
    });
    allSocialRef.current.forEach((x, i) => {
      if (s.idx.has(x.a) && s.idx.has(x.b)) allSocialEls.current[i]?.setAttribute("d", socialArc(at(x.a), at(x.b)).d);
    });
    const from = selRef.current;
    const placed: P2[] = []; // labels of neighbouring arcs must not cover each other → nudge them apart vertically
    if (from && s.idx.has(from)) socialRef.current.forEach((x, i) => {
      if (!s.idx.has(x.other)) return;
      const arc = socialArc(at(from), at(x.other));
      socialEls.current[i]?.setAttribute("d", arc.d);
      let my = arc.my;
      for (let k = 0; k < 8 && placed.some((q) => Math.abs(q.x - arc.mx) < 90 && Math.abs(q.y - my) < 20); k++) my += 21;
      placed.push({ x: arc.mx, y: my });
      socialLblEls.current[i]?.setAttribute("transform", `translate(${arc.mx.toFixed(1)},${my.toFixed(1)})`);
    });
  }, [L]);

  const tick = useCallback((now: number) => {
    const s = S.current;
    s.raf = 0;
    const dt = Math.min(64, now - (s.last || now - 16));
    s.last = now;
    let more = false;
    // camera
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
    // node simulation (fixed 60 Hz steps); stops when settled or SETTLE_MS after the release
    if (s.nodesActive) {
      const steps = Math.max(1, Math.min(4, Math.round(dt / 16.7)));
      let speed = 0;
      for (let st = 0; st < steps; st++) speed = simStep(s);
      if (s.drag < 0) {
        let off = 0;
        if (!s.pins.size) for (let i = 0; i < s.n * 2; i++) off = Math.max(off, Math.abs(s.goal[i] - s.p[i]));
        const settled = speed < 0.02 && (s.pins.size > 0 || off < 0.5);
        if (settled || now - s.releasedAt > SETTLE_MS) {
          if (!s.pins.size && off < 2) s.p.set(s.goal); // back in the slots: snap exactly
          s.v.fill(0); s.nodesActive = false;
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

  useLayoutEffect(() => { socialRef.current = social; allSocialRef.current = allSocial; applyNodes(); }, [social, allSocial, applyNodes]);

  /** Wakes the node simulation (releasedAt restarts the settle timeout). */
  const wake = useCallback(() => {
    const s = S.current;
    s.nodesActive = true; s.releasedAt = performance.now();
    boxRef.current?.setAttribute("data-moving", "true");
    kick();
  }, [kick]);

  /** After a drop: the dropped ids stay; clusters, couples and persons they now overlap are pushed out of the way as a
   *  whole and pinned there (persisted like every pin). */
  const settle = useCallback((fixedIds: string[]) => {
    const s = S.current;
    const units = (): DropUnit[] => {
      const taken = new Set<string>();
      const ix = (ids: string[]) => ids.map((id) => s.idx.get(id)).filter((j): j is number => j !== undefined);
      const out: DropUnit[] = L.groups.map((g, gi) => {
        g.ids.forEach((id) => taken.add(id));
        const extra = groupDecoRef.current[gi]?.extra ?? 0;
        return { ids: ix(g.ids), pad: { l: W / 2 + 16 + extra / 2 - CW / 2, t: 32, r: W / 2 + 16 + extra / 2 - CW / 2, b: 20 } };
      });
      // couples stay side by side: partners (current partnerships, transitively) form one unit
      const part = new Map<string, string>();
      const find = (x: string): string => { const p = part.get(x) ?? x; if (p === x) return x; const r = find(p); part.set(x, r); return r; };
      for (const c of L.couples) if (!c.former && !taken.has(c.a) && !taken.has(c.b)) part.set(find(c.a), find(c.b));
      const comps = new Map<string, string[]>();
      for (const id of s.ids) if (!taken.has(id)) { const r = find(id); comps.set(r, [...(comps.get(r) ?? []), id]); }
      for (const ids of comps.values()) out.push({ ids: ix(ids) });
      return out;
    };
    settleDrop(s, () => computeGoals(s, L.adj), NODE_EXT, units, fixedIds);
    savePins(keyRef.current, s.pins);
    if (s.reduced) { s.p.set(s.goal); s.v.fill(0); applyNodes(); } else wake();
  }, [L, wake, applyNodes]);

  /** Pins node i at its current position; the others re-arrange around it. */
  const pinNode = useCallback((i: number) => {
    const s = S.current;
    if (i < 0 || i >= s.n) return;
    s.pins.set(s.ids[i], [s.p[i * 2], s.p[i * 2 + 1]]);
    settle([s.ids[i]]);
  }, [settle]);

  const animateTo = useCallback((to: { x: number; y: number; k: number }, dur = 480, ease?: (u: number) => number) => {
    const s = S.current;
    s.vel = { x: 0, y: 0 }; s.spring = null;
    if (s.reduced || dur === 0) { s.anim = null; s.cam = { ...to }; apply(); return; }
    s.anim = { from: { ...s.cam }, to, t0: performance.now(), dur, ease };
    kick();
  }, [apply, kick]);

  /** Camera that shows node id in the middle of the free area (above the card when one is shown).
   *  home: use the node's settled goal position (e.g. while everything springs back after a reset). */
  const camFor = useCallback((id: string, k: number, withCard: boolean, home = false) => {
    const s = S.current;
    const i = s.idx.get(id);
    if (i === undefined) return null;
    const src = home ? s.goal : s.p;
    const x = src[i * 2], y = src[i * 2 + 1];
    const freeH = s.vh - (withCard ? CARD_H : 0);
    return { x: s.vw / 2 - x * k, y: Math.max(56, freeH / 2) - (y + 10) * k, k };
  }, []);

  const fitK = useCallback((vh: number) => {
    const s = S.current;
    const e = extent();
    return Math.min(1, Math.max(MIN_K, Math.min((s.vw - 16) / (e.x1 - e.x0), (vh - 16) / (e.y1 - e.y0))));
  }, [extent]);

  /** Camera that shows the whole tree in a viewport of height vh. */
  const fitCam = useCallback((vh: number) => {
    const s = S.current, e = extent(), k = fitK(vh);
    return { x: (s.vw - (e.x1 - e.x0) * k) / 2 - e.x0 * k, y: (vh - (e.y1 - e.y0) * k) / 2 - e.y0 * k, k };
  }, [extent, fitK]);

  // viewport size + initial camera: always the whole tree
  useLayoutEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    const s = S.current;
    const measure = () => { s.vw = el.clientWidth; s.vh = el.clientHeight; if (s.vw > 0) setNarrow(s.vw < 600); };
    measure();
    if (!s.inited && s.vw > 0) {
      s.inited = true;
      // opened for a person (?select=): start readable around them, else the whole tree
      const c = initialSelect && s.idx.has(initialSelect) ? camFor(initialSelect, s.vw < 600 ? 0.82 : 1, true) : null;
      s.cam = c ?? fitCam(s.vh);
      apply();
    }
    applyNodes();
    const ro = new ResizeObserver(() => { measure(); kick(); });
    ro.observe(el);
    return () => ro.disconnect();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [L, apply, applyNodes, fitCam, kick]);

  // range changed (another number of hidden persons): zoom to the whole tree again – not when a selection merely
  // reloads the tree from another person's perspective
  const hiddenKey = useRef(tree.hiddenCount);
  useEffect(() => {
    const s = S.current;
    if (hiddenKey.current === tree.hiddenCount) return;
    hiddenKey.current = tree.hiddenCount;
    if (s.inited) animateTo(fitCam(s.vh - (sel ? CARD_H : 0)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tree.hiddenCount]);

  const zoomAt = useCallback((factor: number, sx: number, sy: number) => {
    const s = S.current;
    const k = Math.min(MAX_K, Math.max(MIN_K, s.cam.k * factor));
    const f = k / s.cam.k;
    if (f > 1) zoomInRef.current?.();
    s.anim = null; s.spring = null;
    s.cam = { x: sx - (sx - s.cam.x) * f, y: sy - (sy - s.cam.y) * f, k };
    apply();
    kick(); // rubber band back into bounds
  }, [apply, kick]);

  const zoomBtn = (factor: number) => {
    const s = S.current;
    const k = Math.min(MAX_K, Math.max(MIN_K, s.cam.k * factor));
    const f = k / s.cam.k;
    if (f > 1) zoomInRef.current?.();
    animateTo({ x: s.vw / 2 - (s.vw / 2 - s.cam.x) * f, y: s.vh / 2 - (s.vh / 2 - s.cam.y) * f, k }, 260);
  };

  // ---- selection ----
  const select = useCallback((id: string | null, center = true) => {
    setSel(id);
    const s = S.current;
    if (!id) return;
    if (center) {
      const c = camFor(id, Math.min(1.4, Math.max(0.8, s.cam.k)), true);
      if (c) animateTo(c);
    }
    // little jelly wobble: the direct relatives get a push away from the selected person
    if (!s.reduced) {
      const i = s.idx.get(id);
      if (i !== undefined) {
        for (const nb of L.adj.get(id) ?? []) {
          const j = s.idx.get(nb)!;
          const dx = s.p[j * 2] - s.p[i * 2], dy = s.p[j * 2 + 1] - s.p[i * 2 + 1], d = Math.hypot(dx, dy) || 1;
          s.v[j * 2] += (dx / d) * 4; s.v[j * 2 + 1] += (dy / d) * 4;
        }
        wake();
      }
    }
  }, [L, animateTo, camFor, wake]);

  // ---- easter egg ----
  const startEgg = () => {
    const s = S.current;
    if (s.reduced || egg) return;
    setSel(null); setSearchOpen(false); setVisOpen(false);
    // the egg's sound needs an audio context created within this tap (autoplay rules)
    try {
      const AC = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
      audioRef.current = AC ? new AC() : null;
    } catch { audioRef.current = null; }
    // start: a warp "whoosh" right away, the song after it; the camera pulls in a little (anticipation), then springs
    // out to "show all", a vignette pulses meanwhile
    const ac = audioRef.current;
    songAtRef.current = ac ? ac.currentTime + WHOOSH_S : 0;
    if (ac) { ac.resume().catch(() => undefined); try { whoosh(ac); } catch { /* no sound */ } }
    setEggIntro(true);
    const c0 = s.cam, z = 1.07;
    animateTo({ x: s.vw / 2 - (s.vw / 2 - c0.x) * z, y: s.vh / 2 - (s.vh / 2 - c0.y) * z, k: c0.k * z }, INTRO_PULL_MS, (u) => 1 - Math.pow(1 - u, 2));
    window.setTimeout(() => {
      const to = fitCam(s.vh), c = s.cam, cw = (v: { x: number; y: number; k: number }) => [Math.log(v.k), (s.vw / 2 - v.x) / v.k, (s.vh / 2 - v.y) / v.k];
      s.anim = null; s.vel = { x: 0, y: 0 };
      s.spring = { p: cw(c), v: [0, 0, 0], t: cw(to) };
      kick();
    }, INTRO_PULL_MS);
    window.setTimeout(() => {
      setEggIntro(false);
      const box = boxRef.current?.getBoundingClientRect(), cam = S.current.cam;
      if (!box) return;
      const at = (id: string) => { const i = s.idx.get(id); return i === undefined ? null : { x: box.left + cam.x + s.p[i * 2] * cam.k, y: box.top + cam.y + s.p[i * 2 + 1] * cam.k }; };
      const out: EggBody[] = [];
      for (const p of L.all) {
        const xy = at(p.n.id);
        if (!xy) continue;
        out.push({ id: p.n.id, ...xy, r: (R + 3.5) * cam.k, photo: p.n.photo, initials: p.n.name.split(" ").map((w) => w[0]).slice(0, 2).join(""), name: p.n.name, creator: p.n.creator });
      }
      if (!out.length) return;
      // the 🌳 emblem (the logo's role: bumper, a tap ends the egg) pops up above the oldest generation
      const minY = Math.min(...out.map((b) => b.y)), top = out.filter((b) => b.y < minY + ROW * cam.k * 0.45);
      const ex = top.reduce((a, b) => a + b.x, 0) / top.length, ey = Math.max(box.top + 44, minY - (R + 52) * cam.k);
      out.unshift({ id: EMBLEM_ID, x: ex, y: ey, r: 6, company: true, emoji: "🌳", name: t("tree") });
      const graph = familyEggGraph({ tree: shownTree, me, at, emblem: { x: ex, y: ey, r: 38 }, k: cam.k, R, row: ROW, lines: L.lines, couples: L.couples, sibs: L.sibs,
        winLayout: (ids) => { const WL = layout(filterTree(shownTree, ids)); return { pos: new Map(WL.all.map((p) => [p.n.id, { x: p.x, y: p.y }])), lines: WL.lines }; } });
      setEgg({ bodies: out, graph });
    }, INTRO_PULL_MS + INTRO_ZOOM_MS + 60);
  };
  /** cluster boxes on screen (the egg draws and burns them) */
  const eggBoxes = useCallback(() => [...(boxRef.current?.querySelectorAll('[data-testid="tree-group"]') ?? [])].map((g) => {
    const r = g.querySelector("rect")!.getBoundingClientRect();
    return { x: r.left, y: r.top, w: r.width, h: r.height, ids: (g.getAttribute("data-ids") ?? "").split(",").filter(Boolean) };
  }), []);
  // the egg's audio context belongs to the tree: closed only when the egg is really over (or the tree unmounts)
  const eggDone = useCallback(() => {
    setEgg(null); setEggPhase(null);
    const a = audioRef.current; // after the fade-out; a new egg meanwhile has its own context
    window.setTimeout(() => { if (audioRef.current === a) audioRef.current = null; a?.close().catch(() => undefined); }, 900);
  }, []);
  useEffect(() => () => { const a = audioRef.current; audioRef.current = null; a?.close().catch(() => undefined); }, []);
  const onEggRef = useRef(onEgg);
  onEggRef.current = onEgg;
  useEffect(() => { onEggRef.current?.(!!eggPhase && eggPhase !== "exit"); }, [eggPhase]);

  // ---- gestures (pointer events on the viewport) ----
  const G = useRef({
    pts: new Map<number, { x: number; y: number }>(),
    mode: "none" as "none" | "pending" | "pan" | "node" | "group" | "pinch",
    node: null as string | null, group: -1, gw: { x: 0, y: 0 }, gStart: [] as [number, number, number][], // group drag: world start + members (idx, x, y)
    sx: 0, sy: 0, lx: 0, ly: 0, lt: 0, dist: 0, mx: 0, my: 0,
    lastTap: { id: "" as string | null, t: 0 },
    taps: 0, tapT0: 0, tapX: 0, tapY: 0, // taps in a row on empty space (triple tap → easter egg)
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
    // toolbar, card, search (incl. its popper portal, whose React events bubble up here)
    if (!boxRef.current?.contains(e.target as Node) || (e.target as Element).closest("[data-tree-ui]")) return;
    if (e.pointerType === "mouse" && e.button !== 0) return;
    const g = G.current, s = S.current;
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
      if (g.mode === "node") { const i = s.drag; s.drag = -1; pinNode(i); }
      if (g.mode === "group") settle(L.groups[g.group]?.ids ?? []);
      g.mode = "pinch";
      s.panning = true;
      Object.assign(g, pinchInfo());
    }
  };

  const onPointerMove = (e: React.PointerEvent) => {
    const g = G.current, s = S.current;
    if (!g.pts.has(e.pointerId)) return;
    const p = local(e);
    g.pts.set(e.pointerId, p);
    if (g.mode === "pinch" && g.pts.size >= 2) {
      const { dist, mx, my } = pinchInfo();
      const k = Math.min(MAX_K, Math.max(MIN_K, s.cam.k * (dist / (g.dist || dist))));
      const f = k / s.cam.k;
      if (f > 1.02) zoomInRef.current?.();
      s.cam = { x: mx - (g.mx - s.cam.x) * f, y: my - (g.my - s.cam.y) * f, k };
      g.dist = dist; g.mx = mx; g.my = my;
      apply();
      return;
    }
    if (g.mode === "pending" && Math.hypot(p.x - g.sx, p.y - g.sy) > 6) {
      g.mode = fixedRef.current ? "pan" : g.node && !s.reduced ? "node" : g.group >= 0 && L.groups[g.group] ? "group" : "pan";
      s.panning = g.mode === "pan";
      if (g.mode === "group") { // remember where the pointer and every member started
        g.gw = { x: (p.x - s.cam.x) / s.cam.k, y: (p.y - s.cam.y) / s.cam.k };
        g.gStart = L.groups[g.group].ids.flatMap((id) => { const j = s.idx.get(id); return j === undefined ? [] : [[j, s.p[j * 2], s.p[j * 2 + 1]] as [number, number, number]]; });
      }
      if (g.mode === "node") { s.drag = s.idx.get(g.node!) ?? -1; s.nodesActive = true; s.dragX = (p.x - s.cam.x) / s.cam.k; s.dragY = (p.y - s.cam.y) / s.cam.k; }
    }
    const now = performance.now();
    const dx = p.x - g.lx, dy = p.y - g.ly, dt = Math.max(1, now - g.lt);
    if (g.mode === "pan") {
      const b = bounds(s.cam.k);
      const out = (v: number, lo: number, hi: number) => v < lo || v > hi;
      s.cam.x += out(s.cam.x, b.minX, b.maxX) ? dx * 0.35 : dx; // rubber band
      s.cam.y += out(s.cam.y, b.minY, b.maxY) ? dy * 0.35 : dy;
      s.vel = { x: s.vel.x * 0.6 + (dx / dt) * 0.4, y: s.vel.y * 0.6 + (dy / dt) * 0.4 };
      apply();
    } else if (g.mode === "node") {
      s.dragX = (p.x - s.cam.x) / s.cam.k;
      s.dragY = (p.y - s.cam.y) / s.cam.k;
      kick();
    } else if (g.mode === "group") { // whole cluster: every member pinned with the pointer's offset, the rest makes room
      const ox = (p.x - s.cam.x) / s.cam.k - g.gw.x, oy = (p.y - s.cam.y) / s.cam.k - g.gw.y;
      for (const [j, x, y] of g.gStart) s.pins.set(s.ids[j], [x + ox, y + oy]);
      computeGoals(s, L.adj);
      if (s.reduced) { for (const [j] of g.gStart) { s.p[j * 2] = s.goal[j * 2]; s.p[j * 2 + 1] = s.goal[j * 2 + 1]; } applyNodes(); } else wake();
    }
    g.lx = p.x; g.ly = p.y; g.lt = now;
  };

  const onPointerUp = (e: React.PointerEvent) => {
    const g = G.current, s = S.current;
    if (!g.pts.has(e.pointerId)) return;
    g.pts.delete(e.pointerId);
    if (g.mode === "pinch") {
      if (g.pts.size === 1) { // continue as pan with the remaining finger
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
      if (g.node) {
        if (g.lastTap.id === g.node && now - g.lastTap.t < 350) { // double tap: the person page (read-only tree: in a new tab)
          if (!fixedRef.current) router.push(`/family/${g.node}`);
          else if (e.pointerType !== "mouse") window.open(`/family/${g.node}`, "_blank", "noopener"); // mouse: onDoubleClick
          return;
        }
        g.lastTap = { id: g.node, t: now };
        select(g.node);
      } else if (g.group < 0) { // empty space: a triple click / triple tap (within ≈ 700 ms) starts the easter egg
        const chain = g.lastTap.id === EMPTY && now - g.lastTap.t < 350 && Math.hypot(g.sx - g.tapX, g.sy - g.tapY) < 24;
        g.taps = chain ? g.taps + 1 : 1;
        if (!chain) g.tapT0 = now;
        g.tapX = g.sx; g.tapY = g.sy;
        if (g.taps >= 3 && now - g.tapT0 < 700) { g.lastTap = { id: null, t: 0 }; g.taps = 0; startEgg(); return; }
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
    if (mode === "node") { // drop: the person stays exactly where released
      const i = s.drag;
      s.drag = -1;
      if (i >= 0) { s.p[i * 2] = s.dragX; s.p[i * 2 + 1] = s.dragY; }
      pinNode(i);
    }
  };

  // wheel zoom (non-passive, so the page does not scroll while the pointer is over the tree)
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

  // Escape = deselect
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setSel(null); };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // ?select=<id>: runs after all layout effects (simulation incl. pins built, viewport measured, initial camera on me)
  const initialDone = useRef(false);
  useEffect(() => {
    if (initialDone.current || !initialSelect) return;
    const s = S.current;
    if (!s.inited || !s.idx.has(initialSelect)) return;
    initialDone.current = true;
    select(initialSelect); // animated camera; reduced motion: camera is set directly
  }, [L, initialSelect, select]);

  const centerMe = () => { setSel(null); const c = camFor(me ?? tree.root, Math.max(0.82, S.current.cam.k), false); if (c) animateTo(c); };
  const fit = () => animateTo(fitCam(S.current.vh - (sel ? CARD_H : 0))); // the selection card covers the bottom
  // keyboard: arrows pan (from the running animation's target, so held keys glide), +/- zoom, 0 home, 9 show all
  useChartKeys({
    pan: (dx, dy) => { const s = S.current, c = s.anim ? s.anim.to : s.cam; animateTo({ x: c.x + dx, y: c.y + dy, k: c.k }, 220); },
    zoom: (f) => zoomBtn(f), home: () => reset(), fit, viewport: () => ({ w: S.current.vw, h: S.current.vh }),
    search: () => { setSearchOpen(true); setVisOpen(false); },
  }, !egg); // off during the easter egg
  /** Reset: forget all pins, everything springs back into its layout slot, camera back to me. */
  const reset = () => {
    const s = S.current;
    setSel(null);
    s.pins.clear();
    computeGoals(s, L.adj);
    savePins(storageKey, s.pins);
    if (s.reduced) { s.p.set(s.goal); s.v.fill(0); applyNodes(); } else wake();
    const c = camFor(me ?? tree.root, s.vw < 600 ? 0.82 : 1, false, true);
    if (c) animateTo(c, 560);
  };

  const selNode = sel ? L.pos.get(sel)?.n : null;
  const meRel = sel && me && sel !== me && relReady ? relTree?.nodes.find((n) => n.id === me)?.rel : null;
  const persons = useMemo(() => L.all.map((p) => p.n).sort((a, b) => a.name.localeCompare(b.name)), [L]);
  const dimmed = !!sel;

  return (
    <Stack spacing={1} sx={fill ? { flex: 1, minHeight: 0 } : undefined}>
      {egg && <OrgEasterEgg bodies={egg.bodies} graph={egg.graph} boxes={eggBoxes} songAt={songAtRef.current} onPhase={setEggPhase} onDone={eggDone} audio={audioRef.current} />}
      {eggIntro && <Box aria-hidden sx={{ position: "fixed", inset: 0, zIndex: 1490, pointerEvents: "none",
        background: "radial-gradient(ellipse at center, transparent 45%, rgba(0,0,0,.45) 100%)",
        animation: `tgEggVignette ${INTRO_PULL_MS + INTRO_ZOOM_MS}ms ease-in-out forwards`,
        "@keyframes tgEggVignette": { "0%": { opacity: 0 }, "45%": { opacity: 1 }, "100%": { opacity: 0 } } }} />}
      <Stack direction="row" spacing={1.5} sx={{ flexWrap: "wrap", rowGap: 0.5, px: fill ? 2 : 0.5, transition: "opacity .4s ease",
        ...(eggPhase && eggPhase !== "exit" ? { opacity: 0, pointerEvents: "none" } : {}) }} data-testid="tree-legend">
        {([["blood", t("treeLegend.blood")], ["partner", t("treeLegend.partner")], ["affinal", t("treeLegend.affinal")]] as const).map(([c, label]) => (
          <Stack key={c} direction="row" spacing={0.6} sx={{ alignItems: "center" }}>
            <Box sx={{ width: 10, height: 10, borderRadius: "50%", bgcolor: CLS_COLOR[c] }} />
            <Typography variant="caption" color="text.secondary">{label}</Typography>
          </Stack>
        ))}
        <Box component="button" type="button" onClick={toggleMore} aria-pressed={more} data-testid="tree-more-toggle" data-on={more ? "true" : "false"}
          sx={{ display: "inline-flex", alignItems: "center", gap: 0.6, p: 0, border: 0, bgcolor: "transparent", cursor: "pointer", font: "inherit",
            color: "text.secondary", opacity: more ? 1 : 0.6, "&:focus-visible": { outline: "2px solid", outlineColor: "primary.main", borderRadius: 1 } }}>
          <Box component="svg" viewBox="0 0 16 10" sx={{ width: 16, height: 10, flexShrink: 0 }}>
            <path d="M1 8 Q8 0 15 8" fill="none" stroke={CLS_COLOR.other} strokeWidth={2} strokeLinecap="round" strokeDasharray="0.5 3.5" />
          </Box>
          <Typography variant="caption" sx={{ textDecoration: more ? "none" : "line-through" }}>{t("treeLegend.more")}</Typography>
          <Box sx={{ width: 22, height: 12, borderRadius: 6, position: "relative", flexShrink: 0, transition: "background-color .2s",
            bgcolor: more ? "primary.main" : "action.disabled" }}>
            <Box sx={{ position: "absolute", top: 2, left: more ? 12 : 2, width: 8, height: 8, borderRadius: "50%", bgcolor: "background.paper", transition: "left .2s" }} />
          </Box>
        </Box>
      </Stack>
      <Box ref={boxRef} data-testid="family-tree" data-selected={sel ?? ""} data-moving="false" data-egg={eggPhase ?? ""}
        onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={onPointerUp} onPointerCancel={onPointerUp}
        onDoubleClick={fixed ? (e) => { // read-only tree: a double click opens the person in a new tab (native event = user activation)
          // pointer capture retargets the event to the box: find the person under the pointer
          const id = document.elementFromPoint(e.clientX, e.clientY)?.closest("[data-node-id]")?.getAttribute("data-node-id");
          if (id) window.open(`/family/${id}`, "_blank", "noopener");
        } : undefined}
        sx={{
          position: "relative", overflow: "hidden", touchAction: "none",
          ...(fill ? { flex: 1, minHeight: 0, borderTop: 1, borderColor: "divider" }
            : { height: { xs: "calc(100dvh - 300px)", sm: "calc(100dvh - 270px)" }, minHeight: 360, border: 1, borderColor: "divider", borderRadius: 3 }), userSelect: "none", WebkitUserSelect: "none", cursor: "grab",
          "&:active": { cursor: "grabbing" },
          bgcolor: "background.paper",
          backgroundImage: "radial-gradient(circle, color-mix(in srgb, var(--mui-palette-text-primary) 9%, transparent) 1px, transparent 1.2px)",
          backgroundSize: "22px 22px",
          "& .tg-node": { transition: "opacity .35s ease" },
          "& .tg-chip": { transition: "opacity .3s ease" },
          // easter egg: its canvas draws (and burns) lines and boxes from the start, the avatars live in the egg overlay
          // from "explode" on; the toolbar goes away
          "&[data-egg='grow'] .tg-lines, &[data-egg='explode'] .tg-lines, &[data-egg='play'] .tg-lines, &[data-egg='exit'] .tg-lines": { opacity: "0 !important", transition: "none !important" },
          "&[data-egg='explode'] .tg-node, &[data-egg='play'] .tg-node, &[data-egg='exit'] .tg-node": { opacity: "0 !important" },
          "&[data-egg='play'] svg": { visibility: "hidden" }, // covered by the egg's backdrop: nothing to composite
          "& [data-tree-ui]": { transition: "opacity .4s ease" },
          "&[data-egg='grow'] [data-tree-ui], &[data-egg='explode'] [data-tree-ui], &[data-egg='play'] [data-tree-ui], &[data-egg='exit'] [data-tree-ui]": { opacity: "0 !important", pointerEvents: "none" },
          "& .tg-pop": { transition: "transform .35s cubic-bezier(.34,1.56,.64,1)" },
          "& .tg-halo": { animation: "tgHalo 1.8s ease-out infinite", transformOrigin: "0 0" },
          "& .tg-flow": { animation: "tgFlow 1.1s linear infinite" },
          "@keyframes tgHalo": { "0%": { transform: "scale(1)", opacity: 0.55 }, "100%": { transform: "scale(1.7)", opacity: 0 } },
          "@keyframes tgFlow": { to: { strokeDashoffset: -18 } },
          ...skinStrokeSx(uid, R),
          "@media (prefers-reduced-motion: reduce)": { "& .tg-halo, & .tg-flow": { animation: "none" }, "& .tg-pop, & .tg-node, & .tg-chip": { transition: "none" } },
        }}>
        <svg width="100%" height="100%" role="img" aria-label={t("tree")} style={{ display: "block", fontFamily: "inherit" }}>
          <defs>
            <clipPath id={`${uid}-clip`}><circle r={R} /></clipPath>
            <SkinStrokeDefs uid={uid} flows={flowIdx} />
          </defs>
          <g ref={worldRef}>
            <g className="tg-lines" data-testid="tree-groups">
              {L.groups.map((g, i) => {
                const { label, extra } = groupDeco[i];
                return (
                  <g key={i} data-testid="tree-group" data-kind={g.kind} data-group={i} data-ids={g.ids.join(",")} style={{ cursor: "move" }}>
                    <rect ref={(el) => { groupRectEls.current[i] = el; }} x={g.x0 - extra / 2} y={g.y0} width={g.x1 - g.x0 + extra} height={g.y1 - g.y0} rx={22}
                      fill="color-mix(in srgb, var(--mui-palette-text-primary) 3.5%, transparent)"
                      stroke="color-mix(in srgb, var(--mui-palette-text-primary) 8%, transparent)" strokeWidth={1} />
                    {label && <text ref={(el) => { groupTextEls.current[i] = el; }} x={g.x0 - extra / 2 + 16} y={g.y0 + 22} fontSize={12.5} fontWeight={700} letterSpacing={0.3}
                      fill="var(--mui-palette-text-secondary)" data-testid="tree-group-label">{label}</text>}
                  </g>
                );
              })}
            </g>
            <g fill="none" stroke="var(--mui-palette-text-secondary)" strokeWidth={1.6} strokeLinecap="round" strokeDasharray="1 7"
              strokeOpacity={dimmed || !more ? 0 : 0.28} style={{ transition: "stroke-opacity .3s" }} className="tg-lines" data-testid="tree-hints">
              {L.hints.map((h, i) => <path key={`${h.a}-${h.b}`} ref={(el) => { hintEls.current[i] = el; }} />)}
            </g>
            <g className="tg-lines" fill="none" stroke="var(--mui-palette-text-secondary)" strokeWidth={1.6} strokeLinecap="round">
              {L.lines.map((l, i) => (
                <path key={`${l.child}-${i}`} ref={(el) => { lineEls.current[i] = el; }}
                  strokeOpacity={hi.lines[i] ? 0 : dimmed ? 0.25 : 0.5} style={{ transition: "stroke-opacity .3s" }} />
              ))}
            </g>
            <g className="tg-lines" fill="none" strokeLinecap="round">
              {L.lines.map((l, i) => (
                <path key={`${l.child}-${i}`} ref={(el) => { lineHiEls.current[i] = el; }} className={hi.lines[i] === 2 ? "tg-flow" : undefined}
                  stroke={CLS_COLOR.self} strokeWidth={hi.lines[i] === 2 ? 3.2 : 2.4} strokeOpacity={hi.lines[i] ? (hi.lines[i] === 2 ? 1 : 0.75) : 0}
                  strokeDasharray={hi.lines[i] === 2 ? "10 8" : undefined} data-testid={hi.lines[i] === 2 ? "tree-path" : undefined}
                  style={hi.lines[i] === 2 ? flowGradStyle(uid, i) : undefined} />
              ))}
            </g>
            <g className="tg-lines" fill="none" strokeLinecap="round" strokeLinejoin="round" data-testid="tree-siblings">
              {L.sibs.map((x, i) => (
                <path key={`${x.a}-${x.b}`} ref={(el) => { sibEls.current[i] = el; }} data-testid="tree-sibling"
                  stroke="var(--mui-palette-text-secondary)" strokeWidth={2} strokeOpacity={dimmed ? 0.35 : 0.7}
                  strokeDasharray={x.half ? "4 5" : undefined} />
              ))}
            </g>
            <g className="tg-lines" fill="none" strokeLinecap="round">
              {L.couples.map((c, i) => (
                <path key={`${c.a}-${c.b}`} ref={(el) => { coupleEls.current[i] = el; }} stroke="var(--mui-palette-secondary-main)"
                  strokeWidth={hi.couples[i] ? 3.2 : 2.2} strokeOpacity={hi.couples[i] ? 1 : dimmed ? 0.45 : 0.85}
                  strokeDasharray={c.former ? "4 5" : undefined} />
              ))}
            </g>
            <g className="tg-lines" pointerEvents="none" data-testid="tree-households">
              {L.houses.map((h, i) => {
                const p = houseAnchor(h, (id) => L.pos.get(id)!);
                const op = visSet ? (visSet.has(h.a) ? 0.8 : 0.12) : dimmed && !(sel && h.members.includes(sel)) ? 0.3 : 0.8;
                return (
                  <text key={h.id} ref={(el) => { houseEls.current[i] = el; }} transform={`translate(${p.x},${p.y})`} textAnchor="middle"
                    fontSize={10.5} fontWeight={700} letterSpacing={0.3} fill="var(--mui-palette-text-secondary)" opacity={op}
                    paintOrder="stroke" stroke="var(--mui-palette-background-paper)" strokeWidth={3} strokeLinejoin="round"
                    style={{ transition: "opacity .3s" }} data-testid="tree-household" data-household={h.id}>
                    {truncate(t("householdName", { name: h.surname }), h.b ? 19 : 17)}</text>
                );
              })}
            </g>
            <g fill="none" stroke={CLS_COLOR.other} strokeWidth={1.8} strokeLinecap="round" strokeDasharray="0.5 6"
              strokeOpacity={dimmed ? 0.25 : 0.55} style={{ transition: "stroke-opacity .3s" }} className="tg-lines" data-testid="tree-social-all">
              {allSocial.map((x, i) => <path key={`${x.a}-${x.b}-${x.kind}`} ref={(el) => { allSocialEls.current[i] = el; }} data-kind={x.kind} />)}
            </g>
            <g className="tg-lines" data-testid="tree-social-layer">
              {social.map((x, i) => (
                <path key={`${x.other}-${x.label}`} ref={(el) => { socialEls.current[i] = el; }} data-testid="tree-social" data-kind={x.label}
                  fill="none" stroke={CLS_COLOR.other} strokeWidth={2.2} strokeLinecap="round" strokeDasharray="0.5 6" strokeOpacity={0.9} />
              ))}
            </g>
            {L.all.map((p, i) => {
              const n = p.n;
              const v = view.get(n.id)!;
              const isRef = n.id === refId;
              const isSel = n.id === sel;
              const isMe = n.id === me;
              const color = CLS_COLOR[v.cls];
              const first = n.name.split(" ")[0];
              const pets = L.pets.get(n.id) ?? [];
              const seesCls = seesMap?.get(n.id);
              const opacity = visSet ? (visSet.has(n.id) ? 1 : 0.12) : seesMap ? (seesCls || isSel ? 1 : 0.3) : !dimmed || isRef || hi.path.has(n.id) ? 1 : socialIds.has(n.id) ? 0.9 : v.cls === "none" ? (relReady ? 0.32 : 0.7) : Math.max(0.72, 1 - (v.steps - 1) * 0.07);
              const chip = isRef && refIsMe ? t("treeYou") : truncate(v.label, 17);
              const chipW = Math.min(W + 8, chip.length * 6 + 16);
              const chipFill = isRef ? CLS_COLOR.self : v.cls === "none" ? "transparent" : mix(color, 18);
              const years = n.birthYear ? (n.deathYear ? `${n.birthYear}–${n.deathYear}` : `* ${n.birthYear}`) : n.deathYear ? `† ${n.deathYear}` : "";
              return (
                <g key={n.id} ref={(el) => { nodeEls.current[i] = el; }} transform={`translate(${p.x},${p.y})`} className="tg-node" opacity={opacity}
                  data-node-id={n.id} data-testid="tree-node" data-selected={isSel ? "true" : undefined} data-cls={v.cls} data-sees={seesCls}
                  style={{ cursor: "pointer", outline: "none" }} tabIndex={0} role="button" aria-label={`${n.name}${v.label ? ` – ${v.label}` : ""}`}
                  onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); if (isSel) { if (fixed) window.open(`/family/${n.id}`, "_blank", "noopener"); else router.push(`/family/${n.id}`); } else select(n.id); } }}>
                  <title>{n.name}{v.full ? ` – ${v.full}` : ""}</title>
                  <circle r={R + 18} fill="transparent" />
                  <g className="tg-pop" style={{ transform: `scale(${isRef && sel ? 1.08 : 1})` }}>
                    {isRef && sel && <circle className="tg-halo" r={R + 4} fill="none" stroke={CLS_COLOR.self} strokeWidth={3} />}
                    {seesCls && <circle r={R + 8} fill="none" strokeWidth={4}
                      stroke={seesCls === "seen" ? "var(--mui-palette-success-main)" : "var(--mui-palette-warning-main)"} />}
                    <circle r={R + 3.5} fill="var(--mui-palette-background-paper)" stroke={isRef ? CLS_COLOR.self : v.cls === "none" ? "var(--mui-palette-divider)" : color}
                      strokeWidth={isRef ? 3.5 : v.cls === "none" ? 1.5 : 2.5} />
                    <circle r={R} fill={n.gender === "f" ? "#f3d5e4" : n.gender === "m" ? "#d3e3f5" : "#e2e2e2"} />
                    <text y={6} textAnchor="middle" fontSize={17} fontWeight={700} fill="#333">{n.name.split(" ").map((s) => s[0]).slice(0, 2).join("")}</text>
                    {n.photo && <image href={mediaUrl(n.photo)} x={-R} y={-R} width={R * 2} height={R * 2} clipPath={`url(#${uid}-clip)`}
                      preserveAspectRatio="xMidYMid slice" style={n.deceased ? { filter: "grayscale(1)" } : undefined} />}
                    {isMe && !isRef && (
                      <g transform={`translate(${R - 4},${-R + 2})`}>
                        <circle r={9} fill={CLS_COLOR.self} stroke="var(--mui-palette-background-paper)" strokeWidth={2} />
                        <text y={3.5} textAnchor="middle" fontSize={9} fontWeight={800} fill="var(--mui-palette-primary-contrastText)">{t("treeMeBadge")}</text>
                      </g>
                    )}
                  </g>
                  <text y={R + 19} textAnchor="middle" fontSize={13} fontWeight={isMe || isRef ? 800 : 600} fill="var(--mui-palette-text-primary)"
                    paintOrder="stroke" stroke="var(--mui-palette-background-paper)" strokeWidth={3} strokeLinejoin="round">
                    {truncate(first, 13)}{n.deceased ? " †" : ""}</text>
                  <g className="tg-chip" opacity={chip ? 1 : 0} data-testid={chip ? "tree-kin" : undefined}>
                    <rect x={-chipW / 2} y={R + 25} width={chipW} height={17} rx={8.5} fill={chipFill}
                      stroke={isRef ? "none" : mix(color, 55)} strokeWidth={v.cls === "none" ? 0 : 1} />
                    <text y={R + 37} textAnchor="middle" fontSize={10.5} fontWeight={700}
                      fill={isRef ? "var(--mui-palette-primary-contrastText)" : "var(--mui-palette-text-primary)"}>{chip}</text>
                  </g>
                  <text y={R + 56} textAnchor="middle" fontSize={10.5} fill="var(--mui-palette-text-secondary)">{years}</text>
                  {pets.length > 0 && (
                    <text y={R + 70} textAnchor="middle" fontSize={10.5} fill="var(--mui-palette-text-secondary)" data-testid="tree-pets">
                      🐾 {truncate(pets.map((x) => x.name).join(", "), 18)}</text>
                  )}
                </g>
              );
            })}
            <g className="tg-lines" pointerEvents="none">{/* social labels above the persons */}
              {social.map((x, i) => {
                const label = `${x.icon} ${x.text}`;
                const w = x.text.length * 6.4 + 34;
                return (
                  <g key={`${x.other}-${x.label}`} ref={(el) => { socialLblEls.current[i] = el; }} data-testid="tree-social-label" data-kind={x.label}>
                    <rect x={-w / 2} y={-9} width={w} height={18} rx={9} fill={mix(CLS_COLOR.other, 16)} stroke={mix(CLS_COLOR.other, 55)} strokeWidth={1} />
                    <text y={3.8} textAnchor="middle" fontSize={10.5} fontWeight={700} fill="var(--mui-palette-text-primary)">{label}</text>
                  </g>
                );
              })}
            </g>
          </g>
        </svg>

        {/* toolbar */}
        <Stack data-tree-ui spacing={0.25} sx={{ position: "absolute", right: 8, top: 8, bgcolor: "background.paper", borderRadius: 2.5, boxShadow: 2, p: 0.25 }}>
          {visibilityTest && <Tooltip title={t("visTest.title")} placement="left"><IconButton size="small" color={visOpen ? "primary" : "default"}
            onClick={() => { setVisOpen((o) => !o); setSearchOpen(false); }} data-testid="vis-test-btn"><ScienceRoundedIcon fontSize="small" /></IconButton></Tooltip>}
          <Tooltip title={t("treeSearch")} placement="left"><IconButton size="small" onClick={() => { setSearchOpen((o) => !o); setVisOpen(false); }} data-testid="tree-search-btn"><SearchRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("treeCenterMe")} placement="left"><IconButton size="small" onClick={centerMe} data-testid="tree-center-me"><MyLocationRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("treeFit")} placement="left"><IconButton size="small" onClick={fit} data-testid="tree-fit"><FitScreenRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("treeReset")} placement="left"><IconButton size="small" onClick={reset} aria-label={t("treeReset")} data-testid="tree-reset"><HomeRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("zoomIn")} placement="left"><IconButton size="small" onClick={() => zoomBtn(1.3)} data-testid="tree-zoom-in"><ZoomInRoundedIcon fontSize="small" /></IconButton></Tooltip>
          <Tooltip title={t("zoomOut")} placement="left"><IconButton size="small" onClick={() => zoomBtn(1 / 1.3)}><ZoomOutRoundedIcon fontSize="small" /></IconButton></Tooltip>
        </Stack>

        {searchOpen && (
          <Paper data-tree-ui elevation={4} sx={{ position: "absolute", left: 8, top: 8, right: 56, borderRadius: 2.5 }}>
            <Autocomplete size="small" openOnFocus autoHighlight options={persons} getOptionLabel={(o) => nameWithCross(o.name, o.deceased)}
              onChange={(_, v) => { if (v) { select(v.id); setSearchOpen(false); } }}
              renderOption={({ key, ...props }, o) => (
                <Box component="li" key={key} {...props} sx={{ display: "flex", gap: 1, alignItems: "center" }}>
                  <PersonAvatar name={o.name} photo={o.photo} size={28} />
                  <Box sx={{ minWidth: 0 }}>
                    <Typography variant="body2" noWrap>{nameWithCross(o.name, o.deceased)}</Typography>
                    <Typography variant="caption" color="text.secondary" noWrap component="div">{kinLabel(o.kinship, locale)}</Typography>
                  </Box>
                </Box>
              )}
              renderInput={(p) => <TextField {...p} autoFocus placeholder={t("treeSearch")}
                slotProps={{ htmlInput: { ...p.inputProps, "data-testid": "tree-search" } }} />} />
          </Paper>
        )}

        {visibilityTest && visOpen && <VisibilityTestPanel state={vis} onChange={setVis} data={visData && visData.id === sel ? visData : undefined}
          loading={visLoading} selName={selNode?.name} onSelect={(id) => select(id)} onClose={() => setVisOpen(false)} />}

        {/* selection card */}
        <Paper data-tree-ui elevation={8} data-testid="tree-card" aria-hidden={!selNode}
          sx={{ position: "absolute", left: 8, right: 8, bottom: 8, mx: "auto", maxWidth: 460, borderRadius: 0.75, p: 1.5,
            transform: selNode ? "translateY(0)" : "translateY(calc(100% + 16px))", opacity: selNode ? 1 : 0,
            transition: "transform .35s cubic-bezier(.2,.9,.3,1.15), opacity .25s", pointerEvents: selNode ? "auto" : "none",
            "@media (prefers-reduced-motion: reduce)": { transition: "none" } }}>
          {selNode && (
            <Stack direction="row" spacing={1.5} sx={{ alignItems: "center" }}>
              <PersonAvatar name={selNode.name} photo={selNode.photo} size={52}
                sx={{ border: 3, borderColor: "primary.main", ...(selNode.deceased ? { filter: "grayscale(1)" } : {}) }} />
              <Box sx={{ flex: 1, minWidth: 0 }}>
                <Typography variant="subtitle1" sx={{ fontWeight: 800, lineHeight: 1.25 }} noWrap data-testid="tree-card-name">{nameWithCross(selNode.name, selNode.deceased)}</Typography>
                <Stack direction="row" spacing={0.75} sx={{ alignItems: "center", flexWrap: "wrap", rowGap: 0.5, mt: 0.25 }}>
                  {sel === me ? <KinshipChip label={t("treeThatsYou")} /> : <KinshipChip kinship={selNode.kinship} />}
                  {lifeSpan(selNode) && <Typography variant="caption" color="text.secondary">{lifeSpan(selNode)}</Typography>}
                </Stack>
                {sel !== me && me && (
                  <Typography variant="caption" color="text.secondary" component="div" noWrap sx={{ mt: 0.5, minHeight: 18 }} data-testid="tree-card-you">
                    {relLoading && !relReady ? <CircularProgress size={12} /> : meRel ? t("treeYouAre", { name: selNode.name.split(" ")[0], label: kinLabel(meRel, locale, true) }) : ""}
                  </Typography>
                )}
              </Box>
              <Stack spacing={0.5} sx={{ alignItems: "flex-end" }}>
                <IconButton size="small" onClick={() => setSel(null)} aria-label={t("treeClose")} sx={{ mt: -0.5, mr: -0.5 }}><CloseRoundedIcon fontSize="small" /></IconButton>
                {!fixed && <Button size="small" variant="contained" endIcon={<ChevronRightRoundedIcon />} onClick={() => router.push(`/family/${selNode.id}`)}
                  data-testid="tree-card-open" sx={{ whiteSpace: "nowrap" }}>{t("treeOpen")}</Button>}
              </Stack>
            </Stack>
          )}
          {selNode && fv && selNode.hasLogin && selNode.kind !== "pet" && sel !== meId && (
            <SeesPanel name={selNode.name.split(" ")[0]} on={seesOn} onToggle={() => setSeesId(seesOn ? null : sel)}
              data={seesOn ? seesData : undefined} loading={seesLoading} error={seesError} max={fv.max} switched={!!seesRadius} />
          )}
        </Paper>
      </Box>
    </Stack>
  );
}

/** Tree card: "Wen meiner Kontakte sieht {name}?" toggle and, while on, the legend (green: sees, orange: hidden by
 *  their smaller range) plus the persons they see outside the viewer's largest range. */
function SeesPanel({ name, on, onToggle, data, loading, error, max, switched }: {
  name: string; on: boolean; onToggle: () => void; data?: FamilySees; loading: boolean; error: boolean; max: number; switched: boolean;
}) {
  const t = useTranslations("family.treeSees");
  const dot = (color: string) => <Box component="span" sx={{ width: 12, height: 12, borderRadius: "50%", border: 3, borderColor: color, flexShrink: 0 }} />;
  return (
    <Box sx={{ mt: 1, pt: 1, borderTop: 1, borderColor: "divider" }}>
      <Button size="small" variant={on ? "contained" : "outlined"} color={on ? "success" : "primary"} startIcon={<VisibilityRoundedIcon />} onClick={onToggle}
        data-testid="tree-sees-toggle" aria-pressed={on} sx={{ textTransform: "none", textAlign: "left", lineHeight: 1.3 }}>{t("toggle", { name })}</Button>
      {on && (
        <Box data-testid="tree-sees-legend" sx={{ mt: 0.75 }}>
          {loading && !data && <CircularProgress size={14} />}
          {error && !data && <Typography variant="caption" color="error">{t("error")}</Typography>}
          {data && (
            <Stack spacing={0.25}>
              <Stack direction="row" spacing={0.75} sx={{ alignItems: "center" }}>
                {dot("success.main")}<Typography variant="caption">{t("seen", { name })}</Typography>
              </Stack>
              {!data.atMax && (
                <Stack direction="row" spacing={0.75} sx={{ alignItems: "center" }}>
                  {dot("warning.main")}<Typography variant="caption">{t("hidden", { name, radius: data.radius, max: data.max })}</Typography>
                </Stack>
              )}
              <Typography variant="caption" color="text.secondary" component="div" data-testid="tree-sees-extra">
                {t("extra", { name, count: data.extra })}</Typography>
              {switched && <Typography variant="caption" color="text.secondary" component="div">{t("maxHint", { max })}</Typography>}
            </Stack>
          )}
        </Box>
      )}
    </Box>
  );
}
