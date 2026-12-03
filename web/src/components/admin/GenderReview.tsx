"use client";
// Admin → Geschlecht (company edition, moderators + admins): effective gender of every person with its source
// (manual correction > photo estimate > first name > unknown), the estimated age group and per-row overrides of both.
// Grouped unknown / women / men with sub-groups by age group young → old (unknown age last). Grouping and the gender/age
// filters use the detected data (photo > first name, photo age) – with the filter "corrected: yes" the corrected data.
// Gender and age only steer the choice of similar answer options for person questions – players never see them.
import { Fragment, useDeferredValue, useMemo, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Card, Chip, CircularProgress, InputAdornment, MenuItem, Pagination, Stack, TextField, Typography } from "@mui/material";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";
import { AGE_GROUPS, useGendersQuery, useSetAgeMutation, useSetGenderMutation, type AgeGroup, type GenderPerson } from "@/lib/genderApi";
import type { Gender, GenderSource } from "@/lib/types";
import { useErrorMessage, useSafe } from "@/lib/useSafe";
import PersonAvatar from "@/components/PersonAvatar";
import GenderChip, { useGenderText } from "./GenderChip";

const GROUPS = ["unknown", "f", "m"] as const;
type Group = (typeof GROUPS)[number];
const PER_PAGE = 50;
const AUTO = "auto"; // select value: no override
const ALL = "all"; // filter value
const UNKNOWN = "unknown";

/** Gender + age group a row is grouped/filtered by: detected (without overrides) or corrected (effective, override wins). */
function viewOf(p: GenderPerson, byCorrected: boolean): { group: Group; age: AgeGroup | "" } {
  const gi = p.genderInfo;
  const g: Gender = byCorrected ? gi.gender : gi.genderPhoto || gi.genderName;
  return { group: g === "f" ? "f" : g === "m" ? "m" : "unknown", age: byCorrected ? p.ageInfo.age : p.ageInfo.agePhoto };
}
/** Sort key of the age group: young → old, unknown last. */
const ageRank = (a: AgeGroup | "") => { const i = AGE_GROUPS.indexOf(a as AgeGroup); return i < 0 ? AGE_GROUPS.length : i; };
const corrected = (p: GenderPerson) => !!p.genderInfo.genderOverride || !!p.ageInfo.ageOverride;

export default function GenderReview({ tenant }: { tenant?: string }) {
  const t = useTranslations("gender");
  const locale = useLocale();
  const errMsg = useErrorMessage();
  const safe = useSafe();
  const gtxt = useGenderText();
  const { data, error, isLoading } = useGendersQuery({ tenant });
  const [setGender] = useSetGenderMutation();
  const [setAge] = useSetAgeMutation();
  const [query, setQuery] = useState("");
  const q = useDeferredValue(query.trim().toLowerCase());
  const [fGender, setFGender] = useState<string>(ALL); // all | f | m | unknown
  const [fAge, setFAge] = useState<string>(ALL); // all | <age group> | unknown
  const [fOverride, setFOverride] = useState<string>(ALL); // all | yes | no
  const [page, setPage] = useState(1);

  const people = useMemo(() => data?.people ?? [], [data]);
  const rows = useMemo(() => {
    const collator = new Intl.Collator(locale, { sensitivity: "base" });
    const byCorrected = fOverride === "yes";
    return people
      .filter((p) => fOverride === ALL || corrected(p) === byCorrected)
      .filter((p) => !q || p.displayName.toLowerCase().includes(q))
      .map((p) => ({ p, ...viewOf(p, byCorrected) }))
      .filter((r) => fGender === ALL || r.group === fGender)
      .filter((r) => fAge === ALL || (fAge === UNKNOWN ? !r.age : r.age === fAge))
      .sort((a, b) => GROUPS.indexOf(a.group) - GROUPS.indexOf(b.group) || ageRank(a.age) - ageRank(b.age)
        || collator.compare(a.p.displayName, b.p.displayName));
  }, [people, fGender, fAge, fOverride, q, locale]);
  // counts per gender group and per gender group + age group ("<group>|<age>")
  const groupCount = useMemo(() => {
    const m = new Map<string, number>();
    for (const r of rows) for (const k of [r.group, `${r.group}|${r.age}`]) m.set(k, (m.get(k) ?? 0) + 1);
    return m;
  }, [rows]);
  const pages = Math.max(1, Math.ceil(rows.length / PER_PAGE));
  const cur = Math.min(page, pages);
  const pageRows = rows.slice((cur - 1) * PER_PAGE, cur * PER_PAGE);

  /** Automatic value = what the person gets without an override (photo estimate > first name > unknown). */
  const autoText = (p: GenderPerson) => {
    const gi = p.genderInfo;
    const g: Gender = gi.genderPhoto || (gi.genderName !== "x" ? gi.genderName : "x");
    const src: GenderSource = gi.genderPhoto ? "photo" : gi.genderName !== "x" ? "name" : "unknown";
    return src === "unknown" ? gtxt.value("x") : `${gtxt.value(g)} · ${gtxt.source(src)}`;
  };
  const ageLabel = (a: AgeGroup) => t(`ages.${a}`);
  const filter = (label: string, value: string, set: (v: string) => void, options: [string, string][], testId: string) => (
    <TextField select size="small" label={label} value={value} sx={{ minWidth: 150 }} data-testid={testId}
      onChange={(e) => { set(e.target.value); setPage(1); }}>
      {options.map(([v, l]) => <MenuItem key={v} value={v} data-testid={`${testId}-${v}`}>{l}</MenuItem>)}
    </TextField>
  );

  return (
    <Stack spacing={2} data-testid="gender-review">
      <Alert severity="info" icon={false} data-testid="gender-intro">{t("intro")}</Alert>
      <TextField size="small" placeholder={t("search")} value={query} onChange={(e) => { setQuery(e.target.value); setPage(1); }}
        sx={{ maxWidth: { sm: 420 } }} slotProps={{ htmlInput: { "data-testid": "gender-search" },
          input: { startAdornment: <InputAdornment position="start"><SearchRoundedIcon fontSize="small" /></InputAdornment> } }} />
      <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1.5 }}>
        {filter(t("filterGender"), fGender, setFGender,
          [[ALL, t("filters.all")], ["f", gtxt.value("f")], ["m", gtxt.value("m")], [UNKNOWN, t("filters.unknown")]], "gender-filter-gender")}
        {filter(t("filterAge"), fAge, setFAge,
          [[ALL, t("filters.all")], ...AGE_GROUPS.map((a): [string, string] => [a, ageLabel(a)]), [UNKNOWN, t("filters.unknown")]], "gender-filter-age")}
        {filter(t("filterOverride"), fOverride, setFOverride,
          [[ALL, t("filters.all")], ["yes", t("yes")], ["no", t("no")]], "gender-filter-override")}
      </Stack>
      {isLoading && <CircularProgress />}
      {error && <Alert severity="error">{errMsg(error)}</Alert>}
      {data && (
        <Card>
          {pageRows.length === 0 && <Typography sx={{ p: 2 }} color="text.secondary">{t("empty")}</Typography>}
          {pageRows.map(({ p, group, age }, i) => {
            const gi = p.genderInfo;
            const ai = p.ageInfo;
            const header = i === 0 || pageRows[i - 1].group !== group;
            const ageHeader = header || pageRows[i - 1].age !== age;
            return (
              <Fragment key={p.id}>
                {header && (
                  <Typography variant="overline" data-testid="gender-group" data-group={group}
                    sx={{ display: "block", px: 1.5, pt: 1, bgcolor: "action.hover", borderBottom: 1, borderColor: "divider", fontWeight: 700 }}>
                    {t(`groups.${group}`)} ({groupCount.get(group) ?? 0})
                  </Typography>
                )}
                {ageHeader && (
                  <Typography variant="caption" color="text.secondary" data-testid="gender-age-group" data-group={group} data-age={age || UNKNOWN}
                    sx={{ display: "block", px: 1.5, py: 0.5, borderBottom: 1, borderColor: "divider", fontWeight: 700 }}>
                    {age ? t("ageGroup", { age: ageLabel(age) }) : t("ageUnknown")} ({groupCount.get(`${group}|${age}`) ?? 0})
                  </Typography>
                )}
                <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} data-testid="gender-row" data-id={p.id} data-group={group}
                  sx={{ p: 1.5, borderBottom: 1, borderColor: "divider", alignItems: { sm: "center" } }}>
                  <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", flex: 1, minWidth: 0 }}>
                    <PersonAvatar name={p.displayName} photo={p.photo} size={40} zoom />
                    <Box sx={{ minWidth: 0 }}>
                      <Typography sx={{ fontWeight: 700 }} noWrap>{p.displayName}</Typography>
                      <Stack direction="row" spacing={0.75} sx={{ alignItems: "center" }}>
                        <GenderChip info={gi} testId="gender-row-chip" />
                        <Typography variant="caption" color="text.secondary" data-testid="gender-row-text">
                          {gtxt.value(gi.gender)} · {gtxt.source(gi.genderSource)}
                        </Typography>
                      </Stack>
                      <Chip size="small" variant="outlined" sx={{ mt: 0.5 }} data-testid="gender-row-age"
                        color={ai.ageSource === "override" ? "primary" : "default"}
                        label={ai.age ? t("ageText", { age: ageLabel(ai.age), source: t(`ageSources.${ai.ageSource}`) }) : t("ageUnknown")} />
                    </Box>
                  </Stack>
                  <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
                    <TextField select size="small" sx={{ minWidth: 200 }} label={t("override")} value={gi.genderOverride || AUTO}
                      data-testid="gender-select"
                      onChange={(e) => safe(async () => {
                        const v = e.target.value;
                        await setGender({ tenant, id: p.id, gender: v === AUTO ? null : (v as Gender) }).unwrap();
                      })()}>
                      <MenuItem value={AUTO} data-testid="gender-option-auto">{t("auto", { value: autoText(p) })}</MenuItem>
                      <MenuItem value="m" data-testid="gender-option-m">{gtxt.value("m")}</MenuItem>
                      <MenuItem value="f" data-testid="gender-option-f">{gtxt.value("f")}</MenuItem>
                      <MenuItem value="x" data-testid="gender-option-x">{gtxt.value("x")}</MenuItem>
                    </TextField>
                    <TextField select size="small" sx={{ minWidth: 170 }} label={t("ageOverride")} value={ai.ageOverride || AUTO}
                      data-testid="age-select"
                      onChange={(e) => safe(async () => {
                        const v = e.target.value;
                        await setAge({ tenant, id: p.id, age: v === AUTO ? null : (v as AgeGroup) }).unwrap();
                      })()}>
                      <MenuItem value={AUTO} data-testid="age-option-auto">
                        {t("ageAuto", { value: ai.agePhoto ? ageLabel(ai.agePhoto) : t("ageSources.unknown") })}
                      </MenuItem>
                      {AGE_GROUPS.map((a) => <MenuItem key={a} value={a} data-testid={`age-option-${a}`}>{ageLabel(a)}</MenuItem>)}
                    </TextField>
                  </Stack>
                </Stack>
              </Fragment>
            );
          })}
        </Card>
      )}
      {pages > 1 && <Pagination count={pages} page={cur} onChange={(_, n) => setPage(n)} sx={{ alignSelf: "center" }} />}
    </Stack>
  );
}
