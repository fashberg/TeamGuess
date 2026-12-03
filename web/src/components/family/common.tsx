"use client";
// Shared bits of the family screens: relation vocabulary, error texts, gender toggle, date field, person picker.
import { useCallback, useEffect, useMemo, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Autocomplete, Box, Chip, FormControlLabel, IconButton, InputAdornment, Stack, Switch, TextField, ToggleButton, ToggleButtonGroup, Typography } from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import PetsRoundedIcon from "@mui/icons-material/PetsRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import { errorCode } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { useErrorMessage } from "@/lib/useSafe";
import { useFamilyPersonsQuery, useFamilyRelationCandidatesQuery, type FamilyCandidatesArgs, type FamilyWriteResult } from "@/lib/familyApi";
import type { FamilyGender, FamilyKinship, FamilyPersonRow, FamilyRelationUi } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";

/** Relation chips "<person> is <kind> of <other>" in display order. Pets only know the owner relation. */
export const PERSON_RELATIONS: FamilyRelationUi[] = ["mother", "father", "daughter", "son", "sister", "brother", "married", "wasMarried",
  "partner", "wasPartner", "godmother", "godfather", "friend", "colleague", "neighbor", "boss", "employee"];
/** Social relations (no kinship, never inferred): friend/colleague/neighbor are mutual, boss/employee directed. */
export const SOCIAL_RELATIONS: FamilyRelationUi[] = ["friend", "colleague", "neighbor", "boss", "employee"];
export const PARTNER_KINDS: FamilyRelationUi[] = ["married", "wasMarried", "partner", "wasPartner"];
/** Gender implied by a relation label (preselects the gender of a new person). */
export const impliedGender = (k?: FamilyRelationUi | null): FamilyGender | null =>
  k === "mother" || k === "daughter" || k === "sister" || k === "godmother" ? "f"
    : k === "father" || k === "son" || k === "brother" || k === "godfather" ? "m" : null;

/** The relation fits the gender of the person it describes ("Mutter" only for women or unknown gender). */
export const relationFitsGender = (k: FamilyRelationUi, gender: FamilyGender) => { const g = impliedGender(k); return !g || gender === "x" || g === gender; };
/** Counterpart of a gendered relation (Mutter ↔ Vater …): a chosen chip after the gender was changed. */
export const GENDER_TWIN: Partial<Record<FamilyRelationUi, FamilyRelationUi>> = { mother: "father", father: "mother", daughter: "son", son: "daughter",
  sister: "brother", brother: "sister", godmother: "godfather", godfather: "godmother" };

/** "<person> ist [chip] von …": the relation chips that fit the gender; deselectable = clicking the chosen chip clears it. */
export function RelationChips({ value, onChange, gender, kinds = PERSON_RELATIONS, deselectable }: {
  value: FamilyRelationUi | null; onChange: (k: FamilyRelationUi | null) => void; gender: FamilyGender; kinds?: FamilyRelationUi[]; deselectable?: boolean;
}) {
  const t = useTranslations("family");
  return (
    <Stack direction="row" sx={{ flexWrap: "wrap", gap: 1 }}>
      {kinds.filter((k) => relationFitsGender(k, gender)).map((k) => (
        <Chip key={k} label={t(`rel.${k}`)} color={value === k ? "primary" : "default"} variant={value === k ? "filled" : "outlined"} data-testid={`rel-${k}`}
          onClick={() => onChange(value === k && deselectable ? null : k)} />
      ))}
    </Stack>
  );
}

/** Request fields for partner kinds (the server also accepts the plain UI kind). */
export const partnerFields = (k: FamilyRelationUi) => PARTNER_KINDS.includes(k)
  ? { married: k === "married" || k === "wasMarried", status: (k === "wasMarried" || k === "wasPartner" ? "former" : "current") as "current" | "former" }
  : {};

const today = () => new Date().toISOString().slice(0, 10);
export { today };

/** "1952 – 2019", "* 2008", "† 2019" for list rows. */
export function lifeSpan(p: { birthYear?: number | null; deathYear?: number | null; deceased?: boolean }) {
  if (p.birthYear && p.deathYear) return `${p.birthYear} – ${p.deathYear}`;
  if (p.birthYear) return `* ${p.birthYear}${p.deceased ? " †" : ""}`;
  if (p.deathYear) return `† ${p.deathYear}`;
  return p.deceased ? "†" : "";
}
export const nameWithCross = (name: string, deceased?: boolean) => (deceased ? `${name} †` : name);

/** Family API errors (409 codes etc.) → text; falls back to the generic error texts. */
export function useFamilyError() {
  const t = useTranslations("family.errors");
  const generic = useErrorMessage();
  return useCallback((e: unknown) => {
    const c = errorCode(e);
    const fields = (e as { data?: { fields?: string[] } })?.data?.fields;
    if (c === "invalid_person" && fields?.length) return fields.map((f) => (t.has(f) ? t(f) : f)).join(" ");
    return c && t.has(c) ? t(c) : generic(e);
  }, [t, generic]);
}

/** Toast after a contribution: "+75 points" or "saved" (already rewarded / daily cap / admin). */
export function usePointsToast() {
  const t = useTranslations("family");
  const dispatch = useAppDispatch();
  return useCallback((r: FamilyWriteResult | undefined, what: "person" | "relation") => {
    const pts = r?.points ?? 0;
    const msg = pts > 0 ? t("pointsEarned", { points: pts }) : r?.reason && t.has(`noPoints.${r.reason}`) ? t(`noPoints.${r.reason}`)
      : t(what === "person" ? "personSaved" : "relationSaved");
    dispatch(pushToast({ message: msg, severity: "success" }));
    r?.warnings?.forEach((w) => { if (t.has(`warnings.${w}`)) dispatch(pushToast({ message: t(`warnings.${w}`), severity: "warning" })); });
  }, [t, dispatch]);
}

export function GenderToggle({ value, onChange, required }: { value: FamilyGender; onChange: (g: FamilyGender) => void; required?: boolean }) {
  const t = useTranslations("family.gender");
  const missing = required && value !== "m" && value !== "f"; // own profile: kinship labels need m/f
  return (
    <Box>
      <Typography variant="caption" color={missing ? "error" : "text.secondary"} component="div" sx={{ mb: 0.5 }}>{t("label")}{required && " *"}</Typography>
      <ToggleButtonGroup exclusive fullWidth size="small" value={value} onChange={(_, v) => v && onChange(v)} data-testid="family-gender"
        sx={missing ? { outline: 1, outlineColor: "error.main", borderRadius: 1 } : undefined}>
        <ToggleButton value="m" data-testid="gender-m">{t("m")}</ToggleButton>
        <ToggleButton value="f" data-testid="gender-f">{t("f")}</ToggleButton>
        <ToggleButton value="x" data-testid="gender-x">{t("x")}</ToggleButton>
      </ToggleButtonGroup>
      {missing && <Typography variant="caption" color="error" data-testid="gender-required">{t("required")}</Typography>}
    </Box>
  );
}

/** Date input (native picker on phones); never in the future. Wedding dates – birth/death dates use PartialDateField. */
/** clearable: small ✕ to empty the field. */
export function DateField({ label, value, onChange, testId, min, helperText, required, clearable }: {
  label: string; value: string; onChange: (v: string) => void; testId?: string; min?: string; helperText?: string; required?: boolean; clearable?: boolean;
}) {
  const t = useTranslations("family.errors");
  const tc = useTranslations("common");
  const max = today();
  const future = !!value && value > max;
  const beforeMin = !!value && !!min && value < min;
  return (
    <TextField type="date" label={label} value={value} onChange={(e) => onChange(e.target.value)} fullWidth required={required}
      error={future || beforeMin || (required && !value)} helperText={future ? t("date_in_future") : beforeMin ? t("death_before_birth") : helperText}
      slotProps={{ inputLabel: { shrink: true }, htmlInput: { max, min, "data-testid": testId },
        // small ✕: native date inputs can't be emptied reliably on every phone
        input: value && clearable ? { endAdornment: (
          <InputAdornment position="end">
            <IconButton size="small" edge="end" aria-label={tc("clear")} onClick={() => onChange("")} data-testid={testId ? `${testId}-clear` : undefined}>
              <CloseRoundedIcon fontSize="small" />
            </IconButton>
          </InputAdornment>) } : undefined }} />
  );
}

/** "Verstorben" switch next to the date of death (staff only, never on one's own person). A known date of death
 *  implies deceased: the switch is then on and disabled; `checked` is the stored flag (deceased without date). */
export function DeceasedSwitch({ checked, onChange, hasDate }: { checked: boolean; onChange: (v: boolean) => void; hasDate: boolean }) {
  const t = useTranslations("family.fields");
  return (
    <FormControlLabel data-testid="person-deceased"
      control={<Switch checked={checked || hasDate} disabled={hasDate} onChange={(e) => onChange(e.target.checked)} slotProps={{ input: { "data-testid": "person-deceased-input" } as object }} />}
      label={<><Typography>{t("deceased")}</Typography>
        <Typography variant="caption" color="text.secondary" component="div">{hasDate ? t("deceasedByDate") : t("deceasedHint")}</Typography></>} />
  );
}

/** Autocomplete with free text (profession, residence, species). */
export function FreeAutocomplete({ label, value, onChange, options, testId, helperText }: {
  label: string; value: string; onChange: (v: string) => void; options: string[]; testId?: string; helperText?: string;
}) {
  return (
    <Autocomplete freeSolo options={options} inputValue={value} onInputChange={(_, v) => onChange(v)}
      renderInput={(p) => <TextField {...p} label={label} helperText={helperText}
        slotProps={{ htmlInput: { ...p.inputProps, maxLength: 80, "data-testid": testId } }} />} />
  );
}

/** Plausibility error codes (dates, gender roles): anyone may save them anyway ("force"). Mirrors family.IsSoft. */
export const SOFT_CODES = ["implausible_age", "disjoint_lifetimes", "gender_mismatch", "mother_exists", "father_exists"];

/** Disabled picker entry: text shown instead of the kinship; implied = relation already exists/follows (green check). */
export interface PickerDisabled { text: string; implied?: boolean }

/** Person picker over all family persons (families are small: the whole list is loaded once).
 *  disabled: entries that are shown but not selectable (e.g. "✓ Bruder (ergibt sich bereits)").
 *  relation: the relation the picked person will get → persons for whom it is impossible (GET /family/relation-candidates,
 *  the same rules the server applies on save) are hidden, unless they are listed in `disabled` (already true → shown as done).
 *  allowSoft: keep persons that only fail a plausibility rule (admins); everyone else can reveal them with the small
 *  "Alle Personen zeigen" link (e.g. two mothers, unusual dates) and then save with "Trotzdem speichern".
 *  Persons ruled out by a hard rule still turn up greyed out with the reason ("Diese Person hat schon zwei Eltern.")
 *  once their name is typed – so nobody wonders where they went; soft ones (gender, dates) stay behind the link. */
export function PersonPicker({ label, value, onChange, kind, exclude, disabled, testId, tenant, admin, autoFocus, relation, allowSoft }: {
  label: string; value: string | null; onChange: (id: string | null, row?: FamilyPersonRow) => void; kind?: "person" | "pet";
  exclude?: string[]; disabled?: Record<string, PickerDisabled>; testId?: string; tenant?: string; admin?: boolean; autoFocus?: boolean;
  relation?: Omit<FamilyCandidatesArgs, "tenant" | "admin"> | null; allowSoft?: boolean;
}) {
  const locale = useLocale();
  const t = useTranslations("family.addRelation");
  const te = useTranslations("family.errors");
  const { data, isLoading } = useFamilyPersonsQuery(admin ? { tenant, admin } : undefined);
  const { data: cand } = useFamilyRelationCandidatesQuery({ ...relation!, ...(admin ? { tenant, admin } : {}) }, { skip: !relation?.kind });
  const [showAll, setShowAll] = useState(false);
  const soft = allowSoft || showAll;
  const hidden = useMemo(() => new Set(relation?.kind ? (cand?.blocked ?? []).filter((b) => !(soft && b.soft) && !disabled?.[b.id]).map((b) => b.id) : []),
    [cand, relation?.kind, soft, disabled]);
  const softHidden = !soft && (cand?.blocked ?? []).some((b) => b.soft && !disabled?.[b.id]);
  const all = useMemo(() => (data?.persons ?? []).filter((p) => (!kind || p.kind === kind) && !exclude?.includes(p.id)), [data, kind, exclude]);
  const options = useMemo(() => all.filter((p) => !hidden.has(p.id)), [all, hidden]);
  // a selection that became impossible (other relation kind chosen) is cleared
  useEffect(() => { if (value && hidden.has(value)) onChange(null); }, [value, hidden, onChange]);
  const hiddenCount = all.length - options.length;
  const selected = options.find((p) => p.id === value) ?? null;
  // reason per hidden person (shown greyed out when its name is typed)
  const blockedWhy = useMemo(() => new Map((cand?.blocked ?? []).filter((b) => hidden.has(b.id) && !b.soft)
    .map((b) => [b.id, te.has(b.code) ? te(b.code) : t("notPossible")])), [cand, hidden, te, t]);
  const disabledText = (id: string) => disabled?.[id]?.text ?? blockedWhy.get(id);
  return (
    <Autocomplete options={all} value={selected} loading={isLoading} onChange={(_, v) => onChange(v?.id ?? null, v ?? undefined)}
      getOptionLabel={(o) => o.displayName} isOptionEqualToValue={(a, b) => a.id === b.id}
      filterOptions={(opts, st) => {
        const q = st.inputValue.trim().toLowerCase();
        return opts.filter((o) => (q ? o.displayName.toLowerCase().includes(q) : true) && (!hidden.has(o.id) || (q.length >= 2 && blockedWhy.has(o.id))));
      }}
      getOptionDisabled={(o) => !!disabled?.[o.id] || hidden.has(o.id)}
      slotProps={{ listbox: { sx: { "& .MuiAutocomplete-option[aria-disabled='true']": { opacity: 0.8 } } } }}
      renderOption={({ key, ...props }, o) => (
        <Box component="li" key={key} {...props} sx={{ display: "flex", gap: 1.25, alignItems: "center" }}
          data-disabled-reason={disabledText(o.id)}>
          <PersonAvatar name={o.displayName} photo={o.photo} size={32} />
          <Box sx={{ minWidth: 0 }}>
            <Typography noWrap>{nameWithCross(o.displayName, o.deceased)}{o.kind === "pet" && <PetsRoundedIcon sx={{ fontSize: 14, ml: 0.5 }} />}</Typography>
            {disabled?.[o.id] ? (
              <Typography variant="caption" noWrap component="div" data-testid="picker-implied"
                sx={{ display: "flex", alignItems: "center", gap: 0.5, color: disabled[o.id].implied ? "success.main" : "text.secondary", fontWeight: 600 }}>
                {disabled[o.id].implied && <CheckCircleRoundedIcon sx={{ fontSize: 14 }} />}{disabled[o.id].text}
              </Typography>
            ) : hidden.has(o.id) ? (
              <Typography variant="caption" color="text.secondary" component="div" data-testid="picker-blocked" sx={{ fontWeight: 600, whiteSpace: "normal" }}>
                {blockedWhy.get(o.id)}
              </Typography>
            ) : (
              <Typography variant="caption" color="text.secondary" noWrap component="div">
                {[kinLabel(o.kinship, locale), lifeSpan(o)].filter(Boolean).join(" · ")}
              </Typography>
            )}
          </Box>
        </Box>
      )}
      renderInput={(p) => <TextField {...p} label={label} autoFocus={autoFocus}
        helperText={hiddenCount > 0 ? <span data-testid="picker-hidden-hint">{t("hiddenCandidates", { count: hiddenCount })}
          {softHidden && <> · <Box component="button" type="button" onClick={() => setShowAll(true)} data-testid="picker-show-all"
            sx={{ p: 0, border: 0, bgcolor: "transparent", color: "inherit", font: "inherit", textDecoration: "underline", cursor: "pointer" }}>
            {t("showAllPersons")}</Box></>}</span> : undefined}
        slotProps={{ htmlInput: { ...p.inputProps, "data-testid": testId } }} />} />
  );
}

/** Kinship label in the UI language ("deine Nichte" / "your niece"); short = without "dein/your". */
export function kinLabel(k: FamilyKinship | string | null | undefined, locale: string, short?: boolean) {
  if (!k) return "";
  if (typeof k === "string") return k;
  return locale === "en" ? (short ? k.shortEn || k.labelEn : k.labelEn) || k.label : (short ? k.short || k.label : k.label);
}

/** Small colored chip with the kinship label ("deine Nichte"). */
export function KinshipChip({ kinship, label: raw }: { kinship?: FamilyKinship | null; label?: string | null }) {
  const locale = useLocale();
  const label = raw ?? kinLabel(kinship, locale);
  if (!label) return null;
  return <Chip size="small" label={label} data-testid="kinship-chip"
    sx={{ height: 22, fontWeight: 600, background: "var(--gw-chip-bg)", color: "var(--gw-chip-fg)" }} />;
}

export function Dots({ count }: { count: number }) {
  if (!count) return null;
  return (
    <Stack direction="row" spacing={0.4} aria-hidden data-testid="missing-dots">
      {Array.from({ length: Math.min(count, 4) }).map((_, i) => <Box key={i} sx={{ width: 6, height: 6, borderRadius: "50%", bgcolor: "warning.main" }} />)}
    </Stack>
  );
}
