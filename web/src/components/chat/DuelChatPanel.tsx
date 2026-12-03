"use client";
// Chat panel at the bottom of the 1:1 duel result screen (both editions): the same 1:1 conversation as in the chat
// list (opened/created with POST /api/chat/direct), shows its history, the composer stays visible with the keyboard
// open. Family tenants get a link to the full conversation. Not available (403/404) → no panel.
import { useEffect, useRef } from "react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Box, Button, Card, Stack, Typography } from "@mui/material";
import ChatRoundedIcon from "@mui/icons-material/ChatRounded";
import { registerDuelChatPanel, useChatDirectMutation, type ChatMember } from "@/lib/chatApi";
import { withTeddy } from "@/components/KidsBadge";
import ChatThread from "./ChatThread";

/** `family`: link to the full conversation – false for company tenants, for players under 14 (no chat list) and for duels with a player under 14 (the chat lives only here). */
export default function DuelChatPanel({ opponent, meId, family }: { opponent: ChatMember; meId: string; family: boolean }) {
  const t = useTranslations("chat");
  const [direct, { data: conv, isError }] = useChatDirectMutation({ fixedCacheKey: `duel-chat-${opponent.userId}` });
  const requested = useRef("");
  useEffect(() => {
    if (requested.current === opponent.userId) return;
    requested.current = opponent.userId;
    void direct(opponent.userId).unwrap().catch(() => undefined);
  }, [opponent.userId, direct]);
  // company tenants show chat toasts only while this panel is open
  useEffect(() => registerDuelChatPanel(), []);

  if (isError || !conv) return null;
  const firstName = opponent.name.split(" ")[0];
  return (
    <Card data-testid="duel-chat" sx={{ display: "flex", flexDirection: "column", scrollMarginBottom: 16 }}>
      <Stack direction="row" spacing={1} sx={{ alignItems: "center", px: 2, pt: 1.5, pb: 1, borderBottom: 1, borderColor: "divider" }}>
        <ChatRoundedIcon color="primary" fontSize="small" />
        <Typography sx={{ fontWeight: 700, flex: 1, minWidth: 0 }} noWrap>{t("duelTitle", { name: withTeddy(opponent.name, opponent.kids) })}</Typography>
        {family && (
          <Button component={Link} href={`/chat/${conv.id}`} size="small" data-testid="duel-chat-open">{t("openInChat")}</Button>
        )}
      </Stack>
      {/* fixed height: the newest messages + composer fit on a phone screen with the keyboard open */}
      <Box sx={{ height: { xs: "min(320px, 45dvh)", sm: 340 }, display: "flex", flexDirection: "column" }}>
        <ChatThread conversationId={conv.id} meId={meId} members={conv.members.length ? conv.members : [opponent]} compact
          placeholder={t("placeholderTo", { name: firstName })} />
      </Box>
    </Card>
  );
}
