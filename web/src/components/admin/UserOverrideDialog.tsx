"use client";
// Admin: override a person's directory data. Per field a checkbox: checked = the entered value wins over every
// import (Entra/Graph, XLSX, self-edit); unchecked = the imported value (shown greyed) is used.
import GuardedDialog from "@/components/GuardedDialog";
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Autocomplete, Box, Button, Checkbox, Chip, CircularProgress, DialogActions, DialogContent, DialogTitle, Divider, FormControlLabel, IconButton, MenuItem, Stack, TextField, Typography, useMediaQuery, useTheme } from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import { errorCode } from "@/lib/api";
import { useProfileOptionsQuery } from "@/lib/manualApi";
import {
  type OverrideDetail, type OverrideField, type OverrideInput, type UserDataRow, usePutUserOverridesMutation, useSetOverridePhotoMutation,
  useUploadOverridePhotoMutation, useUserOverridesQuery,
} from "@/lib/userDataApi";
import { useErrorMessage } from "@/lib/useSafe";
import AdminUserPicker, { type PickedUser } from "@/components/admin/AdminUserPicker";
import { PhotoEditor, usePhotoError } from "@/components/ProfileForm";
import PersonAvatar from "@/components/PersonAvatar";
import { useGenderText } from "@/components/admin/GenderChip";
import type { Gender } from "@/lib/types";

const GENDERS: Gender[] = ["m", "f", "x"];

type TextField_ = "displayName" | "givenName" | "surname" | "jobTitle" | "location" | "hireDate" | "shortCode";
const TEXT_FIELDS: TextField_[] = ["displayName", "givenName", "surname", "jobTitle", "location", "hireDate", "shortCode"];

interface FormState {
  on: Partial<Record<OverrideField, boolean>>;
  text: Record<TextField_, string>;
  departments: string[];
  manager: PickedUser | null;
  gender: Gender; // company tenants: override value (m | f | x = explicitly unknown)
}

const fromDetail = (d: OverrideDetail): FormState => {
  const on: FormState["on"] = {};
  for (const f of d.overridden) on[f] = true;
  // start values: override if set, otherwise the imported value (checking a box starts from it)
  const pick = <K extends keyof OverrideDetail["imported"]>(k: K) => (on[k as OverrideField] ? d.overrides[k] : d.imported[k]);
  const text = Object.fromEntries(TEXT_FIELDS.map((k) => [k, (pick(k) as string | undefined) ?? ""])) as FormState["text"];
  const mgrId = on.managerId ? d.overrides.managerId : d.imported.managerId;
  const mgrName = on.managerId ? d.overrides.managerName : d.imported.managerName;
  return { on, text, departments: (on.departments ? d.overrides.departments : d.imported.departments) ?? [],
    manager: mgrId ? { id: mgrId, name: mgrName ?? "?" } : null,
    gender: (on.gender ? d.overrides.gender : undefined) ?? d.genderAuto?.gender ?? "x" };
};

export default function UserOverrideDialog({ tenantId, tenantName, user, onClose }: { tenantId: string; tenantName: string; user: UserDataRow; onClose: () => void }) {
  const t = useTranslations("userData");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const gtxt = useGenderText();
  const photoErr = usePhotoError();
  const theme = useTheme();
  const mobile = useMediaQuery(theme.breakpoints.down("sm"));
  const { data, error, isLoading } = useUserOverridesQuery({ tenant: tenantId, id: user.id });
  const { data: options } = useProfileOptionsQuery({ tenant: tenantId });
  const [put, putState] = usePutUserOverridesMutation();
  const [upload] = useUploadOverridePhotoMutation();
  const [setPhoto, photoState] = useSetOverridePhotoMutation();
  const [form, setForm] = useState<FormState | null>(null);
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => { if (data && !form) setForm(fromDetail(data)); }, [data, form]);

  const code = (e: unknown) => { const c = errorCode(e); return c && t.has(`errors.${c}`) ? t(`errors.${c}`) : errMsg(e); };
  const toggle = (f: OverrideField, v: boolean) => setForm((x) => x && { ...x, on: { ...x.on, [f]: v } });
  const imported = data?.imported ?? {};
  const importedText = (k: TextField_) => (imported[k] as string | undefined) ?? "";

  const save = async () => {
    if (!form) return;
    setErr(null);
    const fields: OverrideInput = {};
    for (const k of TEXT_FIELDS) if (form.on[k]) fields[k] = form.text[k].trim() || null;
    if (form.on.departments) fields.departments = form.departments;
    if (form.on.managerId) fields.managerId = form.manager?.id ?? null;
    if (form.on.gender && data?.genderAuto) fields.gender = form.gender;
    try {
      await put({ tenant: tenantId, id: user.id, fields }).unwrap();
      onClose();
    } catch (e) {
      setErr(code(e));
    }
  };

  /** One field row: checkbox + editable control (checked) or greyed imported value (unchecked). */
  const row = (f: OverrideField, label: string, control: React.ReactNode, importedValue: string, autoHelper?: string) => (
    <Box key={f} data-testid={`override-row-${f}`}>
      <FormControlLabel sx={{ mb: 0.5 }} label={<Typography variant="body2">{t("overrideField", { field: label })}</Typography>}
        control={<Checkbox size="small" checked={!!form?.on[f]} onChange={(e) => toggle(f, e.target.checked)} data-testid={`override-check-${f}`} />} />
      {form?.on[f] ? control : (
        <TextField size="small" fullWidth disabled label={label} value={importedValue || "—"} helperText={autoHelper ?? t("importedValue")}
          slotProps={{ htmlInput: { "data-testid": `override-imported-${f}` } }} />
      )}
    </Box>
  );
  const textRow = (k: TextField_) => row(k, t(`cols.${k}`, { company: tenantName }),
    <TextField size="small" fullWidth label={t(`cols.${k}`, { company: tenantName })} type={k === "hireDate" ? "date" : "text"} value={form?.text[k] ?? ""}
      required={k === "displayName"} slotProps={{ inputLabel: k === "hireDate" ? { shrink: true } : undefined, htmlInput: { "data-testid": `override-input-${k}` } }}
      helperText={k === "shortCode" ? t("shortCodeHint") : importedText(k) ? t("importedWas", { value: importedText(k) }) : undefined}
      onChange={(e) => setForm((x) => x && { ...x, text: { ...x.text, [k]: e.target.value } })} />,
    importedText(k));

  const photoOverridden = !!data?.overridden.includes("photo");
  const photoAction = async (fn: () => Promise<unknown>) => { setErr(null); try { await fn(); } catch (e) { setErr(code(e)); } };

  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm" fullScreen={mobile} data-testid="override-dialog">
      <DialogTitle sx={{ display: "flex", alignItems: "center", gap: 1 }}>
        <Box sx={{ flex: 1, minWidth: 0 }}>
          <Typography variant="h6" noWrap>{t("overrideTitle", { name: user.displayName })}</Typography>
          <Typography variant="body2" color="text.secondary">{t("overrideHint")}</Typography>
        </Box>
        <IconButton onClick={onClose} aria-label={tc("close")}><CloseRoundedIcon /></IconButton>
      </DialogTitle>
      <DialogContent dividers>
        {isLoading && <CircularProgress />}
        {error && <Alert severity="error">{code(error)}</Alert>}
        {data && form && (
          <Stack spacing={2}>
            <TextField size="small" fullWidth disabled label={t("cols.email")} value={user.email} helperText={t("emailReadOnly")} />
            {/* Photo: actions apply immediately */}
            <Box data-testid="override-row-photo">
              <FormControlLabel label={<Typography variant="body2">{t("overrideField", { field: t("cols.photo") })}</Typography>}
                control={<Checkbox size="small" checked={photoOverridden} disabled={photoState.isLoading} data-testid="override-check-photo"
                  onChange={(e) => photoAction(() => setPhoto({ tenant: tenantId, id: user.id, mode: e.target.checked ? "pin" : "imported" }).unwrap())} />} />
              {photoOverridden ? (
                <PhotoEditor name={user.displayName} photo={data.user.photo}
                  onUpload={async (b) => { try { await upload({ tenant: tenantId, id: user.id, photo: b }).unwrap(); } catch (e) { throw photoErr(e); } }}
                  onDelete={async () => { try { await setPhoto({ tenant: tenantId, id: user.id, mode: "none" }).unwrap(); } catch (e) { throw photoErr(e); } }} />
              ) : (
                <Stack direction="row" spacing={2} sx={{ alignItems: "center", opacity: 0.55 }}>
                  <PersonAvatar name={user.displayName} photo={imported.photo ?? null} size={72} />
                  <Typography variant="caption" color="text.secondary">{imported.photo ? t("importedValue") : t("noPhoto")}</Typography>
                </Stack>
              )}
              <Typography variant="caption" color="text.secondary" component="div" sx={{ mt: 0.5 }}>{t("photoHint")}</Typography>
            </Box>
            <Divider />
            {textRow("displayName")}
            {textRow("givenName")}
            {textRow("surname")}
            {row("departments", t("cols.departments"),
              <Autocomplete multiple freeSolo size="small" options={options?.departments ?? []} value={form.departments}
                onChange={(_, v) => setForm((x) => x && { ...x, departments: v.map((s) => s.trim()).filter(Boolean) })}
                renderTags={(v, getProps) => v.map((opt, i) => {
                  const { key, ...p } = getProps({ index: i });
                  return <Chip key={key} size="small" label={opt} color={i === 0 ? "primary" : "default"} {...p} />;
                })}
                renderInput={(p) => <TextField {...p} label={t("cols.departments")} helperText={t("departmentsHint")}
                  slotProps={{ htmlInput: { ...p.inputProps, "data-testid": "override-input-departments" } }} />} />,
              (imported.departments ?? []).join(", "))}
            {textRow("jobTitle")}
            {row("managerId", t("cols.manager"),
              <AdminUserPicker tenant={tenantId} value={form.manager} exclude={[user.id]} label={t("cols.manager")} testId="override-input-managerId"
                helperText={t("managerHint")} onChange={(v) => setForm((x) => x && { ...x, manager: v })} />,
              imported.managerName ?? "")}
            {textRow("location")}
            {textRow("hireDate")}
            {data.shortcodes && textRow("shortCode")}
            {/* company tenants: gender (only steers similar answer options; never shown to players) */}
            {data.genderAuto && row("gender", t("cols.gender"),
              <TextField select size="small" fullWidth label={t("cols.gender")} value={form.gender} helperText={t("genderHint")}
                onChange={(e) => setForm((x) => x && { ...x, gender: e.target.value as Gender })}
                slotProps={{ htmlInput: { "data-testid": "override-input-gender" }, select: { SelectDisplayProps: { "data-testid": "override-select-gender" } as React.HTMLAttributes<HTMLDivElement> } }}>
                {GENDERS.map((g) => <MenuItem key={g} value={g} data-testid={`override-gender-${g}`}>{gtxt.value(g)}</MenuItem>)}
              </TextField>,
              `${gtxt.value(data.genderAuto.gender)} (${gtxt.source(data.genderAuto.source)})`, t("genderAuto"))}
            {err && <Alert severity="error" data-testid="override-error">{err}</Alert>}
          </Stack>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{tc("cancel")}</Button>
        <Button variant="contained" onClick={save} disabled={!form || putState.isLoading} data-testid="override-save">{tc("save")}</Button>
      </DialogActions>
    </GuardedDialog>
  );
}
