"use client";
// One conversation (family tenants): header with back button, avatar and name, the message list and the composer.
// The page fills the visible area down to the keyboard (visualViewport), the bottom navigation is hidden (AppShell).
// Groups: the header (picture + name) opens the group info (members, moderators, leave).
import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, ButtonBase, CircularProgress, IconButton, Stack, Typography, useMediaQuery, type Theme } from "@mui/material";
import ArrowBackRoundedIcon from "@mui/icons-material/ArrowBackRounded";
import { useMeQuery } from "@/lib/api";
import { conversationName, knownConversations, otherMember, useChatConversationQuery, useChatListQuery } from "@/lib/chatApi";
import ChatMinorNotice from "@/components/chat/ChatMinorNotice";
import { useFillVisibleHeight, useVisualViewportBox } from "@/lib/useVisualViewport";
import PersonAvatar from "@/components/PersonAvatar";
import KidsBadge from "@/components/KidsBadge";
import ChatThread from "@/components/chat/ChatThread";
import GroupInfoDialog from "@/components/chat/GroupInfoDialog";
import PushHint from "@/components/PushHint";

export default function ChatConversationPage() {
  const t = useTranslations("chat");
  const router = useRouter();
  const { id } = useParams<{ id: string }>();
  const { data: me } = useMeQuery();
  const family = me?.tenant.edition === "family";
  const minor = me?.chatAvailable === false;
  const { data: list, isLoading, isFetching, isError, refetch } = useChatListQuery(undefined, { skip: !me || !family || minor });
  // conversations without messages aren't listed – opened right after POST /direct they come from there
  const listed = list?.conversations.find((c) => c.id === id) ?? knownConversations.get(id);
  // not in the list (no messages yet, e.g. after a reload) → load it directly
  const { data: single, isFetching: singleFetching, isError: singleError } = useChatConversationQuery(id,
    { skip: !me || !family || minor || !list || !!listed });
  const conv = listed ?? single;
  // a conversation opened right after "new chat" may not be in a stale list yet → reload once
  const reloaded = useRef(false);
  useEffect(() => {
    if (list && !conv && !reloaded.current) { reloaded.current = true; void refetch(); }
  }, [list, conv, refetch]);
  useEffect(() => { if (me && !family) router.replace("/"); }, [me, family, router]);

  const boxRef = useRef<HTMLDivElement>(null);
  const height = useFillVisibleHeight(boxRef, 240, !!me && family);
  // phones: the conversation is pinned to the visible area above the keyboard (fixed, full screen) – the browser pans
  // or shrinks the viewport when the keyboard opens, an in-flow layout would end up behind the keyboard
  const phone = useMediaQuery((th: Theme) => th.breakpoints.down("sm"));
  const vbox = useVisualViewportBox(phone);
  // phones: the fixed conversation starts below the app bar (logo + profile stay visible, nothing overlaps the title)
  const [barH, setBarH] = useState(56);
  useEffect(() => {
    const bar = document.querySelector<HTMLElement>("header.MuiAppBar-root");
    if (!bar) return;
    const set = () => setBarH(bar.offsetHeight);
    set();
    const ro = new ResizeObserver(set);
    ro.observe(bar);
    return () => ro.disconnect();
  }, []);
  const [infoOpen, setInfoOpen] = useState(false);

  if (!me || !family) return null;
  if (minor || list?.minor) return <ChatMinorNotice />;
  const other = conv ? otherMember(conv, me.user.id) : undefined;
  const name = conv ? conversationName(conv, me.user.id) : "";

  return (
    <Box ref={boxRef} data-testid="chat-conversation"
      sx={phone && vbox
        ? { display: "flex", flexDirection: "column", position: "fixed", left: 0, right: 0,
          top: vbox.top + (vbox.top > 0 ? 0 : barH), height: vbox.height - (vbox.top > 0 ? 0 : barH), // keyboard pans the bar away
          zIndex: (th) => th.zIndex.appBar - 1, bgcolor: "background.default", pb: "calc(env(safe-area-inset-bottom) + 8px)", overflow: "hidden" }
        : { display: "flex", flexDirection: "column", height: height ?? "calc(100dvh - 56px)", mx: { xs: -2, sm: 0 },
          pb: "calc(env(safe-area-inset-bottom) + 8px)", overflow: "hidden" }}>
      <Stack direction="row" spacing={1} sx={{ alignItems: "center", px: { xs: 1, sm: 0 }, py: 1, borderBottom: 1, borderColor: "divider", flexShrink: 0 }}>
        <IconButton component={Link} href="/chat" aria-label={t("back")} data-testid="chat-back"><ArrowBackRoundedIcon /></IconButton>
        {conv && conv.kind === "group" && (
          <ButtonBase onClick={() => setInfoOpen(true)} data-testid="chat-group-header" aria-label={t("groups.info")}
            sx={{ flex: 1, minWidth: 0, justifyContent: "flex-start", gap: 1, borderRadius: 1, py: 0.25, pr: 1 }}>
            <PersonAvatar name={name} photo={conv.photo} size={40} peek={false} />
            <Box sx={{ minWidth: 0, textAlign: "left" }}>
              <Typography variant="h6" noWrap sx={{ fontWeight: 700, lineHeight: 1.2 }} data-testid="chat-title">{name}</Typography>
              <Typography variant="caption" color="text.secondary" noWrap component="div">
                {conv.members.map((m) => m.name.split(" ")[0]).concat(t("groups.you")).join(", ")}
              </Typography>
            </Box>
          </ButtonBase>
        )}
        {conv && conv.kind !== "group" && (
          <>
            <PersonAvatar name={other?.name} photo={other?.photo} size={40} zoom />
            <Typography variant="h6" noWrap sx={{ minWidth: 0, fontWeight: 700 }} data-testid="chat-title">
              {name}<KidsBadge kids={other?.kids} />
            </Typography>
          </>
        )}
      </Stack>
      <PushHint compact sx={{ mx: { xs: 1, sm: 0 }, mt: 1 }} />
      {conv ? (
        <ChatThread key={conv.id} conversationId={conv.id} meId={me.user.id} members={conv.members} group={conv.kind === "group"}
          placeholder={conv.kind === "group" ? undefined : t("placeholderTo", { name: other?.name.split(" ")[0] ?? "" })} />
      ) : isLoading || isFetching || singleFetching || (list && !reloaded.current && !singleError) ? (
        <Box sx={{ display: "grid", placeItems: "center", flex: 1 }}><CircularProgress /></Box>
      ) : (
        <Box sx={{ p: 2 }}>
          <Alert severity={isError ? "error" : "info"} data-testid="chat-not-found"
            action={<Button color="inherit" size="small" component={Link} href="/chat">{t("toList")}</Button>}>
            {isError ? t("loadError") : t("notFound")}
          </Alert>
        </Box>
      )}
      {conv?.kind === "group" && (
        <GroupInfoDialog conversationId={conv.id} open={infoOpen} onClose={() => setInfoOpen(false)} onLeft={() => router.push("/chat")} />
      )}
    </Box>
  );
}
