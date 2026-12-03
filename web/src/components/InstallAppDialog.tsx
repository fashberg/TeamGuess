"use client";
// "Install as app" dialog (profile page): a native install button where the browser offers one (Chromium's
// beforeinstallprompt), otherwise short device-specific steps (iPhone/iPad, Android Firefox, macOS Safari, …).
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Dialog, DialogActions, DialogContent, DialogTitle, Stack, Typography } from "@mui/material";
import IosShareRoundedIcon from "@mui/icons-material/IosShareRounded";
import AddBoxOutlinedIcon from "@mui/icons-material/AddBoxOutlined";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import MoreVertRoundedIcon from "@mui/icons-material/MoreVertRounded";
import InstallMobileRoundedIcon from "@mui/icons-material/InstallMobileRounded";
import InstallDesktopRoundedIcon from "@mui/icons-material/InstallDesktopRounded";
import OpenInBrowserRoundedIcon from "@mui/icons-material/OpenInBrowserRounded";
import MenuRoundedIcon from "@mui/icons-material/MenuRounded";
import { detectPlatform, useInstallPrompt } from "@/lib/pwaInstall";

type StepKey = "iosShare" | "iosAdd" | "iosConfirm" | "iosOpenSafari" | "androidMenu" | "androidFirefoxAdd" | "androidAdd"
  | "androidConfirm" | "macFile" | "macDock" | "desktopIcon" | "desktopMenu";
type Step = { key: StepKey; icon: React.ReactNode };

const IOS_STEPS: Step[] = [
  { key: "iosShare", icon: <IosShareRoundedIcon /> },
  { key: "iosAdd", icon: <AddBoxOutlinedIcon /> },
  { key: "iosConfirm", icon: <CheckCircleRoundedIcon /> },
];

export default function InstallAppDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const t = useTranslations("install");
  const tc = useTranslations("common");
  const { canPrompt, installed, install } = useInstallPrompt();
  const [busy, setBusy] = useState(false);
  const platform = detectPlatform(); // dialog content only renders on the client (closed = unmounted)
  const mobile = platform.startsWith("ios") || platform.startsWith("android");

  const b = (chunks: React.ReactNode) => <b>{chunks}</b>;
  const steps = (list: Step[]) => (
    <Stack component="ol" spacing={1.5} sx={{ m: 0, p: 0, listStyle: "none" }} data-testid={`install-steps-${platform}`}>
      {list.map((s, i) => (
        <Stack key={s.key} component="li" direction="row" spacing={1.5} alignItems="center">
          <Box sx={{ flexShrink: 0, width: 40, height: 40, borderRadius: "50%", display: "grid", placeItems: "center",
            bgcolor: "action.selected", color: "primary.main", position: "relative" }}>
            {s.icon}
            <Box component="span" sx={{ position: "absolute", top: -4, left: -4, width: 18, height: 18, borderRadius: "50%",
              bgcolor: "primary.main", color: "primary.contrastText", fontSize: 11, fontWeight: 700, display: "grid", placeItems: "center" }}>{i + 1}</Box>
          </Box>
          <Typography variant="body2">{t.rich(s.key, { b })}</Typography>
        </Stack>
      ))}
    </Stack>
  );

  const doInstall = async () => {
    setBusy(true);
    try { await install(); } finally { setBusy(false); }
  };

  let body: React.ReactNode;
  if (installed) {
    body = <Alert severity="success" icon={<CheckCircleRoundedIcon />} data-testid="install-done">{mobile ? t("done") : t("doneDesktop")}</Alert>;
  } else if (canPrompt) {
    body = (
      <Stack spacing={1.5} alignItems="stretch">
        <Button variant="contained" size="large" onClick={doInstall} disabled={busy} data-testid="install-button"
          startIcon={mobile ? <InstallMobileRoundedIcon /> : <InstallDesktopRoundedIcon />} sx={{ py: 1.5, fontSize: "1.05rem" }}>
          {t("installButton")}
        </Button>
        <Typography variant="body2" color="text.secondary" textAlign="center">{t("promptHint")}</Typography>
      </Stack>
    );
  } else if (platform === "ios-safari") {
    body = steps(IOS_STEPS);
  } else if (platform === "ios-other") {
    body = (
      <Stack spacing={1.5}>
        <Typography variant="body2">{t("iosOtherIntro")}</Typography>
        {steps([{ key: "iosOpenSafari", icon: <OpenInBrowserRoundedIcon /> }, ...IOS_STEPS])}
        <Typography variant="caption" color="text.secondary">{t("iosOtherNote")}</Typography>
      </Stack>
    );
  } else if (platform === "android-firefox" || platform === "android-other") {
    body = steps([
      { key: "androidMenu", icon: <MoreVertRoundedIcon /> },
      { key: platform === "android-firefox" ? "androidFirefoxAdd" : "androidAdd", icon: <AddBoxOutlinedIcon /> },
      { key: "androidConfirm", icon: <CheckCircleRoundedIcon /> },
    ]);
  } else if (platform === "mac-safari") {
    body = (
      <Stack spacing={1.5}>
        {steps([{ key: "macFile", icon: <MenuRoundedIcon /> }, { key: "macDock", icon: <AddBoxOutlinedIcon /> }])}
        <Typography variant="caption" color="text.secondary">{t("macNote")}</Typography>
      </Stack>
    );
  } else if (platform === "desktop-chromium") {
    body = steps([{ key: "desktopIcon", icon: <InstallDesktopRoundedIcon /> }, { key: "desktopMenu", icon: <MoreVertRoundedIcon /> }]);
  } else {
    body = <Alert severity="info" data-testid="install-unsupported">{t("unsupported")}</Alert>;
  }

  return (
    <Dialog open={open} onClose={onClose} fullWidth maxWidth="xs" data-testid="install-dialog">
      <DialogTitle>{t("title")}</DialogTitle>
      <DialogContent>
        <Stack spacing={2}>
          {!installed && <Typography variant="body2" color="text.secondary">{t("intro")}</Typography>}
          {body}
        </Stack>
      </DialogContent>
      <DialogActions><Button onClick={onClose}>{tc("close")}</Button></DialogActions>
    </Dialog>
  );
}
