"use client";
// "Work profile" hint below the SSO login (Android only): company accounts often work only inside the Android work
// profile (Intune), where links from the personal profile can't be opened directly. The box explains how to open
// TeamGuess there and copies the link; it unfolds by itself after a login error.
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Box, Button, ButtonBase, Collapse, Stack, Typography } from "@mui/material";
import ExpandMoreRoundedIcon from "@mui/icons-material/ExpandMoreRounded";
import WorkOutlineRoundedIcon from "@mui/icons-material/WorkOutlineRounded";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import CheckRoundedIcon from "@mui/icons-material/CheckRounded";

/** True on Android browsers (client only; false during SSR). */
function useIsAndroid() {
  const [android, setAndroid] = useState(false);
  useEffect(() => { setAndroid(/Android/i.test(navigator.userAgent)); }, []);
  return android;
}

export default function WorkProfileHint({ error }: { error?: boolean }) {
  const t = useTranslations("login.workProfile");
  const android = useIsAndroid();
  const [open, setOpen] = useState(!!error);
  const [copied, setCopied] = useState(false);
  useEffect(() => { if (error) setOpen(true); }, [error]);
  if (!android) return null;

  const url = typeof window === "undefined" ? "" : window.location.origin;
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
      setTimeout(() => setCopied(false), 2500);
    } catch { /* no clipboard (insecure context, denied): the link is shown as text to copy by hand */ }
  };

  return (
    <Box data-testid="work-profile-hint" sx={{ width: "100%", textAlign: "left", border: 1, borderColor: "divider", borderRadius: 1 }}>
      <ButtonBase onClick={() => setOpen((o) => !o)} aria-expanded={open} data-testid="work-profile-toggle"
        sx={{ width: "100%", justifyContent: "flex-start", gap: 1, px: 1.5, py: 1, borderRadius: 1 }}>
        <WorkOutlineRoundedIcon fontSize="small" color="action" />
        <Typography variant="body2" sx={{ flex: 1, fontWeight: 600, textAlign: "left" }}>{t("title")}</Typography>
        <ExpandMoreRoundedIcon fontSize="small" color="action" sx={{ transition: "transform .2s", transform: open ? "rotate(180deg)" : "none" }} />
      </ButtonBase>
      <Collapse in={open}>
        <Stack spacing={1.25} sx={{ px: 1.5, pb: 1.5 }} data-testid="work-profile-body">
          <Typography variant="body2" color="text.secondary">{t("intro")}</Typography>
          <Box component="ol" sx={{ m: 0, pl: 2.5, typography: "body2", color: "text.secondary", "& li + li": { mt: 0.5 } }}>
            <li>{t("step1")}</li>
            <li>{t("step2")}</li>
            <li>{t("step3")}</li>
          </Box>
          <Typography variant="body2" sx={{ fontWeight: 600, wordBreak: "break-all", userSelect: "all" }} data-testid="work-profile-url">{url}</Typography>
          <Button variant="outlined" size="small" onClick={copy} data-testid="work-profile-copy"
            startIcon={copied ? <CheckRoundedIcon /> : <ContentCopyRoundedIcon />}>
            {copied ? t("copied") : t("copy")}
          </Button>
        </Stack>
      </Collapse>
    </Box>
  );
}
