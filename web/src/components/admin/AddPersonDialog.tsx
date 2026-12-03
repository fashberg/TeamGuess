"use client";
// Admin: add a person by hand (tenants without SSO) – profile fields, role and optional email invitation.
// Family tenants first ask "Neue Person" (name + gender + first relation → new family person linked to the login) or
// "Vorhandenes Familienmitglied" (pick a living person without a used login + email → the login is linked to it, no
// duplicate person); the invitation goes by mail or as a personal link to pass on.
import GuardedDialog from "@/components/GuardedDialog";
import { errorCode, useAdminTenantsQuery, useMeQuery } from "@/lib/api";
import { useMemo, useRef, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Box, Button, ButtonBase, Checkbox, DialogActions, DialogContent, DialogTitle, FormControlLabel, FormHelperText, IconButton, MenuItem, Radio,
  RadioGroup, Stack, TextField, Typography, useMediaQuery, useTheme,
} from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import PersonAddAlt1RoundedIcon from "@mui/icons-material/PersonAddAlt1Rounded";
import HowToRegRoundedIcon from "@mui/icons-material/HowToRegRounded";
import ProfileForm from "@/components/ProfileForm";
import { type InviteResult, type NewPersonInput, type ProfileData, useAdminCreateUserMutation } from "@/lib/manualApi";
import { apiKind, familyApi, useFamilyPersonsQuery } from "@/lib/familyApi";
import { GenderToggle, PersonPicker, RelationChips, SOFT_CODES, partnerFields, useFamilyError, type PickerDisabled } from "@/components/family/common";
import { useErrorMessage } from "@/lib/useSafe";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import type { AdminUser, FamilyGender, FamilyRelationUi, PlanLimits, PlanUsage, Role } from "@/lib/types";

const ROLES: Role[] = ["employee", "player", "moderator", "tenant_admin"];
const EMPTY: ProfileData = {
  email: "", givenName: "", surname: "", jobTitle: "", department: "", location: "", hireDate: null,
  managerId: null, managerName: null, managerEmail: null, photo: null, complete: false,
};
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

type InviteMode = "mail" | "link" | "none";
type Created = InviteResult & { user: AdminUser };

/** Roles whose plan seat is used up (players count moderators and admins too). */
function fullRoles(limits?: PlanLimits, usage?: PlanUsage): Set<Role> {
  const full = new Set<Role>();
  if (!limits || !usage) return full;
  const over = (max: number | null, used: number) => max !== null && used >= max;
  if (over(limits.players, usage.players)) ["player", "moderator", "tenant_admin"].forEach((r) => full.add(r as Role));
  if (over(limits.moderators, usage.moderators)) full.add("moderator");
  if (over(limits.admins, usage.admins)) full.add("tenant_admin");
  return full;
}

export default function AddPersonDialog({ tenant, isSuper, limits, usage, onClose }: {
  tenant?: string; isSuper: boolean; limits?: PlanLimits; usage?: PlanUsage; onClose: () => void;
}) {
  const t = useTranslations("addPerson");
  const tfam = useTranslations("addPerson.family");
  const tw = useTranslations("family.warnings");
  const { data: me } = useMeQuery();
  const { data: tenantList } = useAdminTenantsQuery(undefined, { skip: !tenant });
  const family = (tenant ? tenantList?.tenants.find((x) => x.id === tenant)?.edition : me?.tenant.edition) === "family";
  const ta = useTranslations("admin");
  const tc = useTranslations("common");
  const locale = useLocale();
  const theme = useTheme();
  const mobile = useMediaQuery(theme.breakpoints.down("sm"));
  const dispatch = useAppDispatch();
  const [create] = useAdminCreateUserMutation();
  const full = fullRoles(limits, usage);
  const [role, setRole] = useState<Role>(full.has("player") ? "employee" : "player");
  const [invite, setInvite] = useState(true);
  const [inviteMode, setInviteMode] = useState<InviteMode>("mail"); // family: mail, personal link or none
  // family: "new" person or "existing" family member (null = not chosen yet)
  const [mode, setMode] = useState<"new" | "existing" | null>(null);
  // Created, but the invitation failed (no SMTP …): show the sign-in link to share; link: personal invitation link
  const [result, setResult] = useState<(InviteResult & { name: string; email: string }) | null>(null);
  const objectsFull = !!limits && limits.objects !== null && !!usage && usage.objects >= limits.objects;
  const canPlay = role !== "employee";
  const [copied, setCopied] = useState(false);

  /** What to request for the invitation (company: checkbox; family: mail / link / none). */
  const inviteFlags = (email: string) => {
    const ok = !!email && canPlay;
    if (!family) return { invite: ok && invite, copyLink: false };
    return { invite: ok && inviteMode === "mail", copyLink: ok && inviteMode === "link" };
  };

  const finish = (r: Created, email: string, wantMail: boolean) => {
    const name = r.user.displayName;
    if (family) dispatch(familyApi.util.invalidateTags(["Family"])); // a new / newly linked family person
    if (r.link || (wantMail && !r.invited) || r.inviteError) { setResult({ ...r, name, email }); return; }
    dispatch(pushToast({ message: r.invited ? t("invited", { name, email }) : t("created", { name }), severity: "success" }));
    onClose();
  };

  const roleInvite = (email: string) => {
    const inviteOk = !!email && canPlay;
    return (
      <Stack spacing={1.5}>
        <TextField select label={t("role")} value={role} onChange={(e) => setRole(e.target.value as Role)}
          slotProps={{ htmlInput: { "data-testid": "add-person-role" } }}>
          {ROLES.map((r) => {
            const superOnly = r === "tenant_admin" && !isSuper;
            return (
              <MenuItem key={r} value={r} disabled={superOnly || full.has(r)} data-testid={`add-person-role-${r}`}>
                {ta(`roles.${r}`)}
                {(superOnly || full.has(r)) && (
                  <Typography component="span" variant="caption" color="text.secondary" sx={{ ml: 1 }}>
                    ({superOnly ? t("adminOnlySuper") : t("roleFull")})
                  </Typography>
                )}
              </MenuItem>
            );
          })}
        </TextField>
        {family ? (
          <Box>
            <Typography variant="caption" color="text.secondary" component="div">{tfam("inviteLabel")}</Typography>
            <RadioGroup value={inviteOk ? inviteMode : "none"} onChange={(e) => setInviteMode(e.target.value as InviteMode)} data-testid="add-person-invite-mode">
              <FormControlLabel value="mail" disabled={!inviteOk} control={<Radio size="small" />} label={tfam("inviteMail")} data-testid="add-person-invite-mail" />
              <FormControlLabel value="link" disabled={!inviteOk} control={<Radio size="small" />} label={tfam("inviteLink")} data-testid="add-person-invite-link" />
              <FormControlLabel value="none" disabled={!inviteOk} control={<Radio size="small" />} label={tfam("inviteNone")} data-testid="add-person-invite-none" />
            </RadioGroup>
            <FormHelperText sx={{ mt: 0 }}>{inviteOk ? t("inviteHint") : t("inviteDisabled")}</FormHelperText>
          </Box>
        ) : (
          <Box>
            <FormControlLabel disabled={!inviteOk}
              control={<Checkbox checked={inviteOk && invite} onChange={(e) => setInvite(e.target.checked)} slotProps={{ input: { "data-testid": "add-person-invite" } as object }} />}
              label={t("invite")} />
            <FormHelperText sx={{ mt: -0.5, ml: 4 }}>{inviteOk ? t("inviteHint") : t("inviteDisabled")}</FormHelperText>
          </Box>
        )}
      </Stack>
    );
  };

  const shareUrl = result?.link ?? result?.loginUrl;

  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm" fullScreen={mobile} data-testid="add-person-dialog">
      <DialogTitle sx={{ display: "flex", alignItems: "center" }}>
        <Box sx={{ flex: 1 }}>{t("title")}</Box>
        <IconButton onClick={onClose} aria-label={tc("close")}><CloseRoundedIcon /></IconButton>
      </DialogTitle>
      {result ? (
        <>
          <DialogContent>
            <Stack spacing={2} data-testid="add-person-result">
              {result.link ? (
                <Alert severity="success">{tfam("linkCreated", { name: result.name })}</Alert>
              ) : (
                <Alert severity="warning">
                  {t("notInvited", { name: result.name })} {t.has(result.inviteError ?? "") ? t(result.inviteError as "mail_failed")
                    : tfam.has(`errors.${result.inviteError}`) ? tfam(`errors.${result.inviteError}` as "errors.link_failed") : result.inviteError}
                </Alert>
              )}
              {shareUrl && (
                <>
                  {!result.link && <Typography variant="body2">{t("shareLink", { email: result.email })}</Typography>}
                  <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
                    <Typography variant="body2" sx={{ fontFamily: "monospace", overflowWrap: "anywhere", flex: 1 }} data-testid="add-person-link">{shareUrl}</Typography>
                    <IconButton aria-label={ta("copy")} onClick={() => { void navigator.clipboard?.writeText(shareUrl); setCopied(true); }}>
                      <ContentCopyRoundedIcon fontSize="small" />
                    </IconButton>
                  </Stack>
                  {result.link && <Typography variant="caption" color="text.secondary">{t("linkHint")}</Typography>}
                  {copied && <Typography variant="caption" color="success.main">{ta("copied")}</Typography>}
                </>
              )}
            </Stack>
          </DialogContent>
          <DialogActions sx={{ px: 3, pb: 2 }}><Button onClick={onClose} variant="contained">OK</Button></DialogActions>
        </>
      ) : family && mode === null ? (
        <>
          <DialogContent>
            <Stack spacing={1.5} sx={{ mt: 1 }} data-testid="add-person-mode">
              {objectsFull && <Alert severity="warning" data-testid="add-person-objects-full">{t("objectsFull", { max: limits?.objects ?? 0 })}</Alert>}
              <Typography variant="subtitle2">{tfam("modeQuestion")}</Typography>
              <ModeButton icon={<PersonAddAlt1RoundedIcon />} title={tfam("modeNew")} hint={tfam("modeNewHint")} onClick={() => setMode("new")} testId="add-person-mode-new" />
              <ModeButton icon={<HowToRegRoundedIcon />} title={tfam("modeExisting")} hint={tfam("modeExistingHint")} onClick={() => setMode("existing")} testId="add-person-mode-existing" />
            </Stack>
          </DialogContent>
          <DialogActions sx={{ px: 3, pb: 2 }}><Button onClick={onClose}>{ta("cancel")}</Button></DialogActions>
        </>
      ) : family && mode === "existing" ? (
        <ExistingMemberForm tenant={tenant} roleInvite={roleInvite} onBack={() => setMode(null)} onNew={() => setMode("new")}
          onSubmit={async (personId, email) => {
            const flags = inviteFlags(email);
            const r = await create({ tenant, body: { familyPersonId: personId, email, role, lang: locale, ...flags } }).unwrap();
            finish(r, email, flags.invite);
          }} />
      ) : (
        <DialogContent>
          <Stack spacing={2} sx={{ mt: 1 }}>
            {objectsFull && <Alert severity="warning" data-testid="add-person-objects-full">{t("objectsFull", { max: limits?.objects ?? 0 })}</Alert>}
            {family ? (
              <NewFamilyPersonForm tenant={tenant} roleInvite={roleInvite} onBack={() => setMode(null)}
                onSubmit={async (body, email) => {
                  const flags = inviteFlags(email);
                  const r = await create({ tenant, body: { ...body, role, lang: locale, ...flags } }).unwrap();
                  r.warnings?.forEach((w) => { if (tw.has(w)) dispatch(pushToast({ message: tw(w as never), severity: "warning" })); });
                  finish(r, email, flags.invite);
                }} />
            ) : (
              <ProfileForm profile={EMPTY} admin tenant={tenant} submitLabel={t("submit")} emailLabel={t("email")} emailHint={t("emailHint")}
                extraActions={<Button onClick={onClose}>{ta("cancel")}</Button>}
                extra={({ email }) => roleInvite(email)}
                onSubmit={async (body) => {
                  const email = body.email ?? "";
                  const flags = inviteFlags(email);
                  const r = await create({ tenant, body: { ...body, role, lang: locale, ...flags } }).unwrap();
                  finish(r, email, flags.invite);
                }} />
            )}
          </Stack>
        </DialogContent>
      )}
    </GuardedDialog>
  );
}

/** One of the two family choices (outlined box, theme radius). */
function ModeButton({ icon, title, hint, onClick, testId }: { icon: React.ReactNode; title: string; hint: string; onClick: () => void; testId: string }) {
  return (
    <ButtonBase onClick={onClick} data-testid={testId}
      sx={{ display: "flex", justifyContent: "flex-start", alignItems: "flex-start", gap: 1.5, p: 1.5, textAlign: "left", border: 1, borderColor: "divider",
        borderRadius: 1, "&:hover": { borderColor: "primary.main", bgcolor: "action.hover" } }}>
      <Box sx={{ color: "primary.main", display: "flex", pt: 0.25 }}>{icon}</Box>
      <Box>
        <Typography sx={{ fontWeight: 700 }}>{title}</Typography>
        <Typography variant="body2" color="text.secondary">{hint}</Typography>
      </Box>
    </ButtonBase>
  );
}

/** Error text of a failed create call: family codes, then the profile field codes, then the generic message. */
function useCreateError() {
  const tfam = useTranslations("addPerson.family");
  const tpe = useTranslations("profileEdit.errors");
  const generic = useErrorMessage();
  return (e: unknown) => {
    const c = errorCode(e);
    const fields = (e as { data?: { fields?: string[] } })?.data?.fields ?? [];
    const text = (code: string) => tfam.has(`errors.${code}`) ? tfam(`errors.${code}` as "errors.link_failed") : tpe.has(code) ? tpe(code as "fix") : null;
    const parts = fields.map(text).filter(Boolean);
    if (parts.length) return parts.join(" ");
    return (c && text(c)) || generic(e);
  };
}

/** "Vorhandenes Familienmitglied": pick a living person without a used login, enter the address. */
function ExistingMemberForm({ tenant, roleInvite, onBack, onNew, onSubmit }: {
  tenant?: string; roleInvite: (email: string) => React.ReactNode; onBack: () => void; onNew: () => void;
  onSubmit: (personId: string, email: string) => Promise<void>;
}) {
  const t = useTranslations("addPerson");
  const tfam = useTranslations("addPerson.family");
  const tc = useTranslations("common");
  const { data } = useFamilyPersonsQuery({ tenant, admin: true });
  const [person, setPerson] = useState<string | null>(null);
  const [email, setEmail] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const errText = useCreateError();
  // shown but not selectable: deceased, excluded, with a login that was used already (older backends: any login)
  const disabled = useMemo(() => {
    const out: Record<string, PickerDisabled> = {};
    for (const p of data?.persons ?? []) {
      if (p.kind !== "person") continue;
      if (p.deceased) out[p.id] = { text: tfam("deceased") };
      else if (p.excluded) out[p.id] = { text: tfam("excluded") };
      else if (p.hasLogin && (p.loginUsed ?? true)) out[p.id] = { text: tfam("hasLogin") };
    }
    return out;
  }, [data, tfam]);
  const mail = email.trim();
  const valid = !!person && EMAIL_RE.test(mail);

  const submit = async () => {
    if (!person) return;
    setErr(null);
    setBusy(true);
    try {
      await onSubmit(person, mail);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }} data-testid="add-person-existing">
          <Box>
            <PersonPicker label={tfam("pickPerson")} value={person} kind="person" tenant={tenant} admin disabled={disabled} testId="add-person-pick" autoFocus
              onChange={(id) => setPerson(id)} />
            <Stack direction="row" spacing={1} sx={{ alignItems: "center", mt: 0.5, flexWrap: "wrap" }}>
              <Typography variant="caption" color="text.secondary">{tfam("pickHint")} {tfam("notFound")}</Typography>
              <Button size="small" onClick={onNew} data-testid="add-person-create-new">{tfam("createNew")}</Button>
            </Stack>
          </Box>
          <TextField type="email" label={tfam("email")} value={email} onChange={(e) => setEmail(e.target.value)} required autoComplete="off"
            helperText={tfam("emailHint")} slotProps={{ htmlInput: { maxLength: 254, inputMode: "email", "data-testid": "add-person-email" } }} />
          {roleInvite(mail)}
          {err && <Alert severity="error" data-testid="add-person-error">{err}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 2 }}>
        <Button onClick={onBack}>{tc("back")}</Button>
        <Box sx={{ flex: 1 }} />
        <Button variant="contained" disabled={!valid || busy} onClick={submit} data-testid="add-person-submit">{t("submit")}</Button>
      </DialogActions>
    </>
  );
}

/** "Neue Person": name + email (ProfileForm), gender and the first relation of the new family person. */
function NewFamilyPersonForm({ tenant, roleInvite, onBack, onSubmit }: {
  tenant?: string; roleInvite: (email: string) => React.ReactNode; onBack: () => void;
  onSubmit: (body: NewPersonInputFamily, email: string) => Promise<void>;
}) {
  const t = useTranslations("addPerson");
  const tfam = useTranslations("addPerson.family");
  const tf = useTranslations("family");
  const tc = useTranslations("common");
  const famErr = useFamilyError();
  const [gender, setGender] = useState<FamilyGender>("x");
  const [rel, setRel] = useState<FamilyRelationUi | null>(null);
  const [other, setOther] = useState<string | null>(null);
  const [relErr, setRelErr] = useState<string | null>(null);
  const [soft, setSoft] = useState(false);
  const force = useRef(false);
  const submitBtn = useRef<HTMLButtonElement | null>(null);

  return (
    <ProfileForm profile={EMPTY} admin tenant={tenant} nameOnly submitLabel={t("submit")} emailLabel={t("email")} emailHint={t("emailHint")}
      extraActions={<Button onClick={onBack}>{tc("back")}</Button>}
      extra={({ email }) => (
        <Stack spacing={2}>
          <GenderToggle value={gender} onChange={setGender} />
          <Box>
            <Typography variant="subtitle2" sx={{ mb: 1 }}>{tfam("relationTitle", { name: tfam("newPerson") })}</Typography>
            <RelationChips value={rel} onChange={(k) => { setRel(k); setRelErr(null); setSoft(false); }} gender={gender} deselectable />
          </Box>
          {rel && (
            <PersonPicker label={tf("addPerson.ofWhom")} value={other} kind="person" tenant={tenant} admin testId="add-person-rel-other"
              relation={{ kind: rel, subject: "new", gender }} allowSoft onChange={(id) => { setOther(id); setRelErr(null); setSoft(false); }} />
          )}
          <Typography variant="caption" color="text.secondary">{tfam("relationHint")}</Typography>
          {relErr && (
            <Alert severity="error" data-testid="add-person-rel-error"
              action={soft ? <Button color="inherit" size="small" data-testid="add-person-force"
                onClick={() => { force.current = true; submitBtn.current?.form?.requestSubmit(); }}>{tf("forceSave")}</Button> : undefined}>
              {relErr}
            </Alert>
          )}
          {roleInvite(email)}
          <button ref={submitBtn} type="submit" hidden aria-hidden tabIndex={-1} />
        </Stack>
      )}
      onSubmit={async (body) => {
        const email = body.email ?? "";
        const useForce = force.current;
        force.current = false;
        setRelErr(null);
        setSoft(false);
        try {
          await onSubmit({
            ...body, familyGender: gender,
            ...(rel && other ? { familyRelation: { kind: apiKind(rel), otherId: other, ...partnerFields(rel), ...(useForce ? { force: true } : {}) } } : {}),
          }, email);
        } catch (e) {
          const c = errorCode(e);
          // relation / family errors are shown next to the relation; profile errors go back to the form
          if (c && tfam.has(`errors.${c}`)) {
            setRelErr(tfam(`errors.${c}` as "errors.link_failed"));
            return;
          }
          if (c && c !== "invalid_profile" && c !== "email_exists" && c !== "email_deleted" && c !== "plan_limit" && tf.has(`errors.${c}`)) {
            setRelErr(famErr(e));
            setSoft(SOFT_CODES.includes(c));
            return;
          }
          throw e;
        }
      }} />
  );
}

type NewPersonInputFamily = Omit<NewPersonInput, "role" | "lang" | "invite">;
