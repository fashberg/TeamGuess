"use client";
import { Chip, Tooltip } from "@mui/material";
import { useTranslations } from "next-intl";

/** "Newbie" tag (in German too): less than 6 weeks at the company. */
export default function NewbieChip({ size = "small" }: { size?: "small" | "medium" }) {
  const t = useTranslations("card");
  return (
    <Tooltip title={t("newbieHint")}>
      <Chip size={size} label="🌱 Newbie" data-testid="newbie-tag"
        sx={{ background: "var(--gw-chip-bg)", color: "var(--gw-chip-fg)", fontWeight: 700, height: size === "small" ? 22 : undefined }} />
    </Tooltip>
  );
}
