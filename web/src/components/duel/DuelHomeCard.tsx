"use client";
// Home page card "Up for a 1:1?" → /duel; while a duel is pending/running it offers to continue it. When someone is
// on the waiting list, the card is highlighted and shows who is waiting (photos + name).
import Link from "next/link";
import { useTranslations } from "next-intl";
import { AvatarGroup, Button, Card, CardContent, Stack, Typography } from "@mui/material";
import DuelIcon from "@/components/duel/DuelIcon";
import PersonAvatar from "@/components/PersonAvatar";
import { DUEL_BONUS, duelActive, useDuelStateQuery } from "@/lib/duelApi";
import { withTeddy } from "@/components/KidsBadge";

// fallback only: the realtime hint "duel_queue" (tenant-wide) triggers the refetch when the waiting list changes
const POLL_MS = 30_000;

/** New players see the card only after answering this many questions (the game hub still offers the 1:1). */
export const DUEL_HOME_MIN_ANSWERED = 10;

/** `skip`: don't load the state (e.g. staff in admin mode – the duel page switches it off, like /play).
 *  `newPlayer`: fewer than DUEL_HOME_MIN_ANSWERED answers → no card unless a duel of theirs is pending/running. */
export default function DuelHomeCard({ skip, newPlayer }: { skip?: boolean; newPlayer?: boolean }) {
  const t = useTranslations("duel");
  const { data, error } = useDuelStateQuery(undefined, { pollingInterval: POLL_MS, skipPollingIfUnfocused: true, skip });
  // not allowed to duel (e.g. role/opt-out decided server-side) → no card
  if ((error as { status?: number } | undefined)?.status === 403) return null;
  const duel = data?.duel;
  const active = duelActive(duel);
  if (newPlayer && !active) return null;
  // on the waiting list myself → the app-wide banner (DuelQueueBanner) says it all
  if (data?.queue.joined && !active) return null;
  const players = data?.queue.players ?? [];
  const waiting = !active && players.length > 0;
  return (
    <Card data-testid="duel-home-card" data-waiting={waiting || undefined}
      sx={waiting ? { outline: 2, outlineColor: "secondary.main", outlineOffset: -2 } : undefined}>
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <DuelIcon color="secondary" />
          <Typography variant="h6">{t("homeTitle")}</Typography>
        </Stack>
        {waiting && (
          <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", mb: 1.5 }} data-testid="duel-home-waiting">
            <AvatarGroup max={4} sx={{ flexShrink: 0, "& .MuiAvatar-root": { width: 44, height: 44, fontSize: 16 } }}>
              {players.map((p) => <PersonAvatar key={p.userId} name={p.name} photo={p.photo} size={44} peek={false} />)}
            </AvatarGroup>
            <Typography sx={{ fontWeight: 700 }} color="secondary.main">
              {players.length === 1
                ? t("homeWaitingOne", { name: withTeddy(players[0].name, players[0].kids) })
                : t("homeWaitingMany", { name: withTeddy(players[0].name, players[0].kids), count: players.length - 1 })}
            </Typography>
          </Stack>
        )}
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} sx={{ alignItems: { sm: "center" }, justifyContent: "space-between" }}>
          <Typography color="text.secondary">
            {active ? t("homeActive", { name: withTeddy(duel.opponent.name, duel.opponent.kids) }) : t("homeText", { bonus: DUEL_BONUS })}
          </Typography>
          <Button component={Link} href="/duel" variant="contained" color="secondary" sx={{ flexShrink: 0 }} data-testid="duel-home-button">
            {active ? t("homeContinue") : waiting ? t("homeChallenge") : t("homePlay")}
          </Button>
        </Stack>
      </CardContent>
    </Card>
  );
}
