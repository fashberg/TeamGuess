"use client";
// Invite link: admin invitations (password + mandatory TOTP setup) and personal player invitations from an
// admin's mail. The link proves the email address (no extra email code): players choose "play now" (no password,
// signed in for 7 days) or set a password / passkey (AccessChoice).
import { use, useState } from "react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardContent, CircularProgress, Stack, TextField, Typography } from "@mui/material";
import LockRoundedIcon from "@mui/icons-material/LockRounded";
import { api, errorCode, useAcceptInviteMutation, useInviteQuery } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import type { ChallengeResponse } from "@/lib/types";
import TotpStep from "@/components/TotpStep";
import AccessChoice from "@/components/manual/AccessChoice";
import { gradientText } from "@/theme";

/** Link states after which the form is pointless: show the message plus a link to the normal sign-in. */
const FINAL = ["invite_used", "invite_expired", "invite_invalid", "wrong_host", "account_disabled", "tenant_inactive"];

const loginUrlOf = (e: unknown) => (e as { data?: { loginUrl?: string } } | undefined)?.data?.loginUrl;

export default function InvitePage({ params }: { params: Promise<{ token: string }> }) {
  const { token } = use(params);
  const t = useTranslations("adminLogin");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const { data, isLoading, error } = useInviteQuery(token);
  const [accept, state] = useAcceptInviteMutation();
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [challenge, setChallenge] = useState<ChallengeResponse | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [final, setFinal] = useState<{ code: string; loginUrl?: string } | null>(null);
  const player = data ? !data.totpRequired : false;
  const min = data?.passwordMinLength || 10;

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      const r = await accept({ token, mode: "password", password: pw }).unwrap();
      if (r.challenge) { setChallenge(r as ChallengeResponse); return; }
      dispatch(api.util.resetApiState()); // session is set – start like after a normal first login
      router.replace("/");
    } catch (x) {
      const code = errorCode(x) ?? "error";
      if (FINAL.includes(code)) setFinal({ code, loginUrl: loginUrlOf(x) ?? data?.loginUrl });
      else setErr(code);
    }
  };

  /** Player path (AccessChoice): final link states replace the form, everything else is shown inline. */
  const choiceError = (x: unknown) => {
    const code = errorCode(x) ?? "error";
    if (FINAL.includes(code)) { setFinal({ code, loginUrl: loginUrlOf(x) ?? data?.loginUrl }); return null; }
    return t.has(`errors.${code}`) ? t(`errors.${code}`) : code;
  };

  const loadCode = error ? errorCode(error) ?? "invite_invalid" : null;
  const shown = final ?? (loadCode ? { code: loadCode, loginUrl: loginUrlOf(error) } : null);
  const msg = (c: string) => (t.has(`errors.${c}`) ? t(`errors.${c}`) : t("errors.invite_invalid"));

  return (
    <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center", p: 2, bgcolor: "background.default" }}>
      <Card sx={{ width: "100%", maxWidth: 440 }}>
        <CardContent>
          <Stack spacing={2}>
            <Typography variant="h5" sx={{ ...gradientText }}>{!data || shown ? t("inviteLinkTitle") : player ? t("playerInviteTitle") : t("inviteTitle")}</Typography>
            {isLoading && <CircularProgress />}
            {shown && (
              <Stack spacing={2} data-testid="invite-final">
                <Alert severity={shown.code === "invite_used" ? "info" : "error"} data-testid={`invite-${shown.code}`}>{msg(shown.code)}</Alert>
                <Button variant="contained" href={shown.loginUrl || "/login"} data-testid="invite-login-link">{t("toLogin")}</Button>
              </Stack>
            )}
            {data && !shown && player && (
              <Stack spacing={2} data-testid="invite-form">
                <Typography>{t("playerInviteText", { name: data.displayName, tenant: data.tenantName })}</Typography>
                <AccessChoice testPrefix="invite" email={data.email} minLength={min} invite={token} playAllowed={data.playAvailable ?? true}
                  context={[data.displayName, data.email.split("@")[0], data.tenantName]}
                  onPlay={() => accept({ token, mode: "play" }).unwrap()}
                  onPassword={(password) => accept({ token, mode: "password", password }).unwrap()}
                  onError={choiceError} />
              </Stack>
            )}
            {data && !shown && !player && !challenge && (
              <Stack component="form" onSubmit={submit} spacing={2} data-testid="invite-form">
                <Typography>{t("inviteText", { name: data.displayName, tenant: data.tenantName })}</Typography>
                {/* For password managers: include the username */}
                <input type="email" name="username" autoComplete="username" value={data.email} readOnly hidden />
                <TextField label={t("newPassword")} type="password" value={pw} onChange={(e) => setPw(e.target.value)} helperText={t("passwordHint")}
                  autoComplete="new-password" autoFocus error={pw.length > 0 && pw.length < min}
                  slotProps={{ htmlInput: { maxLength: 200, "data-testid": "invite-password" } }} />
                <TextField label={t("repeatPassword")} type="password" value={pw2} onChange={(e) => setPw2(e.target.value)} autoComplete="new-password"
                  error={pw2.length > 0 && pw !== pw2} helperText={pw2.length > 0 && pw !== pw2 ? t("passwordMismatch") : " "}
                  slotProps={{ htmlInput: { maxLength: 200, "data-testid": "invite-password2" } }} />
                {err && <Alert severity="error" data-testid="invite-error">{t.has(`errors.${err}`) ? t(`errors.${err}`) : err}</Alert>}
                <Button type="submit" variant="contained" size="large" disabled={pw.length < min || pw !== pw2 || state.isLoading} data-testid="invite-submit"
                  startIcon={state.isLoading ? <CircularProgress size={16} color="inherit" /> : <LockRoundedIcon />}>
                  {t("next")}
                </Button>
              </Stack>
            )}
            {challenge && <TotpStep challenge={challenge} />}
          </Stack>
        </CardContent>
      </Card>
    </Box>
  );
}
