"use client";
// WhatsApp-style state of an own message: clock (sending), ✓ sent, ✓✓ delivered (grey), ✓✓ read (blue).
import { useTranslations } from "next-intl";
import { Box } from "@mui/material";
import DoneRoundedIcon from "@mui/icons-material/DoneRounded";
import DoneAllRoundedIcon from "@mui/icons-material/DoneAllRounded";
import AccessTimeRoundedIcon from "@mui/icons-material/AccessTimeRounded";
import type { ChatStatus } from "@/lib/chatApi";

/** `onPrimary`: inside an own bubble (brand gradient) – bright cyan for "read", the bubble's white otherwise. */
export default function ChatTicks({ status, onPrimary }: { status?: ChatStatus; onPrimary?: boolean }) {
  const t = useTranslations("chat.status");
  if (!status) return null;
  const Icon = status === "pending" ? AccessTimeRoundedIcon : status === "sent" ? DoneRoundedIcon : DoneAllRoundedIcon;
  const read = status === "read";
  return (
    <Box component="span" role="img" aria-label={t(status)} title={t(status)} data-testid="chat-ticks" data-status={status}
      sx={{ display: "inline-flex", verticalAlign: "middle", ml: 0.25, flexShrink: 0,
        color: read ? (onPrimary ? "#5eead4" : "info.main") : onPrimary ? "inherit" : "text.secondary",
        ...(read && onPrimary && { filter: "drop-shadow(0 0 1.5px rgba(0,0,0,.55))" }) }}>
      <Icon sx={{ fontSize: status === "pending" ? 12 : 15 }} />
    </Box>
  );
}
