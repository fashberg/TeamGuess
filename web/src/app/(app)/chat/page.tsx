"use client";
// Chat list (family tenants): all conversations, newest activity first, with preview, time and unread badge;
// "New chat" searches people (/api/chat/people) and opens the (existing or new) 1:1 conversation; "New group" picks
// members, a name and an optional picture (NewGroupDialog). Group rows show the picture/initials and system events.
// Company tenants have no chat list – their chat lives on the 1:1 duel result screen → back to the start page.
import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Card, List, ListItemAvatar, ListItemButton, ListItemText, Skeleton, Stack, Typography } from "@mui/material";
import AddCommentRoundedIcon from "@mui/icons-material/AddCommentRounded";
import GroupAddRoundedIcon from "@mui/icons-material/GroupAddRounded";
import { errorCode, useMeQuery } from "@/lib/api";
import ChatMinorNotice from "@/components/chat/ChatMinorNotice";
import PushHint from "@/components/PushHint";
import { conversationName, otherMember, useChatListQuery, type ChatConversation } from "@/lib/chatApi";
import PersonAvatar from "@/components/PersonAvatar";
import KidsBadge from "@/components/KidsBadge";
import { gradientText } from "@/theme";
import { listTimeLabel } from "@/components/chat/chatFormat";
import NewChatDialog from "@/components/chat/NewChatDialog";
import ChatTicks from "@/components/chat/ChatTicks";
import NewGroupDialog from "@/components/chat/NewGroupDialog";
import { useChatSystemText } from "@/components/chat/useChatSystemText";

export default function ChatListPage() {
  const t = useTranslations("chat");
  const router = useRouter();
  const { data: me } = useMeQuery();
  const family = me?.tenant.edition === "family";
  const minor = me?.chatAvailable === false; // under 14: no chat list (only the short chat after a 1:1 duel)
  const { data, isLoading, isError, error, refetch } = useChatListQuery(undefined, { skip: !me || !family || minor, refetchOnMountOrArgChange: true });
  const [newOpen, setNewOpen] = useState(false);
  const [groupOpen, setGroupOpen] = useState(false);
  useEffect(() => { if (me && !family) router.replace("/"); }, [me, family, router]);
  if (!me || !family) return null;
  if (minor || data?.minor) return <ChatMinorNotice />;
  const code = errorCode(error);
  const blocked = code === "impersonating" || code === "not_released" ? code : null;

  return (
    <Stack spacing={2} data-testid="chat-list-page">
      <Stack direction="row" sx={{ alignItems: "center", justifyContent: "space-between", gap: 1 }}>
        <Typography variant="h4" sx={{ fontWeight: 800, ...gradientText }}>{t("title")}</Typography>
        <Stack direction="row" sx={{ gap: 1, flexWrap: "wrap", justifyContent: "flex-end" }}>
          <Button variant="outlined" startIcon={<GroupAddRoundedIcon />} onClick={() => setGroupOpen(true)} data-testid="chat-new-group">
            {t("groups.newGroup")}
          </Button>
          <Button variant="contained" startIcon={<AddCommentRoundedIcon />} onClick={() => setNewOpen(true)} data-testid="chat-new">
            {t("newChat")}
          </Button>
        </Stack>
      </Stack>
      <PushHint />
      {blocked && <Alert severity="info" data-testid="chat-blocked">{t(`blocked.${blocked}`)}</Alert>}
      {isError && !blocked && <Alert severity="error" action={<Button color="inherit" size="small" onClick={() => refetch()}>{t("retry")}</Button>}>{t("loadError")}</Alert>}
      <Card>
        {isLoading ? (
          <Box sx={{ p: 2 }}>{[0, 1, 2].map((i) => <Skeleton key={i} height={64} />)}</Box>
        ) : data && data.conversations.length === 0 ? (
          <Box sx={{ p: 3, textAlign: "center" }} data-testid="chat-list-empty">
            <Typography color="text.secondary">{t("listEmpty")}</Typography>
            <Button sx={{ mt: 1.5 }} variant="outlined" startIcon={<AddCommentRoundedIcon />} onClick={() => setNewOpen(true)}>{t("newChat")}</Button>
          </Box>
        ) : (
          <List disablePadding>
            {data?.conversations.map((c) => <ConversationRow key={c.id} c={c} meId={me.user.id} />)}
          </List>
        )}
      </Card>
      <NewChatDialog open={newOpen} onClose={() => setNewOpen(false)} onOpened={(id) => router.push(`/chat/${id}`)} />
      <NewGroupDialog open={groupOpen} onClose={() => setGroupOpen(false)} onCreated={(id) => router.push(`/chat/${id}`)} />
    </Stack>
  );
}

function ConversationRow({ c, meId }: { c: ChatConversation; meId: string }) {
  const t = useTranslations("chat");
  const locale = useLocale();
  const other = otherMember(c, meId);
  const unread = c.unread > 0;
  const systemText = useChatSystemText(meId);
  const group = c.kind === "group";
  // groups: first name of the sender before the preview
  const senderFirst = group ? c.members.find((m) => m.userId === c.last?.senderId)?.name.split(" ")[0] : undefined;
  const senderPrefix = c.last?.senderId === meId ? `${t("you")}: ` : senderFirst ? `${senderFirst}: ` : "";
  const preview = !c.last ? t("noMessages") : c.last.system ? systemText(c.last.system)
    : `${senderPrefix}${c.last.image && !c.last.text ? `📷 ${t("photo")}` : c.last.text ?? ""}`;
  return (
    <ListItemButton component={Link} href={`/chat/${c.id}`} divider data-testid="chat-row" data-unread={unread || undefined} sx={{ py: 1.25 }}>
      <ListItemAvatar sx={{ minWidth: 60 }}>
        <PersonAvatar name={group ? conversationName(c, meId) : other?.name} photo={group ? c.photo : other?.photo} size={48} peek={false} />
      </ListItemAvatar>
      <ListItemText disableTypography
        primary={
          <Stack direction="row" sx={{ alignItems: "baseline", gap: 1 }}>
            <Typography noWrap sx={{ flex: 1, minWidth: 0, fontWeight: unread ? 800 : 600 }} data-testid="chat-row-name">
              {conversationName(c, meId)}{c.kind !== "group" && <KidsBadge kids={other?.kids} />}
            </Typography>
            {c.last && (
              <Typography variant="caption" sx={{ flexShrink: 0, color: unread ? "primary.main" : "text.secondary", fontWeight: unread ? 700 : 400 }}>
                {listTimeLabel(c.last.at, locale, t)}
              </Typography>
            )}
          </Stack>
        }
        secondary={
          <Stack direction="row" sx={{ alignItems: "center", gap: 1, mt: 0.25 }}>
            <Typography variant="body2" noWrap sx={{ flex: 1, minWidth: 0, color: unread ? "text.primary" : "text.secondary", fontWeight: unread ? 600 : 400 }}
              data-testid="chat-row-preview">
              {c.last?.senderId === meId && !c.last.system && <ChatTicks status={c.last.status} />}
              {preview}
            </Typography>
            {unread && (
              <Box data-testid="chat-row-unread" aria-label={t("unread", { count: c.unread })}
                sx={{ flexShrink: 0, minWidth: 22, height: 22, px: 0.75, borderRadius: "50%", display: "grid", placeItems: "center",
                  bgcolor: "primary.main", color: "primary.contrastText", fontSize: 12, fontWeight: 800 }}>
                {c.unread > 99 ? "99+" : c.unread}
              </Box>
            )}
          </Stack>
        }
      />
    </ListItemButton>
  );
}
