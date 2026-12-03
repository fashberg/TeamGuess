"use client";
// "Sign in with passkey" above the password step of every login form (admin login, manual tenants). The password
// stays available below as fallback; while the form is shown, the username field also offers passkeys via browser
// autofill (conditional UI, the field needs autoComplete="username webauthn").
import { useTranslations } from "next-intl";
import { Alert, Button, CircularProgress, Divider, Stack } from "@mui/material";
import KeyRoundedIcon from "@mui/icons-material/KeyRounded";
import { usePasskeyLogin } from "@/lib/passkey";

export default function PasskeyLoginButton({ redirectTo = "/" }: { redirectTo?: string }) {
  const t = useTranslations("passkeys");
  const ta = useTranslations("adminLogin.errors");
  const { available, signIn, busy, error } = usePasskeyLogin({ redirectTo, autofill: true });
  if (!available) return null;
  const msg = error ? (t.has(`errors.${error}`) ? t(`errors.${error}`) : ta.has(error) ? ta(error) : t("errors.passkey_failed")) : null;
  return (
    <Stack spacing={2} data-testid="passkey-login">
      <Button variant="contained" size="large" fullWidth onClick={() => void signIn()} disabled={busy} data-testid="passkey-login-button"
        startIcon={busy ? <CircularProgress size={16} color="inherit" /> : <KeyRoundedIcon />}>
        {t("signIn")}
      </Button>
      {msg && <Alert severity="error" data-testid="passkey-login-error">{msg}</Alert>}
      <Divider>{t("orPassword")}</Divider>
    </Stack>
  );
}
