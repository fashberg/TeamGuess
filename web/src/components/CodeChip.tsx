"use client";
import { Chip, Tooltip } from "@mui/material";
import { useTranslations } from "next-intl";

/** A person's short code (UPN part before the @), only if enabled for the tenant – otherwise the API doesn't send it. */
export default function CodeChip({ code }: { code?: string | null }) {
  const t = useTranslations("card");
  if (!code) return null;
  return (
    <Tooltip title={t("codeHint")}>
      <Chip size="small" variant="outlined" label={code} data-testid="code-chip"
        sx={{ fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace", fontWeight: 700, letterSpacing: 0.5, height: 22 }} />
    </Tooltip>
  );
}
