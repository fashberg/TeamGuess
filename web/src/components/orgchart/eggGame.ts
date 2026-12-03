// The hidden game of the org chart easter egg (pure): the enlarged people are the selection; it wins when it is a union
// of complete teams (manager + all direct reports) of at least 3 people that forms one connected subtree. Mirrors the
// backend's check of POST /api/game/egg-win. People who burst still count as team members (their team can't be won).
import type { ChartPerson } from "@/lib/orgChartApi";

export interface EggTree { reports: Map<string, string[]>; managerOf: Map<string, string | null> }

export function eggTree(people: ChartPerson[]): EggTree {
  const ids = new Set(people.map((p) => p.id));
  const reports = new Map<string, string[]>(), managerOf = new Map<string, string | null>();
  for (const p of people) {
    const m = p.managerId && ids.has(p.managerId) ? p.managerId : null;
    managerOf.set(p.id, m);
    if (m) reports.set(m, [...(reports.get(m) ?? []), p.id]);
  }
  return { reports, managerOf };
}

/** S = selected; M = {m ∈ S with ≥1 report, all reports ∈ S}; valid iff ⋃ team(m) for m∈M == S, |S| ≥ 3 and exactly
 *  one member of S has its manager outside S. */
export function isEggWin(sel: Set<string>, t: EggTree): boolean {
  if (sel.size < 3) return false;
  const covered = new Set<string>();
  for (const m of sel) {
    const r = t.reports.get(m) ?? [];
    if (r.length && r.every((x) => sel.has(x))) { covered.add(m); for (const x of r) covered.add(x); }
  }
  if (covered.size !== sel.size) return false;
  let tops = 0;
  for (const id of sel) { const m = t.managerOf.get(id); if (!m || !sel.has(m)) tops++; }
  return tops === 1;
}
