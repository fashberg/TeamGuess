"use client";
// Kids mode switch (family tenants, players under 14) on the profile page. Turning it on needs no confirmation;
// turning it off hides the separate kids-mode score (shown to the player as forfeiting it), so it asks first (PUT { kidsMode: false, forfeitPoints: true }).
import { useEffect, useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardContent, Dialog, DialogActions, DialogContent, DialogTitle, FormControlLabel, Stack, Switch, Typography } from "@mui/material";
import ConfirmDialog from "@/components/ConfirmDialog";
import { TEDDY } from "@/components/KidsBadge";
import { errorCode, useMeQuery, usePutSettingsMutation, type ApiError } from "@/lib/api";
import { duelApi } from "@/lib/duelApi";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";

/** 409 kids_mode_forfeit_required carries the points that would be forfeited. */
const forfeitPointsOf = (e: unknown) =>
  errorCode(e) === "kids_mode_forfeit_required" ? ((e as ApiError).data as { points?: number } | undefined)?.points ?? null : null;

export default function KidsModeSetting() {
  const t = useTranslations("kids");
  const locale = useLocale();
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const [save, saveState] = usePutSettingsMutation();
  const [local, setLocal] = useState<boolean | null>(null); // optimistic, server state wins after the refetch
  const [confirmPoints, setConfirmPoints] = useState<number | null>(null); // dialog open with these points
  useEffect(() => setLocal(null), [me]);
  const km = me?.kidsMode;
  if (!me || !km) return null; // company tenants: the backend omits kidsMode
  if (km.hidden && !km.active) return null; // 16 or older by the birth date: not offered at all (14/15: shown, disabled)

  const on = local ?? km.active;
  const toast = (message: string, severity: "success" | "warning" | "info" = "success") => dispatch(pushToast({ message, severity }));
  const refreshOthers = () => dispatch(duelApi.util.invalidateTags(["Duel"])); // teddy in the duel payloads

  const turnOn = async () => {
    setLocal(true);
    try {
      await save({ ...me.settings, kidsMode: true }).unwrap();
      refreshOthers();
      toast(t("toastOn"));
    } catch (e) {
      setLocal(null);
      toast(errorCode(e) === "kids_mode_unavailable" ? t("unavailable") : t("error"), "warning");
    }
  };
  const turnOff = async () => {
    try {
      await save({ ...me.settings, kidsMode: false, forfeitPoints: true }).unwrap();
      setLocal(false);
      refreshOthers();
      toast(t("toastOff"), "info");
    } catch (e) {
      const pts = forfeitPointsOf(e);
      // stale number: confirm again with the server's value (after ConfirmDialog has closed itself)
      if (pts !== null) { setTimeout(() => setConfirmPoints(pts), 0); return; }
      toast(t("error"), "warning");
    }
  };
  // Switching off: always confirm; a stale UI that sends without forfeitPoints would get 409 + the points anyway
  // me.stats.points is the score of the current mode, i.e. the kids-mode score while kids mode is on
  const askOff = () => setConfirmPoints(me.stats.points);

  return (
    <Card data-testid="kids-mode-card">
      <CardContent>
        <FormControlLabel sx={{ alignItems: "flex-start", m: 0 }}
          control={<Switch checked={on} disabled={(!km.eligible && !on) || saveState.isLoading} data-testid="kids-mode-switch" sx={{ mt: -0.5 }}
            onChange={(e) => (e.target.checked ? void turnOn() : askOff())} />}
          label={<Stack spacing={0.5} sx={{ ml: 1 }}>
            <Typography sx={{ fontWeight: 700 }}>{t("title")} {TEDDY}</Typography>
            <Typography variant="body2" color="text.secondary">{t("explanation")}</Typography>
            <Typography variant="body2" color="warning.main" sx={{ fontWeight: 600 }} data-testid="kids-mode-forfeit-warning">{t("forfeitWarning")}</Typography>
          </Stack>} />
        {!km.eligible && (
          <Alert severity="info" sx={{ mt: 1.5 }} data-testid="kids-mode-unavailable"
            action={me.family?.personId && !km.enabled && !km.endedAt14 ? <Button color="inherit" size="small" component={Link} href="/profile/edit">{t("enterBirthDate")}</Button> : undefined}>
            {km.endedAt14 || km.enabled ? t("autoOff") : t("notEligible")}
          </Alert>
        )}
      </CardContent>
      <ConfirmDialog open={confirmPoints !== null} onClose={() => setConfirmPoints(null)} title={t("offTitle")}
        text={<Alert severity="warning" data-testid="kids-mode-off-text">{t("offText", { points: (confirmPoints ?? 0).toLocaleString(locale) })}</Alert>}
        confirmLabel={t("offConfirm")} onConfirm={turnOff} />
    </Card>
  );
}

/** Home page: one-time info toast when kids mode ended at the 14th birthday (dismissal remembered per user). */
export function KidsEndedToast() {
  const t = useTranslations("kids");
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const ended = !!me?.kidsMode?.endedAt14;
  const userId = me?.user.id;
  useEffect(() => {
    if (!ended || !userId) return;
    const key = `gw-kids-ended-14:${userId}`;
    try {
      if (localStorage.getItem(key)) return;
      localStorage.setItem(key, "1");
    } catch { return; } // no storage (private window …): the profile hint is enough
    dispatch(pushToast({ message: t("autoOff"), severity: "info" }));
  }, [ended, userId, dispatch, t]);
  return null;
}

/**
 * One-time welcome when a player plays in kids mode (e.g. a new member under 14 who just joined – the backend switches
 * kids mode on by itself): explains in simple words what is different. Remembered per user in localStorage.
 */
export function KidsIntroDialog() {
  const t = useTranslations("kids");
  const { data: me } = useMeQuery();
  const active = !!me?.kidsMode?.active;
  const userId = me?.user.id;
  const [open, setOpen] = useState(false);
  const key = `gw-kids-intro:${userId}`;
  useEffect(() => {
    if (!active || !userId) return;
    try {
      if (!localStorage.getItem(key)) setOpen(true);
    } catch { /* no storage: skip the welcome, the profile explains it */ }
  }, [active, userId, key]);
  const close = () => {
    setOpen(false);
    try { localStorage.setItem(key, "1"); } catch { /* ignore */ }
  };
  if (!open) return null;
  const points = ["introTime", "introNoRush", "introNoMinus", "introTeddy", "introScore"] as const;
  return (
    <Dialog open onClose={close} maxWidth="xs" fullWidth data-testid="kids-intro">
      <DialogTitle sx={{ fontWeight: 800 }}>{TEDDY} {t("introTitle")}</DialogTitle>
      <DialogContent>
        <Typography sx={{ mb: 1.5 }}>{t("introText")}</Typography>
        <Stack spacing={1}>
          {points.map((k) => (
            <Box key={k} sx={{ display: "flex", gap: 1, alignItems: "flex-start" }}>
              <Typography component="span" aria-hidden>✔️</Typography>
              <Typography>{t(k)}</Typography>
            </Box>
          ))}
        </Stack>
        <Typography variant="body2" color="text.secondary" sx={{ mt: 1.5 }}>{t("introProfile")}</Typography>
      </DialogContent>
      <DialogActions>
        <Button variant="contained" onClick={close} data-testid="kids-intro-ok">{t("introOk")}</Button>
      </DialogActions>
    </Dialog>
  );
}
