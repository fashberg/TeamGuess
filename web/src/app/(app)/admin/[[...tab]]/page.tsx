"use client";
import EditionMessages from "@/components/EditionMessages";
import { Suspense, use, useEffect, useState } from "react";
import { useRouter } from "next/navigation";

const TENANT_KEY = "tg_admin_tenant";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, MenuItem, Stack, Tab, Tabs, TextField, Typography } from "@mui/material";
import { useAuthConfigQuery, useAdminOverviewQuery, useAdminTenantsQuery, useMeQuery } from "@/lib/api";
import { hasAdminAccess, isAdminRole } from "@/lib/types";
import { useAdminModeSwitch } from "@/lib/useAdminMode";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import Overview from "@/components/admin/Overview";
import Tenants from "@/components/admin/Tenants";
import Users from "@/components/admin/Users";
import UserData from "@/components/admin/UserData";
import Questions from "@/components/admin/Questions";
import Autogen from "@/components/admin/Autogen";
import AISettingsPanel from "@/components/admin/AISettings";
import SSOWizard from "@/components/admin/SSOWizard";
import CompanyQuestions from "@/components/admin/CompanyQuestions";
import SmtpSettings from "@/components/admin/SmtpSettings";
import PrivacySettings from "@/components/admin/PrivacySettings";
import AppearanceSettings from "@/components/admin/AppearanceSettings";
import GameSettings from "@/components/admin/GameSettings";
import Flags from "@/components/admin/Flags";
import Reports from "@/components/admin/Reports";
import FamilyAdmin from "@/components/admin/FamilyAdmin";
import FamilyModeration from "@/components/admin/FamilyModeration";
import GenderReview from "@/components/admin/GenderReview";
import AutoCrop from "@/components/admin/AutoCrop";
import Logs from "@/components/admin/Logs";
import { siblingOrigin, useHost } from "@/lib/host";
import { useEnterTenant } from "@/components/admin/useEnterTenant";

type TabKey = "overview" | "tenants" | "sso" | "users" | "userdata" | "gender" | "autocrop" | "family" | "flags" | "questions" | "company" | "moderation" | "reports" | "autogen" | "ai" | "settings" | "logs";
const TABS: TabKey[] = ["overview", "settings", "tenants", "sso", "users", "userdata", "gender", "autocrop", "family", "flags", "questions", "company", "moderation", "reports", "autogen", "ai", "logs"];
const FAMILY_ONLY: TabKey[] = ["family"]; // Admin → Familie (persons, merge, link, XLSX import)
const COMPANY_ONLY: TabKey[] = ["gender", "userdata"]; // gender review of colleagues (family persons have an explicit gender field); directory user data + overrides
const SUPER_ONLY: TabKey[] = ["settings", "logs"]; // platform settings (SMTP …), platform log viewer
const HIDDEN: TabKey[] = ["sso"];
const MODERATOR_TABS: TabKey[] = ["overview", "gender", "questions", "company", "moderation", "reports"]; // moderators: question moderation, gender review + reports only // SSO & import: via the button on the tenant card (platform admins only)
/** Admin host (subdomain mode) = platform console: platform tabs only; the cross-tenant overview is the
 *  "Statistics" entry of the bottom navigation (/admin/overview). Tenant-scoped tabs are used inside the tenant. */
const PLATFORM_TABS: TabKey[] = ["tenants", "settings", "ai", "logs", "overview"];
const PLATFORM_NAV_ONLY: TabKey[] = ["overview"];

/** Each tab has its own path: /admin (overview; admin host: tenants), /admin/sso, /admin/autogen/specials, … */
const pathOf = (k: TabKey, sub?: string, adminHost = false) => (k === (adminHost ? "tenants" : "overview") ? "/admin" : `/admin/${k}${sub ? `/${sub}` : ""}`);

export default function AdminPage({ params }: { params: Promise<{ tab?: string[] }> }) {
  const { tab: segments = [] } = use(params);
  const router = useRouter();
  const adminMode = useAdminModeSwitch();
  const { data: me } = useMeQuery();
  const { data: authCfg } = useAuthConfigQuery();
  const { host } = useHost();
  const adminHost = host.mode === "admin";
  const tenantHost = host.mode === "tenant"; // subdomain mode inside a tenant: no tenant picker, no platform tabs
  const enterTenant = useEnterTenant();
  const isModerator = me?.user.role === "moderator";
  const allowed = adminHost ? PLATFORM_TABS : (isModerator ? MODERATOR_TABS : TABS).filter((k) => !tenantHost || !SUPER_ONLY.includes(k));
  const tab: TabKey = allowed.includes(segments[0] as TabKey) ? (segments[0] as TabKey) : adminHost ? "tenants" : "overview";
  const sub = segments[1];
  const setTab = (k: TabKey, s?: string) => router.push(pathOf(k, s, adminHost));
  const t = useTranslations("admin");
  const { data: tenants } = useAdminTenantsQuery(undefined, { skip: !me || !isAdminRole(me.user.role) });
  const { data: overview } = useAdminOverviewQuery(undefined, { skip: !me });
  const [tenant, setTenantState] = useState<string>("");
  // Remember the last active tenant (convenience only; localStorage may be missing/blocked)
  const setTenant = (id: string) => {
    setTenantState(id);
    try { localStorage.setItem(TENANT_KEY, id); } catch { /* ignore */ }
  };
  // Return from Entra admin consent: show result, open SSO tab, clean up URL
  const dispatch = useAppDispatch();
  const tSso = useTranslations("sso");
  useEffect(() => {
    const p = new URLSearchParams(window.location.search);
    const consent = p.get("consent");
    if (!consent && p.get("tab") !== "sso") return;
    if (consent === "ok") dispatch(pushToast({ message: tSso("consentOk"), severity: "success" }));
    if (consent === "failed") dispatch(pushToast({ message: `${tSso("consentFailed")} ${p.get("consent_error") ?? ""}`, severity: "error" }));
    router.replace("/admin/sso"); // old return URL (/admin?consent=…) → dedicated path
  }, [dispatch, tSso, router]);

  useEffect(() => {
    if (!tenants || tenant) return;
    try {
      const saved = localStorage.getItem(TENANT_KEY);
      if (saved && tenants.tenants.some((x) => x.id === saved)) setTenantState(saved);
    } catch { /* ignore */ }
  }, [tenants, tenant]);
  if (!me) return null;
  if (!hasAdminAccess(me.user.role)) {
    // staff with admin mode off: "you have admin rights, but they are switched off right now"
    if (me.adminMode?.available) return (
      <Alert severity="info" data-testid="admin-mode-off" action={
        <Button variant="contained" size="small" disabled={adminMode.busy} onClick={() => void adminMode.toggle(true)} data-testid="admin-mode-on">{t("adminModeStart")}</Button>}>
        {t("adminModeOffText")}
      </Alert>
    );
    return <Alert severity="error">403</Alert>;
  }
  const isSuper = me.user.role === "super_admin";
  if (adminHost && !isSuper) {
    // organisation admins/moderators manage their tenant at its own address, not on the platform console
    return (
      <Alert severity="info" data-testid="admin-host-tenant-only" action={host.baseDomain ? (
        <Button color="inherit" size="small" href={`${siblingOrigin(host.baseDomain, me.tenant.slug)}/admin`}>{t("openOwnTenant")}</Button>) : undefined}>
        {t("platformSuperOnly", { tenant: me.tenant.name })}
      </Alert>
    );
  }
  // the tenant picker only exists in single mode (subdomain mode: each tenant on its own host)
  const tenantId = (host.mode === "single" && tenant) || me.tenant.id;
  const tenantParam = tenantId === me.tenant.id ? undefined : tenantId;
  const current = tenants?.tenants.find((x) => x.id === tenantId);
  const manual = (current ? current.settings.authMode : me.authMode) === "manual";
  const family = (current ? current.edition : me.tenant.edition) === "family";
  const singleTenant = !!authCfg?.defaultTenant; // single-tenant installation (env TENANT): tab is just "Tenant"
  const counts = overview?.tenants.find((c) => c.tenantId === tenantId);
  const openReports = counts?.openReports ?? 0;
  // To-do counters behind the tab names (open reports, anomalies, questions waiting for review + family moderation queue)
  const todo: Partial<Record<TabKey, number>> = { reports: openReports, flags: counts?.openFlags ?? 0,
    moderation: (counts?.pendingReview ?? 0) + (family ? counts?.familyPending ?? 0 : 0),
    company: counts?.openSuggestions ?? 0 };
  const tabName = (k: TabKey) => k === "company" && family ? t("familyQuestionsTab") : k === "sso" && manual ? t("ssoManual") : k === "userdata" ? t("userData")
    : k === "tenants" ? (singleTenant ? t("tenantSingle") : isSuper ? t("tenants") : t("tenantSettings")) : t(k);

  return (
    <Stack spacing={2}>
      <Stack direction={{ xs: "column", sm: "row" }} spacing={1} sx={{ justifyContent: "space-between", alignItems: { sm: "center" } }}>
        <Typography variant="h4">{t("title")}</Typography>
        {isSuper && tenants && host.mode === "single" && (
          <TextField select size="small" label={t("tenant")} value={tenantId} onChange={(e) => setTenant(e.target.value)} sx={{ minWidth: 200 }}>
            {tenants.tenants.map((x) => <MenuItem key={x.id} value={x.id}>{x.name}</MenuItem>)}
          </TextField>
        )}
      </Stack>
      <Box sx={{ borderBottom: 1, borderColor: "divider" }}>
        <Tabs value={tab === "sso" ? "tenants" : adminHost && PLATFORM_NAV_ONLY.includes(tab) ? false : tab} onChange={(_, v) => setTab(v)} variant="scrollable" allowScrollButtonsMobile>
          {allowed.filter((k) => !HIDDEN.includes(k) && (isSuper || !SUPER_ONLY.includes(k)) && (!tenantHost || !SUPER_ONLY.includes(k))
            && (!adminHost || !PLATFORM_NAV_ONLY.includes(k)) && (family || !FAMILY_ONLY.includes(k)) && (!family || !COMPANY_ONLY.includes(k))).map((k) => <Tab key={k} value={k} label={(todo[k] ?? 0) > 0
              ? <span>{tabName(k)}<Box component="span" data-testid={`${k}-tab-badge`} sx={{ ml: 0.75, px: 0.75, py: 0.125, borderRadius: 999, bgcolor: "error.main", color: "error.contrastText", fontSize: "0.7rem", fontWeight: 700 }}>{todo[k]}</Box></span> : tabName(k)} href={pathOf(k, undefined, adminHost)} data-testid={`admin-tab-${k}`}
            onClick={(e: React.MouseEvent) => { if (!e.metaKey && !e.ctrlKey) e.preventDefault(); }} component="a" />)}
        </Tabs>
      </Box>
      {tab === "overview" && (adminHost
        ? <Overview onOpen={(id, k) => void enterTenant(id, `/admin/${k}`)} />
        : <Overview onlyTenantId={tenantHost ? me.tenant.id : undefined} canUsers={!isModerator}
            onOpen={(id, k) => { if (isSuper) setTenant(id); setTab(k); }} />)}
      {tab === "tenants" && <Tenants isSuper={isSuper} platform={adminHost} onlyTenantId={tenantHost ? me.tenant.id : undefined}
        onOpenSso={adminHost ? undefined : (id) => { setTenant(id); setTab("sso"); }} />}
      {tab === "sso" && !isSuper && <Alert severity="info">{t("ssoSuperOnly")}</Alert>}
      {tab === "sso" && isSuper && <SSOWizard key={tenantId} tenantId={tenantId} tenantParam={tenantParam} onFinished={() => setTab("tenants")} manual={manual} isSuper={isSuper}
        tenantName={tenants?.tenants.find((x) => x.id === tenantId)?.name ?? me.tenant.name} />}
      {/* family tenant managed by a platform admin from a company tenant: family wording in these tabs too */}
      <EditionMessages family={family}>
        {tab === "users" && <Users tenant={tenantParam} isSuper={isSuper} meId={me.user.id} canImpersonate={me.canImpersonate} manual={manual} family={family}
          canAdd={manual && !isModerator && !current?.settings.demo} limits={current?.limits} usage={current?.usage}
          tenantStatus={tenants?.tenants.find((x) => x.id === tenantId)?.status ?? me.tenant.status} />}
        {tab === "userdata" && !family && <UserData key={tenantId} tenantId={tenantId} tenantName={current?.name ?? me.tenant.name} />}
        {tab === "userdata" && family && <Alert severity="info">{t("companyOnly")}</Alert>}
        {tab === "gender" && !family && <GenderReview key={tenantId} tenant={tenantParam} />}
        {tab === "gender" && family && <Alert severity="info">{t("companyOnly")}</Alert>}
        {tab === "autocrop" && <AutoCrop key={tenantId} tenant={tenantParam} />}
        {tab === "family" && family && <FamilyAdmin key={tenantId} tenant={tenantParam} />}
        {tab === "family" && !family && <Alert severity="info">{t("familyOnly")}</Alert>}
        {tab === "flags" && <Flags key={tenantId} tenant={tenantParam} />}
        {tab === "questions" && <Questions tenant={tenantParam} canRunLifecycle={!isModerator} />}
        {tab === "company" && <CompanyQuestions key={tenantId} tenant={tenantParam} />}
        {tab === "moderation" && family && (
          <Stack spacing={3}>
            <FamilyModeration key={tenantId} tenant={tenantParam} />
            <Typography variant="h6">{t("questionModerationTitle")}</Typography>
          </Stack>
        )}
        {tab === "moderation" && <Questions tenant={tenantParam} moderation canRunLifecycle={!isModerator} />}
        {tab === "reports" && <Reports key={tenantId} tenant={tenantParam} />}
        {tab === "autogen" && <Autogen tenant={tenantParam} family={family} view={sub} onView={(v) => setTab("autogen", v === "levels" ? undefined : v)} />}
      </EditionMessages>
      {tab === "ai" && <AISettingsPanel tenant={tenantParam} isSuper={isSuper} fixedScope={adminHost ? "global" : tenantHost ? "tenant" : undefined}
        tenantName={tenants?.tenants.find((x) => x.id === tenantId)?.name ?? me.tenant.name} />}
      {tab === "logs" && !isSuper && <Alert severity="info">{t("logsSuperOnly")}</Alert>}
      {tab === "logs" && isSuper && !tenantHost && <Suspense fallback={null}><Logs /></Suspense>}
      {tab === "settings" && isSuper && !tenantHost && (
        <Stack spacing={2}>
          <AppearanceSettings />
          <GameSettings />
          <SmtpSettings ownEmail={me.user.email} />
          <PrivacySettings fixedScope="global" />
        </Stack>
      )}
    </Stack>
  );
}
