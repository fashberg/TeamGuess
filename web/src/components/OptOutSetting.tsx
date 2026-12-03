"use client";
// Opt-out switch ("use me in no question") with confirmation – shared by /settings and /privacy.
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Button, DialogActions, DialogContent, DialogTitle, FormControlLabel, Switch, Typography } from "@mui/material";
import GuardedDialog from "@/components/GuardedDialog";
import { useMeQuery, usePutSettingsMutation } from "@/lib/api";
import { useSafe } from "@/lib/useSafe";

export default function OptOutSetting() {
  const t = useTranslations("settings");
  const to = useTranslations("optOut");
  const tc = useTranslations("common");
  const { data: me } = useMeQuery();
  const [save] = usePutSettingsMutation();
  const safe = useSafe();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [local, setLocal] = useState<boolean | null>(null); // optimistic, server state wins after the refetch
  useEffect(() => setLocal(null), [me]);
  if (!me) return null;
  const optOut = local ?? me.user.userOptOut;
  const update = (v: boolean) => safe(async () => {
    setLocal(v);
    await save({ ...me.settings, userOptOut: v }).unwrap();
  })().catch(() => setLocal(null));

  return (
    <>
      <FormControlLabel control={<Switch checked={optOut} data-testid="optout-switch"
        onChange={(e) => (e.target.checked ? setConfirmOpen(true) : update(false))} />}
        label={<><Typography>{t("excludeFromAutogen")}</Typography><Typography variant="caption" color="text.secondary">{t("excludeHint")}</Typography></>} />
      {me.user.adminOptOut && <Alert severity="info" sx={{ mt: 2 }}>{t("adminOptOut")}</Alert>}
      <GuardedDialog open={confirmOpen} onClose={() => setConfirmOpen(false)}>
        <DialogTitle>{to("confirmTitle")}</DialogTitle>
        <DialogContent><Typography>{to("confirmText")}</Typography></DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirmOpen(false)}>{tc("cancel")}</Button>
          <Button color="error" variant="contained" data-testid="optout-confirm"
            onClick={() => { setConfirmOpen(false); update(true); }}>{to("confirm")}</Button>
        </DialogActions>
      </GuardedDialog>
    </>
  );
}
