"use client";
// Home page tiles: daily streak bonus, invite colleagues, About.
import { useEffect, useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import {
  Box, Button, Card, CardActionArea, CardContent, Dialog, DialogContent, IconButton, LinearProgress, Stack, Tooltip, Typography, Zoom,
} from "@mui/material";
import LocalFireDepartmentRoundedIcon from "@mui/icons-material/LocalFireDepartmentRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import GroupAddRoundedIcon from "@mui/icons-material/GroupAddRounded";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import ShareRoundedIcon from "@mui/icons-material/ShareRounded";
import InfoOutlinedIcon from "@mui/icons-material/InfoOutlined";
import HelpOutlineRoundedIcon from "@mui/icons-material/HelpOutlineRounded";
import PlayArrowRoundedIcon from "@mui/icons-material/PlayArrowRounded";
import { useMeQuery, useMyReferralQuery } from "@/lib/api";
import { useEdition } from "@/lib/useEdition";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import type { DailyOffer } from "@/lib/types";
import { gradientText } from "@/theme";

const SEEN_KEY = "tg_daily_seen";

export function DailyBonusCard({ daily }: { daily: DailyOffer }) {
  const t = useTranslations("daily");
  const [open, setOpen] = useState(false);
  const left = Math.max(0, daily.needed - daily.answeredToday);
  const active = daily.bonus > 0 && !daily.claimed;

  // Show as a notice once a day when opening the app
  useEffect(() => {
    if (!active || left === 0) return;
    const today = new Date().toISOString().slice(0, 10);
    try {
      if (localStorage.getItem(SEEN_KEY) === today) return;
      localStorage.setItem(SEEN_KEY, today);
    } catch { /* no storage: show anyway */ }
    setOpen(true);
  }, [active, left]);

  const playedToday = daily.answeredToday > 0;
  // Day 1 without playing today: nothing to show yet
  if (daily.bonus === 0 && !playedToday) return null;
  const days = playedToday ? daily.streak : daily.streak - 1; // streak reached so far
  const tomorrow = daily.tomorrowBonus;                      // bonus tomorrow if played today (backend rules)
  const showTomorrow = daily.claimed || daily.bonus === 0;
  return (
    <>
      <Card data-testid="daily-card" sx={{ borderColor: "warning.main", borderWidth: active ? 2 : 1 }}>
        <CardContent>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
            {daily.claimed ? <CheckCircleRoundedIcon color="success" /> : <LocalFireDepartmentRoundedIcon color="warning" />}
            <Box sx={{ flex: 1, minWidth: 0 }}>
              <Typography variant="h6">{daily.bonus > 0 ? t("title", { day: daily.streak }) : t("already", { days })}</Typography>
              {days > 0 && daily.bonus > 0 && <Typography variant="caption" color="text.secondary" data-testid="daily-days">{t("already", { days })}</Typography>}
            </Box>
            <Box sx={{ textAlign: "right" }}>
              <Typography variant="h5" sx={{ ...gradientText, lineHeight: 1.1 }} data-testid="daily-points">
                +{showTomorrow ? tomorrow : daily.bonus}
              </Typography>
              {showTomorrow && <Typography variant="caption" color="text.secondary">{t("tomorrowLabel")}</Typography>}
            </Box>
          </Stack>
          {daily.claimed && <Typography color="text.secondary">{t("claimed", { points: daily.bonus })}</Typography>}
          {showTomorrow && <Typography sx={{ mt: daily.claimed ? 0.5 : 0, fontWeight: 600 }} data-testid="daily-tomorrow">
            {t("tomorrow", { needed: daily.needed, points: tomorrow })}</Typography>}
          {active && (
            <>
              <Typography>{t("offer", { day: daily.streak, points: daily.bonus, needed: daily.needed })}</Typography>
              <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", mt: 1.5 }}>
                <LinearProgress variant="determinate" color="warning" value={(Math.min(daily.answeredToday, daily.needed) / daily.needed) * 100}
                  sx={{ flex: 1, height: 10, borderRadius: 5 }} />
                <Typography variant="body2" sx={{ fontWeight: 700 }}>{Math.min(daily.answeredToday, daily.needed)}/{daily.needed}</Typography>
              </Stack>
              {daily.streak < 5 && <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 1 }}>
                {t("next", { points: tomorrow })}</Typography>}
            </>
          )}
        </CardContent>
      </Card>
      <Dialog open={open} onClose={() => setOpen(false)} slots={{ transition: Zoom }} data-testid="daily-dialog">
        <DialogContent sx={{ textAlign: "center", p: 4 }}>
          <Typography variant="h3" sx={{ mb: 1 }}>🔥</Typography>
          <Typography variant="h5" sx={{ ...gradientText }}>{t("dialogTitle", { day: daily.streak })}</Typography>
          <Typography sx={{ mt: 1.5 }}>{t("dialogText", { points: daily.bonus, needed: left })}</Typography>
          <Stack spacing={1} sx={{ mt: 3 }}>
            <Button component={Link} href="/play" variant="contained" size="large" startIcon={<PlayArrowRoundedIcon />}>{t("dialogPlay")}</Button>
            <Button onClick={() => setOpen(false)}>{t("dialogLater")}</Button>
          </Stack>
        </DialogContent>
      </Dialog>
    </>
  );
}

export function InviteCard() {
  const t = useTranslations("invite");
  const locale = useLocale();
  const dispatch = useAppDispatch();
  const { data } = useMyReferralQuery();
  const edition = useEdition(); // family tenants: "invite family members"
  const [showQr, setShowQr] = useState(false);
  const { data: me } = useMeQuery();
  const beta = me?.tenant.status === "beta"; // closed beta: only admins invite → card greyed out, link/QR blurred
  // Jump from "How it works" (/#invite): card only exists after loading → then scroll to it
  useEffect(() => {
    if (data && window.location.hash === "#invite") {
      setTimeout(() => document.getElementById("invite")?.scrollIntoView({ behavior: "smooth", block: "start" }), 50);
    }
  }, [data]);
  if (!data) return null;

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(data.link);
      dispatch(pushToast({ message: t("copied"), severity: "success" }));
    } catch { /* clipboard not available */ }
  };
  const share = async () => {
    try { await navigator.share({ title: "TeamGuess", text: t("shareText", { edition }), url: data.link }); } catch { /* cancelled */ }
  };

  return (
    <Card id="invite" data-testid="invite-card" data-disabled={beta || undefined} sx={{ scrollMarginTop: 72 }}>
      <CardContent>
        <Box sx={beta ? { opacity: 0.5, filter: "grayscale(1)" } : undefined}>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <GroupAddRoundedIcon color="primary" />
          <Typography variant="h6" sx={{ flex: 1 }}>{t("title", { edition })}</Typography>
          <Typography variant="h6" sx={{ ...gradientText }}>+{data.points}</Typography>
        </Stack>
        <Typography color="text.secondary">{t("text", { points: data.points, edition })}</Typography>
        <Stack direction="row" spacing={2} sx={{ mt: 2, alignItems: "center" }}>
          <Box component="img" src={data.qr} alt={t("qrAlt")} onClick={beta ? undefined : () => setShowQr(true)} data-testid="invite-qr"
            sx={{ width: 96, height: 96, borderRadius: "4px", bgcolor: "#fff", p: 0.5, cursor: beta ? "default" : "zoom-in", flexShrink: 0,
              ...(beta && { filter: "blur(5px)", pointerEvents: "none", userSelect: "none" }) }} />
          <Stack spacing={1} sx={{ minWidth: 0, flex: 1 }}>
            <Typography variant="caption" data-testid="invite-link" aria-hidden={beta || undefined}
              sx={{ fontFamily: "monospace", overflowWrap: "anywhere", ...(beta && { filter: "blur(4px)", userSelect: "none" }) }}>{data.link}</Typography>
            <Stack direction="row" spacing={1}>
              <Tooltip title={t("copy")}><span><IconButton size="small" onClick={copy} disabled={beta} data-testid="invite-copy">
                <ContentCopyRoundedIcon fontSize="small" /></IconButton></span></Tooltip>
              {typeof navigator !== "undefined" && "share" in navigator && (
                <Tooltip title={t("share")}><span><IconButton size="small" onClick={share} disabled={beta}><ShareRoundedIcon fontSize="small" /></IconButton></span></Tooltip>
              )}
            </Stack>
          </Stack>
        </Stack>
        </Box>
        {beta && (
          <Typography variant="caption" sx={{ display: "block", mt: 1, color: "warning.main", fontWeight: 600 }} data-testid="invite-beta-disabled">
            {t("betaDisabled")}</Typography>
        )}
        <Button component={Link} href="/profile#invited" size="small" sx={{ mt: 1.5, px: 0 }} data-testid="invite-earned">
          {t("earned", { points: data.earned.toLocaleString(locale), count: data.count })} →
        </Button>
      </CardContent>
      <Dialog open={showQr} onClose={() => setShowQr(false)}>
        <DialogContent sx={{ textAlign: "center" }}>
          <Box component="img" src={data.qr} alt={t("qrAlt")} sx={{ width: "min(320px, 80vw)", bgcolor: "#fff", borderRadius: "4px" }} />
          <Typography sx={{ mt: 1 }}>{t("scan")}</Typography>
        </DialogContent>
      </Dialog>
    </Card>
  );
}

export function HelpTile() {
  const t = useTranslations("help");
  return (
    <Card variant="outlined" data-testid="help-tile">
      <CardActionArea component={Link} href="/help">
        <CardContent sx={{ display: "flex", alignItems: "center", gap: 1.5 }}>
          <HelpOutlineRoundedIcon color="action" />
          <Box sx={{ flex: 1 }}>
            <Typography sx={{ fontWeight: 700 }}>{t("tileTitle")}</Typography>
            <Typography variant="body2" color="text.secondary">{t("tileText")}</Typography>
          </Box>
          <Typography color="text.secondary">→</Typography>
        </CardContent>
      </CardActionArea>
    </Card>
  );
}

export function AboutTile() {
  const t = useTranslations("about");
  return (
    <Card variant="outlined" data-testid="about-tile">
      <CardActionArea component={Link} href="/about">
        <CardContent sx={{ display: "flex", alignItems: "center", gap: 1.5 }}>
          <InfoOutlinedIcon color="action" />
          <Box sx={{ flex: 1 }}>
            <Typography sx={{ fontWeight: 700 }}>{t("tileTitle")}</Typography>
            <Typography variant="body2" color="text.secondary">{t("tileText")}</Typography>
          </Box>
          <Typography color="text.secondary">→</Typography>
        </CardContent>
      </CardActionArea>
    </Card>
  );
}
