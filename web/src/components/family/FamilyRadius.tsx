"use client";
// Family visibility filter (docs/multifamily.md): radius in kinship steps, shared by the player settings, the admin
// tenant settings, the tree/list hints and the admin visibility test. Labels: messages family.radius.steps.<n>
// (cumulative examples; everything from step 7 on shares one label).
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Slider, Stack, Tooltip, Typography } from "@mui/material";
import VisibilityOffRoundedIcon from "@mui/icons-material/VisibilityOffRounded";
import HourglassTopRoundedIcon from "@mui/icons-material/HourglassTopRounded";
import { useMeQuery, usePutSettingsMutation, useSettingsQuery } from "@/lib/api";
import { familyApi } from "@/lib/familyApi";
import { useAppDispatch } from "@/lib/hooks";

/** Highest step with its own example label. */
const LABELED_STEPS = 7;
/** Smallest radius players and tenants may use (store.FamilyRadiusMin) – smaller circles leave too few people for
 *  fair questions and leaderboards. The admin visibility test in the tree still goes down to 1. */
export const FAMILY_RADIUS_MIN = 5;

/** Example label for a radius ("Großeltern, Geschwister …"). */
export function useRadiusLabel() {
  const t = useTranslations("family.radius");
  return (n: number) => t(`steps.${Math.max(1, Math.min(n, LABELED_STEPS))}`);
}

/** Radius slider FAMILY_RADIUS_MIN..max with the current value and its example label below. */
export function FamilyRadiusSlider({ value, max, onChange, onCommit, label, disabled, testId }: {
  value: number; max: number; onChange: (v: number) => void; onCommit?: (v: number) => void; label?: string; disabled?: boolean; testId?: string;
}) {
  const t = useTranslations("family.radius");
  const radiusLabel = useRadiusLabel();
  const v = Math.max(FAMILY_RADIUS_MIN, Math.min(value, max));
  return (
    <Box data-testid={testId}>
      {label && <Typography variant="body2" sx={{ fontWeight: 600 }}>{label}</Typography>}
      <Stack direction="row" spacing={2} sx={{ alignItems: "center", px: 1 }}>
        <Slider min={FAMILY_RADIUS_MIN} max={Math.max(max, FAMILY_RADIUS_MIN)} step={1} marks value={v} disabled={disabled || max <= FAMILY_RADIUS_MIN} valueLabelDisplay="auto"
          onChange={(_, x) => onChange(x as number)} onChangeCommitted={(_, x) => onCommit?.(x as number)}
          aria-label={label ?? t("aria")} slotProps={{ input: { "data-testid": testId ? `${testId}-input` : undefined } as object }} />
        <Typography sx={{ fontWeight: 800, minWidth: 20, textAlign: "right" }} data-testid={testId ? `${testId}-value` : undefined}>{v}</Typography>
      </Stack>
      <Typography variant="caption" color="text.secondary" component="div" data-testid={testId ? `${testId}-label` : undefined}>
        {t("stepLabel", { n: v, label: radiusLabel(v) })}
      </Typography>
    </Box>
  );
}

/** Unobtrusive hint: "12 more relatives are hidden – change your range in the settings". */
export function FamilyHiddenHint({ count, sx }: { count: number; sx?: object }) {
  const t = useTranslations("family.radius");
  if (count <= 0) return null;
  return (
    <Alert severity="info" icon={<VisibilityOffRoundedIcon fontSize="small" />} data-testid="family-hidden-hint" sx={{ py: 0, ...sx }}
      action={<Button component={Link} href="/settings#family-radius" size="small" color="inherit" data-testid="family-hidden-settings">{t("change")}</Button>}>
      {t("hidden", { count })}
    </Alert>
  );
}

/** Tree: the range slider right there (min..max of the tenant), always shown while the filter is on. The text counts
 *  only what the slider can change: persons hidden at the chosen step but visible at the tenant maximum
 *  (hiddenByRadius); persons out of reach even at the maximum are not mentioned. Dragging previews the count, the
 *  chosen step is saved after a short pause and the tree refreshes. */
export function FamilyRangeBar({ hiddenByRadius, hiddenCount, playHint, inPlay, sx }: {
  hiddenByRadius?: Record<string, number>; hiddenCount: number;
  /** family list: "Du spielst nur mit diesen Personen … Das sind aktuell n Personen." below the slider */
  playHint?: number;
  /** persons in play at the current range: shows the points factor of the chosen step (game.PeopleFactor) */
  inPlay?: number; sx?: object;
}) {
  const t = useTranslations("family.radius");
  const radiusLabel = useRadiusLabel();
  const locale = useLocale();
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const { data: settings } = useSettingsQuery(undefined, { skip: me?.tenant.edition !== "family" });
  const [save] = usePutSettingsMutation();
  const fv = settings?.familyVisibility ?? null;
  const [value, setValue] = useState<number | null>(null); // while dragging / saving
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const saved = useRef<number | null>(null); // last radius sent (the settings refetch may still be running)
  useEffect(() => () => { if (timer.current) clearTimeout(timer.current); }, []);
  useEffect(() => setValue(null), [fv?.radius]);
  if (!fv || !hiddenByRadius || !me) return hiddenCount > 0 ? <FamilyHiddenHint count={hiddenCount} sx={sx} /> : null;
  const min = FAMILY_RADIUS_MIN;
  const max = Math.max(fv.max, min);
  const v = Math.max(min, Math.min(value ?? fv.radius, max));
  // persons in play at the chosen step → points factor (same formula as the server)
  const atStep = inPlay !== undefined ? inPlay + (hiddenByRadius[String(fv.radius)] ?? hiddenCount) - (hiddenByRadius[String(v)] ?? hiddenCount) : null;
  const factor = atStep !== null ? peopleFactor(atStep) : null;
  // reachable by a larger range (up to the tenant maximum) – what the slider can change
  const outside = Math.max(0, (hiddenByRadius[String(v)] ?? hiddenCount) - (hiddenByRadius[String(max)] ?? 0));
  const commit = (r: number) => {
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(async () => {
      if (r === (saved.current ?? fv.radius)) return;
      saved.current = r;
      try {
        await save({ ...me.settings, familyRadius: r }).unwrap();
        // a different range changes what the player sees everywhere (like the settings page)
        dispatch(familyApi.util.invalidateTags(["Family", "FamilyTodos", "Leaderboard", "Qotd", "Eligibility", "Me"]));
      } catch { saved.current = null; setValue(null); }
    }, 350);
  };
  return (
    <Alert severity="info" icon={<VisibilityOffRoundedIcon fontSize="small" />} data-testid="family-range-bar"
      sx={{ py: 0.25, "& .MuiAlert-message": { width: "100%", py: 0.75, overflow: "visible" }, ...sx }}>
      {/* wide screens: text · narrow slider · step label in one row; phones: stacked */}
      <Stack direction={{ xs: "column", md: "row" }} spacing={{ xs: 0.25, md: 2 }} sx={{ alignItems: { md: "center" } }}>
        <Typography variant="body2" data-testid="family-range-text" sx={{ flex: { md: "1 1 auto" }, minWidth: 0 }}>
          {outside > 0 ? t("rangeOutside", { count: outside }) : t("rangeAll")}
        </Typography>
        {max > min && (
          <Stack direction="row" spacing={1.25} sx={{ alignItems: "center", flexShrink: 0, pr: { xs: 1, md: 0 } }}>
            <Typography variant="caption" sx={{ whiteSpace: "nowrap" }}>{t("aria")}</Typography>
            <Slider size="small" min={min} max={max} step={1} marks value={v} valueLabelDisplay="auto" aria-label={t("aria")}
              sx={{ width: { xs: "auto", md: 140 }, flex: { xs: 1, md: "none" }, py: 1 }}
              onChange={(_, x) => { setValue(x as number); commit(x as number); }}
              slotProps={{ input: { "data-testid": "family-range-input" } as object }} />
            <Typography sx={{ fontWeight: 800, minWidth: 14, textAlign: "right" }} data-testid="family-range-value">{v}</Typography>
            {factor !== null && (
              <Tooltip title={t("factorHint", { count: atStep ?? 0 })}>
                <Typography variant="caption" sx={{ fontWeight: 800, whiteSpace: "nowrap", color: "warning.main" }} data-testid="family-range-factor">
                  {t("factor", { factor: factor.toLocaleString(locale, { maximumFractionDigits: 1 }) })}</Typography>
              </Tooltip>
            )}
          </Stack>
        )}
        <Typography variant="caption" color="text.secondary" component="div" sx={{ flex: { md: "0 1 auto" }, maxWidth: { md: 300 } }}>
          {t("stepLabel", { n: v, label: radiusLabel(v) })}
        </Typography>
      </Stack>
      {playHint !== undefined && <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.5 }} data-testid="family-range-play">
        {t("playHint", { count: playHint })}</Typography>}
    </Alert>
  );
}

/** Points factor of the family edition: √(persons / 50), 0.5 … 2.5, rounded to 0.1 (game.PeopleFactor). */
export const peopleFactor = (n: number) => (n <= 0 ? 1 : Math.round(Math.min(2.5, Math.max(0.5, Math.sqrt(n / 50))) * 10) / 10);

/** Own claim of an existing person ("Bist du …?") still awaits confirmation: until then the player only sees
 *  themselves and the persons they entered (visibility filter with confirmClaims). */
export function FamilyClaimPendingNotice({ sx }: { sx?: object }) {
  const t = useTranslations("family.radius");
  const { data: me } = useMeQuery();
  if (me?.tenant.edition !== "family" || !me.family?.claimPending) return null;
  return <Alert severity="info" icon={<HourglassTopRoundedIcon fontSize="small" />} data-testid="family-claim-pending" sx={sx}>{t("claimPending")}</Alert>;
}
