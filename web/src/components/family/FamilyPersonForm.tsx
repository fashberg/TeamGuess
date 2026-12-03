"use client";
// Edit a family person (own profile, family page, admin panel): base data, photo, per-field privacy, opt-out.
import { useMeQuery } from "@/lib/api";
import { hasAdminAccess } from "@/lib/types";
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Divider, FormControlLabel, Stack, Switch, TextField, Typography } from "@mui/material";
import { useDeleteFamilyPhotoMutation, useFamilyOptionsQuery, usePutFamilyPhotoMutation, useUpdateFamilyPersonMutation } from "@/lib/familyApi";
import type { FamilyGender, FamilyPerson, FamilyPrivateField } from "@/lib/types";
import { PhotoEditor, usePhotoError } from "@/components/ProfileForm";
import PartialDateField from "@/components/common/PartialDateField";
import { comparePartialDates, isValidPartialDate } from "@/lib/partialDate";
import { DeceasedSwitch, FreeAutocomplete, GenderToggle, useFamilyError } from "./common";

const PRIVATE: FamilyPrivateField[] = ["birth_date", "residence", "profession", "photo", "middle_name"];

export default function FamilyPersonForm({ person, self, canPrivate, canExclude, canPhoto = true, canSetDeath, tenant, admin, submitLabel, onSaved, extraActions }: {
  person: FamilyPerson; self?: boolean; canPrivate?: boolean; canExclude?: boolean; canPhoto?: boolean; canSetDeath?: boolean; tenant?: string; admin?: boolean;
  submitLabel: string; onSaved: (p: FamilyPerson) => void; extraActions?: React.ReactNode;
}) {
  const t = useTranslations("family");
  // date of death: admins/moderators and the person's children, grandchildren, nieces/nephews and cousins
  // (backend canSetDeath), never on one's own person
  const staff = hasAdminAccess(useMeQuery().data?.user.role);
  const death = !self && (admin || staff || !!canSetDeath);
  const pet = person.kind === "pet";
  const [v, setV] = useState({
    givenName: person.givenName, middleName: person.middleName, surname: person.surname, maidenName: person.maidenName, nickname: person.nickname ?? "",
    gender: person.gender as FamilyGender, residence: person.residence, birthDate: person.birthDate ?? "", deathDate: person.deathDate ?? "",
    profession: person.profession, species: person.species,
  });
  const [priv, setPriv] = useState<FamilyPrivateField[]>(person.privateFields ?? []);
  // middle name in the displayed name (default off: it is only used for the middle name question)
  const [showMiddle, setShowMiddle] = useState(!!person.showMiddleName);
  // nickname instead of the given name in the displayed name ("Willi Habelt"; default off)
  const [showNick, setShowNick] = useState(!!person.showNickname);
  const [excluded, setExcluded] = useState(person.excluded);
  const [deceased, setDeceased] = useState(person.deceased && !person.deathDate); // flag without date (staff)
  const [err, setErr] = useState<string | null>(null);
  // gender prefilled from the photo (Gesichts-Match) and not confirmed yet: hint + confirm until confirmed/changed
  const [genderConfirmed, setGenderConfirmed] = useState(false);
  const genderSuggested = !!person.genderSuggested && !genderConfirmed && v.gender === person.gender;
  const [save, state] = useUpdateFamilyPersonMutation();
  const [putPhoto] = usePutFamilyPhotoMutation();
  const [delPhoto] = useDeleteFamilyPhotoMutation();
  const { data: options } = useFamilyOptionsQuery(undefined, { skip: !!tenant });
  const famErr = useFamilyError();
  const photoErr = usePhotoError();
  // birth/death dates: full, day+month or year only (src/lib/partialDate.ts); death not before birth where comparable
  const [birthValid, setBirthValid] = useState(true), [deathValid, setDeathValid] = useState(true); // PartialDateField: incomplete/impossible input
  const datesOk = birthValid && (!death || deathValid) && isValidPartialDate(v.birthDate) && isValidPartialDate(v.deathDate) && (comparePartialDates(v.deathDate, v.birthDate) ?? 0) >= 0;
  const set = (k: keyof typeof v) => (x: string) => setV((o) => ({ ...o, [k]: x }));
  // own profile: given name, surname, gender (m/f) and birth date are required (profile completeness, GET /me)
  const req = !!self && !pet;
  const missing = req ? [
    !v.givenName.trim() && t("fields.givenName"), !v.surname.trim() && t("fields.surname"),
    v.gender !== "m" && v.gender !== "f" && t("gender.label"), !v.birthDate && t("fields.birthDate"),
  ].filter(Boolean) as string[] : [];
  const tf = (k: keyof typeof v, label: string, testId?: string, required?: boolean, maxLength = 80, helperText?: string) => (
    <TextField label={label} value={v[k]} onChange={(e) => set(k)(e.target.value)} required={required} error={required && req && !String(v[k]).trim()}
      helperText={helperText} slotProps={{ htmlInput: { maxLength, "data-testid": testId } }} />
  );

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      const r = await save({ tenant, admin, id: person.id, body: {
        givenName: v.givenName.trim(), middleName: pet ? "" : v.middleName.trim(), showMiddleName: !pet && !!v.middleName.trim() && showMiddle,
        surname: pet ? "" : v.surname.trim(),
        maidenName: pet ? "" : v.maidenName.trim(), gender: pet ? "x" : v.gender, residence: pet ? "" : v.residence.trim(),
        nickname: pet ? "" : v.nickname.trim(), showNickname: !pet && !!v.nickname.trim() && showNick,
        // deathDate "" clears (null = unchanged)
        birthDate: v.birthDate || null, ...(death ? { deathDate: v.deathDate, deceased } : {}), profession: pet ? "" : v.profession.trim(),
        species: pet ? v.species.trim() : "", ...(canPrivate ? { privateFields: priv } : {}), ...(canExclude ? { excluded } : {}),
      } }).unwrap();
      onSaved(r.person);
    } catch (x) {
      setErr(famErr(x));
    }
  };

  return (
    <Stack component="form" spacing={2.25} onSubmit={submit} data-testid="family-person-form">
      {canPhoto && (
        <Box>
          <Typography variant="subtitle2" sx={{ mb: 1 }}>{t("fields.photo")}</Typography>
          <PhotoEditor name={person.displayName} photo={person.photo}
            cropTarget={{ base: `${admin ? "/admin/family" : "/family"}/persons/${person.id}/photo`, tenant }}
            onUpload={async (b) => { try { await putPhoto({ tenant, admin, id: person.id, photo: b }).unwrap(); } catch (x) { throw photoErr(x); } }}
            onDelete={async () => { try { await delPhoto({ tenant, admin, id: person.id }).unwrap(); } catch (x) { throw photoErr(x); } }} />
        </Box>
      )}
      {tf("givenName", pet ? t("fields.petName") : t("fields.givenName"), "person-given", true)}
      {pet ? (
        <FreeAutocomplete label={t("fields.species")} value={v.species} onChange={set("species")} options={options?.species ?? (t.raw("speciesDefaults") as string[])} />
      ) : (<>
        <Box sx={{ display: "flex", flexDirection: "column" }}>
          {tf("middleName", t("fields.middleName"))}
          <FormControlLabel data-testid="person-show-middle" sx={{ mt: 0.5 }} disabled={!v.middleName.trim()}
            control={<Switch size="small" checked={showMiddle && !!v.middleName.trim()} onChange={(e) => setShowMiddle(e.target.checked)} />}
            label={<><Typography variant="body2">{t("fields.showMiddleName")}</Typography>
              <Typography variant="caption" color="text.secondary" component="div">{t("fields.showMiddleNameHint")}</Typography></>} />
        </Box>
        <Box sx={{ display: "flex", flexDirection: "column" }}>
          {tf("nickname", t("fields.nickname"), "person-nickname", false, 40, t("fields.nicknameHint"))}
          <FormControlLabel data-testid="person-show-nickname" sx={{ mt: 0.5 }} disabled={!v.nickname.trim()}
            control={<Switch size="small" checked={showNick && !!v.nickname.trim()} onChange={(e) => setShowNick(e.target.checked)} />}
            label={<><Typography variant="body2">{t("fields.showNickname")}</Typography>
              <Typography variant="caption" color="text.secondary" component="div">{t("fields.showNicknameHint")}</Typography></>} />
        </Box>
        {tf("surname", t("fields.surname"), "person-surname", true)}
        {tf("maidenName", t("fields.maidenName"), "person-maiden")}
        <Box>
          <GenderToggle value={v.gender} onChange={(g) => setV((o) => ({ ...o, gender: g }))} required={req} />
          {genderSuggested && (
            <Stack direction="row" spacing={1} sx={{ alignItems: "center", mt: 0.5 }} data-testid="gender-suggested">
              <Typography variant="caption" color="warning.main" sx={{ flex: 1 }}>{t("gender.suggested")}</Typography>
              <Button size="small" data-testid="gender-confirm" disabled={state.isLoading} onClick={async () => {
                setErr(null);
                try {
                  await save({ tenant, admin, id: person.id, body: { confirmGender: true } }).unwrap();
                  setGenderConfirmed(true);
                } catch (x) {
                  setErr(famErr(x));
                }
              }}>{t("gender.confirm")}</Button>
            </Stack>
          )}
        </Box>
        <FreeAutocomplete label={t("fields.residence")} value={v.residence} onChange={set("residence")} options={options?.residences ?? []} testId="person-residence" />
      </>)}
      <PartialDateField label={t("fields.birthDate")} value={v.birthDate} onChange={set("birthDate")} testId="person-birth" onValidChange={setBirthValid} required={req} />
      {/* clearing a stored date of death keeps the person deceased (flag without date) */}
      {death && <PartialDateField label={t("fields.deathDate")} value={v.deathDate} testId="person-death" onValidChange={setDeathValid} clearable
        onChange={(x) => { if (!x && person.deathDate) setDeceased(true); set("deathDate")(x); }}
        min={v.birthDate || undefined} minError={t("errors.death_before_birth")} helperText={t("fields.deathDateHint")} />}
      {death && <DeceasedSwitch checked={deceased} onChange={setDeceased} hasDate={!!v.deathDate} />}
      {!pet && <FreeAutocomplete label={t("fields.profession")} value={v.profession} onChange={set("profession")} options={options?.professions ?? []}
        testId="person-profession" helperText={t("fields.professionHint")} />}
      {canPrivate && !pet && (<>
        <Divider />
        <Box>
          <Typography variant="subtitle2">{t("privacy.title")}</Typography>
          <Typography variant="caption" color="text.secondary">{t("privacy.hint")}</Typography>
          <Stack>
            {PRIVATE.map((f) => (
              <FormControlLabel key={f} data-testid={`private-${f}`}
                control={<Switch checked={priv.includes(f)} onChange={(e) => setPriv((p) => (e.target.checked ? [...p, f] : p.filter((x) => x !== f)))} />}
                label={t(`privacy.${f}`)} />
            ))}
          </Stack>
        </Box>
      </>)}
      {canExclude && (
        <FormControlLabel data-testid="person-excluded"
          control={<Switch checked={excluded} onChange={(e) => setExcluded(e.target.checked)} />}
          label={<><Typography>{t("excluded")}</Typography><Typography variant="caption" color="text.secondary" component="div">{t("excludedHint")}</Typography></>} />
      )}
      {req && (missing.length > 0
        ? <Alert severity="warning" data-testid="person-form-missing">{t("requiredMissing", { fields: missing.join(", ") })}</Alert>
        : <Typography variant="caption" color="text.secondary">{t("requiredHint")}</Typography>)}
      {err && <Alert severity="error" data-testid="person-form-error">{err}</Alert>}
      <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end" }}>
        {extraActions}
        <Button type="submit" variant="contained" disabled={!v.givenName.trim() || missing.length > 0 || !datesOk || state.isLoading} data-testid="person-form-save">{submitLabel}</Button>
      </Stack>
    </Stack>
  );
}
