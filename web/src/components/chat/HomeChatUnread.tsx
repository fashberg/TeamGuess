"use client";
// Home page: compact card at the very top while there are unread chat messages (family tenants, not under 14).
// Senders come from the cached chat list; the whole card opens the chat list – or the conversation when only one has
// unread messages. Live through the realtime chat/chat_read events (they update /me.chatUnread and the list cache).
import Link from "next/link";
import { useTranslations } from "next-intl";
import { AvatarGroup, Card, CardActionArea, CardContent, Stack, Typography } from "@mui/material";
import ChatRoundedIcon from "@mui/icons-material/ChatRounded";
import ChevronRightRoundedIcon from "@mui/icons-material/ChevronRightRounded";
import type { Me } from "@/lib/types";
import { otherMember, useChatListQuery } from "@/lib/chatApi";
import PersonAvatar from "@/components/PersonAvatar";
import { withTeddy } from "@/components/KidsBadge";

export default function HomeChatUnread({ me }: { me: Me }) {
  const t = useTranslations("chat");
  const count = me.tenant.edition === "family" && me.chatAvailable !== false ? me.chatUnread ?? 0 : 0;
  const { data } = useChatListQuery(undefined, { skip: count === 0 });
  if (count === 0) return null;
  const unread = (data?.conversations ?? []).filter((c) => c.unread > 0);
  const senders = unread.map((c) => otherMember(c, me.user.id)).filter(Boolean);
  const single = unread.length === 1 && unread[0].kind === "direct" ? senders[0] : undefined;
  return (
    <Card data-testid="home-chat-unread" sx={{ outline: 2, outlineColor: "primary.main", outlineOffset: -2 }}>
      <CardActionArea component={Link} href={unread.length === 1 ? `/chat/${unread[0].id}` : "/chat"}>
        <CardContent sx={{ py: 1.5, "&:last-child": { pb: 1.5 } }}>
          <Stack direction="row" spacing={1.5} sx={{ alignItems: "center" }}>
            {senders.length > 0 ? (
              <AvatarGroup max={3} sx={{ flexShrink: 0, "& .MuiAvatar-root": { width: 36, height: 36, fontSize: 14 } }}>
                {senders.map((p) => <PersonAvatar key={p.userId} name={p.name} photo={p.photo} size={36} peek={false} />)}
              </AvatarGroup>
            ) : <ChatRoundedIcon color="primary" />}
            <Typography sx={{ flex: 1, minWidth: 0, fontWeight: 700 }}>
              {single ? t("homeUnreadFrom", { count, name: withTeddy(single.name, single.kids) }) : t("homeUnread", { count })}
            </Typography>
            <ChevronRightRoundedIcon color="action" />
          </Stack>
        </CardContent>
      </CardActionArea>
    </Card>
  );
}
