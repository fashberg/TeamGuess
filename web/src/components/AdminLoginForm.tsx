"use client";
import { useState } from "react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Button, MenuItem, Stack, TextField } from "@mui/material";
import LockRoundedIcon from "@mui/icons-material/LockRounded";
import { api, useLocalLoginMutation } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import type { ChallengeResponse } from "@/lib/types";
import TotpStep from "./TotpStep";
import PasskeyLoginButton from "./PasskeyLogin";
import { markPasswordLogin, usePasskeysAvailable } from "@/lib/passkey";
import { LoginCodeStep } from "./manual/ManualAuth";

export default function AdminLoginForm() {
  const t = useTranslations("adminLogin");
  const [login, setLogin] = useState("");
  const [password, setPassword] = useState("");
  const [tenant, setTenant] = useState("");
  const [tenants, setTenants] = useState<{ slug: string; name: string }[] | null>(null);
  const [challenge, setChallenge] = useState<ChallengeResponse | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [codeChallenge, setCodeChallenge] = useState<string | null>(null); // weak password (players): + email code
  const [doLogin, state] = useLocalLoginMutation();
  const router = useRouter();
  const dispatch = useAppDispatch();
  const passkeys = usePasskeysAvailable();

  if (challenge) return <TotpStep challenge={challenge} />;
  if (codeChallenge) {
    return <LoginCodeStep challenge={codeChallenge} email={login.trim()} onBack={() => { setCodeChallenge(null); setPassword(""); }}
      onResend={async () => {
        try {
          const r = await doLogin({ login, password, tenant: tenant || undefined }).unwrap();
          return r.codeRequired && r.challenge ? r.challenge : null;
        } catch { return null; }
      }} />;
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      const res = await doLogin({ login, password, tenant: tenant || undefined }).unwrap();
      markPasswordLogin(); // password accepted: the app may suggest adding a passkey afterwards
      if (res.codeRequired && res.challenge) { setCodeChallenge(res.challenge); return; }
      if (res.ok && !res.challenge) { // manual tenant without TOTP: session is already set
        dispatch(api.util.resetApiState());
        router.replace("/");
        return;
      }
      setChallenge(res as ChallengeResponse);
    } catch (x) {
      const data = (x as { data?: { error?: string; tenants?: { slug: string; name: string }[] } }).data;
      if (data?.error === "choose_tenant" && data.tenants) setTenants(data.tenants);
      else setErr(data?.error ?? "error");
    }
  };

  return (
    <Stack spacing={2}>
    <PasskeyLoginButton />
    <Stack component="form" onSubmit={submit} spacing={2}>
      <TextField label={t("login")} value={login} onChange={(e) => setLogin(e.target.value)} autoComplete="username webauthn" required
        slotProps={{ htmlInput: { "data-testid": "admin-login" } }} />
      <TextField label={t("password")} type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required
        slotProps={{ htmlInput: { "data-testid": "admin-password" } }} />
      {tenants && (
        <TextField select label={t("tenant")} value={tenant} onChange={(e) => setTenant(e.target.value)} required>
          {tenants.map((x) => <MenuItem key={x.slug} value={x.slug}>{x.name}</MenuItem>)}
        </TextField>
      )}
      {err && <Alert severity="error">{t.has(`errors.${err}`) ? t(`errors.${err}`) : err}</Alert>}
      <Button type="submit" variant={passkeys ? "outlined" : "contained"} size="large" startIcon={<LockRoundedIcon />} disabled={state.isLoading} data-testid="admin-submit">
        {t("submit")}
      </Button>
    </Stack>
    </Stack>
  );
}
