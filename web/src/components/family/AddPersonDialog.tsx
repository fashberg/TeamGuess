"use client";
// Add a person or pet in three steps (full screen on phones):
// 1 "Who?" – name, gender (persons) / species (pets), live duplicate search ("Did you mean …?")
// 2 "How related?" – relation chip + person picker (pets: owner) → the first relation is required for players
// 3 Details (optional) – dates, residence, profession, photo; pets: dates + photo only; living persons: email +
//   "Jetzt zum Mitspielen einladen" (the email is only used for the invitation, never stored on the person)
// After saving a person (not pets) the dialog switches to "more relations" for the new person (RelationAdder multi-add:
// add, add the next one, … → Done); relations that already follow from the entered ones are shown with a green check.
import { hasAdminAccess } from "@/lib/types";
import { useMeQuery } from "@/lib/api";
import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Box, Button, Chip, DialogActions, DialogContent, DialogTitle, List, ListItemAvatar, ListItemButton, ListItemText,
  Checkbox, FormControlLabel, MobileStepper, Stack, Switch, TextField, ToggleButton, ToggleButtonGroup, Typography, useMediaQuery, useTheme,
} from "@mui/material";
import PersonRoundedIcon from "@mui/icons-material/PersonRounded";
import PetsRoundedIcon from "@mui/icons-material/PetsRounded";
import PhotoCameraRoundedIcon from "@mui/icons-material/PhotoCameraRounded";
import { errorCode } from "@/lib/api";
import {
  apiKind, useCreateFamilyPersonMutation, useCreateFamilyRelationMutation, useFamilyOptionsQuery, useFamilyPersonsQuery, useInviteFamilyPersonMutation, usePutFamilyPhotoMutation,
} from "@/lib/familyApi";
import type { FamilyGender, FamilyRelationUi } from "@/lib/types";
import PartialDateField from "@/components/common/PartialDateField";
import { comparePartialDates, isValidPartialDate } from "@/lib/partialDate";
import PersonAvatar from "@/components/PersonAvatar";
import GuardedDialog from "@/components/GuardedDialog";
import PhotoCropper from "@/components/PhotoCropper";
import type { UploadPhoto } from "@/lib/photoApi";
import {
  DateField, FreeAutocomplete, GenderToggle, kinLabel, PersonPicker, impliedGender, lifeSpan, partnerFields, useFamilyError, usePointsToast,
  DeceasedSwitch, SOFT_CODES, GENDER_TWIN, RelationChips, relationFitsGender,
} from "./common";
import { useRelationAdder } from "./RelationAdder";
import { EMAIL_RE } from "./InviteRelative";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";

/** relation/relations: what the NEW person is of ofPersonId (to-dos: "father" = the missing father). Step 2 reads
 *  "<new person> ist [chip] von <picked person>"; the chips follow the gender from step 1. */
export interface AddPersonPreset {
  kind?: "person" | "pet"; relation?: FamilyRelationUi; ofPersonId?: string; ofPersonName?: string;
  /** Kinds the to-do asks for (e.g. mother/father); the gender from step 1 decides which one is saved. */
  relations?: FamilyRelationUi[];
}

const norm = (s: string) => s.trim().toLowerCase();

export default function AddPersonDialog({ open, onClose, preset, admin, tenant, onCreated }: {
  open: boolean; onClose: () => void; preset?: AddPersonPreset;
  /** Admin panel: relation optional, no points hint. */
  admin?: boolean; tenant?: string; onCreated?: (id: string) => void;
}) {
  const t = useTranslations("family");
  const { data: me } = useMeQuery();
  const staff = hasAdminAccess(me?.user.role);
  const tc = useTranslations("common");
  const locale = useLocale();
  const theme = useTheme();
  const phone = useMediaQuery(theme.breakpoints.down("sm"));
  const [step, setStep] = useState(0);
  const [kind, setKind] = useState<"person" | "pet">(preset?.kind ?? "person");
  const [given, setGiven] = useState("");
  const [surname, setSurname] = useState("");
  const [nickname, setNickname] = useState("");
  const [showNick, setShowNick] = useState(false); // nickname instead of the given name in the displayed name (default off)
  const [gender, setGender] = useState<FamilyGender>(impliedGender(preset?.relation) ?? "x");
  const [species, setSpecies] = useState("");
  // what the NEW person is of the picked one ("Almut ist [Tochter] von Gundula"); pets: "pet"
  const [rel, setRel] = useState<FamilyRelationUi | null>(preset?.kind === "pet" ? "pet" : preset?.relation ?? null);
  // "von / mit wem": a to-do's person is preselected, never the user's own person (they pick themselves if meant) –
  // except as the owner of a new pet
  const presetOther = preset?.ofPersonId && (preset.kind === "pet" || preset.ofPersonId !== me?.family?.personId) ? preset.ofPersonId : null;
  const [other, setOther] = useState<string | null>(presetOther);
  const [otherName, setOtherName] = useState(presetOther ? preset?.ofPersonName ?? "" : "");
  const [owners2, setOwners2] = useState<string | null>(null); // pets: optional second owner
  const [showMiddle, setShowMiddle] = useState(false); // middle name in the displayed name (default off)
  const [d, setD] = useState({ middleName: "", maidenName: "", birthDate: "", deathDate: "", residence: "", profession: "", civilDate: "", churchDate: "" });
  const [photo, setPhoto] = useState<UploadPhoto | null>(null);
  const [photoUrl, setPhotoUrl] = useState<string | null>(null);
  const [cropOpen, setCropOpen] = useState(false);
  const [deceased, setDeceased] = useState(false); // staff: deceased without known date
  const [err, setErr] = useState<string | null>(null);
  const [softErr, setSoftErr] = useState(false); // plausibility rule failed → "Trotzdem speichern" (force)
  const [created, setCreated] = useState<{ id: string; name: string } | null>(null); // → "more relations" step
  const [email, setEmail] = useState(""); // only for the invitation (POST /family/persons/{id}/invite), not stored on the person
  const [inviteChoice, setInviteChoice] = useState<boolean | null>(null); // null = untouched → checked once an email is typed
  const [inviteMut] = useInviteFamilyPersonMutation();
  const dispatch = useAppDispatch();
  const ti = useTranslations("family.inviteRelative");
  const [create, state] = useCreateFamilyPersonMutation();
  const [createRel] = useCreateFamilyRelationMutation();
  const [putPhoto] = usePutFamilyPhotoMutation();
  const { data: options } = useFamilyOptionsQuery(undefined, { skip: !open || !!tenant });
  const { data: all } = useFamilyPersonsQuery(admin ? { tenant, admin } : undefined, { skip: !open });
  const famErr = useFamilyError();
  const toast = usePointsToast();
  const pet = kind === "pet";
  // date of death: staff, or the new person is a parent (of me, a parent, grandparent, aunt/uncle …) – the backend keeps
  // it only for the person's children, grandchildren, nieces/nephews and cousins (canSetDeath)
  const death = !pet && (staff || admin || rel === "mother" || rel === "father" || rel === "parent");
  const more = useRelationAdder({ person: created ? { ...created, kind: "person" } : null, enabled: open && !!created, admin, tenant });

  useEffect(() => () => { if (photoUrl) URL.revokeObjectURL(photoUrl); }, [photoUrl]);

  // Duplicate search: same given name (and surname if typed) among existing persons
  const similar = useMemo(() => {
    const g = norm(given);
    if (g.length < 2 || !all) return [];
    const s = norm(surname);
    return all.persons.filter((p) => p.kind === kind && norm(p.givenName ?? p.displayName.split(" ")[0]).startsWith(g)
      && (!s || norm(p.surname ?? p.displayName).includes(s))).slice(0, 4);
  }, [all, given, surname, kind]);

  // "<new person> ist [chip] von …": only the chips that fit the gender from step 1 (a woman: Mutter, Tochter, Schwester …)
  const fitsGender = (k: FamilyRelationUi) => relationFitsGender(k, gender);
  // a chip of the other gender (gender changed afterwards): its counterpart (Mutter ↔ Vater …)
  useEffect(() => {
    if (pet || !rel || fitsGender(rel)) return;
    setRel(GENDER_TWIN[rel] ?? null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [gender]);
  const married = rel === "married" || rel === "wasMarried";
  const step1ok = given.trim().length > 0 && (!pet || species.trim().length > 0);
  const step2ok = admin ? (!rel || !!other) : !!rel && !!other;
  // birth/death dates: full, day+month or year only (src/lib/partialDate.ts); death not before birth where comparable
  const [birthValid, setBirthValid] = useState(true), [deathValid, setDeathValid] = useState(true); // PartialDateField: incomplete/impossible input
  const datesOk = birthValid && (!death || deathValid) && isValidPartialDate(d.birthDate) && isValidPartialDate(d.deathDate) && (comparePartialDates(d.deathDate, d.birthDate) ?? 0) >= 0;
  // like the server's displayName: the nickname replaces the given name when shown by default ("Willi Habelt")
  const name = [!pet && showNick && nickname.trim() ? nickname.trim() : given.trim(), pet ? "" : surname.trim()].filter(Boolean).join(" ");
  // invite right away: living persons only (admin panel too; ?tenant= for platform admins)
  const canInvite = !pet && !(death && (deceased || !!d.deathDate)) && !me?.tenant.demo; // demo tenants: no invitations
  const emailValid = EMAIL_RE.test(email.trim());
  const inviteNow = canInvite && emailValid && (inviteChoice ?? true);

  const submit = async (force = false) => {
    setErr(null);
    setSoftErr(false);
    try {
      const r = await create({ tenant, admin, body: {
        kind, givenName: given.trim(), surname: pet ? "" : surname.trim(), gender: pet ? "x" : gender, species: pet ? species.trim() : "",
        middleName: pet ? "" : d.middleName.trim(), showMiddleName: !pet && !!d.middleName.trim() && showMiddle, maidenName: pet ? "" : d.maidenName.trim(),
        nickname: pet ? "" : nickname.trim(), showNickname: !pet && !!nickname.trim() && showNick,
        birthDate: d.birthDate || null, ...(death ? { deathDate: d.deathDate || null, deceased } : {}),
        residence: pet ? "" : d.residence.trim(), profession: pet ? "" : d.profession.trim(),
        ...(force ? { force: true } : {}),
        ...(rel && other ? { relation: { kind: apiKind(rel), otherId: other, ...partnerFields(rel),
          ...(married ? { civilDate: d.civilDate || null, churchDate: d.churchDate || null } : {}) } } : {}),
      } }).unwrap();
      const id = r.person.id;
      if (photo) await putPhoto({ tenant, admin, id, photo }).unwrap().catch(() => undefined);
      if (pet && owners2) await createRel({ tenant, admin, kind: "pet", personId: id, otherId: owners2 }).unwrap().catch(() => undefined);
      let invited = false;
      if (inviteNow) { // the person stays created even when the invitation fails (reason as a warning)
        try {
          await inviteMut({ id, email: email.trim(), lang: locale, tenant }).unwrap();
          invited = true;
        } catch (ie) {
          const c = errorCode(ie);
          dispatch(pushToast({ severity: "warning", message: `${ti("addedNotInvited", { name })} ${c && ti.has(`errors.${c}`) ? ti(`errors.${c}`, { name }) : famErr(ie)}` }));
        }
      }
      if (invited) {
        const pts = r.points ?? 0;
        dispatch(pushToast({ severity: "success", message: pts > 0 ? ti("addedAndInvitedPoints", { name, points: pts }) : ti("addedAndInvited", { name }) }));
        r.warnings?.forEach((w) => { if (t.has(`warnings.${w}`)) dispatch(pushToast({ message: t(`warnings.${w}`), severity: "warning" })); });
      } else toast(r, "person");
      onCreated?.(id);
      if (pet) onClose();
      else setCreated({ id, name });
    } catch (e) {
      const c = errorCode(e);
      setErr(famErr(e));
      setSoftErr(SOFT_CODES.includes(c ?? ""));
      if (c === "relation_required" || c === "use_parents" || c === "too_many_parents" || c === "cycle" || c === "close_kin" || SOFT_CODES.includes(c ?? "")) setStep(1);
    }
  };

  // step 1 → 2: the to-do's relation that fits the gender ("Eltern von …" + male → Vater)
  const next = () => {
    if (step === 0 && !pet && !rel) {
      const fit = (preset?.relation ? [preset.relation] : preset?.relations ?? []).filter(fitsGender);
      if (fit.length) setRel(fit[0]);
    }
    setStep(step + 1);
  };

  const steps = [t("addPerson.stepWho"), t("addPerson.stepRelation"), t("addPerson.stepDetails")];

  return (
    <GuardedDialog open={open} onClose={onClose} cleanKey={created ? `c${more.added.length}` : 0} fullScreen={phone} fullWidth maxWidth="sm" data-testid="add-person-dialog">
      <DialogTitle sx={{ pb: 0.5 }}>{created ? t("addPerson.moreTitle", { name: created.name }) : pet ? t("addPerson.titlePet") : t("addPerson.title")}</DialogTitle>
      {!created && <Typography variant="caption" color="text.secondary" sx={{ px: 3 }}>{t("addPerson.step", { n: step + 1, total: 3, name: steps[step] })}</Typography>}
      <DialogContent>
        {created ? (
          <Stack spacing={2.25} sx={{ pt: 1.5 }} data-testid="person-more">
            <Alert severity="success" data-testid="person-created">{t("addPerson.created", { name: created.name })}</Alert>
            {more.body}
          </Stack>
        ) : (
        <Stack spacing={2.25} sx={{ pt: 1.5 }}>
          {step === 0 && (<>
            <ToggleButtonGroup exclusive fullWidth value={kind} size="small"
              onChange={(_, v) => { if (!v) return; setKind(v); setRel(v === "pet" ? "pet" : null); }}>
              <ToggleButton value="person" data-testid="kind-person"><PersonRoundedIcon fontSize="small" sx={{ mr: 0.75 }} />{t("addPerson.kindPerson")}</ToggleButton>
              <ToggleButton value="pet" data-testid="kind-pet"><PetsRoundedIcon fontSize="small" sx={{ mr: 0.75 }} />{t("addPerson.kindPet")}</ToggleButton>
            </ToggleButtonGroup>
            <TextField label={pet ? t("fields.petName") : t("fields.givenName")} value={given} onChange={(e) => setGiven(e.target.value)} required autoFocus
              slotProps={{ htmlInput: { maxLength: 80, "data-testid": "person-given" } }} />
            {pet ? (
              <FreeAutocomplete label={t("fields.species")} value={species} onChange={setSpecies} options={options?.species ?? t.raw("speciesDefaults") as string[]}
                testId="person-species" helperText={t("fields.speciesHint")} />
            ) : (<>
              <Box sx={{ display: "flex", flexDirection: "column" }}>
                <TextField label={t("fields.nickname")} value={nickname} onChange={(e) => setNickname(e.target.value)} helperText={t("fields.nicknameHint")}
                  slotProps={{ htmlInput: { maxLength: 40, "data-testid": "person-nickname" } }} />
                <FormControlLabel data-testid="person-show-nickname" sx={{ mt: 0.5 }} disabled={!nickname.trim()}
                  control={<Switch size="small" checked={showNick && !!nickname.trim()} onChange={(e) => setShowNick(e.target.checked)} />}
                  label={<Typography variant="body2">{t("fields.showNickname")}</Typography>} />
              </Box>
              <FreeAutocomplete label={t("fields.surname")} value={surname} onChange={setSurname} options={options?.surnames ?? []} testId="person-surname" />
              <GenderToggle value={gender} onChange={setGender} />
            </>)}
            {similar.length > 0 && (
              <Alert severity="warning" icon={false} data-testid="duplicate-hint" sx={{ "& .MuiAlert-message": { width: "100%" } }}>
                <Typography variant="body2" sx={{ fontWeight: 700 }}>{t("addPerson.didYouMean")}</Typography>
                <List dense disablePadding>
                  {similar.map((p) => (
                    <ListItemButton key={p.id} component={Link} href={`/family/${p.id}`} onClick={onClose} sx={{ px: 0.5, borderRadius: 1 }}>
                      <ListItemAvatar sx={{ minWidth: 44 }}><PersonAvatar name={p.displayName} photo={p.photo} size={32} /></ListItemAvatar>
                      <ListItemText primary={p.displayName} secondary={[kinLabel(p.kinship, locale), lifeSpan(p)].filter(Boolean).join(" · ") || undefined} />
                    </ListItemButton>
                  ))}
                </List>
                <Typography variant="caption" color="text.secondary">{t("addPerson.didYouMeanHint")}</Typography>
              </Alert>
            )}
          </>)}

          {step === 1 && (<>
            <Typography variant="subtitle2">{pet ? t("addPerson.whoseOwner", { name }) : t("addPerson.howRelated", { name })}</Typography>
            {!pet && (
              <RelationChips value={rel} onChange={setRel} gender={gender} deselectable={admin} />
            )}
            {(rel || pet) && (
              <PersonPicker label={pet ? t("addPerson.owner") : t("addPerson.ofWhom")} value={other} kind="person" tenant={tenant} admin={admin} testId="person-of"
                relation={!pet && rel ? { kind: rel, subject: "new", gender } : null} allowSoft={admin}
                onChange={(id, row) => { setOther(id); setOtherName(row?.displayName ?? ""); }} />
            )}
            {pet && other && (
              <PersonPicker label={t("addPerson.owner2")} value={owners2} kind="person" tenant={tenant} admin={admin} exclude={[other]} onChange={(id) => setOwners2(id)} />
            )}
            {rel && other && (
              <Alert severity="info" icon={false} data-testid="person-sentence">
                {t("addRelation.sentence", { other: name, rel: t(`relOf.${rel}`), name: otherName || "…" })}
              </Alert>
            )}
            {married && (
              <Stack direction={{ xs: "column", sm: "row" }} spacing={2}>
                <DateField label={t("fields.civilDate")} value={d.civilDate} onChange={(v) => setD({ ...d, civilDate: v })} />
                <DateField label={t("fields.churchDate")} value={d.churchDate} onChange={(v) => setD({ ...d, churchDate: v })} />
              </Stack>
            )}
            {admin && <Typography variant="caption" color="text.secondary">{t("addPerson.adminRelationOptional")}</Typography>}
          </>)}

          {step === 2 && (<>
            <Stack direction="row" spacing={2} sx={{ alignItems: "center" }}>
              <PersonAvatar name={name} photo={null} src={photoUrl ?? undefined} size={72} />
              <Button variant="outlined" startIcon={<PhotoCameraRoundedIcon />} onClick={() => setCropOpen(true)} data-testid="person-photo">
                {photo ? t("addPerson.photoChange") : t("addPerson.photo")}
              </Button>
            </Stack>
            {!pet && (<>
              <TextField label={t("fields.middleName")} value={d.middleName} onChange={(e) => setD({ ...d, middleName: e.target.value })}
                slotProps={{ htmlInput: { maxLength: 80 } }} />
              <FormControlLabel data-testid="person-show-middle" sx={{ mt: -1 }} disabled={!d.middleName.trim()}
                control={<Switch size="small" checked={showMiddle && !!d.middleName.trim()} onChange={(e) => setShowMiddle(e.target.checked)} />}
                label={<Typography variant="body2">{t("fields.showMiddleName")}</Typography>} />
              <TextField label={t("fields.maidenName")} value={d.maidenName} onChange={(e) => setD({ ...d, maidenName: e.target.value })}
                slotProps={{ htmlInput: { maxLength: 80, "data-testid": "person-maiden" } }} />
            </>)}
            <PartialDateField label={t("fields.birthDate")} value={d.birthDate} onChange={(v) => setD((o) => ({ ...o, birthDate: v }))} testId="person-birth" onValidChange={setBirthValid} />
            {death && <PartialDateField label={t("fields.deathDate")} value={d.deathDate} onChange={(v) => setD((o) => ({ ...o, deathDate: v }))} testId="person-death" onValidChange={setDeathValid}
              clearable min={d.birthDate || undefined} minError={t("errors.death_before_birth")} helperText={t("fields.deathDateHint")} />}
            {death && <DeceasedSwitch checked={deceased} onChange={setDeceased} hasDate={!!d.deathDate} />}
            {!pet && (<>
              <FreeAutocomplete label={t("fields.residence")} value={d.residence} onChange={(v) => setD({ ...d, residence: v })} options={options?.residences ?? []} testId="person-residence" />
              <FreeAutocomplete label={t("fields.profession")} value={d.profession} onChange={(v) => setD({ ...d, profession: v })} options={options?.professions ?? []}
                testId="person-profession" helperText={t("fields.professionHint")} />
            </>)}
            {canInvite && (<>
              <TextField type="email" label={ti("emailOptional")} value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="off"
                helperText={ti("emailOnlyForInvite")} slotProps={{ htmlInput: { maxLength: 254, inputMode: "email", "data-testid": "person-invite-email" } }} />
              <FormControlLabel sx={{ mt: -1 }} disabled={!emailValid} data-testid="person-invite-now"
                control={<Checkbox checked={emailValid && (inviteChoice ?? true)} onChange={(e) => setInviteChoice(e.target.checked)} />}
                label={<Typography variant="body2">{ti("inviteNow")}</Typography>} />
            </>)}
            <PhotoCropper open={cropOpen} onClose={() => setCropOpen(false)}
              onSave={async (b) => { setPhoto(b); setPhotoUrl(URL.createObjectURL(b.square)); }} />
          </>)}

          {err && <Alert severity="error" data-testid="person-error"
            action={softErr ? <Button color="inherit" size="small" onClick={() => submit(true)} data-testid="person-force">{t("forceSave")}</Button> : undefined}>{err}</Alert>}
          {!admin && (
            <Box sx={{ display: "flex", gap: 1, alignItems: "center" }} data-testid="points-hint">
              <Chip size="small" color="warning" label="+100 +50" />
              <Typography variant="caption" color="text.secondary">{t("addPerson.pointsHint")}</Typography>
            </Box>
          )}
        </Stack>
        )}
      </DialogContent>
      {!created && <MobileStepper variant="dots" steps={3} position="static" activeStep={step} sx={{ bgcolor: "transparent", justifyContent: "center" }}
        backButton={null} nextButton={null} />}
      <DialogActions sx={{ px: 3, pb: 2 }}>
        {created ? (<>
          <Button onClick={onClose} data-testid="person-done">{t("addRelation.done")}</Button>
          <Box sx={{ flex: 1 }} />
          {more.saveButton}
        </>) : (<>
        {step === 0 ? <Button onClick={onClose}>{tc("cancel")}</Button> : <Button onClick={() => setStep(step - 1)}>{tc("back")}</Button>}
        <Box sx={{ flex: 1 }} />
        {step === 2 && <Button variant="contained" disabled={!datesOk || state.isLoading} onClick={() => submit()} data-testid="person-save">{tc("save")}</Button>}
        {step < 2 && <Button variant="contained" disabled={step === 0 ? !step1ok : !step2ok} onClick={next} data-testid="person-next">
          {step === 1 ? t("addPerson.moreDetails") : t("addPerson.next")}</Button>}
        </>)}
      </DialogActions>
    </GuardedDialog>
  );
}
