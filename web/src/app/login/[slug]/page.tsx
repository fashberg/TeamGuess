"use client";
import { Suspense, use, useEffect, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import WorkProfileHint from "@/components/WorkProfileHint";
import { Alert, Box, Button, Card, CardContent, CircularProgress, Stack, Typography } from "@mui/material";
import MicrosoftIcon from "@mui/icons-material/Microsoft";
import { useSetRefMutation, useTenantLoginQuery } from "@/lib/api";
import { useSkin } from "@/app/providers";
import { gradientText } from "@/theme";
import SkinLogo from "@/components/SkinLogo";
import ManualLogin from "@/components/manual/ManualAuth";
import UnknownTenant from "@/components/UnknownTenant";
import DemoEnterButton from "@/components/DemoEnterButton";
import { useHost } from "@/lib/host";
import { useRedirectSignedIn } from "@/lib/useRedirectSignedIn";

// Personal links (?email=…): the address is passed to Microsoft as login hint (pre-filled account)
const startUrl = (slug: string, email?: string | null) =>
  `/api/auth/entra/start?tenant=${encodeURIComponent(slug)}${email ? `&email=${encodeURIComponent(email)}` : ""}`;

/** /login/<tenant>: straight to this tenant's Microsoft login without email. */
function TenantLogin({ slug }: { slug: string }) {
  const t = useTranslations("login");
  const params = useSearchParams();
  const error = params.get("error");
  const { data, isLoading, isError } = useTenantLoginQuery(slug);
  const { setSkin } = useSkin();
  // already signed in to this tenant → start page
  const redirecting = useRedirectSignedIn(true, slug);
  useEffect(() => { if (data?.skin) setSkin(data.skin, data.brand ?? null); }, [data, setSkin]);

  // Remember the invite code (?ref=) as a cookie – credited on first login
  const ref = params.get("ref");
  const [setRef] = useSetRefMutation();
  const [refDone, setRefDone] = useState(!ref);
  useEffect(() => {
    if (ref) void setRef(ref).finally(() => setRefDone(true));
  }, [ref, setRef]);

  // Redirect immediately – except after an error (otherwise endless loop)
  useEffect(() => {
    if (data?.sso && !data.manual && !data.inactive && !error && refDone && !redirecting) window.location.replace(startUrl(slug, params.get("email")));
  }, [data, error, slug, refDone, redirecting]);

  // Tenant host (<slug>.<base>/login): unknown slug → friendly "team not found" page
  const { host } = useHost();
  if (host.mode === "tenant" && (host.unknownTenant || isError)) return <UnknownTenant baseDomain={host.baseDomain} />;
  if (redirecting) return <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center" }}><CircularProgress /></Box>;

  return (
    <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center", p: 2, bgcolor: "background.default" }}>
      <Card sx={{ width: "100%", maxWidth: 420 }}>
        <CardContent>
          <Stack spacing={2} sx={{ alignItems: "center", textAlign: "center" }}>
            <SkinLogo />
            <Typography variant="h5" sx={{ ...gradientText }}>
              {data?.name ?? "TeamGuess"}
            </Typography>
            {/* Family tenants: no company account – people sign in with the address they were invited with */}
            {(data?.edition ?? host.tenant?.edition) === "family" && data?.manual && !data.inactive && (
              <Typography color="text.secondary" data-testid="family-login-hint">{t("familySubtitle")}</Typography>
            )}
            {isLoading && <CircularProgress />}
            {isError && <Alert severity="error" sx={{ width: "100%" }}>{t("unknownTenant")}</Alert>}
            {data?.inactive && <Alert severity="warning" sx={{ width: "100%" }} data-testid="tenant-inactive">{t("tenantInactive")}</Alert>}
            {data?.demo && !data.inactive && <DemoEnterButton tenant={slug} family={(data.edition ?? host.tenant?.edition) === "family"} />}
            {data && !data.sso && !data.manual && !data.demo && !data.inactive && <Alert severity="warning" sx={{ width: "100%" }}>{t("ssoUnavailable")}</Alert>}
            {error && !(data?.inactive && error === "tenant_inactive") && <Alert severity="error" sx={{ width: "100%" }}>{t.has(`errors.${error}`) ? t(`errors.${error}`) : error}</Alert>}
            {data?.manual && !data.inactive && (
              <Box sx={{ width: "100%", textAlign: "left" }}><ManualLogin tenant={slug} family={(data.edition ?? host.tenant?.edition) === "family"} allowNewUsers={data.allowNewUsers} initialEmail={params.get("email") ?? ""}
                invited={!!ref}
                initialMode={params.get("first") === "1" || ref ? "first" : undefined} /></Box>
            )}
            {data?.sso && !data.manual && !data.inactive && !error && (
              <Stack spacing={1} sx={{ alignItems: "center" }} data-testid="sso-redirecting">
                <CircularProgress size={28} />
                <Typography color="text.secondary">{t("redirecting")}</Typography>
              </Stack>
            )}
            {data?.sso && !data.manual && !data.inactive && (
              <Button variant="contained" size="large" startIcon={<MicrosoftIcon />} href={startUrl(slug, params.get("email"))} fullWidth>
                {error ? t("retry") : t("continue")}
              </Button>
            )}
            {data?.sso && !data.manual && !data.inactive && <WorkProfileHint error={!!error} />}
            <Button component={Link} href="/login/local" size="small" color="inherit">{t("otherLogin")}</Button>
          </Stack>
        </CardContent>
      </Card>
    </Box>
  );
}

export default function Page({ params }: { params: Promise<{ slug: string }> }) {
  const { slug } = use(params);
  return <Suspense><TenantLogin slug={slug} /></Suspense>;
}
