"use client";
// Edit a stored relation (PUT /family/relations/{id}): with subjectId (person page) the type itself can be changed
// ("<other> is <type> of <subject>" – a mistake, or a wife who became an ex-wife); partners → wedding dates, siblings
// → half sibling yes/no. Without subjectId: partners → married yes/no, current/former and the dates.
// datesOnly: the wedding-dates to-do – only the two dates (the couple is married, status stays as stored).
// Marriages (not datesOnly): the wedding witnesses (Trauzeug:innen, ≤ 4) are picked here as well.
import { useMemo, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Autocomplete, Box, Button, Checkbox, Chip, DialogActions, DialogContent, DialogTitle, FormControlLabel, Stack, Switch, TextField, ToggleButton, ToggleButtonGroup, Typography } from "@mui/material";
import GuardedDialog from "@/components/GuardedDialog";
import { apiKind, useFamilyPersonsQuery, useUpdateFamilyRelationMutation } from "@/lib/familyApi";
import type { FamilyRelation, FamilyRelationUi, FamilyWitness } from "@/lib/types";
import PersonAvatar from "@/components/PersonAvatar";
import { DateField, PARTNER_KINDS, PERSON_RELATIONS, nameWithCross, today, useFamilyError } from "./common";

export type EditableRelation = Pick<FamilyRelation, "id" | "kind"> & Partial<Pick<FamilyRelation, "status" | "married" | "civilDate" | "churchDate" | "noCivil" | "noChurch" | "half" | "aId" | "bId" | "other" | "witnesses">>;

/** Maximum number of wedding witnesses per marriage (server: family.MaxWitnesses). */
export const MAX_WITNESSES = 4;

/** Multi-select of the wedding witnesses: family persons without the two spouses and pets, at most MAX_WITNESSES. */
function WitnessPicker({ value, onChange, exclude }: { value: FamilyWitness[]; onChange: (v: FamilyWitness[]) => void; exclude: string[] }) {
  const t = useTranslations("family.editRelation");
  const { data, isLoading } = useFamilyPersonsQuery();
  const options = useMemo<(FamilyWitness & { deceased?: boolean })[]>(() => (data?.persons ?? [])
    .filter((p) => p.kind !== "pet" && !exclude.includes(p.id))
    .map((p) => ({ id: p.id, name: p.displayName, photo: p.photo, gender: p.gender, deceased: p.deceased })), [data, exclude]);
  const full = value.length >= MAX_WITNESSES;
  return (
    <Autocomplete multiple options={options} value={value} loading={isLoading} filterSelectedOptions
      onChange={(_, v) => onChange(v.slice(0, MAX_WITNESSES))}
      getOptionLabel={(o) => o.name} isOptionEqualToValue={(a, b) => a.id === b.id}
      getOptionDisabled={() => full}
      renderOption={({ key, ...props }, o) => (
        <Box component="li" key={key} {...props} sx={{ display: "flex", gap: 1.25, alignItems: "center" }} data-testid="witness-option">
          <PersonAvatar name={o.name} photo={o.photo} size={28} />
          <Typography noWrap>{nameWithCross(o.name, (o as { deceased?: boolean }).deceased)}</Typography>
        </Box>
      )}
      renderTags={(v, getTagProps) => v.map((o, i) => {
        const { key, ...item } = getTagProps({ index: i });
        return <Chip key={key} {...item} size="small" label={o.name} avatar={<PersonAvatar name={o.name} photo={o.photo} size={20} />} data-testid="witness-chip" />;
      })}
      renderInput={(p) => <TextField {...p} label={t("witnesses", { max: MAX_WITNESSES })}
        helperText={full ? t("witnessesFull", { max: MAX_WITNESSES }) : t("witnessesHint")}
        slotProps={{ htmlInput: { ...p.inputProps, "data-testid": "witness-picker" } }} />} />
  );
}

/** Relation kinds with editable details. */
export const relationEditable = (r: Pick<FamilyRelation, "kind">) => r.kind === "partner" || r.kind === "sibling";

/** The type can be changed between two persons (pets keep their owner relation). */
export const relationKindEditable = (r: EditableRelation, subjectKind?: string) => !!r.other && r.other.kind !== "pet" && subjectKind !== "pet";

/** Current type in UI vocabulary from the subject's point of view: "<other> is <kind> of <subject>". */
export function currentUiKind(r: EditableRelation, subjectId: string): FamilyRelationUi | "parent" | "sibling" | "godparent" | "godchild" {
  const otherIsA = r.aId !== subjectId; // the other person is the edge's A side
  const g = r.other?.gender;
  switch (r.kind) {
    case "parent": return otherIsA ? (g === "f" ? "mother" : g === "m" ? "father" : "parent") : (g === "f" ? "daughter" : g === "m" ? "son" : "child");
    case "sibling": return g === "f" ? "sister" : g === "m" ? "brother" : "sibling";
    case "partner": return r.status === "former" ? (r.married ? "wasMarried" : "wasPartner") : r.married ? "married" : "partner";
    case "godparent": return otherIsA ? (g === "f" ? "godmother" : g === "m" ? "godfather" : "godparent") : "godchild";
    case "owner": return otherIsA ? "owner" : "pet";
    case "boss": return otherIsA ? "boss" : "employee";
    default: return r.kind as FamilyRelationUi;
  }
}

export default function EditRelationDialog({ relation, title, datesOnly, subjectId, subjectName, onClose, onSaved }: {
  relation: EditableRelation; title?: string; datesOnly?: boolean; subjectId?: string; subjectName?: string; onClose: () => void; onSaved?: () => void;
}) {
  const t = useTranslations("family");
  const tc = useTranslations("common");
  const famErr = useFamilyError();
  const [update, state] = useUpdateFamilyRelationMutation();
  // type change (person page): chips "<other> is … of <subject>"
  const kindMode = !!subjectId && !datesOnly && relationKindEditable(relation);
  const current = subjectId ? currentUiKind(relation, subjectId) : null;
  const [kind, setKind] = useState<string | null>(current);
  const kindChanged = kindMode && kind !== current;
  const chosenPartner = kindMode ? PARTNER_KINDS.includes(kind as FamilyRelationUi) : relation.kind === "partner";
  const chosenMarried = kind === "married" || kind === "wasMarried";
  const partner = chosenPartner;
  const [married, setMarried] = useState(datesOnly || !!relation.married || !!relation.civilDate || !!relation.churchDate);
  const [status, setStatus] = useState<"current" | "former">(relation.status === "former" ? "former" : "current");
  const [civil, setCivil] = useState(relation.civilDate ?? "");
  const [church, setChurch] = useState(relation.churchDate ?? "");
  // "not applicable / not known" per wedding kind (no civil or no church wedding): the to-dos stop asking
  const [noCivil, setNoCivil] = useState(!relation.civilDate && !!relation.noCivil);
  const [noChurch, setNoChurch] = useState(!relation.churchDate && !!relation.noChurch);
  const [half, setHalf] = useState(!!relation.half);
  const [witnesses, setWitnesses] = useState<FamilyWitness[]>(relation.witnesses ?? []);
  const spouses = useMemo(() => [relation.aId, relation.bId].filter((x): x is string => !!x), [relation.aId, relation.bId]);
  const [err, setErr] = useState<string | null>(null);

  const max = today();
  const badDate = [civil, church].some((d) => !!d && d > max);
  // wedding witnesses: marriages only (also former), not in the wedding-dates to-do
  const showWitnesses = partner && !datesOnly && (kindMode ? chosenMarried : married);
  const invalid = badDate || (datesOnly && !civil && !church && !noCivil && !noChurch) || (kindMode && !kind);

  const save = async () => {
    setErr(null);
    // without "married" there are no wedding dates (the server sets married=true as soon as a date is stored)
    const sibling = kindMode ? ["sister", "brother", "sibling"].includes(kind ?? "") : relation.kind === "sibling";
    let body: Parameters<typeof update>[0]["body"];
    if (kindChanged && relation.other && subjectId) {
      body = { kind: apiKind(kind as FamilyRelationUi), personId: relation.other.id, otherId: subjectId,
        ...(sibling ? { half } : {}), ...(chosenMarried ? { civilDate: civil || null, churchDate: church || null } : {}) };
    } else if (kindMode) {
      if (!partner && !sibling) { onClose(); return; } // nothing else to edit
      body = !partner ? { half } : { married: chosenMarried, status: kind === "wasMarried" || kind === "wasPartner" ? "former" : "current",
        civilDate: chosenMarried ? civil : "", churchDate: chosenMarried ? church : "" };
    } else {
      body = !partner ? { half }
        : datesOnly ? { civilDate: civil, churchDate: church, noCivil, noChurch } // "" clears a date (null would mean unchanged)
          : { married, status, civilDate: married ? civil : "", churchDate: married ? church : "", ...(married ? { noCivil, noChurch } : {}) };
    }
    if (showWitnesses) body = { ...body, witnesses: witnesses.map((w) => w.id) };
    try {
      await update({ id: relation.id, body }).unwrap();
      onSaved?.();
      onClose();
    } catch (e) {
      setErr(famErr(e));
    }
  };

  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="xs" data-testid="relation-edit-dialog">
      <DialogTitle>{title ?? t("editRelation.title")}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          {kindMode && (
            <Box>
              <Typography variant="subtitle2" sx={{ mb: 1 }}>{t("editRelation.kind", { name: relation.other?.name ?? "", subject: subjectName ?? "" })}</Typography>
              <Stack direction="row" sx={{ flexWrap: "wrap", gap: 1 }}>
                {[...(PERSON_RELATIONS.includes(current as FamilyRelationUi) ? [] : [current!]), ...PERSON_RELATIONS].map((k) => (
                  <Chip key={k} label={t(`rel.${k}`)} color={kind === k ? "primary" : "default"} variant={kind === k ? "filled" : "outlined"}
                    onClick={() => { setKind(k); setErr(null); }} data-testid={`edit-rel-${k}`} />
                ))}
              </Stack>
            </Box>
          )}
          {partner && !datesOnly && !kindMode && (<>
            <FormControlLabel
              control={<Switch checked={married} onChange={(e) => setMarried(e.target.checked)} slotProps={{ input: { "data-testid": "relation-married" } as object }} />}
              label={<><Typography>{t(status === "former" ? "editRelation.wasMarried" : "editRelation.married")}</Typography>
                <Typography variant="caption" color="text.secondary" component="div">{t(status === "former" ? "editRelation.wasMarriedHint" : "editRelation.marriedHint")}</Typography></>} />
            <Stack spacing={0.5}>
              <Typography variant="body2" color="text.secondary">{t("editRelation.status")}</Typography>
              <ToggleButtonGroup exclusive size="small" value={status} onChange={(_, v) => { if (v) setStatus(v); }} data-testid="relation-status">
                <ToggleButton value="current" data-testid="relation-status-current">{t("editRelation.current")}</ToggleButton>
                <ToggleButton value="former" data-testid="relation-status-former">{t("editRelation.former")}</ToggleButton>
              </ToggleButtonGroup>
              {status === "former" && <Typography variant="caption" color="text.secondary">{t("editRelation.formerHint")}</Typography>}
            </Stack>
          </>)}
          {partner && (kindMode ? chosenMarried : married) && (<>
            <Box>
              {!noCivil && <DateField label={t("fields.civilDate")} value={civil} onChange={setCivil} testId="wedding-civil" clearable />}
              <FormControlLabel sx={{ mt: noCivil ? 0 : 0.5 }} label={<Typography variant="body2">{t(noCivil ? "editRelation.noCivilSet" : "editRelation.noWedding")}</Typography>}
                control={<Checkbox size="small" checked={noCivil} onChange={(e) => { setNoCivil(e.target.checked); if (e.target.checked) setCivil(""); }}
                  slotProps={{ input: { "data-testid": "wedding-no-civil" } as object }} />} />
            </Box>
            <Box>
              {!noChurch && <DateField label={t("fields.churchDate")} value={church} onChange={setChurch} testId="wedding-church" clearable helperText={t("editRelation.datesHint")} />}
              <FormControlLabel sx={{ mt: noChurch ? 0 : 0.5 }} label={<Typography variant="body2">{t(noChurch ? "editRelation.noChurchSet" : "editRelation.noWedding")}</Typography>}
                control={<Checkbox size="small" checked={noChurch} onChange={(e) => { setNoChurch(e.target.checked); if (e.target.checked) setChurch(""); }}
                  slotProps={{ input: { "data-testid": "wedding-no-church" } as object }} />} />
            </Box>
          </>)}
          {showWitnesses && <WitnessPicker value={witnesses} onChange={setWitnesses} exclude={spouses} />}
          {!partner && (!kindMode || ["sister", "brother", "sibling"].includes(kind ?? "")) && (
            <FormControlLabel
              control={<Switch checked={half} onChange={(e) => setHalf(e.target.checked)} slotProps={{ input: { "data-testid": "relation-half" } as object }} />}
              label={<><Typography>{t("addRelation.half")}</Typography>
                <Typography variant="caption" color="text.secondary" component="div">{t("addRelation.halfHint")}</Typography></>} />
          )}
          {err && <Alert severity="error" data-testid="relation-edit-error">{err}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{tc("cancel")}</Button>
        <Button variant="contained" disabled={invalid || state.isLoading} onClick={save} data-testid="wedding-save">{tc("save")}</Button>
      </DialogActions>
    </GuardedDialog>
  );
}
