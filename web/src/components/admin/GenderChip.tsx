"use client";
// Compact gender marker for staff screens (company edition): ♂ / ♀ / ? with a tooltip "Gender: male – source: first name".
// The gender only steers the choice of similar answer options; it is never shown to players.
import { useTranslations } from "next-intl";
import { Chip, Tooltip } from "@mui/material";
import type { GenderInfo } from "@/lib/types";

export const GENDER_SYMBOL = { m: "♂", f: "♀", x: "?" } as const;

/** "männlich · Vorname" etc. (shared by chip tooltip, user data column and the gender tab). */
export function useGenderText() {
  const t = useTranslations("gender");
  return {
    value: (g: GenderInfo["gender"]) => t(`values.${g}`),
    source: (s: GenderInfo["genderSource"]) => t(`sources.${s}`),
    full: (gi: GenderInfo) => t("tooltip", { gender: t(`values.${gi.gender}`), source: t(`sources.${gi.genderSource}`) }),
  };
}

export default function GenderChip({ info, testId = "gender-chip" }: { info: GenderInfo; testId?: string }) {
  const txt = useGenderText();
  const override = info.genderSource === "override";
  return (
    <Tooltip title={txt.full(info)}>
      <Chip size="small" variant={override ? "filled" : "outlined"} color={override ? "primary" : "default"} label={GENDER_SYMBOL[info.gender]}
        aria-label={txt.full(info)} data-testid={testId} data-gender={info.gender} data-source={info.genderSource}
        sx={{ minWidth: 28, height: 22, fontWeight: 700, "& .MuiChip-label": { px: 0.75 } }} />
    </Tooltip>
  );
}
