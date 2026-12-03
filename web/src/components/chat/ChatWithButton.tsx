"use client";
// "Chat" button on person pages (family tenants): only for players with a login, not oneself, and only when chat is
// available for me (not under 14). Refusals by the server (the person is under 14 …) show the reason as a toast.
import { Button, type ButtonProps } from "@mui/material";
import { useTranslations } from "next-intl";
import ChatRoundedIcon from "@mui/icons-material/ChatRounded";
import { useOpenChat } from "./useOpenChat";

export default function ChatWithButton({ userId, self, ...rest }: { userId?: string | null; self?: boolean } & ButtonProps) {
  const t = useTranslations("chat");
  const chat = useOpenChat();
  if (!userId || self || !chat.available) return null;
  return (
    <Button variant="contained" startIcon={<ChatRoundedIcon />} disabled={chat.loading} onClick={() => void chat.open(userId)}
      data-testid="person-chat" {...rest}>
      {t("chatWith")}
    </Button>
  );
}
