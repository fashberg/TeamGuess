"use client";
// Waiting list membership is app-wide: players keep playing normally while they wait for a 1:1. Mounted in AppShell:
// keeps the duel state subscribed (realtime "duel" pushes land in the cache), sends the queue heartbeat while
// joined and shows a compact banner on every page except /duel itself.
import { useEffect, useRef } from "react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useTranslations } from "next-intl";
import { Box, Button, IconButton, Tooltip, Typography } from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import DuelIcon from "@/components/duel/DuelIcon";
import { audio } from "@/lib/audio";
import { duelActive, useDuelStateQuery, useJoinDuelQueueMutation, useLeaveDuelQueueMutation } from "@/lib/duelApi";

const HEARTBEAT_MS = 20_000; // waiting list entries expire after 45 s without a heartbeat

/** `enabled`: the user can duel (player in a tenant, not opted out/unreleased, not in admin mode). */
export default function DuelQueueBanner({ enabled }: { enabled: boolean }) {
  const t = useTranslations("duel");
  const pathname = usePathname();
  const { data } = useDuelStateQuery(undefined, { skip: !enabled });
  const [join] = useJoinDuelQueueMutation();
  const [leave, leaveState] = useLeaveDuelQueueMutation();
  const waiting = enabled && !!data?.queue.joined && !duelActive(data.duel);

  // Chime when somebody new joins the waiting list while I'm on it (also on /duel; not for those already waiting)
  const seenRef = useRef<Set<string> | null>(null);
  const ids = (data?.queue.players ?? []).map((p) => p.userId).join(",");
  useEffect(() => {
    if (!waiting) { seenRef.current = null; return; }
    const now = ids ? ids.split(",") : [];
    const seen = seenRef.current;
    seenRef.current = new Set(now);
    if (seen && now.some((id) => !seen.has(id))) audio.chime();
  }, [waiting, ids]);

  // Heartbeat (also when coming back from a background tab: the entry may have expired meanwhile)
  useEffect(() => {
    if (!waiting) return;
    const beat = () => { if (document.visibilityState === "visible") void join().unwrap().catch(() => undefined); };
    const id = setInterval(beat, HEARTBEAT_MS);
    document.addEventListener("visibilitychange", beat);
    return () => { clearInterval(id); document.removeEventListener("visibilitychange", beat); };
  }, [waiting, join]);

  if (!waiting || pathname.startsWith("/duel")) return null;
  // compact single line: players keep playing below it
  return (
    <Box data-testid="duel-queue-banner" sx={{ mb: 1.5, pl: 1.25, pr: 0.5, py: 0.25, borderRadius: 1, border: 1, borderColor: "secondary.main",
      bgcolor: "background.paper", display: "flex", alignItems: "center", gap: 1, minHeight: 36 }}>
      <DuelIcon color="secondary" sx={{ fontSize: 18 }} />
      <Typography variant="body2" noWrap sx={{ flex: 1, minWidth: 0, fontWeight: 600 }}>{t("bannerText")}</Typography>
      <Button size="small" color="secondary" component={Link} href="/duel" sx={{ minWidth: 0, px: 1 }} data-testid="duel-banner-go">
        {t("bannerGo")}
      </Button>
      <Tooltip title={t("leave")}>
        <span>
          <IconButton size="small" aria-label={t("leave")} disabled={leaveState.isLoading}
            onClick={() => void leave().unwrap().catch(() => undefined)} data-testid="duel-banner-leave">
            <CloseRoundedIcon fontSize="small" />
          </IconButton>
        </span>
      </Tooltip>
    </Box>
  );
}
