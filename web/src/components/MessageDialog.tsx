"use client";
import GuardedDialog from "@/components/GuardedDialog";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Button, CircularProgress, DialogActions, DialogContent, DialogTitle, Stack, Typography } from "@mui/material";
import MailOutlineRoundedIcon from "@mui/icons-material/MailOutlineRounded";
import ChatRoundedIcon from "@mui/icons-material/ChatRounded";
import HomeRoundedIcon from "@mui/icons-material/HomeRounded";
import { usePersonQuery } from "@/lib/api";
import { useIsFamily } from "@/lib/useEdition";
import { useOpenChat } from "@/components/chat/useOpenChat";
import { InviteRelativeButton } from "@/components/family/InviteRelative";

/**
 * "This may not be Tinder …" (opened via swipe gesture): company → Teams chat or email; family → chat in TeamGuess
 * (+ email). Family persons without a login (no `userId`) → a short notice that they aren't signed up yet, plus
 * "Einladen" (email invitation) when the family person (`personId`) is within the caller's invitation reach.
 */
export default function MessageDialog({ userId, personId, name, email, open, onClose }: {
  userId?: string; personId?: string; name?: string; email?: string | null; open: boolean; onClose: () => void;
}) {
  const t = useTranslations("message");
  const family = useIsFamily(); // family tenants: no Microsoft Teams chat – the in-app chat instead
  const chat = useOpenChat();
  // Load the email address from the public profile if needed (the in-game reveal doesn't include one)
  const { data, isFetching } = usePersonQuery(userId ?? "", { skip: !open || !!email || !userId });
  const mail = email ?? data?.user.email;
  const who = name ?? data?.user.displayName ?? "";
  const inAppChat = family && !!userId && chat.available;
  return (
    <GuardedDialog open={open} onClose={onClose} fullWidth maxWidth="xs" data-testid="message-dialog">
      <DialogTitle>{t("title")}</DialogTitle>
      <DialogContent>
        <Typography>{t("text", { name: who })}</Typography>
        {family && !userId ? (
          <>
            <Typography color="text.secondary" sx={{ mt: 2 }} data-testid="message-no-login">{t("noLogin", { name: who })}</Typography>
            <InviteRelativeButton personId={personId} variant="contained" sx={{ mt: 2 }} />
          </>
        ) : (
        <Stack spacing={1} sx={{ mt: 2 }}>
          {inAppChat && <Button variant="contained" startIcon={<ChatRoundedIcon />} disabled={chat.loading} data-testid="message-app-chat"
            onClick={() => { void chat.open(userId).then((ok) => { if (ok) onClose(); }); }}>{t("appChat")}</Button>}
          {isFetching && !mail ? <CircularProgress size={24} sx={{ alignSelf: "center" }} /> : (
            <>
              {!family && <Button variant="contained" startIcon={<ChatRoundedIcon />} disabled={!mail} data-testid="message-chat"
                href={mail ? `https://teams.microsoft.com/l/chat/0/0?users=${encodeURIComponent(mail)}` : "#"}
                target="_blank" rel="noopener noreferrer">{t("chat")}</Button>}
              {(!family || mail || !inAppChat) && <Button variant={family && !inAppChat ? "contained" : "outlined"} startIcon={<MailOutlineRoundedIcon />}
                disabled={!mail} data-testid="message-mail" href={mail ? `mailto:${mail}` : "#"}>{t("mail")}</Button>}
            </>
          )}
        </Stack>
        )}
      </DialogContent>
      <DialogActions>
        <Button component={Link} href="/" startIcon={<HomeRoundedIcon />} data-testid="message-home">{t("home")}</Button>
        <Button onClick={onClose}>{t("close")}</Button>
      </DialogActions>
    </GuardedDialog>
  );
}
