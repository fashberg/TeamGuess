"use client";
// Kids mode (family edition): a teddy bear next to the name of every player whose kids mode is active.
// <KidsBadge /> for JSX (with an accessible label), withTeddy() for names inside translated strings.
import { useTranslations } from "next-intl";
import { Box } from "@mui/material";

export const TEDDY = "🧸";

/** "Name 🧸" when kids mode is active for that player, else the plain name. */
export const withTeddy = (name: string, kids?: boolean | null) => (kids ? `${name} ${TEDDY}` : name);

/** Teddy after a name; renders nothing unless `kids` is set. */
export default function KidsBadge({ kids, size }: { kids?: boolean | null; size?: number | string }) {
  const t = useTranslations("kids");
  if (!kids) return null;
  return (
    <Box component="span" role="img" aria-label={t("badge")} title={t("badge")} data-testid="kids-badge"
      sx={{ ml: 0.5, fontSize: size ?? "0.95em", lineHeight: 1, display: "inline-block", verticalAlign: "baseline", flexShrink: 0 }}>
      {TEDDY}
    </Box>
  );
}
