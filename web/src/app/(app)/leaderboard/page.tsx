"use client";
import Link from "next/link";
import { useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Box, Card, CardContent, Chip, Paper, Skeleton, Stack, Tab, Tabs, ToggleButton, ToggleButtonGroup, Typography } from "@mui/material";
import { useDeptLeaderboardQuery, useLeaderboardQuery, useMeQuery, type LeaderGroup, type LeaderPeriod } from "@/lib/api";
import type { LeaderRow } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import KidsBadge from "@/components/KidsBadge";
import { useDuelLeaderboardQuery, type DuelBoardRow } from "@/lib/duelApi";
import { gradient } from "@/theme";
import { useSwipe } from "@/lib/useSwipe";
import { useIsFamily } from "@/lib/useEdition";
import { useFlip, type FlipMove } from "@/lib/useFlip";
import { CountUp, flipRowSx, Leaving, MoveMark } from "@/components/FlipRank";

const medals = ["🥇", "🥈", "🥉"];
const PERIODS: readonly LeaderPeriod[] = ["week", "month", "all"];
/** Boards below the period: all players individually, grouped by department, grouped by location, "1:1" (duels
 *  played / won). Family tenants additionally get "household" (households, "Familie <surname>") right after the
 *  players. */
const BOARDS = ["players", "department", "location", "duels"] as const;
const FAMILY_BOARDS = ["players", "household", "department", "location", "duels"] as const;
type Board = (typeof FAMILY_BOARDS)[number];
/** Group boards → API grouping; family tenants group by household, residence and family name instead. */
const GROUP_BY: Record<Exclude<Board, "players" | "duels">, { company: LeaderGroup; family: LeaderGroup }> = {
  household: { company: "family", family: "family" }, // family tenants only
  department: { company: "department", family: "residence" },
  location: { company: "location", family: "surname" },
};

function Row({ r, me, locale, moved, flipRef, testId = "leader-row" }: { r: LeaderRow; me: boolean; locale: string;
  moved?: FlipMove | null; flipRef?: (el: HTMLElement | null) => void; testId?: string }) {
  const t = useTranslations("common");
  return (
    <Stack direction="row" spacing={1.5} component={Link} href={`/people/${r.userId}`} data-testid={testId} ref={flipRef}
      data-moved={moved ?? undefined}
      sx={{ alignItems: "center", py: 1, px: 1.5, borderRadius: 1, bgcolor: me ? "action.selected" : "background.paper", textDecoration: "none", color: "inherit", "&:hover": { bgcolor: "action.hover" }, ...flipRowSx }}>
      <Stack sx={{ width: 28, alignItems: "center", flexShrink: 0 }}>
        <Typography sx={{ fontWeight: 800, color: "text.secondary", lineHeight: 1.2 }}>{r.rank}</Typography>
        <Box sx={{ height: 0, overflow: "visible", display: "flex", justifyContent: "center" }}><MoveMark dir={moved} /></Box>
      </Stack>
      <PersonAvatar name={r.name} photo={r.photo} size={40} />
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Box sx={{ display: "flex", alignItems: "center", minWidth: 0 }}>
          <Typography sx={{ fontWeight: me ? 800 : 600 }} noWrap>{r.name}</Typography><KidsBadge kids={r.kids} />
        </Box>
        <Typography variant="caption" color="text.secondary" noWrap component="div">{r.department ? `${r.department} · ` : ""}{t("level")} {r.level}</Typography>
      </Box>
      <Typography sx={{ fontWeight: 800 }} data-testid="leader-points"><CountUp value={r.points} locale={locale} /></Typography>
    </Stack>
  );
}

/** One row of the "1:1" board: place, player, duels played, wins. */
function DuelRow({ r, me }: { r: DuelBoardRow; me: boolean }) {
  const t = useTranslations("leaderboard");
  return (
    <Stack direction="row" spacing={1.5} component={Link} href={`/people/${r.userId}`} data-testid="duel-board-row"
      sx={{ alignItems: "center", py: 1, px: 1.5, borderRadius: 1, bgcolor: me ? "action.selected" : "background.paper", textDecoration: "none", color: "inherit", "&:hover": { bgcolor: "action.hover" } }}>
      <Typography sx={{ width: 28, fontWeight: 800, textAlign: "center", flexShrink: 0 }}>{r.rank <= 3 ? medals[r.rank - 1] : r.rank}</Typography>
      <PersonAvatar name={r.name} photo={r.photo} size={40} />
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Box sx={{ display: "flex", alignItems: "center", minWidth: 0 }}>
          <Typography sx={{ fontWeight: me ? 800 : 600 }} noWrap>{r.name}</Typography><KidsBadge kids={r.kids} />
        </Box>
        <Typography variant="caption" color="text.secondary" component="div" data-testid="duel-board-played">{t("duelsPlayed", { count: r.played })}</Typography>
      </Box>
      <Typography sx={{ fontWeight: 800, whiteSpace: "nowrap" }} data-testid="duel-board-wins">{t("duelWins", { count: r.wins })}</Typography>
    </Stack>
  );
}

export default function LeaderboardPage() {
  const t = useTranslations("leaderboard");
  const tc = useTranslations("common");
  const locale = useLocale();
  const [period, setPeriod] = useState<LeaderPeriod>("week");
  const emptyKey = period === "week" ? "emptyWeek" : period === "month" ? "emptyMonth" : "empty";
  const [board, setBoard] = useState<Board>("players");
  const family = useIsFamily();
  const boards: readonly Board[] = family ? FAMILY_BOARDS : BOARDS;
  const duelBoard = board === "duels";
  const groupBoard = board !== "players" && !duelBoard;
  const householdBoard = board === "household";
  // Swiping switches the period (left = next, right = previous)
  const step = (d: number) => setPeriod((cur) => PERIODS[Math.min(PERIODS.length - 1, Math.max(0, PERIODS.indexOf(cur) + d))]);
  useSwipe({ left: () => step(1), right: () => step(-1) });
  const { data: me } = useMeQuery();
  const { data, isLoading } = useLeaderboardQuery(period, { skip: groupBoard || duelBoard });
  const { data: depts, isLoading: deptsLoading } = useDeptLeaderboardQuery(
    { period, by: groupBoard ? GROUP_BY[board as keyof typeof GROUP_BY][family ? "family" : "company"] : undefined }, { skip: !groupBoard });
  const { data: duels, isLoading: duelsLoading } = useDuelLeaderboardQuery(period, { skip: !duelBoard });
  const rows = data?.rows ?? [];
  const podium = rows.slice(0, 3);
  // Live order changes (realtime "leaderboard" → refetch): rows glide to their new place; period/board switch = instant
  const flip = useFlip(rows, (r) => r.userId, { reset: `${period}/${board}` });

  return (
    <Stack spacing={2}>
      <Stack>
        <Typography variant="h4">{t("title")}</Typography>
        {me && <Typography color="text.secondary" data-testid="leaderboard-tenant">{me.tenant.name}</Typography>}
      </Stack>
      <Tabs value={period} onChange={(_, v) => setPeriod(v)} variant="fullWidth" data-testid="leaderboard-periods">
        {PERIODS.map((p) => <Tab key={p} value={p} label={t(p)} data-testid={`period-${p}`} />)}
      </Tabs>
      <ToggleButtonGroup exclusive fullWidth size="small" color="primary" value={board} aria-label={t("boardsLabel")}
        onChange={(_, v: Board | null) => v && setBoard(v)} data-testid="leaderboard-boards">
        {boards.map((b) => (
          <ToggleButton key={b} value={b} data-testid={`board-${b}`} sx={{ textTransform: "none", fontWeight: 700 }}>{t(`boards.${b}`)}</ToggleButton>
        ))}
      </ToggleButtonGroup>

      {duelBoard ? (
        duelsLoading ? <Skeleton variant="rounded" height={300} /> : (
          <>
            <Card data-testid="duel-board">
              <CardContent sx={{ px: 1 }}>
                {duels?.rows.length === 0 && <Typography color="text.secondary" sx={{ px: 1 }}>{t("duelsEmpty")}</Typography>}
                {duels?.rows.map((r) => <DuelRow key={r.userId} r={r} me={r.userId === me?.user.id} />)}
              </CardContent>
            </Card>
            {duels?.me && !duels.rows.some((r) => r.userId === duels.me!.userId) && (
              <Paper elevation={6} sx={{ position: "sticky", bottom: 80, px: 1 }}><DuelRow r={duels.me} me /></Paper>
            )}
          </>
        )
      ) : groupBoard ? (
        deptsLoading ? <Skeleton variant="rounded" height={300} /> : <Card data-testid="group-board">
          <CardContent>
            {depts?.rows.length === 0 && <Typography color="text.secondary">{t(emptyKey)}</Typography>}
            {depts?.rows.map((d, i) => {
              const name = d.name ?? d.department;
              return (
              <Stack key={d.key ?? d.department} direction="row" spacing={1.5} sx={{ alignItems: "center", py: 1 }} data-testid="group-row">
                <Typography sx={{ width: 28, fontWeight: 800, textAlign: "center" }}>{medals[i] ?? i + 1}</Typography>
                <Box sx={{ flex: 1 }}>
                  <Typography sx={{ fontWeight: 700 }}>
                    {householdBoard ? (name ? t("householdName", { name }) : t("householdUnnamed")) : name}
                  </Typography>
                  <Typography variant="caption" color="text.secondary">
                    {t("players", { count: d.players })} · {t("perPlayer", { value: Math.round(d.perPlayer) })}
                  </Typography>
                </Box>
                <Typography sx={{ fontWeight: 800 }}>{d.points.toLocaleString(locale)}</Typography>
              </Stack>
              );
            })}
          </CardContent>
        </Card>
      ) : isLoading ? (
        <Skeleton variant="rounded" height={300} />
      ) : rows.length === 0 ? (
        <Card><CardContent><Typography color="text.secondary" data-testid="leaderboard-empty">{t(emptyKey)}</Typography></CardContent></Card>
      ) : (
        <>
          <Stack spacing={2} ref={flip.containerRef} data-testid="leader-board">
          <Paper sx={{ background: "var(--gw-panel-bg)", color: "var(--gw-panel-fg)", borderTop: "var(--gw-hero-border)", borderImage: `${gradient} 1`, borderImageSlice: "6 0 0 0", p: 2, display: "grid", gridTemplateColumns: "1fr 1fr 1fr", alignItems: "end", gap: 1 }}>
            {[1, 0, 2].map((idx) => {
              const r = podium[idx];
              if (!r) return <Box key={idx} />;
              const size = idx === 0 ? 72 : 56;
              const moved = flip.moved.get(r.userId);
              return (
                <Stack key={r.userId} spacing={0.5} component={Link} href={`/people/${r.userId}`} ref={flip.ref(r.userId)}
                  data-testid="podium-place" data-flip-hop="22" data-moved={moved}
                  sx={{ alignItems: "center", textAlign: "center", pb: idx === 0 ? 2 : 0, textDecoration: "none", color: "inherit", position: "relative", minWidth: 0 }}>
                  <Typography fontSize={idx === 0 ? 30 : 24}>{medals[idx]}</Typography>
                  <PersonAvatar name={r.name} photo={r.photo} size={size} sx={{ border: "3px solid #fff",
                    ...(moved === "up" && { boxShadow: "0 0 0 3px var(--mui-palette-success-light), 0 0 18px 4px rgba(var(--mui-palette-success-mainChannel) / .6)", transition: "box-shadow 1.5s", "@media (prefers-reduced-motion: reduce)": { transition: "none" } }) }} />
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "center", maxWidth: "100%", minWidth: 0 }}>
                    <Typography variant="body2" sx={{ fontWeight: 700 }} noWrap>{r.name.split(" ")[0]}</Typography><KidsBadge kids={r.kids} />
                  </Box>
                  <Typography variant="caption" sx={{ opacity: 0.85, lineHeight: 1.1, mt: "-2px !important" }} data-testid="podium-level">{tc("level")} {r.level}</Typography>
                  <Chip size="small" label={<CountUp value={r.points} locale={locale} />} sx={{ bgcolor: "rgba(255,255,255,.25)", color: "#fff" }} />
                  <Box sx={{ position: "absolute", top: 0, right: 4 }}><MoveMark dir={moved} /></Box>
                </Stack>
              );
            })}
          </Paper>
          <Card sx={{ overflow: "visible" }}>
            <CardContent sx={{ px: 1 }}>
              {rows.slice(3).map((r) => <Row key={r.userId} r={r} me={r.userId === me?.user.id} locale={locale}
                moved={flip.moved.get(r.userId)} flipRef={flip.ref(r.userId)} />)}
              {flip.leaving.map(({ key, item }) => (
                <Leaving key={`leaving-${key}`}><Row r={item} me={false} locale={locale} testId="leader-row-leaving" /></Leaving>
              ))}
            </CardContent>
          </Card>
          </Stack>
          {data?.me && !rows.some((r) => r.userId === data.me!.userId) && (
            <Paper elevation={6} sx={{ position: "sticky", bottom: 80, px: 1 }}>
              <Row r={data.me} me locale={locale} />
            </Paper>
          )}
        </>
      )}
    </Stack>
  );
}
