"use client";
// One conversation: message list (date separators, own messages right, lazy loading of older pages when scrolling up
// with the scroll position kept) + composer (multiline text, emoji picker, photo upload). Used by the conversation page
// and the chat panel on the 1:1 duel result screen. Marks the conversation read while it is on screen.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, CircularProgress, IconButton, InputBase, Stack, Tooltip, Typography } from "@mui/material";
import SendRoundedIcon from "@mui/icons-material/SendRounded";
import PhotoCameraRoundedIcon from "@mui/icons-material/PhotoCameraRounded";
import { errorCode } from "@/lib/api";
import {
  CHAT_MAX_LEN, setActiveChat, useChatMessagesQuery, useLoadOlderChatMessagesMutation, useMarkChatReadMutation,
  useChatUploadMutation, useSendChatMessageMutation, type ChatMember, type ChatMessage,
} from "@/lib/chatApi";
import { mediaUrl, useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useVisualViewportChange } from "@/lib/useVisualViewport";
import { PhotoOverlay } from "@/components/PhotoPeek";
import { withTeddy } from "@/components/KidsBadge";
import { EMOJI_FONT } from "@/lib/emojiFont";
import { gradient, thinScrollbar } from "@/theme";
import EmojiPicker from "./EmojiPicker";
import ChatTicks from "./ChatTicks";
import { dayLabel, sameDay, timeLabel } from "./chatFormat";
import { useChatSystemText } from "./useChatSystemText";

const BLOCKING = ["chat_minor", "chat_not_available", "impersonating", "not_released"] as const;
type Blocking = (typeof BLOCKING)[number];

const NEAR_BOTTOM = 80; // px – closer than this to the end counts as "following" the conversation

/** Only 1–4 emojis (no other text) → shown large, like messengers do: the fewer, the bigger. */
const EMOJI_ONLY = /^(?:\p{Extended_Pictographic}|\p{Emoji_Component}|‍|️|\s)+$/u;
const graphemes = (s: string) => typeof Intl.Segmenter === "function"
  ? [...new Intl.Segmenter(undefined, { granularity: "grapheme" }).segment(s)].filter((g) => g.segment.trim()).length
  : [...s.replace(/\s/g, "")].length;
/** font size (px) for an emoji-only message, null for normal text */
const emojiSize = (s: string): number | null => {
  if (!s || !EMOJI_ONLY.test(s) || /^[\d\s#*]+$/.test(s)) return null;
  const n = graphemes(s);
  return n === 1 ? 56 : n === 2 ? 46 : n <= 4 ? 38 : null;
};

export interface ChatThreadProps {
  conversationId: string;
  meId: string;
  members: ChatMember[];
  /** group conversations show the sender's name above messages of others */
  group?: boolean;
  /** compact panel (duel result screen): smaller paddings, no "start of the conversation" line */
  compact?: boolean;
  autoFocus?: boolean;
  /** placeholder of the text field (e.g. "Nachricht an Klaus") */
  placeholder?: string;
}

export default function ChatThread({ conversationId, meId, members, group, compact, autoFocus, placeholder }: ChatThreadProps) {
  const t = useTranslations("chat");
  const locale = useLocale();
  const { data, isLoading, isError } = useChatMessagesQuery(conversationId);
  const [loadOlder, olderState] = useLoadOlderChatMessagesMutation();
  const [markRead] = useMarkChatReadMutation();
  const [zoom, setZoom] = useState<string | null>(null);

  const scrollRef = useRef<HTMLDivElement>(null);
  const topRef = useRef<HTMLDivElement>(null);
  const followRef = useRef(true); // user is at the end of the conversation
  const anchorRef = useRef<{ fromBottom: number } | null>(null); // restore point while an older page loads
  const initRef = useRef(false); // initial scroll to the end done
  const prevRef = useRef<{ first?: string; last?: string }>({});

  const messages = data?.messages ?? [];
  const hasMore = !!data?.hasMore;
  const first = messages[0];
  const last = messages[messages.length - 1];

  // presence: no unread bump / toast for this conversation while it is on screen
  // (remount with key={conversationId} to switch conversations – the scroll refs belong to one conversation)
  useEffect(() => setActiveChat(conversationId), [conversationId]);

  const scrollToEnd = useCallback(() => {
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, []);

  // keep the position: initial → end; older page prepended → same message stays in place; new message → end when following
  useLayoutEffect(() => {
    const el = scrollRef.current;
    if (!el || !data) return;
    const prev = prevRef.current;
    if (!initRef.current) {
      scrollToEnd();
      initRef.current = true;
    } else if (anchorRef.current && first?.id !== prev.first) {
      el.scrollTop = el.scrollHeight - anchorRef.current.fromBottom;
      anchorRef.current = null;
    } else if (last && last.id !== prev.last && (followRef.current || last.senderId === meId)) {
      scrollToEnd();
    }
    prevRef.current = { first: first?.id, last: last?.id };
  }, [data, first?.id, last?.id, last, meId, scrollToEnd]);

  // container shrinks (keyboard opens) or images load → stay at the end when following
  useEffect(() => {
    const el = scrollRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => { if (followRef.current) scrollToEnd(); });
    ro.observe(el);
    return () => ro.disconnect();
  }, [scrollToEnd]);

  const onScroll = () => {
    const el = scrollRef.current;
    if (el) followRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_BOTTOM;
  };

  // lazy loading upwards: sentinel at the top of the list
  const loadRef = useRef<() => void>(() => undefined);
  loadRef.current = () => {
    const el = scrollRef.current;
    if (!el || !initRef.current || !hasMore || !first || olderState.isLoading || anchorRef.current) return;
    anchorRef.current = { fromBottom: el.scrollHeight - el.scrollTop };
    loadOlder({ id: conversationId, before: first.id }).unwrap()
      // normally the layout effect consumes the anchor; an empty page changes nothing → release it anyway
      .then(() => setTimeout(() => { anchorRef.current = null; }, 150))
      .catch(() => { anchorRef.current = null; });
  };
  useEffect(() => {
    const root = scrollRef.current, target = topRef.current;
    if (!root || !target || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver((entries) => { if (entries.some((e) => e.isIntersecting)) loadRef.current(); },
      { root, rootMargin: "200px 0px 0px 0px" });
    io.observe(target);
    return () => io.disconnect();
  }, [conversationId, data != null]); // eslint-disable-line react-hooks/exhaustive-deps
  // a short page that doesn't fill the box: the sentinel stays visible → keep loading after each page
  useEffect(() => {
    const el = scrollRef.current;
    if (el && hasMore && el.scrollHeight <= el.clientHeight + 200) loadRef.current();
  }, [hasMore, first?.id]);

  // mark read: on open, when a message of someone else arrives and when the tab becomes visible again
  const lastOther = last && last.senderId !== meId && !last.system ? last.id : "";
  useEffect(() => {
    if (!data) return;
    const read = () => { if (document.visibilityState === "visible") void markRead(conversationId); };
    read();
    document.addEventListener("visibilitychange", read);
    return () => document.removeEventListener("visibilitychange", read);
  }, [conversationId, lastOther, data != null, markRead]); // eslint-disable-line react-hooks/exhaustive-deps

  const memberById = new Map(members.map((m) => [m.userId, m]));
  const systemText = useChatSystemText(meId);
  const onComposerFocus = useCallback(() => { followRef.current = true; scrollToEnd(); }, [scrollToEnd]);

  return (
    <Box sx={{ display: "flex", flexDirection: "column", flex: 1, minHeight: 0, height: "100%" }} data-testid="chat-thread">
      <Box ref={scrollRef} onScroll={onScroll} data-testid="chat-messages"
        sx={{ ...thinScrollbar, flex: 1, minHeight: 0, overflowY: "auto", overscrollBehavior: "contain", px: compact ? 1 : { xs: 1, sm: 2 }, py: 1 }}>
        <Box ref={topRef} sx={{ height: 1 }} />
        {olderState.isLoading && <Box sx={{ display: "grid", placeItems: "center", py: 1 }}><CircularProgress size={20} /></Box>}
        {isLoading && <Box sx={{ display: "grid", placeItems: "center", py: 4 }}><CircularProgress size={28} /></Box>}
        {isError && <Typography color="error" variant="body2" sx={{ textAlign: "center", py: 2 }}>{t("loadError")}</Typography>}
        {data && messages.length === 0 && (
          <Typography color="text.secondary" variant="body2" sx={{ textAlign: "center", py: compact ? 2 : 4 }} data-testid="chat-empty">
            {t("empty")}
          </Typography>
        )}
        {data && !hasMore && messages.length > 0 && !compact && (
          <Typography color="text.secondary" variant="caption" sx={{ display: "block", textAlign: "center", py: 1 }}>{t("start")}</Typography>
        )}
        {messages.map((m, i) => {
          const prev = messages[i - 1];
          const own = m.senderId === meId;
          const sender = memberById.get(m.senderId);
          return (
            <Box key={m.id}>
              {(!prev || !sameDay(prev.at, m.at)) && (
                <Box sx={{ display: "flex", justifyContent: "center", my: 1 }}>
                  <Typography variant="caption" data-testid="chat-day"
                    sx={{ px: 1, py: 0.25, borderRadius: 1, bgcolor: "action.selected", color: "text.secondary", fontWeight: 600 }}>
                    {dayLabel(m.at, locale, t)}
                  </Typography>
                </Box>
              )}
              {m.system ? (
                // group timeline event: centred note, no bubble
                <Box sx={{ display: "flex", justifyContent: "center", my: 0.75 }}>
                  <Typography variant="caption" data-testid="chat-system" data-type={m.system.type}
                    sx={{ px: 1, py: 0.25, maxWidth: "85%", textAlign: "center", borderRadius: 1, bgcolor: "action.hover", color: "text.secondary" }}>
                    {systemText(m.system)}
                  </Typography>
                </Box>
              ) : (
                <Bubble message={m} own={own} locale={locale} onZoom={setZoom} onImageLoad={() => { if (followRef.current) scrollToEnd(); }}
                  senderName={group && !own && (prev?.senderId !== m.senderId || !!prev?.system)
                    ? (sender ? withTeddy(sender.name, sender.kids) : m.senderName) : undefined}
                  tight={!!prev && !prev.system && prev.senderId === m.senderId && sameDay(prev.at, m.at)} />
              )}
            </Box>
          );
        })}
      </Box>
      <Composer conversationId={conversationId} autoFocus={autoFocus} placeholder={placeholder} compact={compact}
        onFocus={onComposerFocus} />
      {zoom && <PhotoOverlay src={zoom} alt={t("photo")} onClose={() => setZoom(null)} testId="chat-photo-zoom" />}
    </Box>
  );
}

function Bubble({ message, own, locale, onZoom, onImageLoad, senderName, tight }: {
  message: ChatMessage; own: boolean; locale: string; onZoom: (src: string) => void; onImageLoad: () => void; senderName?: string; tight: boolean;
}) {
  const t = useTranslations("chat");
  const src = mediaUrl(message.image);
  const text = message.text ?? "";
  const emoji = src ? null : emojiSize(text.trim());
  const big = emoji !== null;
  return (
    <Box sx={{ display: "flex", justifyContent: own ? "flex-end" : "flex-start", mt: tight ? 0.25 : 0.75 }}
      data-testid="chat-message" data-own={own || undefined}>
      <Box sx={{
        maxWidth: "80%", minWidth: 64, px: 1.25, py: 0.75, borderRadius: 1,
        // own messages in the brand gradient (skin variable) with white text; others on the card surface
        background: big ? "transparent" : own ? gradient : undefined,
        bgcolor: big || own ? undefined : "background.paper",
        border: big || own ? undefined : 1, borderColor: "divider",
        color: own && !big ? "#fff" : "text.primary",
      }}>
        {senderName && <Typography variant="caption" sx={{ display: "block", fontWeight: 700, color: "secondary.main" }}>{senderName}</Typography>}
        {src && (
          <Box component="img" src={src} alt={t("photo")} loading="lazy" onLoad={onImageLoad} onClick={() => onZoom(src)} data-testid="chat-image"
            sx={{ display: "block", width: 240, maxWidth: "100%", maxHeight: 320, objectFit: "cover", borderRadius: 1, cursor: "zoom-in",
              mb: text ? 0.5 : 0, bgcolor: "action.selected" }} />
        )}
        {text && (
          <Typography component="div" data-testid="chat-text"
            sx={{ whiteSpace: "pre-wrap", wordBreak: "break-word", overflowWrap: "anywhere", fontSize: emoji ?? "0.95rem", lineHeight: big ? 1.15 : 1.4,
              // colour emoji fallback per glyph (newer emojis on older phones)
              fontFamily: (th) => big ? EMOJI_FONT : `${th.typography.fontFamily}, ${EMOJI_FONT}` }}>
            {text}
          </Typography>
        )}
        <Typography variant="caption" component="div"
          sx={{ textAlign: "right", fontSize: 11, lineHeight: 1.2, mt: 0.25,
            // own bubble: translucent white time, ticks at full strength (read = cyan stays visible on the gradient)
            ...(own && !big ? { color: "rgba(255,255,255,.8)" } : { opacity: 0.75, color: big ? "text.secondary" : "inherit" }) }}>
          {timeLabel(message.at, locale)}
          {own && <ChatTicks status={message.status} onPrimary={!big} />}
        </Typography>
      </Box>
    </Box>
  );
}

function Composer({ conversationId, autoFocus, placeholder, compact, onFocus }: {
  conversationId: string; autoFocus?: boolean; placeholder?: string; compact?: boolean; onFocus: () => void;
}) {
  const t = useTranslations("chat");
  const dispatch = useAppDispatch();
  const [text, setText] = useState("");
  const [send, sendState] = useSendChatMessageMutation();
  const [upload, uploadState] = useChatUploadMutation();
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const boxRef = useRef<HTMLDivElement>(null);
  const busy = sendState.isLoading || uploadState.isLoading;
  // writing not possible (any more) → composer replaced by a notice: chat_minor (under 14: the short chat time after
  // the duel is over), chat_not_available (may not write to this person any more), impersonating (admin sudo), not_released
  const [blocked, setBlocked] = useState<string | null>(null);

  // keyboard opened/closed while typing → keep the composer (and the newest message) in view
  const keepVisible = useCallback(() => {
    if (document.activeElement !== inputRef.current) return;
    onFocus();
    boxRef.current?.scrollIntoView({ block: "nearest" });
  }, [onFocus]);
  useVisualViewportChange(keepVisible);

  const fail = (e: unknown) => {
    const code = errorCode(e);
    if (code && (BLOCKING as readonly string[]).includes(code)) { setBlocked(code); return; }
    if (code === "empty_message") return;
    const key = code === "rate_limited" ? "errors.rateLimited" : code === "text_too_long" ? "errors.tooLong"
      : code === "file_too_large" || code === "image_too_large" ? "errors.tooLarge" : code === "invalid_image" ? "errors.invalidImage"
        : code === "file_missing" ? "errors.upload" : "errors.send";
    dispatch(pushToast({ message: t(key), severity: "error" }));
  };

  const submit = async () => {
    const body = text.trim();
    if (!body || busy) return;
    setText("");
    try {
      await send({ id: conversationId, text: body }).unwrap();
    } catch (e) {
      setText((cur) => cur || body); // give the text back
      fail(e);
    }
    inputRef.current?.focus();
  };

  const sendPhoto = async (file: File) => {
    try {
      const { key } = await upload(file).unwrap();
      await send({ id: conversationId, image: key }).unwrap();
    } catch (e) {
      if (errorCode(e)) fail(e);
      else dispatch(pushToast({ message: t("errors.upload"), severity: "error" }));
    }
  };

  const insertEmoji = (emoji: string) => {
    const el = inputRef.current;
    const start = el?.selectionStart ?? text.length, end = el?.selectionEnd ?? text.length;
    const next = (text.slice(0, start) + emoji + text.slice(end)).slice(0, CHAT_MAX_LEN);
    setText(next);
    requestAnimationFrame(() => {
      el?.focus();
      const pos = start + emoji.length;
      el?.setSelectionRange(pos, pos);
    });
  };

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    // desktop: Enter sends, Shift+Enter = new line; touch keyboards: Enter is a new line (send button)
    if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
    if (typeof window !== "undefined" && window.matchMedia?.("(pointer: coarse)").matches) return;
    e.preventDefault();
    void submit();
  };

  if (blocked) {
    return (
      <Box sx={{ borderTop: 1, borderColor: "divider", p: 1 }}>
        <Alert severity="info" icon={blocked === "chat_minor" ? <span aria-hidden>🧸</span> : undefined} data-testid="chat-blocked" data-reason={blocked}>
          {t(`blocked.${blocked as Blocking}`)}
        </Alert>
      </Box>
    );
  }
  return (
    <Stack ref={boxRef} direction="row" spacing={0.5} data-testid="chat-composer"
      sx={{ alignItems: "flex-end", borderTop: 1, borderColor: "divider", px: compact ? 0.5 : 1, py: 0.75, bgcolor: "background.paper" }}>
      <EmojiPicker onPick={insertEmoji} disabled={busy} />
      <Tooltip title={t("photoButton")}>
        <span>
          <IconButton aria-label={t("photoButton")} onClick={() => fileRef.current?.click()} disabled={busy} data-testid="chat-photo-button">
            {uploadState.isLoading ? <CircularProgress size={20} /> : <PhotoCameraRoundedIcon />}
          </IconButton>
        </span>
      </Tooltip>
      <input ref={fileRef} type="file" accept="image/*" hidden data-testid="chat-photo-input"
        onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) void sendPhoto(f); }} />
      <InputBase inputRef={inputRef} value={text} onChange={(e) => setText(e.target.value.slice(0, CHAT_MAX_LEN))} onKeyDown={onKeyDown}
        onFocus={() => setTimeout(keepVisible, 300)} multiline maxRows={5} autoFocus={autoFocus}
        placeholder={placeholder ?? t("placeholder")} inputProps={{ maxLength: CHAT_MAX_LEN, "aria-label": t("placeholder"), "data-testid": "chat-input", enterKeyHint: "send" }}
        sx={{ flex: 1, minWidth: 0, px: 1.25, py: 0.75, borderRadius: 1, bgcolor: "action.hover", fontSize: 16 /* ≥ 16 px: no iOS zoom on focus */,
          fontFamily: (th) => `${th.typography.fontFamily}, ${EMOJI_FONT}` }} />
      <IconButton color="primary" aria-label={t("send")} onClick={() => void submit()} disabled={!text.trim() || busy} data-testid="chat-send">
        {sendState.isLoading ? <CircularProgress size={20} /> : <SendRoundedIcon />}
      </IconButton>
    </Stack>
  );
}
