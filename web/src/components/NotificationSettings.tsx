"use client";
// Settings → "Benachrichtigungen": chat Web Push (account-wide switch + this device's subscription + the list of
// subscribed devices) and the daily email about unread chat messages. Backend: internal/api/push.go, chat_mail.go.
import { useState } from "react";
import { useFormatter, useTranslations } from "next-intl";
import { Alert, Box, Card, CardContent, Chip, Divider, FormControlLabel, IconButton, Stack, Switch, Typography } from "@mui/material";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import { useMeQuery } from "@/lib/api";
import { usePush } from "@/lib/push";
import { usePushDeleteDeviceMutation } from "@/lib/pushApi";
import type { UserSettings } from "@/lib/types";

export default function NotificationSettings({ settings, onChange }: {
  settings: Partial<UserSettings>; onChange: (patch: Partial<UserSettings>) => void;
}) {
  const t = useTranslations("push");
  const fmt = useFormatter();
  const { data: me } = useMeQuery();
  const push = usePush(me?.user.id);
  const [deleteDevice] = usePushDeleteDeviceMutation();
  const [result, setResult] = useState<"denied" | "error" | null>(null);
  if (!me) return null;
  const chatPush = settings.chatPush !== false;
  const impersonating = !!me.impersonation;
  const denied = push.permission === "denied" || result === "denied";

  const toggleDevice = async (on: boolean) => {
    setResult(null);
    if (!on) return push.disable();
    const r = await push.enable();
    if (r !== "ok") setResult(r);
  };

  return (
    <Card id="notifications" sx={{ scrollMarginTop: 80 }} data-testid="notification-settings">
      <CardContent>
        <Stack spacing={1.5}>
          <Typography variant="h6">{t("settingsTitle")}</Typography>
          <FormControlLabel control={<Switch checked={chatPush} onChange={(e) => onChange({ chatPush: e.target.checked })} data-testid="chat-push-switch" />}
            label={<><Typography>{t("chatPush")}</Typography><Typography variant="caption" color="text.secondary" component="div">{t("chatPushHint")}</Typography></>} />
          {chatPush && (
            <Box sx={{ pl: { xs: 0, sm: 2 } }}>
              {push.support === "supported" && (
                <Stack spacing={1}>
                  <FormControlLabel disabled={!push.ready || push.busy || impersonating || (denied && !push.enabled)}
                    control={<Switch checked={push.enabled} onChange={(e) => toggleDevice(e.target.checked)} data-testid="push-device-switch" />}
                    label={<><Typography>{t("device")}</Typography><Typography variant="caption" color="text.secondary" component="div">{t("deviceHint")}</Typography></>} />
                  {impersonating && <Alert severity="info">{t("impersonating")}</Alert>}
                  {denied && !push.enabled && <Alert severity="warning" data-testid="push-denied">{t("denied")}</Alert>}
                  {result === "error" && <Alert severity="error">{t("error")}</Alert>}
                </Stack>
              )}
              {push.support === "ios-install" && <Alert severity="info" data-testid="push-ios-install">{t("iosInstall")}</Alert>}
              {push.support === "unsupported" && <Typography variant="body2" color="text.secondary">{t("unsupported")}</Typography>}
              {push.devices.length > 0 && (
                <Box sx={{ mt: 1.5 }} data-testid="push-devices">
                  <Typography variant="subtitle2" sx={{ mb: 0.5 }}>{t("devices")}</Typography>
                  {push.devices.map((d) => {
                    const current = push.enabled && d.id === push.currentId;
                    return (
                      <Stack key={d.id} direction="row" spacing={1} sx={{ alignItems: "center", py: 0.5 }}>
                        <Box sx={{ flex: 1, minWidth: 0 }}>
                          <Typography variant="body2" noWrap>
                            {d.label}{current && <Chip size="small" label={t("thisDevice")} sx={{ ml: 1 }} />}
                          </Typography>
                          {d.lastUsedAt && (
                            <Typography variant="caption" color="text.secondary">
                              {t("lastUsed", { date: fmt.dateTime(new Date(d.lastUsedAt), { dateStyle: "medium", timeStyle: "short" }) })}
                            </Typography>
                          )}
                        </Box>
                        <IconButton size="small" aria-label={t("removeDevice")} disabled={push.busy}
                          onClick={() => (current ? push.disable() : deleteDevice(d.id))}>
                          <DeleteOutlineRoundedIcon fontSize="small" />
                        </IconButton>
                      </Stack>
                    );
                  })}
                </Box>
              )}
            </Box>
          )}
          {!me.user.guest && (
            <>
              <Divider />
              <FormControlLabel control={<Switch checked={settings.chatMail !== false} onChange={(e) => onChange({ chatMail: e.target.checked })} data-testid="chat-mail-switch" />}
                label={<><Typography>{t("chatMail")}</Typography><Typography variant="caption" color="text.secondary" component="div">{t("chatMailHint")}</Typography></>} />
            </>
          )}
        </Stack>
      </CardContent>
    </Card>
  );
}
