"use client";
// Dismissible hint at the top of the chat ("Über neue Nachrichten benachrichtigt werden" + enable button): shown when
// this browser supports Web Push but this device isn't subscribed for the signed-in account, the account didn't turn
// chat pushes off and the browser hasn't blocked notifications. Dismissing hides it on this device for this account.
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, AlertTitle, Button, IconButton, type SxProps, type Theme } from "@mui/material";
import NotificationsActiveRoundedIcon from "@mui/icons-material/NotificationsActiveRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import { useMeQuery } from "@/lib/api";
import { usePush } from "@/lib/push";

const dismissKey = (userId: string) => `tg-push-hint-dismissed:${userId}`;

export default function PushHint({ compact, sx }: { compact?: boolean; sx?: SxProps<Theme> }) {
  const t = useTranslations("push");
  const { data: me } = useMeQuery();
  const userId = me?.user.id;
  const push = usePush(userId);
  const [dismissed, setDismissed] = useState(true); // until localStorage was read (no flash)
  const [result, setResult] = useState<"denied" | "error" | null>(null);
  useEffect(() => {
    if (!userId) return;
    try {
      setDismissed(window.localStorage.getItem(dismissKey(userId)) === "1");
    } catch {
      setDismissed(false);
    }
  }, [userId]);
  if (!me || !userId || me.impersonation || me.visitor || me.settings.chatPush === false) return null;
  if (!push.ready || push.support !== "supported" || push.enabled || dismissed) return null;
  if (push.permission === "denied" && result !== "denied") return null;

  const dismiss = () => {
    setDismissed(true);
    try {
      window.localStorage.setItem(dismissKey(userId), "1");
    } catch {
      /* hidden for this visit only */
    }
  };
  const enable = async () => {
    setResult(null);
    const r = await push.enable();
    if (r !== "ok") setResult(r);
  };

  return (
    <Alert severity={result ? (result === "denied" ? "warning" : "error") : "info"} icon={<NotificationsActiveRoundedIcon />} data-testid="push-hint"
      sx={[{ alignItems: "center", flexShrink: 0 }, ...(Array.isArray(sx) ? sx : [sx])]}
      action={<>
        {!result && <Button color="inherit" size="small" onClick={enable} disabled={push.busy} data-testid="push-hint-enable">{t("hintEnable")}</Button>}
        <IconButton color="inherit" size="small" aria-label={t("hintDismiss")} onClick={dismiss} data-testid="push-hint-dismiss">
          <CloseRoundedIcon fontSize="small" />
        </IconButton>
      </>}>
      {result ? t(result) : compact ? t("hintTitle") : <><AlertTitle sx={{ mb: 0 }}>{t("hintTitle")}</AlertTitle>{t("hintBody")}</>}
    </Alert>
  );
}
