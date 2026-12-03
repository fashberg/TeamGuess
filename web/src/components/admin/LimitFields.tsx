"use client";
// Question limit inputs (platform default and per tenant): off, N per calendar day, or N per rolling Y hours.
import { useTranslations } from "next-intl";
import { MenuItem, Stack, TextField } from "@mui/material";

export type LimitMode = "default" | "off" | "day" | "window";
export interface LimitForm { mode: LimitMode; limit: string; hours: string }

/** Stored values → form (limit null = platform default, only offered with allowDefault). */
export function toLimitForm(limit: number | null | undefined, hours: number | null | undefined, allowDefault: boolean, def = 200): LimitForm {
  if (limit == null) return allowDefault ? { mode: "default", limit: String(def), hours: "24" } : { mode: "day", limit: String(def), hours: "24" };
  if (limit === 0) return { mode: "off", limit: String(def), hours: "24" };
  return hours ? { mode: "window", limit: String(limit), hours: String(hours) } : { mode: "day", limit: String(limit), hours: "24" };
}

/** Form → API values. */
export function fromLimitForm(f: LimitForm): { dailyQuestionLimit: number | null; dailyLimitHours: number | null } {
  switch (f.mode) {
    case "default": return { dailyQuestionLimit: null, dailyLimitHours: null };
    case "off": return { dailyQuestionLimit: 0, dailyLimitHours: null };
    case "day": return { dailyQuestionLimit: Number(f.limit), dailyLimitHours: 0 };
    default: return { dailyQuestionLimit: Number(f.limit), dailyLimitHours: Number(f.hours) };
  }
}

export const limitFormValid = (f: LimitForm) => {
  const n = Number(f.limit), h = Number(f.hours);
  if (f.mode === "day" || f.mode === "window") { if (f.limit.trim() === "" || !Number.isInteger(n) || n < 1 || n > 1000) return false; }
  if (f.mode === "window") { if (f.hours.trim() === "" || !Number.isInteger(h) || h < 1 || h > 168) return false; }
  return true;
};

export default function LimitFields({ value, onChange, allowDefault, testId }: {
  value: LimitForm; onChange: (v: LimitForm) => void; allowDefault?: boolean; testId?: string;
}) {
  const t = useTranslations("gameSettings");
  const modes: LimitMode[] = allowDefault ? ["default", "off", "day", "window"] : ["off", "day", "window"];
  return (
    <Stack spacing={1.5} data-testid={testId}>
      <TextField select label={t("limitMode")} value={value.mode} sx={{ maxWidth: 320 }} data-testid={testId && `${testId}-mode`}
        onChange={(e) => onChange({ ...value, mode: e.target.value as LimitMode })} helperText={t(`limitModeHint.${value.mode}`)}>
        {modes.map((m) => <MenuItem key={m} value={m}>{t(`limitModes.${m}`)}</MenuItem>)}
      </TextField>
      {(value.mode === "day" || value.mode === "window") && (
        <Stack direction="row" spacing={1.5}>
          <TextField type="number" label={t("limitCount")} value={value.limit} sx={{ maxWidth: 160 }} data-testid={testId && `${testId}-count`}
            onChange={(e) => onChange({ ...value, limit: e.target.value })} inputProps={{ min: 1, max: 1000 }} />
          {value.mode === "window" && (
            <TextField type="number" label={t("limitHours")} value={value.hours} sx={{ maxWidth: 160 }} data-testid={testId && `${testId}-hours`}
              onChange={(e) => onChange({ ...value, hours: e.target.value })} inputProps={{ min: 1, max: 168 }} helperText="1–168" />
          )}
        </Stack>
      )}
    </Stack>
  );
}
