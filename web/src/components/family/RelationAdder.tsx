"use client";
// Shared multi-add relation form (AddRelationDialog and the "more relations" step of AddPersonDialog):
// relation chip + person picker (+ partner details) → POST /family/relations, wording "<other> is <kind> of <person>".
// After "Add" the relation is listed below and the selection is cleared, so several relations can be entered in a row.
// Relations that already exist or follow from the recorded ones (derived via GET /family/persons/{id} → relatives,
// re-fetched after every add) are not hidden but shown with a green check and disabled: kinds that are complete
// (both parents, a mother, a current partner) and people who already are e.g. the person's sibling.
// People for whom the chosen relation is impossible (born after the person, a second mother, a descendant as parent,
// lifetimes that don't overlap, …) are hidden by the picker (GET /family/relation-candidates, the server's own rules).
import { useMemo, useRef, useState, type ReactNode } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Chip, FormControlLabel, Stack, Switch, Typography } from "@mui/material";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import { errorCode } from "@/lib/api";
import { useCreateFamilyRelationMutation, useFamilyPersonQuery } from "@/lib/familyApi";
import type { FamilyRelation, FamilyRelationKind, FamilyRelationUi, FamilyRelativeGroup } from "@/lib/types";
import RelationSuggestions from "./RelationSuggestions";
import { DateField, PARTNER_KINDS, PERSON_RELATIONS, PersonPicker, SOCIAL_RELATIONS, SOFT_CODES, partnerFields, useFamilyError, usePointsToast, type PickerDisabled } from "./common";

export interface RelationTarget { id: string; name: string; kind: "person" | "pet" }

/** Canonical edge kind of a UI relation kind (duplicates are checked per canonical kind). */
export const canonicalKind = (k: FamilyRelationUi): FamilyRelationKind =>
  k === "boss" || k === "employee" ? "boss" : SOCIAL_RELATIONS.includes(k) ? (k as FamilyRelationKind)
  : k === "mother" || k === "father" || k === "parent" || k === "child" || k === "daughter" || k === "son" ? "parent"
    : PARTNER_KINDS.includes(k) ? "partner"
      : k === "sister" || k === "brother" || k === "sibling" ? "sibling"
        : k === "pet" || k === "owner" ? "owner" : "godparent";

/** Relatives group (person detail) in which <other> already is <kind> of the person. */
const SOCIAL_GROUP: Partial<Record<FamilyRelationUi, FamilyRelativeGroup>> = {
  friend: "friends", colleague: "colleagues", neighbor: "neighbors", boss: "bosses", employee: "employees" };
const groupOf = (k: FamilyRelationUi): FamilyRelativeGroup =>
  SOCIAL_GROUP[k] ?? (k === "mother" || k === "father" || k === "parent" ? "parents" : k === "child" || k === "daughter" || k === "son" ? "children"
    : k === "sister" || k === "brother" || k === "sibling" ? "siblings" : PARTNER_KINDS.includes(k) ? "partners"
      : k === "pet" ? "pets" : k === "owner" ? "owners" : "godparents");
/** Group that rules a kind out (a parent can't also be a child, a boss not also an employee, and vice versa). */
const conflictOf = (k: FamilyRelationUi): FamilyRelativeGroup | null =>
  groupOf(k) === "parents" ? "children" : groupOf(k) === "children" ? "parents" : k === "boss" ? "employees" : k === "employee" ? "bosses" : null;

export function useRelationAdder({ person, enabled, presetKind, presetKinds, presetOther, admin, canForce, tenant }: {
  /** null while the person does not exist yet (AddPersonDialog before saving). */
  person: RelationTarget | null; enabled: boolean; presetKind?: FamilyRelationUi;
  /** Only offer these kinds (to-dos: e.g. only the missing parent). */
  presetKinds?: FamilyRelationUi[]; presetOther?: string;
  /** Admin panel (admin routes, no points hint); canForce: admins see plausibility-blocked persons right away. */
  admin?: boolean; canForce?: boolean; tenant?: string;
}): { body: ReactNode; saveButton: ReactNode; added: string[]; answered: boolean } {
  const t = useTranslations("family");
  const locale = useLocale();
  const pet = person?.kind === "pet";
  const personId = person?.id ?? "";
  const personName = person?.name ?? "";
  const kinds: FamilyRelationUi[] = pet ? ["owner"] : presetKinds?.length ? presetKinds : [...PERSON_RELATIONS, "pet"];
  const initialKind = pet ? "owner" : presetKind ?? (presetKinds?.length === 1 ? presetKinds[0] : null);
  const [kind, setKind] = useState<FamilyRelationUi | null>(initialKind);
  const [other, setOther] = useState<string | null>(presetOther ?? null);
  const [otherName, setOtherName] = useState("");
  const [civil, setCivil] = useState("");
  const [church, setChurch] = useState("");
  const [half, setHalf] = useState(false);
  const [err, setErr] = useState<{ code?: string; text: string } | null>(null);
  const [added, setAdded] = useState<string[]>([]);
  const [answered, setAnswered] = useState(false); // a suggestion was accepted or rejected
  const [create, state] = useCreateFamilyRelationMutation();
  // RTK Query refetches the detail after every write (tag invalidation) → derived relatives stay current
  const { data: detail } = useFamilyPersonQuery({ id: personId, lang: locale, ...(admin ? { tenant, admin } : {}) }, { skip: !enabled || !person });
  const famErr = useFamilyError();
  const toast = usePointsToast();

  const relLabel = (r: FamilyRelation) => (r.label ? (locale === "en" ? r.label.en : r.label.de) : t(`relKind.${r.kind}`));
  // existing relations of the person (from its perspective) → chips, fulfilled kinds, disabled picker entries
  const rels = useMemo(() => detail?.relations ?? [], [detail]);
  const status = useMemo(() => {
    const parents = rels.filter((r) => r.kind === "parent" && r.bId === personId);
    return {
      parentsFull: parents.length >= 2,
      hasMother: parents.some((r) => r.other?.gender === "f"),
      hasFather: parents.some((r) => r.other?.gender === "m"),
      currentPartner: rels.some((r) => r.kind === "partner" && r.status !== "former"),
    };
  }, [rels, personId]);
  const fulfilledHint = (k: FamilyRelationUi): string | null => {
    if (k === "mother" || k === "father") {
      if (status.parentsFull) return t("addRelation.parentsComplete");
      if (k === "mother" && status.hasMother) return t("addRelation.motherExists");
      if (k === "father" && status.hasFather) return t("addRelation.fatherExists");
    }
    if ((k === "married" || k === "partner") && status.currentPartner) return t("addRelation.partnerExists");
    return null;
  };
  const exclude = useMemo(() => [personId], [personId]);
  // people who already are <kind> of the person (directly or derived) → ✓ "Bruder (ergibt sich bereits)"
  const disabled = useMemo(() => {
    const out: Record<string, PickerDisabled> = {};
    if (!kind || !detail) return out;
    const conflict = conflictOf(kind);
    if (conflict) (detail.relatives[conflict] ?? []).forEach((r) => { out[r.id] = { text: t("addRelation.alreadyOther", { label: r.label }) }; });
    (detail.relatives[groupOf(kind)] ?? []).forEach((r) => { out[r.id] = { text: t("addRelation.implied", { label: r.label }), implied: true }; });
    // direct edges of the same canonical kind (in case the relatives omit them, e.g. pets/owners)
    const ck = canonicalKind(kind);
    rels.filter((r) => r.kind === ck && r.other && !out[r.other.id]).forEach((r) => { out[r.other!.id] = { text: t("addRelation.alreadyOther", { label: relLabel(r) }) }; });
    return out;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [kind, detail, rels, t, locale]);

  const married = kind === "married" || kind === "wasMarried";
  const sibling = kind === "sister" || kind === "brother";
  const otherKind = kind === "pet" ? "pet" : "person";
  const blocked = !!kind && !!fulfilledHint(kind);
  const otherBlocked = !!other && !!disabled[other];

  const bodyRef = useRef<HTMLDivElement>(null);
  const reset = () => {
    // the Add button gets disabled → keep focus inside the dialog, otherwise Escape/keyboard input goes nowhere
    bodyRef.current?.focus({ preventScroll: true });
    setKind(pet ? "owner" : null);
    setOther(null);
    setOtherName("");
    setCivil("");
    setChurch("");
    setHalf(false);
  };

  const submit = async (force = false) => {
    if (!kind || !other || !person) return;
    setErr(null);
    try {
      const r = await create({ tenant, admin, kind, personId: other, otherId: person.id, ...partnerFields(kind),
        ...(married ? { civilDate: civil || null, churchDate: church || null } : {}),
        ...(sibling && half ? { half: true } : {}), ...(force ? { force: true } : {}) }).unwrap();
      toast(r, "relation");
      setAdded((a) => [...a, t("addRelation.sentence", { other: otherName || "…", rel: t(`relOf.${kind}`), name: personName })]);
      reset();
    } catch (e) {
      setErr({ code: errorCode(e), text: famErr(e) });
    }
  };

  const body = (
    <Stack spacing={2.5} ref={bodyRef} tabIndex={-1} sx={{ outline: "none" }}>
      {rels.length > 0 && (
        <Box data-testid="relation-existing">
          <Typography variant="caption" color="text.secondary" component="div" sx={{ mb: 0.5 }}>{t("addRelation.existing", { name: personName })}</Typography>
          <Stack direction="row" sx={{ flexWrap: "wrap", gap: 0.75 }}>
            {rels.map((r) => (
              <Chip key={r.id} size="small" variant="outlined" data-testid="existing-rel"
                label={<><Box component="span" sx={{ color: "text.secondary" }}>{relLabel(r)}:</Box> {r.other?.name ?? "?"}</>} />
            ))}
          </Stack>
        </Box>
      )}
      <Box>
        <Typography variant="subtitle2" sx={{ mb: 1 }}>{pet ? t("addRelation.petOwner") : t("addRelation.which", { name: personName })}</Typography>
        <Stack direction="row" sx={{ flexWrap: "wrap", gap: 1 }}>
          {kinds.map((k) => {
            const done = !!fulfilledHint(k);
            return (
              <Chip key={k} label={t(`rel.${k}`)} color={kind === k ? "primary" : "default"} variant={kind === k ? "filled" : "outlined"} disabled={done}
                icon={done ? <CheckCircleRoundedIcon color="success" data-testid="rel-done-icon" /> : undefined}
                sx={done ? { "&.Mui-disabled": { opacity: 1, color: "text.secondary", borderColor: "success.main" } } : undefined}
                onClick={() => { setKind(k); setErr(null); if (canonicalKind(k) !== (kind && canonicalKind(kind)) || (k === "pet") !== (kind === "pet")) setOther(null); }}
                data-testid={`rel-${k}`} data-done={done || undefined} />
            );
          })}
        </Stack>
        {kinds.some((k) => fulfilledHint(k)) && (
          <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.75 }} data-testid="relation-disabled-hint">
            {[...new Set(kinds.map(fulfilledHint).filter(Boolean))].join(" ")}
          </Typography>
        )}
      </Box>
      {kind && !blocked && (
        <PersonPicker label={kind === "pet" ? t("addRelation.pickPet") : t("addRelation.pickPerson")} value={other} kind={otherKind}
          exclude={exclude} disabled={disabled} tenant={tenant} admin={admin} testId="relation-other"
          relation={person ? { kind, of: person.id, half: sibling && half } : null} allowSoft={admin || canForce}
          onChange={(id, row) => { setOther(id); setOtherName(row?.displayName ?? ""); }} />
      )}
      {kind && other && !otherBlocked && (
        <Alert severity="info" icon={false} data-testid="relation-sentence">
          {t("addRelation.sentence", { other: otherName || "…", rel: t(`relOf.${kind}`), name: personName })}
        </Alert>
      )}
      {married && (
        <Stack direction={{ xs: "column", sm: "row" }} spacing={2}>
          <DateField label={t("fields.civilDate")} value={civil} onChange={setCivil} testId="civil-date" />
          <DateField label={t("fields.churchDate")} value={church} onChange={setChurch} testId="church-date" />
        </Stack>
      )}
      {sibling && (
        <FormControlLabel control={<Switch checked={half} onChange={(e) => setHalf(e.target.checked)} />}
          label={<><Typography>{t("addRelation.half")}</Typography>
            <Typography variant="caption" color="text.secondary" component="div">{t("addRelation.halfHint")}</Typography></>} />
      )}
      {kind && PARTNER_KINDS.includes(kind) && !married && (
        <Typography variant="caption" color="text.secondary">{t("addRelation.partnerHint")}</Typography>
      )}
      {err && (
        <Alert severity={err.code === "relation_exists" ? "info" : "error"} data-testid="relation-error"
          action={SOFT_CODES.includes(err.code ?? "") ? <Button color="inherit" size="small" onClick={() => submit(true)}>{t("forceSave")}</Button> : undefined}>
          {err.text}
        </Alert>
      )}
      {added.length > 0 && (
        <Stack spacing={0.5} data-testid="relation-added">
          {added.map((a, i) => (
            <Stack key={i} direction="row" spacing={0.75} sx={{ alignItems: "center" }} data-testid="relation-added-row">
              <CheckCircleRoundedIcon color="success" fontSize="small" />
              <Typography variant="body2">{a}</Typography>
            </Stack>
          ))}
        </Stack>
      )}
      {!admin && person && !pet && <RelationSuggestions personId={person.id} onAnswered={() => setAnswered(true)} />}
      {!admin && <Typography variant="caption" color="text.secondary">{t("addRelation.pointsHint")}</Typography>}
    </Stack>
  );

  const saveButton = (
    <Button variant="contained" disabled={!kind || !other || blocked || otherBlocked || state.isLoading || !person} onClick={() => submit()} data-testid="relation-save">
      {t("addRelation.add")}</Button>
  );

  return { body, saveButton, added, answered };
}
