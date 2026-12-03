"use client";
import GuardedDialog from "@/components/GuardedDialog";
import { useRef, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardActions, CardContent, Chip, DialogActions, DialogContent, DialogTitle, MenuItem, Slider, Stack, TextField, Typography } from "@mui/material";
import SyncRoundedIcon from "@mui/icons-material/SyncRounded";
import { errorCode, useAdminInvitationsQuery, useAdminInviteMutation, useAdminSaveTenantMutation, useAdminSyncTenantMutation, useAdminTenantsQuery } from "@/lib/api";
import PersonAddRoundedIcon from "@mui/icons-material/PersonAddRounded";
import VpnKeyRoundedIcon from "@mui/icons-material/VpnKeyRounded";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import PrivacySettings, { type PrivacySettingsHandle } from "@/components/admin/PrivacySettings";
import LimitFields, { fromLimitForm, limitFormValid, toLimitForm, type LimitForm } from "@/components/admin/LimitFields";
import { slugify, validSlug } from "@/lib/slug";
import ContentCopyRoundedIcon from "@mui/icons-material/ContentCopyRounded";
import { FormControlLabel, IconButton, Switch, Tooltip } from "@mui/material";
import { useErrorMessage, useSafe } from "@/lib/useSafe";
import type { FaceMatchSetting, QuestionLanguages, Tenant, TenantStatus } from "@/lib/types";
import FaceMatchField from "@/components/admin/FaceMatchField";
import { FAMILY_RADIUS_MIN, FamilyRadiusSlider } from "@/components/family/FamilyRadius";
import LinkRoundedIcon from "@mui/icons-material/LinkRounded";
import TenantSkinFields from "@/components/admin/TenantSkinFields";
import type { Skin } from "@/theme";
import TenantInviteLinkDialog from "@/components/admin/TenantInviteLinkDialog";
import LobbyLinkDialog from "@/components/admin/LobbyLinkDialog";
import TvRoundedIcon from "@mui/icons-material/TvRounded";
import { DemoTenantActions, DemoTenantInfo } from "@/components/admin/DemoTenantTools";
import { TenantTransferActions } from "@/components/admin/TenantTransferTools";
import { PlanChip, PlanUsageGrid, usePlanSummary } from "@/components/admin/PlanInfo";
import type { Edition, PlanId } from "@/lib/types";
import { Radio } from "@mui/material";
import BusinessRoundedIcon from "@mui/icons-material/BusinessRounded";
import FamilyRestroomRoundedIcon from "@mui/icons-material/FamilyRestroomRounded";
import OpenInNewRoundedIcon from "@mui/icons-material/OpenInNewRounded";
import { Link as MuiLink } from "@mui/material";
import { useEnterTenant } from "@/components/admin/useEnterTenant";
import SearchRoundedIcon from "@mui/icons-material/SearchRounded";

/** Quick search: every word must appear in name, slug, email domains, status, plan or edition (case-insensitive). */
function tenantMatches(x: Tenant, query: string): boolean {
  const hay = [x.name, x.slug, ...(x.emailDomains ?? []), x.status, x.plan ?? "", x.edition ?? "company"].join(" ").toLowerCase();
  return query.toLowerCase().split(/\s+/).filter(Boolean).every((w) => hay.includes(w));
}

const STATUSES: TenantStatus[] = ["active", "invite", "beta", "inactive"];
/** Family tenants have no email domains → no "active (everyone with a matching domain)" status. */
const FAMILY_STATUSES: TenantStatus[] = ["invite", "beta", "inactive"];
export const statusColor = (s?: string) => (s === "active" ? "success" : s === "invite" || s === "beta" ? "warning" : "default") as "success" | "warning" | "default";

interface Form {
  id?: string; name: string; slug: string; entraTenantId: string; emailDomains: string; graphClientId: string; graphClientSecret: string;
  profileEditUrl: string; timezone: string; personalizedShare: number; status: TenantStatus; hasGraphSecret?: boolean; skin: Skin; allowedSkins: Skin[];
  authMode: "entra" | "manual"; allowNewUsers: boolean; shortcodes: boolean; departmentSeparator: DeptSeparator;
  limit: LimitForm; // question limit (platform default / off / per day / per Y hours)
  learnTrainer: boolean; // on by default
  learnTrainerSaved: boolean; // saved state – only disabling that deletes data (confirmation)
  questionLanguages: QuestionLanguages; // both (default) | de | en – single language: no AI translation
  faceMatch: FaceMatchSetting; // Gesichts-Match: "" = platform default | off | local
  demo: boolean; // demo tenant (super admin only)
  plan: PlanId; // super admin only; new tenants default to free
  aiMonthlyOverride: string; // "" = plan default (super admin only)
  edition: Edition | ""; // chosen once on create ("" = not chosen yet), immutable afterwards
  familyVisibility: { enabled: boolean; default: number; max: number; confirmClaims: boolean }; // family tenants only
}

/** Defaults when a family tenant turns the visibility filter on (backend store.FamilyRadiusDefault/Max). */
const FAMILY_RADIUS_DEFAULT = 6, FAMILY_RADIUS_MAX = 10;

// Separator for multiple departments ("" = off; "off" in the select because MUI renders "" as empty)
type DeptSeparator = "" | ";" | "/" | "-" | "|";
const DEPT_SEPARATORS: DeptSeparator[] = ["", ";", "/", "-", "|"];
const QUESTION_LANGUAGES: QuestionLanguages[] = ["both", "de", "en"];

const toForm = (x?: Tenant): Form => ({
  id: x?.id, name: x?.name ?? "", slug: x?.slug ?? "", entraTenantId: x?.entraTenantId ?? "", emailDomains: (x?.emailDomains ?? []).join(", "),
  graphClientId: x?.graphClientId ?? "", graphClientSecret: "", profileEditUrl: x?.settings.profileEditUrl ?? "",
  timezone: x?.settings.timezone ?? "Europe/Berlin", skin: x?.settings.skin ?? "default", allowedSkins: x?.settings.allowedSkins ?? [], personalizedShare: x?.settings.personalizedShare || 0.7, status: x?.status ?? "active",
  hasGraphSecret: x?.hasGraphSecret, authMode: x?.settings.authMode ?? "entra", allowNewUsers: !!x?.settings.allowNewUsers,
  shortcodes: !!x?.settings.shortcodes, departmentSeparator: x?.settings.departmentSeparator ?? "",
  limit: toLimitForm(x?.settings.dailyQuestionLimit, x?.settings.dailyLimitHours, true),
  learnTrainer: x?.settings.learnTrainer !== false,
  learnTrainerSaved: !!x?.id && x.settings.learnTrainer !== false,
  questionLanguages: x?.settings.questionLanguages || "both",
  faceMatch: x?.settings.faceMatch ?? "",
  demo: !!x?.settings.demo,
  plan: x?.plan ?? "free",
  aiMonthlyOverride: x?.aiMonthlyOverride != null ? String(x.aiMonthlyOverride) : "",
  edition: x ? x.edition ?? "company" : "",
  familyVisibility: {
    enabled: !!x?.settings.familyVisibility?.enabled,
    default: Math.max(FAMILY_RADIUS_MIN, x?.settings.familyVisibility?.default || FAMILY_RADIUS_DEFAULT),
    max: Math.max(FAMILY_RADIUS_MIN, x?.settings.familyVisibility?.max || FAMILY_RADIUS_MAX),
    confirmClaims: !!x?.settings.familyVisibility?.confirmClaims, // off by default
  },
});

function InviteDialog({ tenant, onClose }: { tenant: Tenant; onClose: () => void }) {
  const t = useTranslations("admin");
  const tc = useTranslations("common");
  const locale = useLocale();
  const [email, setEmail] = useState("");
  const [name, setName] = useState("");
  const [link, setLink] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [invite, state] = useAdminInviteMutation();
  const { data } = useAdminInvitationsQuery(tenant.id);
  return (
    <GuardedDialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>{t("inviteAdmin")} – {tenant.name}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          <TextField label="E-Mail" type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
          <TextField label={t("displayName")} value={name} onChange={(e) => setName(e.target.value)} />
          {err && <Alert severity="error">{err}</Alert>}
          {link && (
            <Alert severity="success">
              {t("inviteLink")}
              <Typography sx={{ fontFamily: "monospace", fontSize: 12, wordBreak: "break-all", mt: 1 }} data-testid="invite-link">{link}</Typography>
              <Button size="small" sx={{ mt: 1 }} onClick={() => navigator.clipboard.writeText(link)}>{t("copy")}</Button>
            </Alert>
          )}
          {data && data.invitations.length > 0 && (
            <>
              <Typography variant="subtitle2">{t("invitations")}</Typography>
              {data.invitations.map((i) => (
                <Typography key={i.id} variant="body2" color="text.secondary">
                  {i.displayName} · {i.email} · {i.acceptedAt ? t("accepted") : t("open")} · {new Date(i.createdAt).toLocaleDateString(locale)}
                </Typography>
              ))}
            </>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{tc("close")}</Button>
        <Button variant="contained" disabled={!email.includes("@") || state.isLoading} onClick={async () => {
          setErr(null);
          try {
            setLink((await invite({ tenantId: tenant.id, email, displayName: name }).unwrap()).link);
          } catch (e) {
            setErr(errorCode(e) ?? "error");
          }
        }}>{t("inviteAdmin")}</Button>
      </DialogActions>
    </GuardedDialog>
  );
}

/** platform: platform console (admin host, subdomain mode) – "Open ↗" enters the tenant on its own host.
 *  onlyTenantId: inside a tenant host only that tenant's card (no tenant creation there). */
export default function Tenants({ isSuper, onOpenSso, platform, onlyTenantId }: {
  isSuper: boolean; onOpenSso?: (tenantId: string) => void; platform?: boolean; onlyTenantId?: string;
}) {
  const t = useTranslations("admin");
  const tc = useTranslations("common");
  const tl = useTranslations("lobbyLink");
  const locale = useLocale();
  const { data } = useAdminTenantsQuery();
  const [save, saveState] = useAdminSaveTenantMutation();
  const [sync] = useAdminSyncTenantMutation();
  const [form, setForm] = useState<Form | null>(null);
  const planSummary = usePlanSummary();
  const planDefs = data?.plans ?? [];
  const formPlan = planDefs.find((p) => p.id === form?.plan);
  const overrideValid = !form || form.aiMonthlyOverride.trim() === "" || /^\d{1,7}$/.test(form.aiMonthlyOverride.trim());
  const [msg, setMsg] = useState<string | null>(null);
  const enterTenant = useEnterTenant();
  const [entering, setEntering] = useState<string | null>(null);
  const [inviteFor, setInviteFor] = useState<Tenant | null>(null);
  const [inviteLinkFor, setInviteLinkFor] = useState<Tenant | null>(null);
  const [lobbyLinkFor, setLobbyLinkFor] = useState<Tenant | null>(null);
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  // Login URL from the API (subdomain mode: https://<slug>.<base>/login); fallback for older backends
  const loginUrl = (x: Tenant) => x.loginUrl ?? `${origin}/login/${x.slug}`;
  const safe = useSafe();
  const errMsg = useErrorMessage();
  const [err, setErr] = useState<string | null>(null);
  const [trainerOff, setTrainerOff] = useState(false); // confirmation: disabling deletes all learning trainer data
  const [query, setQuery] = useState(""); // quick search over name, slug, domains, status, plan, edition

  const privacyRef = useRef<PrivacySettingsHandle>(null); // tenant privacy text is saved with the tenant settings
  const submit = async () => {
    if (!form) return;
    setErr(null);
    if (domainsRequired && !form.emailDomains.trim()) { setErr(t("emailDomainsRequired")); return; }
    if (!form.id && form.slug.trim() && !validSlug(form.slug.trim().toLowerCase())) { setErr(t("slugInvalid")); return; }
    if (!form.id && !form.edition) { setErr(t("edition.required")); return; }
    try {
      await save({ id: form.id, body: {
        name: form.name, slug: form.id ? form.slug : form.slug.trim().toLowerCase(), entraTenantId: form.entraTenantId, graphClientId: form.graphClientId,
        emailDomains: isFamily ? [] : form.emailDomains.split(",").map((d) => d.trim()).filter(Boolean),
        status: isFamily && form.status === "active" ? "invite" : form.status,
        ...(!form.id ? { edition: form.edition } : {}),
        ...(isSuper ? { plan: form.plan, aiMonthlyOverride: form.aiMonthlyOverride.trim() === "" ? null : Number(form.aiMonthlyOverride) } : {}),
        settings: {
          profileEditUrl: form.profileEditUrl || undefined, timezone: form.timezone, personalizedShare: form.personalizedShare, skin: form.skin,
          allowedSkins: form.allowedSkins,
          shortcodes: form.shortcodes, departmentSeparator: form.departmentSeparator,
          ...fromLimitForm(form.limit),
          learnTrainer: form.learnTrainer,
          questionLanguages: form.questionLanguages,
          faceMatch: form.faceMatch,
          ...(isFamily ? { familyVisibility: form.familyVisibility } : {}),
          ...(form.authMode === "manual" || isFamily ? { allowNewUsers: form.allowNewUsers } : {}),
          ...(isSuper ? { authMode: isFamily ? "manual" : form.authMode, demo: form.demo } : {}),
        },
      } }).unwrap();
      await privacyRef.current?.save(); // one save button: the tenant's privacy text (only if changed)
      setForm(null);
      setMsg(tc("saved"));
    } catch (e) {
      setErr(errMsg(e));
    }
  };

  const isFamily = form?.edition === "family";
  const domainsRequired = !isFamily && form?.authMode === "manual" && form.allowNewUsers;
  const f = (k: keyof Form) => ({
    value: form?.[k] ?? "", onChange: (e: React.ChangeEvent<HTMLInputElement>) => setForm((x) => x && { ...x, [k]: e.target.value }),
  });

  // Tenant settings inline in the card (full width) instead of a dialog; new tenants get a card at the top
  const editor = form && (
    <Box data-testid="tenant-editor" sx={{ borderTop: 1, borderColor: "divider", px: 2, py: 2 }}>
      <Stack spacing={2}>
        <TextField label={t("name")} {...f("name")} disabled={!isSuper} required data-testid="tenant-name" />
        {/* Slug: chosen once on create (super admins), read-only afterwards for everyone */}
        {form?.id ? (
          <TextField label={t("slug")} value={form.slug} disabled data-testid="tenant-slug" helperText={t("slugImmutable")} />
        ) : (
          <TextField label={t("slug")} {...f("slug")} data-testid="tenant-slug" placeholder={form?.name.trim() ? slugify(form.name) : undefined}
            error={!!form?.slug.trim() && !validSlug(form.slug.trim().toLowerCase())}
            helperText={form?.slug.trim() ? t("slugCreateHint") : form?.name.trim() ? t("slugPreview", { slug: slugify(form.name) }) : t("slugCreateHint")} />
        )}
        {/* Edition: chosen actively on create (no preselection), immutable afterwards */}
        {form?.id ? (
          <Alert severity="info" icon={form.edition === "family" ? <FamilyRestroomRoundedIcon /> : <BusinessRoundedIcon />} data-testid="tenant-edition-readonly">
            {t("edition.label")}: <strong>{t(`plan.editions.${form.edition || "company"}`)}</strong> · {t("edition.immutable")}
          </Alert>
        ) : (
          <Box data-testid="tenant-edition">
            <Typography variant="subtitle2">{t("edition.label")} *</Typography>
            <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr" }, gap: 1, mt: 0.5 }}>
              {(["company", "family"] as Edition[]).map((ed) => (
                <Card key={ed} variant="outlined" data-testid={`tenant-edition-${ed}`} onClick={() => setForm((x) => x && { ...x, edition: ed,
                    ...(ed === "family" ? { authMode: "manual", status: x.status === "active" ? "invite" : x.status, shortcodes: false, departmentSeparator: "" } : {}) })}
                  sx={{ cursor: "pointer", p: 1.5, display: "flex", gap: 1, alignItems: "flex-start",
                    borderColor: form?.edition === ed ? "primary.main" : "divider", borderWidth: form?.edition === ed ? 2 : 1 }}>
                  <Radio checked={form?.edition === ed} size="small" sx={{ p: 0.25 }} inputProps={{ "aria-label": t(`plan.editions.${ed}`) }} />
                  <Box>
                    <Typography sx={{ fontWeight: 700 }}>{t(`plan.editions.${ed}`)}</Typography>
                    <Typography variant="caption" color="text.secondary">{t(`edition.hint.${ed}`)}</Typography>
                  </Box>
                </Card>
              ))}
            </Box>
            {!form?.edition && <Typography variant="caption" color="text.secondary">{t("edition.chooseHint")}</Typography>}
          </Box>
        )}
        {!isFamily && <TextField label={t("emailDomains")} {...f("emailDomains")} disabled={!isSuper} required={domainsRequired} data-testid="tenant-domains"
          error={domainsRequired && !form?.emailDomains.trim()}
          helperText={domainsRequired ? t("emailDomainsManualHint") : t("emailDomainsHint")} />}
        {/* Plan: super admins pick plan + optional monthly AI override; tenant admins see it read-only */}
        {isSuper ? (<>
          <TextField select label={t("plan.label")} value={form?.plan ?? "free"} data-testid="tenant-plan"
            onChange={(e) => setForm((x) => x && { ...x, plan: e.target.value as PlanId })}
            helperText={formPlan ? planSummary(formPlan.limits) : undefined}
            slotProps={{ select: { renderValue: (v) => t(`plan.names.${v as PlanId}`) } }}>
            {planDefs.map((p) => (
              <MenuItem key={p.id} value={p.id} sx={{ display: "block", whiteSpace: "normal" }} data-testid={`tenant-plan-option-${p.id}`}>
                <Typography>{t(`plan.names.${p.id}`)}</Typography>
                <Typography variant="caption" color="text.secondary">{planSummary(p.limits)}</Typography>
              </MenuItem>
            ))}
          </TextField>
          <TextField label={t("plan.aiOverride")} value={form?.aiMonthlyOverride ?? ""} data-testid="tenant-ai-override"
            onChange={(e) => setForm((x) => x && { ...x, aiMonthlyOverride: e.target.value })} error={!overrideValid}
            slotProps={{ htmlInput: { inputMode: "numeric" } }}
            placeholder={formPlan ? String(formPlan.limits.aiMonthly) : undefined}
            helperText={t("plan.aiOverrideHint", { def: formPlan?.limits.aiMonthly ?? "—" })} />
        </>) : form?.id && (() => {
          const cur = data?.tenants.find((x) => x.id === form.id);
          return cur?.limits ? (
            <Alert severity="info" icon={false} data-testid="tenant-plan-readonly">
              <Typography variant="body2" sx={{ fontWeight: 600 }}>{t("plan.label")}: {cur.plan ? t(`plan.names.${cur.plan}`) : "—"}</Typography>
              <Typography variant="body2">{planSummary(cur.limits)}</Typography>
              <Typography variant="caption" color="text.secondary">{t("plan.onlySuper")}</Typography>
            </Alert>
          ) : null;
        })()}
        {/* Profile edit link only with SSO (empty = Microsoft profile); without SSO people edit their profile in TeamGuess */}
        {form?.authMode !== "manual" && !isFamily && <TextField label={t("profileUrl")} {...f("profileEditUrl")} helperText={t("profileUrlHint")} />}
        <TextField label={t("timezone")} {...f("timezone")} />
        {form && <TenantSkinFields value={{ skin: form.skin, allowedSkins: form.allowedSkins }} isSuper={isSuper}
          saved={data?.tenants.find((x) => x.id === form.id)?.settings} tenantId={form.id}
          brand={data?.tenants.find((x) => x.id === form.id)?.brand ?? null}
          onChange={(v) => setForm((x) => x && { ...x, ...v })} />}
        <Typography variant="body2">{t("personalizedShare")}: {Math.round((form?.personalizedShare ?? 0.7) * 100)} %</Typography>
        <Slider min={0.1} max={1} step={0.05} value={form?.personalizedShare ?? 0.7}
          onChange={(_, v) => setForm((x) => x && { ...x, personalizedShare: v as number })} />
        {form && <LimitFields value={form.limit} allowDefault testId="tenant-daily-limit"
          onChange={(v) => setForm((x) => x && { ...x, limit: v })} />}
        <TextField select label={t("status")} value={form?.status ?? "active"} disabled={!isSuper} data-testid="tenant-status"
          onChange={(e) => setForm((x) => x && { ...x, status: e.target.value as TenantStatus })}
          helperText={<>{form && t(`tenantStatusHint.${form.status}`)}{!isSuper && <><br />{t("statusOnlySuper")}</>}</>}
          slotProps={{ select: { renderValue: (v) => t(`tenantStatus.${v as TenantStatus}`) } }}>
          {(isFamily ? FAMILY_STATUSES : STATUSES).map((st) => (
            <MenuItem key={st} value={st} sx={{ display: "block", whiteSpace: "normal" }} data-testid={`tenant-status-option-${st}`}>
              <Typography>{t(`tenantStatus.${st}`)}</Typography>
              <Typography variant="caption" color="text.secondary">{t(`tenantStatusHint.${st}`)}</Typography>
            </MenuItem>
          ))}
        </TextField>
        {isFamily ? <Alert severity="info" icon={false} data-testid="tenant-authmode-family">{t("authMode")}: {t("authModes.manual")} · {t("edition.manualOnly")}</Alert> : (
        <TextField select label={t("authMode")} value={form?.authMode ?? "entra"} disabled={!isSuper} data-testid="tenant-authmode"
          onChange={(e) => setForm((x) => x && { ...x, authMode: e.target.value as Form["authMode"] })}
          helperText={<>{form && t(`authModeHint.${form.authMode}`)}{!isSuper && <><br />{t("authModeOnlySuper")}</>}</>}>
          <MenuItem value="entra">{t("authModes.entra")}</MenuItem>
          <MenuItem value="manual">{t("authModes.manual")}</MenuItem>
        </TextField>)}
        <FormControlLabel data-testid="tenant-demo" disabled={!isSuper}
          control={<Switch checked={form?.demo ?? false} onChange={(e) => setForm((x) => x && { ...x, demo: e.target.checked })} />}
          label={<><Typography>{t("demoTenant")}</Typography>
            <Typography variant="caption" color="text.secondary" component="div">
              {t("demoTenantHint")}{!isSuper && <><br />{t("demoOnlySuper")}</>}
            </Typography></>} />
        {form?.authMode === "manual" && !isFamily && <FormControlLabel data-testid="tenant-allow-new"
          control={<Switch checked={form?.allowNewUsers ?? false} onChange={(e) => setForm((x) => x && { ...x, allowNewUsers: e.target.checked })} />}
          label={<><Typography>{t("allowNewUsers")}</Typography>
            <Typography variant="caption" color="text.secondary" component="div">
              {t("allowNewUsersHint")}
            </Typography></>} />}
        {!isFamily && <FormControlLabel data-testid="tenant-shortcodes"
          control={<Switch checked={form?.shortcodes ?? false} onChange={(e) => setForm((x) => x && { ...x, shortcodes: e.target.checked })} />}
          label={<><Typography>{t("shortcodes")}</Typography>
            <Typography variant="caption" color="text.secondary" component="div">{t("shortcodesHint")}</Typography></>} />}
        <FormControlLabel data-testid="tenant-learn-trainer"
          control={<Switch checked={form?.learnTrainer ?? true}
            onChange={(e) => (e.target.checked || !form?.learnTrainerSaved ? setForm((x) => x && { ...x, learnTrainer: e.target.checked }) : setTrainerOff(true))} />}
          label={<><Typography>{t("learnTrainer")}</Typography>
            <Typography variant="caption" color="text.secondary" component="div">{t("learnTrainerHint")}</Typography></>} />
        <GuardedDialog open={trainerOff} onClose={() => setTrainerOff(false)}>
          <DialogTitle>{t("learnTrainerOffTitle")}</DialogTitle>
          <DialogContent><Typography>{t("learnTrainerOffText")}</Typography></DialogContent>
          <DialogActions>
            <Button onClick={() => setTrainerOff(false)}>{tc("cancel")}</Button>
            <Button color="error" variant="contained" data-testid="tenant-learn-trainer-confirm"
              onClick={() => { setTrainerOff(false); setForm((x) => x && { ...x, learnTrainer: false }); }}>{t("learnTrainerOffConfirm")}</Button>
          </DialogActions>
        </GuardedDialog>
        <TextField select label={t("questionLanguages")} value={form?.questionLanguages ?? "both"} data-testid="tenant-question-languages"
          onChange={(e) => setForm((x) => x && { ...x, questionLanguages: e.target.value as QuestionLanguages })}
          helperText={t(`questionLanguagesHint.${form?.questionLanguages ?? "both"}`)}>
          {QUESTION_LANGUAGES.map((l) => (
            <MenuItem key={l} value={l} data-testid={`tenant-question-languages-${l}`}>{t(`questionLanguagesOption.${l}`)}</MenuItem>
          ))}
        </TextField>
        {/* Family visibility filter (docs/multifamily.md): everybody (admins too) sees only relatives within their range */}
        {isFamily && form && (
          <Box data-testid="tenant-family-visibility">
            <FormControlLabel
              control={<Switch checked={form.familyVisibility.enabled} data-testid="tenant-family-visibility-switch"
                onChange={(e) => setForm((x) => x && { ...x, familyVisibility: { ...x.familyVisibility, enabled: e.target.checked } })} />}
              label={<><Typography>{t("familyVisibility.title")}</Typography>
                <Typography variant="caption" color="text.secondary" component="div">{t("familyVisibility.hint")}</Typography></>} />
            {form.familyVisibility.enabled && (
              <Stack spacing={2} sx={{ mt: 1, pl: { xs: 0, sm: 6 } }}>
                <FamilyRadiusSlider label={t("familyVisibility.default")} value={form.familyVisibility.default} max={form.familyVisibility.max}
                  testId="tenant-family-radius-default"
                  onChange={(v) => setForm((x) => x && { ...x, familyVisibility: { ...x.familyVisibility, default: v } })} />
                <FamilyRadiusSlider label={t("familyVisibility.max")} value={form.familyVisibility.max} max={10}
                  testId="tenant-family-radius-max"
                  onChange={(v) => setForm((x) => x && { ...x, familyVisibility: { ...x.familyVisibility, max: v,
                    default: Math.min(x.familyVisibility.default, v) } })} />
                <Typography variant="caption" color="text.secondary">{t("familyVisibility.maxHint")}</Typography>
                <FormControlLabel data-testid="tenant-family-confirm-claims"
                  control={<Switch checked={form.familyVisibility.confirmClaims}
                    onChange={(e) => setForm((x) => x && { ...x, familyVisibility: { ...x.familyVisibility, confirmClaims: e.target.checked } })} />}
                  label={<><Typography>{t("familyVisibility.confirmClaims")}</Typography>
                    <Typography variant="caption" color="text.secondary" component="div">{t("familyVisibility.confirmClaimsHint")}</Typography></>} />
              </Stack>
            )}
          </Box>
        )}
        {form && <FaceMatchField tenantId={form.id} value={form.faceMatch} onChange={(v) => setForm((x) => x && { ...x, faceMatch: v })} />}
        {!isFamily && <TextField select label={t("departmentSeparator")} value={form?.departmentSeparator || "off"} data-testid="tenant-dept-separator"
          onChange={(e) => setForm((x) => x && { ...x, departmentSeparator: (e.target.value === "off" ? "" : e.target.value) as DeptSeparator })}
          helperText={t("departmentSeparatorHint")}>
          {DEPT_SEPARATORS.map((sep) => (
            <MenuItem key={sep || "off"} value={sep || "off"}>
              {sep ? <Typography component="span" sx={{ fontFamily: "monospace", fontWeight: 700 }}>{sep}</Typography> : t("departmentSeparatorOff")}
            </MenuItem>
          ))}
        </TextField>}
        {err && <Alert severity="error">{err}</Alert>}
        {/* Tenant's privacy notice (own save button; empty = global default) */}
        {form?.id && <PrivacySettings tenant={form.id} embeddedRef={privacyRef} />}
      </Stack>
      <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end", mt: 2 }}>
        <Button onClick={() => setForm(null)}>{tc("cancel")}</Button>
        <Button variant="contained" onClick={submit} data-testid="tenant-save"
          disabled={saveState.isLoading || (!!form && !limitFormValid(form.limit)) || !overrideValid}>{tc("save")}</Button>
      </Stack>
    </Box>
  );

  return (
    <Stack spacing={2}>
      {isSuper && !onlyTenantId && <Button variant="contained" sx={{ alignSelf: "flex-start" }} onClick={() => setForm(toForm())}>+ {t("newTenant")}</Button>}
      {msg && <Alert severity="success" onClose={() => setMsg(null)}>{msg}</Alert>}
      {form && !form.id && (
        <Card sx={{ borderColor: "primary.main", borderWidth: 2 }}>
          <CardContent sx={{ pb: 0 }}><Typography variant="h6">{t("newTenant")}</Typography></CardContent>
          {editor}
        </Card>
      )}
      {!onlyTenantId && (data?.tenants.length ?? 0) > 1 && (
        <TextField size="small" value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t("tenantSearch")}
          data-testid="tenant-search" sx={{ maxWidth: 360 }}
          slotProps={{ input: { startAdornment: <SearchRoundedIcon fontSize="small" sx={{ mr: 1, color: "text.secondary" }} /> } }} />
      )}
      {!onlyTenantId && query.trim() && !data?.tenants.some((x) => tenantMatches(x, query)) && (
        <Typography color="text.secondary" data-testid="tenant-search-empty">{t("tenantSearchEmpty")}</Typography>
      )}
      {data?.tenants.filter((x) => (!onlyTenantId || x.id === onlyTenantId) && tenantMatches(x, query)).map((x) => (
        <Card key={x.id} sx={form?.id === x.id ? { borderColor: "primary.main", borderWidth: 2 } : undefined}>
          <CardContent>
            <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
              <Typography variant="h6" sx={{ flex: 1, minWidth: 0 }}>
                {platform && x.url ? <MuiLink href={x.url} color="inherit" underline="hover" data-testid={`tenant-link-${x.slug}`}>{x.name}</MuiLink> : x.name}
              </Typography>
              {x.edition === "family" && <Chip size="small" variant="outlined" icon={<FamilyRestroomRoundedIcon />} label={t("plan.editions.family")} data-testid={`tenant-edition-chip-${x.slug}`} />}
              <Tooltip title={STATUSES.includes(x.status) ? t(`tenantStatusHint.${x.status}`) : ""}>
                <Chip size="small" data-testid={`tenant-status-${x.slug}`} label={STATUSES.includes(x.status) ? t(`tenantStatusShort.${x.status}`) : x.status}
                  color={statusColor(x.status)} variant={x.status === "inactive" ? "outlined" : "filled"} />
              </Tooltip>
            </Stack>
            <PlanUsageGrid tenant={x} />
            <Typography variant="body2" color="text.secondary">
              <span data-testid={`tenant-slug-${x.slug}`}>{t("slug")}: <Box component="span" sx={{ fontFamily: "monospace" }}>{x.slug}</Box></span>
              {x.edition !== "family" && <>{" · "}{x.emailDomains.join(", ") || "—"}</>}
            </Typography>
            {x.settings.authMode === "manual" ? (
              <Typography variant="body2" color="text.secondary" data-testid={`tenant-authmode-${x.slug}`}>
                {t("authMode")}: {t("authModes.manual")}{x.settings.allowNewUsers ? ` · ${t("allowNewUsers")}` : ""}
              </Typography>
            ) : (<>
              <Typography variant="body2" color="text.secondary">{t("entraTenantId")}: {x.entraTenantId ?? "—"}</Typography>
              <Typography variant="body2" color="text.secondary">
                {t("lastSync")}: {x.lastSyncAt ? `${new Date(x.lastSyncAt).toLocaleString(locale)} – ${x.lastSyncStatus}` : t("never")}
              </Typography>
            </>)}
            <Typography variant="body2" color="text.secondary">{t("usersCount")}: {x.counts?.users ?? 0} · {t("questionsCount")}: {x.counts?.questions ?? 0}</Typography>
            <DemoTenantInfo tenant={x} />
            <Stack direction="row" sx={{ alignItems: "center", mt: 1 }}>
              <Typography variant="body2" sx={{ fontFamily: "monospace" }} data-testid={`login-url-${x.slug}`}>{t("loginLink")}: {loginUrl(x)}</Typography>
              <Tooltip title={t("copy")}>
                <IconButton size="small" onClick={() => navigator.clipboard.writeText(loginUrl(x))}><ContentCopyRoundedIcon sx={{ fontSize: 16 }} /></IconButton>
              </Tooltip>
            </Stack>
          </CardContent>
          {/* Actions as real buttons; two columns on narrow screens instead of being cut off */}
          <CardActions sx={{ px: 2, pb: 2, pt: 0, display: "grid", gap: 1,
            gridTemplateColumns: { xs: "repeat(2, minmax(0, 1fr))", sm: "repeat(auto-fit, minmax(150px, max-content))" },
            gridAutoRows: "1fr", // all buttons equally high, also when a label wraps on phones
            "& .MuiButton-root": { whiteSpace: { sm: "nowrap" } },
            "& > :not(style) ~ :not(style)": { ml: 0 } }}>
            {platform && isSuper && (
              <Button variant="contained" endIcon={<OpenInNewRoundedIcon />} disabled={entering === x.id} data-testid={`enter-tenant-${x.slug}`}
                onClick={() => { setEntering(x.id); void enterTenant(x.id).finally(() => setEntering(null)); }}>{t("enterTenant")}</Button>
            )}
            <Button variant={form?.id === x.id ? "contained" : "outlined"} startIcon={<EditRoundedIcon />} data-testid={`open-settings-${x.slug}`}
              onClick={() => setForm(form?.id === x.id ? null : toForm(x))}>{t("editTenant")}</Button>
            <Button variant="outlined" startIcon={<LinkRoundedIcon />} onClick={() => setInviteLinkFor(x)} data-testid={`open-invite-link-${x.slug}`}>
              {t("tenantInviteLink")}
            </Button>
            <Button variant="outlined" startIcon={<TvRoundedIcon />} onClick={() => setLobbyLinkFor(x)} data-testid={`open-lobby-link-${x.slug}`}>
              {tl("button")}
            </Button>
            {x.settings.authMode !== "manual" && <Button variant="outlined" startIcon={<SyncRoundedIcon />}
              onClick={safe(async () => { await sync(x.id).unwrap(); setMsg(t("syncQueued")); })}>{t("sync")}</Button>}
            {isSuper && <Button variant="outlined" startIcon={<PersonAddRoundedIcon />} onClick={() => setInviteFor(x)}>{t("inviteAdmin")}</Button>}
            {isSuper && onOpenSso && x.edition !== "family" && <Button variant="outlined" startIcon={<VpnKeyRoundedIcon />} onClick={() => onOpenSso(x.id)} data-testid={`open-sso-${x.slug}`}>
              {x.settings.authMode === "manual" ? t("ssoManual") : t("sso")}
            </Button>}
            {isSuper && <DemoTenantActions tenant={x} onDone={setMsg} />}
            {isSuper && <TenantTransferActions tenant={x} />}
          </CardActions>
          {form?.id === x.id && editor}
        </Card>
      ))}

      {inviteFor && <InviteDialog tenant={inviteFor} onClose={() => setInviteFor(null)} />}
      {inviteLinkFor && <TenantInviteLinkDialog tenantId={inviteLinkFor.id} tenantName={inviteLinkFor.name} onClose={() => setInviteLinkFor(null)} />}
      {lobbyLinkFor && <LobbyLinkDialog tenantId={lobbyLinkFor.id} tenantName={lobbyLinkFor.name} family={lobbyLinkFor.edition === "family"}
        onClose={() => setLobbyLinkFor(null)} />}
    </Stack>
  );
}
