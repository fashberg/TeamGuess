"use client";
// Magic link from the login/reset email: /login/verify?token=…&tenant=<slug> → "play now" or set a password/passkey.
import { Suspense, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardContent, CircularProgress, Stack, Typography } from "@mui/material";
import { useTenantLoginQuery } from "@/lib/api";
import { type EmailVerifyResult, useEmailVerifyMutation } from "@/lib/manualApi";
import { useSkin } from "@/app/providers";
import { gradientText } from "@/theme";
import SkinLogo from "@/components/SkinLogo";
import { VerifiedStep, useManualError } from "@/components/manual/ManualAuth";

function Verify() {
  const t = useTranslations("manual");
  const params = useSearchParams();
  const token = params.get("token") ?? "";
  const slug = params.get("tenant") ?? "";
  const { data: tenant } = useTenantLoginQuery(slug, { skip: !slug });
  const { setSkin } = useSkin();
  useEffect(() => { if (tenant?.skin) setSkin(tenant.skin, tenant.brand ?? null); }, [tenant, setSkin]);
  const [verify] = useEmailVerifyMutation();
  const msg = useManualError();
  const [setup, setSetup] = useState<EmailVerifyResult | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const started = useRef(false);
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    if (!token) { setErr(t("errors.code_expired")); return; }
    verify({ token }).unwrap().then(setSetup).catch((e) => setErr(msg(e)));
  }, [token, verify, msg, t]);
  const back = slug || setup?.tenant ? `/login/${encodeURIComponent(slug || setup!.tenant)}` : "/login";

  return (
    <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center", p: 2, bgcolor: "background.default" }}>
      <Card sx={{ width: "100%", maxWidth: 440 }}>
        <CardContent>
          <Stack spacing={2}>
            <Stack spacing={1} sx={{ alignItems: "center", textAlign: "center" }}>
              <SkinLogo />
              <Typography variant="h5" sx={{ ...gradientText }}>{tenant?.name ?? "TeamGuess"}</Typography>
            </Stack>
            {!setup && !err && <Stack sx={{ alignItems: "center" }} spacing={1}><CircularProgress /><Typography color="text.secondary">{t("verifying")}</Typography></Stack>}
            {err && <Alert severity="error" data-testid="verify-error">{err}</Alert>}
            {err && <Button component={Link} href={back} variant="contained">{t("toLogin")}</Button>}
            {setup && <VerifiedStep setup={setup} intent={params.get("reset") === "1" ? "forgot" : undefined} />}
          </Stack>
        </CardContent>
      </Card>
    </Box>
  );
}

export default function Page() {
  return <Suspense><Verify /></Suspense>;
}
