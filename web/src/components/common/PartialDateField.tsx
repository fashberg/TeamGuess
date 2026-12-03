"use client";
// Date input for dates that may be only partly known: full date, day + month only, or year only.
// One large text field: "14.3.1982", "14.3." or "1982" – the precision follows from what is typed, so there is no
// calendar to page through and no extra switch. Below it the date is spelled out ("14. März 1982") as a check.
// Fully controlled via the contract string of src/lib/partialDate.ts ("YYYY-MM-DD" | "--MM-DD" | "YYYY", "" = empty);
// unparsable or impossible input is kept locally, reported as "" and flagged via onValidChange.
import { useEffect, useRef, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Box, Button, FormHelperText, Stack, TextField } from "@mui/material";
import { comparePartialDates, DATE_PRECISIONS, daysInMonth, formatPartialDate, isFuturePartialDate, parsePartialDate, toPartialDateString, type DatePrecision } from "@/lib/partialDate";

type Parsed = { value: string; precision: DatePrecision } | { error: "notUnderstood" | "yearDigits" | "invalidDay" | "invalidMonth" } | null;

/** Typed text → contract string. Accepts "14.3.1982", "14.03.", "14.3", "1982" (also "/", "-" or spaces as separators, ISO "1982-03-14"). */
function parseInput(raw: string): Parsed {
  const s = raw.trim();
  if (!s) return null;
  let m = /^(\d{4})-(\d{1,2})-(\d{1,2})$/.exec(s); // pasted ISO date
  const parts = m ? [m[3], m[2], m[1]] : s.replace(/[\s/-]+/g, ".").replace(/\.$/, "").split(".");
  if (parts.some((p) => !/^\d+$/.test(p)) || parts.length > 3) return { error: "notUnderstood" };
  if (parts.length === 1) {
    if (parts[0].length !== 4) return { error: parts[0].length > 2 ? "yearDigits" : "notUnderstood" };
    return { value: parts[0], precision: "year" };
  }
  const [d, mo, y] = parts.map(Number);
  if (mo < 1 || mo > 12) return { error: "invalidMonth" };
  if (parts.length === 3 && parts[2].length !== 4) return { error: "yearDigits" };
  const year = parts.length === 3 ? y : null;
  if (d < 1 || d > daysInMonth(mo, year)) return { error: "invalidDay" };
  const precision: DatePrecision = year ? "full" : "day_month";
  return { value: toPartialDateString({ precision, year, month: mo, day: d }), precision };
}

/** Contract string → text shown in the field ("14.03.1982" | "14.03." | "1982"). */
function toInput(value: string): string {
  const p = parsePartialDate(value);
  if (!p) return "";
  const dd = String(p.day ?? "").padStart(2, "0"), mm = String(p.month ?? "").padStart(2, "0");
  return p.precision === "year" ? String(p.year) : p.precision === "day_month" ? `${dd}.${mm}.` : `${dd}.${mm}.${p.year}`;
}

export interface PartialDateFieldProps {
  label: string;
  /** Contract string ("YYYY-MM-DD" | "--MM-DD" | "YYYY") or "" */
  value: string;
  onChange: (v: string) => void;
  /** false while the input is unparsable, impossible (31.02.), out of range, of a precision not allowed or before `min` – disable saving then. */
  onValidChange?: (valid: boolean) => void;
  /** Accepted precisions (default: all three). */
  allowedPrecisions?: DatePrecision[];
  /** Accepted year range (default 1000 … current year). */
  minYear?: number; maxYear?: number;
  /** Earliest allowed date (contract string, e.g. the birth date for a date of death); minError is shown when violated. */
  min?: string; minError?: string;
  required?: boolean; disabled?: boolean;
  /** "Clear date" action (sets ""). */
  clearable?: boolean;
  error?: boolean; helperText?: React.ReactNode;
  /** Base data-testid: <id>-input, <id>-clear, <id>-field */
  testId?: string;
}

export default function PartialDateField({ label, value, onChange, onValidChange, allowedPrecisions = DATE_PRECISIONS, minYear = 1000, maxYear, min, minError,
  required, disabled, clearable, error, helperText, testId }: PartialDateFieldProps) {
  const t = useTranslations("common.partialDate");
  const locale = useLocale();
  const maxY = maxYear ?? new Date().getFullYear();
  const [text, setText] = useState(() => toInput(value));
  const [touched, setTouched] = useState(false); // format errors only after leaving the field (no red text while typing)
  const emitted = useRef(value);
  // value changed from outside (reset, loaded data) → take it over
  useEffect(() => {
    if (value === emitted.current) return;
    emitted.current = value;
    setText(toInput(value));
  }, [value]);

  const parsed = parseInput(text);
  const ok = parsed && "value" in parsed ? parsed : null;
  const year = ok ? parsePartialDate(ok.value)?.year ?? null : null;
  const badYear = year != null && (year < minYear || year > maxY);
  const notAllowed = !!ok && !allowedPrecisions.includes(ok.precision);
  const future = !!ok && isFuturePartialDate(ok.value);
  const beforeMin = !!ok && !!min && (comparePartialDates(ok.value, min) ?? 0) < 0;
  const accepted = ok && !badYear && !notAllowed && !future && !beforeMin ? ok.value : "";

  const update = (s: string) => {
    setText(s);
    const p = parseInput(s);
    const v = p && "value" in p ? p.value : "";
    emitted.current = v;
    if (v !== value) onChange(v);
  };

  const formatError = parsed && "error" in parsed ? parsed.error : null;
  const valid = !formatError && !badYear && !notAllowed && !future && !beforeMin;
  useEffect(() => { onValidChange?.(valid); }, [valid, onValidChange]);

  const msg = future ? t("future") : badYear ? t("invalidYear", { min: minYear, max: maxY })
    : notAllowed ? t("needs", { what: allowedPrecisions.map((p) => t(`example_${p}`)).join(" / ") })
    : beforeMin ? minError ?? null
    : formatError && touched ? t(formatError)
    : required && !text.trim() && touched ? t("required") : null;
  // spelled-out check of what was understood ("14. März 1982", "14. März (ohne Jahr)", "1982 (nur das Jahr)")
  const readout = accepted ? t(`readout_${ok!.precision}`, { date: formatPartialDate(accepted, locale, "long") ?? "" }) : null;
  const tid = (s: string) => (testId ? `${testId}-${s}` : undefined);

  return (
    <Box data-testid={tid("field")}>
      <TextField fullWidth label={label} required={required} value={text} disabled={disabled} error={!!error || !!msg}
        onChange={(e) => update(e.target.value.replace(/[^\d.\s/-]/g, "").slice(0, 12))} onBlur={() => setTouched(true)}
        sx={{ "& .MuiInputBase-input": { fontVariantNumeric: "tabular-nums" } }}
        slotProps={{ inputLabel: { shrink: true }, htmlInput: { inputMode: "decimal", autoComplete: "off", placeholder: t("placeholder"), "data-testid": tid("input") } }} />
      <Stack direction="row" spacing={1} useFlexGap sx={{ alignItems: "center", justifyContent: "space-between", mt: 0.25, minHeight: 28 }}>
        <FormHelperText error={!!msg} sx={{ mx: 1.75, mt: 0, color: msg ? undefined : readout ? "text.primary" : undefined }}
          data-testid={tid("readout")}>
          {msg ?? readout ?? helperText ?? t("examples", { examples: allowedPrecisions.map((p) => t(`example_${p}`)).join(" · ") })}
        </FormHelperText>
        {clearable && text && !disabled && (
          <Button size="small" onClick={() => { setTouched(false); update(""); }} data-testid={tid("clear")} sx={{ flexShrink: 0 }}>{t("clear")}</Button>
        )}
      </Stack>
    </Box>
  );
}
