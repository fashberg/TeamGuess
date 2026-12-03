"use client";
// Game hub ("Spiel" in the bottom navigation): play now, 1:1 duel (with the waiting list), leaderboard, own questions
// and – for moderators/admins – the moderation area. The pages themselves keep their routes (/play, /duel …).
import Link from "next/link";
import type { ReactNode } from "react";
import { useTranslations } from "next-intl";
import { AvatarGroup, Box, Button, Card, CardActionArea, CardContent, Stack, Typography } from "@mui/material";
import PlayArrowRoundedIcon from "@mui/icons-material/PlayArrowRounded";
import EmojiEventsRoundedIcon from "@mui/icons-material/EmojiEventsRounded";
import QuestionMarkRoundedIcon from "@mui/icons-material/QuestionMarkRounded";
import FactCheckRoundedIcon from "@mui/icons-material/FactCheckRounded";
import ChevronRightRoundedIcon from "@mui/icons-material/ChevronRightRounded";
import { useMeQuery } from "@/lib/api";
import { duelActive, useDuelStateQuery } from "@/lib/duelApi";
import { hasAdminAccess } from "@/lib/types";
import { heroSx, gradientText } from "@/theme";
import DuelIcon from "@/components/duel/DuelIcon";
import PersonAvatar from "@/components/PersonAvatar";
import { withTeddy } from "@/components/KidsBadge";
import OptedOutNotice, { isOptedOut } from "@/components/OptedOutNotice";
import NotReleasedNotice, { isEmployee } from "@/components/NotReleasedNotice";

export default function GameHubPage() {
  const t = useTranslations("gameHub");
  const td = useTranslations("duel");
  const { data: me } = useMeQuery();
  const optedOut = isOptedOut(me);
  const employee = isEmployee(me);
  const canDuel = !!me && !optedOut && !employee && !me.teamSetup?.blocked;
  // admin mode: the card still shows (the duel page switches admin mode off), only the waiting list isn't loaded
  const { data: duelState, error: duelError } = useDuelStateQuery(undefined,
    { skip: !canDuel || !!me?.adminMode?.on, pollingInterval: 30_000, skipPollingIfUnfocused: true });
  if (!me) return null;
  const staff = hasAdminAccess(me.user.role);

  const moderation = staff && (
    <HubTile href="/admin" icon={<FactCheckRoundedIcon color="primary" />} title={t("moderation")} text={t("moderationText")} testId="game-moderation" />
  );
  if (optedOut) return <Stack spacing={2}><OptedOutNotice me={me} />{moderation}</Stack>;
  if (employee) {
    return (
      <Stack spacing={2}>
        <NotReleasedNotice me={me} />
        <HubTile href="/leaderboard" icon={<EmojiEventsRoundedIcon color="primary" />} title={t("leaderboard")} text={t("leaderboardText")} testId="game-leaderboard" />
        {moderation}
      </Stack>
    );
  }

  const duel = duelState?.duel;
  const active = duelActive(duel);
  const players = duelState?.queue.players ?? [];
  const waiting = !active && players.length > 0;
  const duelAllowed = canDuel && (duelError as { status?: number } | undefined)?.status !== 403;

  return (
    <Stack spacing={2} data-testid="game-hub">
      <Typography variant="h4" sx={{ fontWeight: 800, ...gradientText }}>{t("title")}</Typography>
      <Card sx={heroSx}>
        <CardContent sx={{ p: 3 }}>
          <Typography variant="h5">{t("playTitle")}</Typography>
          <Typography sx={{ mt: 1, opacity: 0.9 }}>{t("playText")}</Typography>
          <Button component={Link} href="/play" size="large" variant="contained" startIcon={<PlayArrowRoundedIcon />} fullWidth
            disabled={me.teamSetup?.blocked} data-testid="game-play"
            sx={{ mt: 2, background: "var(--gw-hero-btn-bg)", color: "var(--gw-hero-btn-fg)", "&:hover": { background: "var(--gw-hero-btn-bg)", opacity: 0.92 } }}>
            {t("play")}
          </Button>
        </CardContent>
      </Card>

      {duelAllowed && (
        <Card data-testid="game-duel" data-waiting={waiting || undefined}
          sx={waiting ? { outline: 2, outlineColor: "secondary.main", outlineOffset: -2 } : undefined}>
          <CardActionArea component={Link} href="/duel" data-testid="game-duel-link">
            <CardContent>
              <Stack direction="row" spacing={1.5} sx={{ alignItems: "center" }}>
                <DuelIcon color="secondary" fontSize="large" />
                <Box sx={{ flex: 1, minWidth: 0 }}>
                  <Typography variant="h6">{t("duel")}</Typography>
                  <Typography variant="body2" color={waiting ? "secondary.main" : "text.secondary"} sx={{ fontWeight: waiting ? 700 : 400 }}
                    data-testid="game-duel-status">
                    {active ? td("homeActive", { name: withTeddy(duel.opponent.name, duel.opponent.kids) })
                      : players.length === 0 ? t("duelNobody")
                        : players.length === 1 ? td("homeWaitingOne", { name: withTeddy(players[0].name, players[0].kids) })
                          : td("homeWaitingMany", { name: withTeddy(players[0].name, players[0].kids), count: players.length - 1 })}
                  </Typography>
                </Box>
                {waiting && (
                  <AvatarGroup max={3} sx={{ flexShrink: 0, "& .MuiAvatar-root": { width: 36, height: 36, fontSize: 14 } }}>
                    {players.map((p) => <PersonAvatar key={p.userId} name={p.name} photo={p.photo} size={36} peek={false} />)}
                  </AvatarGroup>
                )}
                <ChevronRightRoundedIcon color="action" />
              </Stack>
            </CardContent>
          </CardActionArea>
        </Card>
      )}

      <HubTile href="/leaderboard" icon={<EmojiEventsRoundedIcon color="primary" />} title={t("leaderboard")} text={t("leaderboardText")} testId="game-leaderboard" />
      <HubTile href="/my-questions" icon={<QuestionMarkRoundedIcon color="primary" />} title={t("questions")}
        text={me.stats.credits > 0 ? t("questionsCredits", { count: me.stats.credits }) : t("questionsText")} testId="game-questions" />
      {moderation}
    </Stack>
  );
}

function HubTile({ href, icon, title, text, testId }: { href: string; icon: ReactNode; title: string; text: string; testId: string }) {
  return (
    <Card>
      <CardActionArea component={Link} href={href} data-testid={testId}>
        <CardContent>
          <Stack direction="row" spacing={1.5} sx={{ alignItems: "center" }}>
            <Box sx={{ display: "grid", placeItems: "center", fontSize: 35, "& .MuiSvgIcon-root": { fontSize: 32 } }}>{icon}</Box>
            <Box sx={{ flex: 1, minWidth: 0 }}>
              <Typography variant="h6">{title}</Typography>
              <Typography variant="body2" color="text.secondary">{text}</Typography>
            </Box>
            <ChevronRightRoundedIcon color="action" />
          </Stack>
        </CardContent>
      </CardActionArea>
    </Card>
  );
}
