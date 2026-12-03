"use client";
// Profile form for manual tenants: own data (/profile/edit) and admin editing (user management).
import { useTenantName } from "@/lib/tenantName";
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Autocomplete, Box, Button, CircularProgress, Stack, TextField, Typography } from "@mui/material";
import PhotoCameraRoundedIcon from "@mui/icons-material/PhotoCameraRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import CropRoundedIcon from "@mui/icons-material/CropRounded";
import { errorCode } from "@/lib/api";
import { type ProfileData, type ProfileInput, useProfileOptionsQuery } from "@/lib/manualApi";
import { useErrorMessage } from "@/lib/useSafe";
import PersonAvatar from "@/components/PersonAvatar";
import PhotoCropper, { PhotoAdjustDialog } from "@/components/PhotoCropper";
import type { PhotoBase, UploadPhoto } from "@/lib/photoApi";
import AdminUserPicker, { DirectoryPicker, type PickedUser } from "@/components/admin/AdminUserPicker";

type Field = "givenName" | "surname" | "jobTitle" | "department" | "location" | "hireDate" | "manager" | "email";
const SNAKE: Record<string, Field> = {
  given_name: "givenName", surname: "surname", job_title: "jobTitle", department: "department", location: "location",
  hire_date: "hireDate", manager: "manager", email: "email",
};
/** Field code (missing_given_name, invalid_hire_date, job_title_too_long, email_exists …) → form field. */
const fieldOf = (code: string): Field | undefined => {
  const base = code.replace(/^missing_|^invalid_/, "").replace(/_too_long$|_exists$|_deleted$/, "");
  return SNAKE[base];
};

/** Photo with "Change" (file/camera + crop), "Adjust crop" (re-crop the kept original; only with cropTarget) and
 *  "Remove". onUpload/onDelete throw an Error with translated text. cropOnly: imported photo (e.g. Entra) – only the
 *  crop can be adjusted, no new upload/removal. */
export function PhotoEditor({ name, photo, onUpload, onDelete, disabled, cropTarget, cropOnly }: {
  name: string; photo: string | null; onUpload: (p: UploadPhoto) => Promise<void>; onDelete: () => Promise<void>; disabled?: boolean;
  cropOnly?: boolean;
  /** photo endpoint base for GET/PUT …/crop (e.g. { base: "/me/photo" }) */
  cropTarget?: PhotoBase;
}) {
  const t = useTranslations("photo");
  const [open, setOpen] = useState(false);
  const [adjust, setAdjust] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  return (
    <Stack direction="row" spacing={2} sx={{ alignItems: "center" }}>
      <PersonAvatar name={name} photo={photo} size={96} />
      <Stack spacing={1} sx={{ alignItems: "flex-start" }}>
        {!cropOnly && (
          <Button variant="outlined" startIcon={<PhotoCameraRoundedIcon />} onClick={() => setOpen(true)} disabled={disabled} data-testid="photo-change">
            {photo ? t("change") : t("add")}
          </Button>
        )}
        {photo && cropTarget && (
          <Button variant="outlined" size="small" startIcon={<CropRoundedIcon />} onClick={() => setAdjust(true)} disabled={disabled} data-testid="photo-adjust">
            {t("adjust")}
          </Button>
        )}
        {photo && !cropOnly && (
          <Button color="error" size="small" startIcon={busy ? <CircularProgress size={14} /> : <DeleteOutlineRoundedIcon />} disabled={disabled || busy}
            onClick={async () => { setBusy(true); setErr(null); try { await onDelete(); } catch (e) { setErr((e as Error).message); } finally { setBusy(false); } }}>
            {t("remove")}
          </Button>
        )}
        {err && <Typography variant="caption" color="error">{err}</Typography>}
      </Stack>
      <PhotoCropper open={open} onClose={() => setOpen(false)} onSave={onUpload} />
      {cropTarget && <PhotoAdjustDialog open={adjust} onClose={() => setAdjust(false)} target={cropTarget} onReupload={cropOnly ? undefined : () => setOpen(true)} />}
    </Stack>
  );
}

/** Translates photo error codes (photo_not_allowed, invalid_image, …). */
export function usePhotoError() {
  const t = useTranslations("photo.errors");
  const errMsg = useErrorMessage();
  return (e: unknown) => {
    const c = errorCode(e) ?? ((e as { status?: number }).status === 413 ? "file_too_large" : undefined);
    return new Error(c && t.has(c) ? t(c) : errMsg(e));
  };
}

export default function ProfileForm({ profile, onSubmit, admin, tenant, submitLabel, extraActions, emailLabel, emailHint, extra, nameOnly }: {
  profile: ProfileData; onSubmit: (body: ProfileInput) => Promise<void>; admin?: boolean; tenant?: string;
  /** Family tenants: only name + email (no job title, department, location, start date, manager). */
  nameOnly?: boolean;
  submitLabel: string; extraActions?: React.ReactNode;
  /** Admin email field: label/hint override (e.g. "optional" when adding a person). */
  emailLabel?: string; emailHint?: string;
  /** Additional fields below the profile fields (e.g. role + invitation when adding a person); gets the current email. */
  extra?: (s: { email: string }) => React.ReactNode;
}) {
  const t = useTranslations("profileEdit");
  const tp = useTranslations("profile");
  const tenantName = useTenantName();
  const errMsg = useErrorMessage();
  const { data: options } = useProfileOptionsQuery(admin ? { tenant } : undefined);
  const [v, setV] = useState({
    givenName: profile.givenName ?? "", surname: profile.surname ?? "", jobTitle: profile.jobTitle ?? "", department: profile.department ?? "",
    location: profile.location ?? "", hireDate: profile.hireDate ?? "", email: profile.email ?? "",
  });
  const initialManager = profile.managerId ? { id: profile.managerId, name: profile.managerName ?? profile.managerEmail ?? "?" } : null;
  const [manager, setManager] = useState<PickedUser | null>(initialManager);
  const [errors, setErrors] = useState<Partial<Record<Field, string>>>({});
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [touched, setTouched] = useState(false);
  const set = (k: keyof typeof v, val: string) => { setV((x) => ({ ...x, [k]: val })); setErrors((e) => ({ ...e, [k]: undefined })); };

  const required: (keyof typeof v)[] = nameOnly ? ["givenName", "surname"] : ["givenName", "surname", "jobTitle", "department", "location"]; // start date optional
  const missing = required.filter((k) => !v[k].trim());

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setTouched(true);
    setErr(null);
    if (missing.length) return;
    const body: ProfileInput = {
      givenName: v.givenName.trim(), surname: v.surname.trim(), jobTitle: v.jobTitle.trim(), department: v.department.trim(),
      location: v.location.trim(), hireDate: v.hireDate,
    };
    if ((manager?.id ?? null) !== (profile.managerId ?? null)) body.managerId = manager?.id ?? "";
    if (admin && v.email.trim() !== profile.email) body.email = v.email.trim();
    setBusy(true);
    try {
      await onSubmit(body);
    } catch (x) {
      const d = (x as { data?: { error?: string; fields?: string[] } }).data;
      if ((d?.error === "invalid_profile" || d?.error === "email_exists" || d?.error === "email_deleted") && d.fields) {
        const fe: Partial<Record<Field, string>> = {};
        const rest: string[] = [];
        for (const c of d.fields) {
          const f = fieldOf(c);
          const msg = t.has(`errors.${c}`) ? t(`errors.${c}`) : c.endsWith("_too_long") ? t("errors.too_long") : c;
          if (f) fe[f] = msg; else rest.push(msg);
        }
        setErrors(fe);
        setErr(rest.length ? rest.join(" · ") : t("errors.fix"));
      } else {
        const c = errorCode(x);
        setErr(c && t.has(`errors.${c}`) ? t(`errors.${c}`) : errMsg(x));
      }
    } finally {
      setBusy(false);
    }
  };

  const fieldProps = (k: keyof typeof v) => {
    const miss = touched && required.includes(k) && !v[k].trim();
    return { error: !!errors[k as Field] || miss, helperText: errors[k as Field] ?? (miss ? t("required") : undefined) };
  };
  // Multiple departments: hint about the tenant's separator (the first is the primary)
  const sep = options?.departmentSeparator;
  const hint = (k: "jobTitle" | "department" | "location") => (k === "department" && sep ? t("departmentsHint", { sep }) : undefined);
  const free = (k: "jobTitle" | "department" | "location", label: string, opts: string[] = []) => (
    <Autocomplete freeSolo options={opts} value={v[k]} inputValue={v[k]} onInputChange={(_, val) => set(k, val)} fullWidth
      renderInput={(p) => <TextField {...p} label={label} required {...fieldProps(k)}
        {...(!fieldProps(k).helperText && hint(k) ? { helperText: hint(k) } : {})} slotProps={{ htmlInput: { ...p.inputProps, maxLength: 120, "data-testid": `profile-${k}` } }} />} />
  );

  return (
    <Stack component="form" spacing={2} onSubmit={submit} noValidate>
      {admin && (
        <TextField label={emailLabel ?? tp("email")} type="email" value={v.email} onChange={(e) => set("email", e.target.value)} {...fieldProps("email")}
          {...(!fieldProps("email").helperText && emailHint ? { helperText: emailHint } : {})} autoComplete="off"
          slotProps={{ htmlInput: { "data-testid": "profile-email" } }} />
      )}
      <Stack direction={{ xs: "column", sm: "row" }} spacing={2}>
        <TextField label={tp("givenName")} value={v.givenName} onChange={(e) => set("givenName", e.target.value)} required fullWidth autoComplete="given-name"
          {...fieldProps("givenName")} slotProps={{ htmlInput: { maxLength: 80, "data-testid": "profile-givenName" } }} />
        <TextField label={tp("surname")} value={v.surname} onChange={(e) => set("surname", e.target.value)} required fullWidth autoComplete="family-name"
          {...fieldProps("surname")} slotProps={{ htmlInput: { maxLength: 80, "data-testid": "profile-surname" } }} />
      </Stack>
      {!nameOnly && (<>
      {free("jobTitle", tp("jobTitle"), options?.jobTitles)}
      <Stack direction={{ xs: "column", sm: "row" }} spacing={2}>
        {free("department", tp("department"), options?.departments)}
        {free("location", tp("location"), options?.locations)}
      </Stack>
      <TextField label={t("hireDate", { company: tenantName })} type="date" value={v.hireDate} onChange={(e) => set("hireDate", e.target.value)}
        {...fieldProps("hireDate")} slotProps={{ inputLabel: { shrink: true }, htmlInput: { max: new Date().toISOString().slice(0, 10), "data-testid": "profile-hireDate" } }} />
      <Box>
        {admin
          ? <AdminUserPicker tenant={tenant} value={manager} onChange={setManager} label={`${tp("manager")} (${t("optional")})`} size="medium" testId="profile-manager"
            exclude={[]} error={!!errors.manager} helperText={errors.manager} />
          : <DirectoryPicker value={manager} onChange={setManager} label={`${tp("manager")} (${t("optional")})`} />}
        {!admin && errors.manager && <Typography variant="caption" color="error">{errors.manager}</Typography>}
      </Box>
      </>)}
      {extra?.({ email: v.email.trim() })}
      {touched && missing.length > 0 && <Alert severity="warning">{t("missing")}</Alert>}
      {err && <Alert severity="error" data-testid="profile-error">{err}</Alert>}
      <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end" }}>
        {extraActions}
        <Button type="submit" variant="contained" size="large" disabled={busy} data-testid="profile-save"
          startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}>{submitLabel}</Button>
      </Stack>
    </Stack>
  );
}
