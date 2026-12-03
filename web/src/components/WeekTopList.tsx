"use client";
import Link from "next/link";
import { alpha, Box, Stack, Typography } from "@mui/material";
import type { LeaderRow } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import { useFlip } from "@/lib/useFlip";
import { CountUp, flipRowSx, Leaving, MoveMark } from "@/components/FlipRank";
import KidsBadge from "@/components/KidsBadge";

/** Points bar under a leaderboard row: share of the leader's points (the leader's bar in full colour). */
export function ShareBar({ value, max, lead }: { value: number; max: number; lead?: boolean }) {
  const pct = max > 0 ? Math.max(0, Math.min(100, (value / max) * 100)) : 0;
  return (
    <Box data-testid="points-bar" sx={{ height: 4, borderRadius: 1, overflow: "hidden", bgcolor: (t) => alpha(t.palette.primary.main, 0.14) }}>
      <Box sx={{ height: "100%", width: `${pct}%`, borderRadius: 1, bgcolor: "primary.main", opacity: lead ? 1 : 0.55,
        transition: "width .6s cubic-bezier(.2,.8,.2,1)" }} />
    </Box>
  );
}

/** Home "Top this week" rows: live order changes glide into place (useFlip), points count up; tabular digits and a bar
 *  per row relative to the leader show how close it is. */
export default function WeekTopList({ rows, meId, locale }: { rows: readonly LeaderRow[]; meId: string; locale: string }) {
  const flip = useFlip(rows, (r) => r.userId);
  const max = Math.max(0, ...rows.map((r) => r.points));
  const row = (r: LeaderRow, live: boolean) => {
    const moved = live ? flip.moved.get(r.userId) : undefined;
    return (
      <Stack key={r.userId} direction="row" spacing={1.5} component={Link} href={`/people/${r.userId}`}
        ref={live ? flip.ref(r.userId) : undefined} data-testid={live ? "week-top-row" : undefined} data-moved={moved}
        sx={{ alignItems: "center", py: 0.75, borderRadius: 1, bgcolor: "background.paper", textDecoration: "none", color: "inherit", ...flipRowSx }}>
        <Stack sx={{ width: 24, alignItems: "center", flexShrink: 0 }}>
          <Typography sx={{ fontWeight: 800, color: "text.secondary", lineHeight: 1.2 }}>{r.rank}</Typography>
          <Box sx={{ height: 0, overflow: "visible", display: "flex", justifyContent: "center" }}><MoveMark dir={moved} /></Box>
        </Stack>
        <PersonAvatar name={r.name} photo={r.photo} size={32} />
        <Stack sx={{ flex: 1, minWidth: 0, gap: 0.5 }}>
          <Stack direction="row" spacing={1.5} sx={{ alignItems: "baseline" }}>
            <Box sx={{ flex: 1, minWidth: 0, display: "flex", alignItems: "baseline" }}>
              <Typography sx={{ minWidth: 0, fontWeight: r.userId === meId ? 800 : 500 }} noWrap>{r.name}</Typography><KidsBadge kids={r.kids} />
            </Box>
            <Typography sx={{ fontWeight: 700, fontVariantNumeric: "tabular-nums" }}><CountUp value={r.points} locale={locale} /></Typography>
          </Stack>
          <ShareBar value={r.points} max={max} lead={r.rank === 1} />
        </Stack>
      </Stack>
    );
  };
  return (
    <Box ref={flip.containerRef}>
      {rows.map((r) => row(r, true))}
      {flip.leaving.map(({ key, item }) => <Leaving key={`leaving-${key}`}>{row(item, false)}</Leaving>)}
    </Box>
  );
}
