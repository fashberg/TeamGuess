"use client";
// Side-by-side score table of a 1:1 duel: me left, opponent right, one row per question with a green/red mark on
// each side and the question number in the middle. Fills up row by row (rounds), the current row shows who already
// answered (without revealing whether it was right).
import { useTranslations } from "next-intl";
import { Box, Card, CardContent, Stack, Typography } from "@mui/material";
import CheckRoundedIcon from "@mui/icons-material/CheckRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import MoreHorizRoundedIcon from "@mui/icons-material/MoreHorizRounded";
import PersonAvatar from "@/components/PersonAvatar";
import type { Duel, DuelRoundSide } from "@/lib/duelApi";
import KidsBadge from "@/components/KidsBadge";

type Mark = { side?: DuelRoundSide; answered?: boolean; current?: boolean };

function Cell({ mark, testId }: { mark: Mark; testId: string }) {
  const { side, answered, current } = mark;
  const state = side ? (side.correct ? "correct" : "wrong") : answered ? "answered" : current ? "current" : "open";
  return (
    <Box data-testid={testId} data-state={state} sx={{
      height: 26, borderRadius: 0.5, display: "grid", placeItems: "center", color: "#fff",
      bgcolor: side ? (side.correct ? "success.main" : "error.main") : "action.hover",
      outline: current && !side ? 1 : 0, outlineColor: "divider", transition: "background-color .3s",
    }}>
      {side ? (
        <Stack direction="row" spacing={0.5} sx={{ alignItems: "center" }}>
          {side.correct ? <CheckRoundedIcon sx={{ fontSize: 18 }} /> : <CloseRoundedIcon sx={{ fontSize: 18 }} />}
          {side.correct && side.points > 0 && <Typography sx={{ fontSize: 12, fontWeight: 700 }}>+{side.points}</Typography>}
        </Stack>
      ) : answered ? <MoreHorizRoundedIcon sx={{ fontSize: 18, color: "text.secondary" }} /> : null}
    </Box>
  );
}

export default function DuelScoreTable({ duel }: { duel: Duel }) {
  const t = useTranslations("duel");
  const rounds = duel.rounds ?? [];
  const live = duel.status === "running" && duel.phase === "question";
  // winner bonus (+250) as an extra row below the rounds, included in the winner's total
  const bonus = duel.status === "finished" && duel.winner ? (duel.bonus ?? 0) : 0;
  const bonusOf = (p: Duel["me"]) => (bonus > 0 && duel.winner === p.userId ? bonus : 0);
  const bonusCell = (p: Duel["me"], testId: string) => (
    <Box key={testId} data-testid={testId} sx={{ height: 30, display: "grid", placeItems: "center" }}>
      {bonusOf(p) > 0 && (
        <Typography sx={{ fontWeight: 900, fontSize: 18, color: "success.main" }}>+{bonusOf(p)}</Typography>
      )}
    </Box>
  );
  const head = (p: Duel["me"], right: boolean, testId: string) => (
    <Stack direction={right ? "row-reverse" : "row"} spacing={1} sx={{ alignItems: "center", minWidth: 0 }} data-testid={testId}>
      <PersonAvatar name={p.name} photo={p.photo} size={32} />
      <Box sx={{ minWidth: 0, textAlign: right ? "right" : "left" }}>
        <Box sx={{ display: "flex", alignItems: "center", minWidth: 0, justifyContent: right ? "flex-end" : "flex-start" }}>
          <Typography noWrap sx={{ fontWeight: 700, fontSize: 14, lineHeight: 1.2 }}>{p.name}</Typography><KidsBadge kids={p.kids} />
        </Box>
        <Typography variant="caption" color="text.secondary">{t("points", { points: p.points + bonusOf(p) })}</Typography>
      </Box>
    </Stack>
  );
  return (
    <Card data-testid="duel-score">
      <CardContent sx={{ p: 1.5, "&:last-child": { pb: 1.5 } }}>
        <Box sx={{ display: "grid", gridTemplateColumns: "minmax(0, 1fr) auto minmax(0, 1fr)", columnGap: 1, rowGap: 0.5, alignItems: "center" }}>
          {head(duel.me, false, "duel-score-me")}
          <Typography sx={{ fontWeight: 800, fontSize: 18, px: 0.5, whiteSpace: "nowrap" }} data-testid="duel-score-total">
            {duel.me.correct} : {duel.opponent.correct}
          </Typography>
          {head(duel.opponent, true, "duel-score-opponent")}
          {Array.from({ length: duel.total }, (_, i) => {
            const r = rounds.find((x) => x.index === i);
            const current = live && i === duel.index;
            return [
              <Cell key={`m${i}`} testId={`duel-row-${i}-me`}
                mark={{ side: r?.me, current, answered: current && !!duel.answered?.me }} />,
              <Typography key={`n${i}`} sx={{ textAlign: "center", fontWeight: 700, fontSize: 13, color: current ? "primary.main" : "text.secondary", minWidth: 24 }}>
                {i + 1}
              </Typography>,
              <Cell key={`o${i}`} testId={`duel-row-${i}-opponent`}
                mark={{ side: r?.opponent, current, answered: current && !!duel.answered?.opponent }} />,
            ];
          })}
          {bonus > 0 && [
            bonusCell(duel.me, "duel-row-bonus-me"),
            <Typography key="nb" sx={{ textAlign: "center", fontWeight: 700, fontSize: 11, color: "text.secondary" }}>{t("bonusLabel")}</Typography>,
            bonusCell(duel.opponent, "duel-row-bonus-opponent"),
          ]}
        </Box>
      </CardContent>
    </Card>
  );
}
