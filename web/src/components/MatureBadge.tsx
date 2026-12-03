"use client";
// Mature questions (family edition): a small "E" square next to the question text, like the explicit label in music
// apps. The backend never serves these questions to players under 14; the badge tells everyone else why it's there.
import { useTranslations } from "next-intl";
import { Box, Tooltip } from "@mui/material";

/** "E" badge; renders nothing unless `mature` is set. */
export default function MatureBadge({ mature, size = 17, sx }: { mature?: boolean | null; size?: number; sx?: object }) {
  const t = useTranslations("mature");
  if (!mature) return null;
  return (
    <Tooltip title={t("badgeHint")}>
      <Box component="span" role="img" aria-label={t("badge")} data-testid="mature-badge"
        sx={{
          display: "inline-flex", alignItems: "center", justifyContent: "center", flexShrink: 0,
          width: size, height: size, borderRadius: 1, fontSize: Math.round(size * 0.65), fontWeight: 800, lineHeight: 1,
          fontFamily: "system-ui, sans-serif", letterSpacing: 0, userSelect: "none", cursor: "default",
          bgcolor: "text.secondary", color: "background.paper", verticalAlign: "middle", ml: 0.75, position: "relative", top: "-0.1em",
          ...sx,
        }}>
        E
      </Box>
    </Tooltip>
  );
}
