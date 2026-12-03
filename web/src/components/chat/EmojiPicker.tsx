"use client";
// Emoji picker: common colour emojis in groups (newer ones render through the self-hosted colour font on older phones), a scrollable grid in a popover (plain Unicode, no library). The grid uses
// fixed cells centred in the panel, so the margins left and right are always equal.
import { thinScrollbar } from "@/theme";
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Box, IconButton, Popover, Tooltip, Typography } from "@mui/material";
import EmojiEmotionsOutlinedIcon from "@mui/icons-material/EmojiEmotionsOutlined";
import { EMOJI_FONT, colorEmoji } from "@/lib/emojiFont";

export const EMOJI_GROUPS = {
  smileys: [
    "😀", "😃", "😄", "😁", "😆", "😅", "😂", "🥲", "🤣", "😊", "😇", "🙂", "🙃", "😉", "😌", "😍", "🥰", "😘", "😗", "😙",
    "😚", "😋", "😛", "😝", "😜", "🤪", "🤨", "🧐", "🤓", "🥸", "😎", "🤩", "🥳", "😏", "😒", "😞", "😔", "😟", "😕", "🙁",
    "😣", "😖", "😫", "😩", "🥺", "😢", "😭", "😤", "😠", "😡", "🤬", "🤯", "😳", "🥵", "🥶", "😱", "😨", "😰", "😥", "😓",
    "🤗", "🫣", "🤔", "🤭", "🫢", "🤫", "🤥", "😶", "😐", "😑", "😬", "🙄", "😯", "😦", "😧", "😮", "😲", "🥱", "😴", "🤤",
    "😪", "😵", "🤐", "🥴", "🤢", "🤮", "🤧", "😷", "🤒", "🤕", "🤑", "🤠", "😈", "👻", "💩", "🤡", "👽", "🤖", "🎃", "😺",
  ],
  gestures: [
    "👍", "👎", "👌", "🤌", "✌️", "🤞", "🫰", "🤟", "🤘", "🤙", "👈", "👉", "👆", "👇", "☝️", "✋", "🤚", "🖐️", "🖖", "👋",
    "👏", "🙌", "🫶", "👐", "🤲", "🤝", "🙏", "✍️", "💪", "🦾", "🙈", "🙉", "🙊", "👀", "🧠", "💃", "🕺", "🤷", "🤦", "🙋",
  ],
  hearts: ["❤️", "🧡", "💛", "💚", "💙", "💜", "🤎", "🖤", "🤍", "💕", "💞", "💓", "💗", "💖", "💘", "💝", "💔", "❣️", "💋", "🌹"],
  animals: [
    "🐶", "🐱", "🐭", "🐹", "🐰", "🦊", "🐻", "🐼", "🐨", "🐯", "🦁", "🐮", "🐷", "🐸", "🐵", "🐔", "🐧", "🐦", "🦆", "🦉",
    "🐴", "🦄", "🐝", "🦋", "🐌", "🐞", "🐢", "🐍", "🐙", "🐬", "🐳", "🐟", "🦈", "🐘", "🦒", "🐿️", "🦔", "🌸", "🌻", "🌳",
  ],
  food: [
    "🍎", "🍐", "🍊", "🍋", "🍌", "🍉", "🍇", "🍓", "🍒", "🍑", "🥝", "🍅", "🥑", "🥕", "🌽", "🥨", "🥐", "🍞", "🧀", "🥚",
    "🍳", "🥓", "🍔", "🍟", "🍕", "🌭", "🥪", "🌮", "🍝", "🍣", "🍦", "🍰", "🎂", "🧁", "🍫", "🍿", "🍩", "🍪", "☕", "🍵",
    "🍺", "🍻", "🥂", "🍷", "🥤", "🧃",
  ],
  activities: [
    "🎉", "🎊", "🎈", "🎁", "🎄", "🎆", "✨", "⚽", "🏀", "🏈", "⚾", "🎾", "🏐", "🏓", "⛳", "🚴", "🏊", "⛷️", "🏆", "🥇",
    "🎮", "🎲", "🧩", "🎨", "🎬", "🎤", "🎧", "🎸", "🎹", "📚",
  ],
  travel: [
    "🚗", "🚕", "🚌", "🚑", "🚒", "🚲", "🛴", "🏍️", "🚂", "✈️", "🚀", "⛵", "🏖️", "🏝️", "⛰️", "🏕️", "🏠", "🏡", "🏰", "🗽",
    "🌞", "🌙", "⭐", "🌈", "☁️", "⛅", "🌧️", "⛈️", "❄️", "☃️",
  ],
  objects: [
    "📱", "💻", "📷", "📺", "⏰", "💡", "🔑", "🎓", "💼", "📅", "✏️", "📎", "✂️", "🔨", "🧸", "🪴", "🛒", "💰", "💎", "🍀",
    "✅", "❌", "❓", "❗", "💯", "🔥", "💥", "💤", "🎵", "🔔",
  ],
} as const;
export type EmojiGroup = keyof typeof EMOJI_GROUPS;
export const EMOJIS = Object.values(EMOJI_GROUPS).flat();

const CELL = 40; // px per emoji cell

export default function EmojiPicker({ onPick, disabled }: { onPick: (emoji: string) => void; disabled?: boolean }) {
  const t = useTranslations("chat");
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  return (
    <>
      <Tooltip title={t("emoji")}>
        <span>
          <IconButton aria-label={t("emoji")} onClick={(e) => setAnchor(e.currentTarget)} disabled={disabled} data-testid="chat-emoji-button">
            <EmojiEmotionsOutlinedIcon />
          </IconButton>
        </span>
      </Tooltip>
      <Popover open={!!anchor} anchorEl={anchor} onClose={() => setAnchor(null)} disableRestoreFocus marginThreshold={16}
        anchorOrigin={{ vertical: "top", horizontal: "left" }} transformOrigin={{ vertical: "bottom", horizontal: "left" }}
        slotProps={{ paper: { sx: { width: "calc(100vw - 32px)", maxWidth: 440, borderRadius: 1 } } }}>
        <Box sx={{ ...thinScrollbar, maxHeight: "min(50dvh, 360px)", overflowY: "auto", overscrollBehavior: "contain", py: 1 }} data-testid="chat-emoji-picker">
          {(Object.keys(EMOJI_GROUPS) as EmojiGroup[]).map((g) => (
            <Box key={g}>
              <Typography variant="caption" color="text.secondary" component="div"
                sx={{ px: 2, pt: 1, pb: 0.5, fontWeight: 700, position: "sticky", top: -8, bgcolor: "background.paper", zIndex: 1 }}>
                {t(`emojiGroups.${g}`)}
              </Typography>
              <Box sx={{ display: "grid", gridTemplateColumns: `repeat(auto-fill, ${CELL}px)`, justifyContent: "center", px: 1 }}>
                {EMOJI_GROUPS[g].map((e) => (
                  <Box key={e} component="button" type="button" onClick={() => onPick(colorEmoji(e))} aria-label={e}
                    sx={{ width: CELL, height: CELL, fontSize: 24, fontFamily: EMOJI_FONT, lineHeight: 1, p: 0, border: 0, bgcolor: "transparent", cursor: "pointer",
                      borderRadius: 1, display: "grid", placeItems: "center",
                      "&:hover, &:focus-visible": { bgcolor: "action.hover", outline: "none" } }}>
                    {colorEmoji(e)}
                  </Box>
                ))}
              </Box>
            </Box>
          ))}
        </Box>
      </Popover>
    </>
  );
}
