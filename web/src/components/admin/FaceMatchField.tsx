"use client";
// Gesichts-Match setting (tenant settings form + platform game settings): a small age/gender model runs locally on
// the server and stores only a coarse age bracket + gender estimate per photo, used to choose similar answer
// options. Switching it off deletes the stored estimates (confirmation).
import GuardedDialog from "@/components/GuardedDialog";
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, DialogActions, DialogContent, DialogTitle, LinearProgress, MenuItem, Stack, TextField, Typography } from "@mui/material";
import { useFaceMatchQuery } from "@/lib/genderApi";
import type { FaceMatchMode, FaceMatchSetting } from "@/lib/types";

const INHERIT = "inherit"; // select value for "" (MUI renders "" as empty)

/** Confirmation before switching off: the stored estimates get deleted. */
export function FaceMatchOffDialog({ open, onCancel, onConfirm }: { open: boolean; onCancel: () => void; onConfirm: () => void }) {
  const t = useTranslations("faceMatch");
  const tc = useTranslations("common");
  return (
    <GuardedDialog open={open} onClose={onCancel}>
      <DialogTitle>{t("offTitle")}</DialogTitle>
      <DialogContent><Typography>{t("offText")}</Typography></DialogContent>
      <DialogActions>
        <Button onClick={onCancel}>{tc("cancel")}</Button>
        <Button color="error" variant="contained" data-testid="face-match-off-confirm" onClick={onConfirm}>{t("offConfirm")}</Button>
      </DialogActions>
    </GuardedDialog>
  );
}

/** Privacy hint (shared by tenant and platform setting). */
export function FaceMatchPrivacyHint() {
  const t = useTranslations("faceMatch");
  return <Typography variant="caption" color="text.secondary" component="div" sx={{ whiteSpace: "pre-line" }} data-testid="face-match-privacy">{t("privacyHint")}</Typography>;
}

export function FaceMatchUnavailable() {
  const t = useTranslations("faceMatch");
  return <Alert severity="warning" data-testid="face-match-unavailable">{t("unavailable")}</Alert>;
}

/** Tenant setting: inherit (platform default) / off / local, plus availability and progress of the saved tenant. */
export default function FaceMatchField({ tenantId, value, onChange }: {
  tenantId?: string; value: FaceMatchSetting; onChange: (v: FaceMatchSetting) => void;
}) {
  const t = useTranslations("faceMatch");
  const { data: st } = useFaceMatchQuery({ tenant: tenantId }, { skip: !tenantId });
  const [confirmOff, setConfirmOff] = useState<FaceMatchSetting | null>(null);
  const modeName = (m: FaceMatchMode) => t(`modes.${m}`);
  const configuredOff = (v: FaceMatchSetting) => v === "off" || (v === "" && st?.global === "off");
  const pick = (v: FaceMatchSetting) => {
    // only an actually running Gesichts-Match has estimates to delete (saved effective mode local)
    if (st && st.mode === "local" && configuredOff(v) && !configuredOff(value)) setConfirmOff(v);
    else onChange(v);
  };
  return (
    <Box data-testid="tenant-face-match">
      <Stack spacing={1}>
        <TextField select label={t("label")} value={value || INHERIT} data-testid="tenant-face-match-select"
          onChange={(e) => pick((e.target.value === INHERIT ? "" : e.target.value) as FaceMatchSetting)}>
          <MenuItem value={INHERIT} data-testid="face-match-option-inherit">
            {st ? t("inheritWith", { mode: modeName(st.global) }) : t("inherit")}
          </MenuItem>
          <MenuItem value="off" data-testid="face-match-option-off">{modeName("off")}</MenuItem>
          <MenuItem value="local" data-testid="face-match-option-local">{modeName("local")}</MenuItem>
        </TextField>
        {st && !st.available && <FaceMatchUnavailable />}
        {st && st.available && st.mode === "local" && (
          <Box data-testid="face-match-progress">
            <Typography variant="body2">{t("progress", { analyzed: st.analyzed, total: st.total })}</Typography>
            {st.total > 0 && <LinearProgress variant="determinate" value={Math.min(100, (st.analyzed / st.total) * 100)} sx={{ mt: 0.5, maxWidth: 360 }} />}
          </Box>
        )}
        {st && st.available && st.mode === "off" && <Typography variant="body2" color="text.secondary" data-testid="face-match-inactive">{t("inactive")}</Typography>}
        <FaceMatchPrivacyHint />
      </Stack>
      <FaceMatchOffDialog open={confirmOff !== null} onCancel={() => setConfirmOff(null)}
        onConfirm={() => { if (confirmOff !== null) onChange(confirmOff); setConfirmOff(null); }} />
    </Box>
  );
}
