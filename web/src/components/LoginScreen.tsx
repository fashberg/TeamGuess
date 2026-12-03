"use client";
// Login screen for /login and /login/local (local = never redirect to SSO).
import { Suspense, useEffect, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import {
  Alert, Box, Button, Card, CardContent, CircularProgress, Divider, List, ListItemAvatar, ListItemButton, ListItemText, MenuItem,
  Stack, Tab, Tabs, TextField, Typography,
} from "@mui/material";
import MicrosoftIcon from "@mui/icons-material/Microsoft";
import WorkProfileHint from "@/components/WorkProfileHint";
import { api, errorCode, useSetRefMutation, useAuthConfigQuery, useDevLoginMutation, useDevUsersQuery, useDiscoverMutation } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import AdminLoginForm from "@/components/AdminLoginForm";
import PersonAvatar from "@/components/PersonAvatar";
import { gradientText } from "@/theme";
import { useSkin } from "@/app/providers";
import SkinLogo from "@/components/SkinLogo";
import ManualLogin from "@/components/manual/ManualAuth";
import Link from "next/link";
import { useHost } from "@/lib/host";
import UnknownTenant from "@/components/UnknownTenant";
import DemoEnterButton from "@/components/DemoEnterButton";
import { useRedirectSignedIn } from "@/lib/useRedirectSignedIn";

function DevLogin({ fixedTenant }: { fixedTenant?: string }) {
  const t = useTranslations("login");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [tenant, setTenant] = useState(fixedTenant ?? "demo");
  const [q, setQ] = useState("");
  const { data } = useDevUsersQuery({ tenant, q });
  const [devLogin] = useDevLoginMutation();

  const [err, setErr] = useState<string | null>(null);
  const login = async (userId: string) => {
    try {
      await devLogin({ tenant, userId }).unwrap();
      dispatch(api.util.resetApiState());
      router.replace("/");
    } catch (e) {
      setErr(errorCode(e) ?? "login_failed");
    }
  };

  return (
    <Card>
      <CardContent>
        <Typography variant="h6">{t("devTitle")}</Typography>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>{t("devHint")}</Typography>
        <Stack direction="row" spacing={1}>
          {!fixedTenant && <TextField select size="small" value={tenant} onChange={(e) => setTenant(e.target.value)} sx={{ minWidth: 140 }}>
            {(data?.tenants ?? [{ slug: "demo", name: "Demo GmbH" }]).map((x) => <MenuItem key={x.slug} value={x.slug}>{x.name}</MenuItem>)}
          </TextField>}
          <TextField size="small" fullWidth placeholder={t("devSearch")} value={q} onChange={(e) => setQ(e.target.value)} inputProps={{ "data-testid": "dev-search" }} />
        </Stack>
        {err && <Alert severity="error" sx={{ mt: 1 }}>{t.has(`errors.${err}`) ? t(`errors.${err}`) : err}</Alert>}
        <List dense sx={{ maxHeight: 320, overflow: "auto", mt: 1 }}>
          {data?.users.map((u) => (
            <ListItemButton key={u.id} onClick={() => login(u.id)} data-testid="dev-user">
              <ListItemAvatar><PersonAvatar name={u.name} size={36} /></ListItemAvatar>
              <ListItemText primary={u.name + (u.role !== "player" && u.role !== "employee" ? ` · ${u.role}` : "")} secondary={[u.title, u.department].filter(Boolean).join(" · ")} />
            </ListItemButton>
          ))}
        </List>
      </CardContent>
    </Card>
  );
}

export default function LoginScreen({ local = false }: { local?: boolean }) {
  const t = useTranslations("login");
  const params = useSearchParams();
  const { data: cfg } = useAuthConfigQuery();
  const [discover, discoverState] = useDiscoverMutation();
  const [email, setEmail] = useState("");
  const [tenants, setTenants] = useState<{ slug: string; name: string; entra: boolean; inactive?: boolean; manual?: boolean }[] | null>(null);
  const router = useRouter();
  const tm = useTranslations("manual");
  const [tab, setTab] = useState<"sso" | "admin">(local && !params.get("dev") ? "admin" : "sso");
  const ta = useTranslations("adminLogin");
  const urlError = params.get("error");
  // Single-tenant: no email field, direct SSO button for the default tenant (/login/local still asks for the email)
  const single = !local ? cfg?.defaultTenant : undefined;
  const singleManual = single?.authMode === "manual";
  // Single-tenant: appearance (skin, logo, favicon) of the default tenant – also on /login/local
  const { setSkin } = useSkin();
  const [setRef] = useSetRefMutation();
  useEffect(() => { const ref = params.get("ref"); if (ref) void setRef(ref); }, [params, setRef]);
  useEffect(() => {
    // Default tenant's skin, otherwise the platform default skin (Admin → Settings)
    const skin = cfg?.defaultTenant?.skin ?? cfg?.defaultSkin;
    if (skin) setSkin(skin, cfg?.defaultTenant?.brand ?? null);
  }, [cfg, setSkin]);

  const go = (slug: string, manual?: boolean) => {
    if (manual) { router.push(`/login/${encodeURIComponent(slug)}?email=${encodeURIComponent(email)}`); return; }
    window.location.href = `/api/auth/entra/start?tenant=${encodeURIComponent(slug)}&email=${encodeURIComponent(email)}`;
  };

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    let res;
    try {
      res = await discover(email).unwrap();
    } catch {
      setTenants([]);
      return;
    }
    setTenants(res.tenants);
    const usable = res.tenants.filter((x) => (x.entra || x.manual) && !x.inactive);
    if (usable.length === 1 && res.tenants.length === 1) go(usable[0].slug, usable[0].manual);
  };

  useEffect(() => setTenants(null), [email]);

  // Subdomain mode: admin host = local admin login only; tenant host (/login/local) = admin login of this tenant
  const { host, loading: hostLoading } = useHost();
  // already signed in → start page (not on /login/local, the explicit way to sign in differently)
  const redirecting = useRedirectSignedIn(!local);
  // until /api/auth/config tells the host mode, show nothing: otherwise the admin/tenant host first flashes the
  // single-mode screen (SSO tab, tenant search) before switching to its own login
  if (hostLoading || redirecting) return <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center" }}><CircularProgress /></Box>;
  if (host.mode === "tenant" && host.unknownTenant) return <UnknownTenant baseDomain={host.baseDomain} />;
  if (host.mode === "admin" || host.mode === "tenant") {
    return (
      <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center", p: 2, bgcolor: "background.default" }}>
        <Stack spacing={2} sx={{ width: "100%", maxWidth: 440 }}>
          <Stack spacing={1} sx={{ alignItems: "center", textAlign: "center", mb: 1 }}>
            <SkinLogo height={72} />
            <Typography variant="h4" sx={{ ...gradientText }}>{host.mode === "admin" ? ta("adminHostTitle") : (host.tenant?.name ?? t("title"))}</Typography>
            <Typography color="text.secondary">{host.mode === "admin" ? ta("adminHostSubtitle") : ta("tabAdmin")}</Typography>
          </Stack>
          {urlError && <Alert severity="error">{t.has(`errors.${urlError}`) ? t(`errors.${urlError}`) : urlError}</Alert>}
          <Card data-testid="admin-host-login"><CardContent><AdminLoginForm /></CardContent></Card>
          {host.mode === "tenant" && <Button component={Link} href="/login" color="inherit">{t("backToTenantLogin")}</Button>}
          {host.mode === "tenant" && cfg?.devAuth && <DevLogin fixedTenant={host.tenant?.slug} />}
        </Stack>
      </Box>
    );
  }

  return (
    <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center", p: 2, bgcolor: "background.default" }}>
      <Stack spacing={2} sx={{ width: "100%", maxWidth: 440 }}>
        <Stack spacing={1} sx={{ alignItems: "center", textAlign: "center", mb: 1 }}>
          <SkinLogo height={72} />
          <Typography variant="h4" sx={{ ...gradientText }}>{t("title")}</Typography>
          <Typography color="text.secondary">{(single?.edition ?? host.tenant?.edition ?? host.edition) === "family" ? t("familySubtitle") : t("subtitle")}</Typography>
        </Stack>
        {urlError && <Alert severity="error">{t.has(`errors.${urlError}`) ? t(`errors.${urlError}`) : urlError}</Alert>}
        <Tabs value={tab} onChange={(_, v) => setTab(v)} variant="fullWidth">
          <Tab value="sso" label={singleManual ? tm("tabLogin") : ta("tabSso")} data-testid="tab-sso" />
          <Tab value="admin" label={ta("tabAdmin")} data-testid="tab-admin" />
        </Tabs>
        {tab === "admin" && <Card><CardContent><AdminLoginForm /></CardContent></Card>}
        {tab === "sso" && single && singleManual && !single.demo && <Card><CardContent><ManualLogin tenant={single.slug} family={(single.edition ?? host.edition) === "family"} /></CardContent></Card>}
        {tab === "sso" && single?.demo && <Card><CardContent><DemoEnterButton tenant={single.slug} family={(single.edition ?? host.edition) === "family"} /></CardContent></Card>}
        {tab === "sso" && single && !singleManual && !single.demo && <Card>
          <CardContent>
            <Button variant="contained" size="large" fullWidth startIcon={<MicrosoftIcon />} data-testid="sso-single"
              href={`/api/auth/entra/start?tenant=${encodeURIComponent(single.slug)}`}>
              {t("continueTenant", { tenant: single.name })}
            </Button>
            <Box sx={{ mt: 2 }}><WorkProfileHint error={!!urlError} /></Box>
          </CardContent>
        </Card>}
        {tab === "sso" && !single && <Card>
          <CardContent component="form" onSubmit={submit}>
            <Stack spacing={2}>
              <TextField type="email" label={t("email")} value={email} onChange={(e) => setEmail(e.target.value)} required autoComplete="email" fullWidth />
              <Button type="submit" variant="contained" size="large" startIcon={<MicrosoftIcon />} disabled={discoverState.isLoading} data-testid="discover-submit">
                {t("continue")}
              </Button>
              <WorkProfileHint error={!!urlError} />
              {tenants && tenants.length === 0 && <Alert severity="warning">{t("noTenant")}</Alert>}
              {tenants && tenants.length > 0 && tenants.every((x) => x.inactive) && <Alert severity="warning">{t("tenantInactive")}</Alert>}
              {tenants && tenants.length > 0 && (tenants.length > 1 || (!tenants[0].entra && !tenants[0].manual)) && (
                <>
                  <Divider>{t("chooseTenant")}</Divider>
                  {tenants.map((x) => (
                    <Button key={x.slug} variant="outlined" disabled={(!x.entra && !x.manual) || x.inactive} onClick={() => go(x.slug, x.manual)}
                      data-testid={x.inactive ? `tenant-inactive-${x.slug}` : undefined}>
                      {x.name}{x.inactive ? ` – ${t("tenantInactiveShort")}` : !x.entra && !x.manual && ` – ${t("ssoUnavailable")}`}
                    </Button>
                  ))}
                </>
              )}
            </Stack>
          </CardContent>
        </Card>}
        {cfg?.devAuth && (tab === "sso" || local) && <DevLogin />}
      </Stack>
    </Box>
  );
}

