"use client";
// After the email address is proven (personal invitation link, email code/link): "play now" (no password, signed in
// for 7 days) or "set a password / passkey" (stays signed in). A passkey needs a session, so that path signs in
// with "play" first and then registers the passkey (the backend then upgrades the session).
import { useState } from "react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, CircularProgress, Collapse, Divider, Stack, TextField, Typography } from "@mui/material";
import PlayArrowRoundedIcon from "@mui/icons-material/PlayArrowRounded";
import LockRoundedIcon from "@mui/icons-material/LockRounded";
import KeyRoundedIcon from "@mui/icons-material/KeyRounded";
import ExpandMoreRoundedIcon from "@mui/icons-material/ExpandMoreRounded";
import { api } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import type { LoginStepResult } from "@/lib/authApi";
import type { ChallengeResponse } from "@/lib/types";
import { defaultPasskeyName, isSilentWebAuthnError, passkeyErrorCode, usePasskeyRegister, usePasskeysAvailable } from "@/lib/passkey";
import TotpStep from "@/components/TotpStep";
import { PasswordMeter, usePasswordStrength } from "./PasswordStrength";

export default function AccessChoice({
  email, minLength = 10, playAllowed = true, onPlay, onPassword, onError, redirectTo = "/", testPrefix, invite, setup, context, error,
}: {
  email: string; minLength?: number;
  /** false: only the password path (e.g. accounts with TOTP). */
  playAllowed?: boolean;
  onPlay: () => Promise<LoginStepResult>;
  onPassword: (password: string) => Promise<LoginStepResult>;
  /** Error of a step (thrown by onPlay/onPassword) → text shown in the form; return null to handle it yourself. */
  onError: (e: unknown) => string | null;
  redirectTo?: string;
  /** data-testid prefix ("invite", "setup"). */
  testPrefix: string;
  /** Token for the public live strength check. */
  invite?: string; setup?: string;
  /** User context words (name, email local part) for the client estimate. */
  context?: string[];
  /** Error shown from outside (e.g. a failed automatic step). */
  error?: string | null;
}) {
  const t = useTranslations("loginLevels");
  const tm = useTranslations("manual");
  const tp = useTranslations("passkeys");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const passkeys = usePasskeysAvailable();
  const registerPasskey = usePasskeyRegister();
  const [open, setOpen] = useState(!playAllowed);
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [busy, setBusy] = useState<"play" | "password" | "passkey" | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [challenge, setChallenge] = useState<ChallengeResponse | null>(null);
  const [signedIn, setSignedIn] = useState(false); // passkey path: "play" session exists, passkey still missing
  const strength = usePasswordStrength(pw, { invite, setup, context, min: minLength });
  if (challenge) return <TotpStep challenge={challenge} redirectTo={redirectTo} />;

  const done = () => {
    dispatch(api.util.resetApiState()); // session is set – start like after a normal first login
    router.replace(redirectTo);
  };
  /** true = session set (continue), false = challenge shown. */
  const handle = (r: LoginStepResult) => {
    if (r?.challenge && r.stage) { setChallenge(r as ChallengeResponse); return false; }
    return true;
  };
  const run = async (kind: "play" | "password", fn: () => Promise<LoginStepResult>) => {
    setErr(null);
    setBusy(kind);
    try {
      if (handle(await fn())) done();
      else setBusy(null);
    } catch (e) {
      setErr(onError(e));
      setBusy(null);
    }
  };
  const passkey = async () => {
    setErr(null);
    setBusy("passkey");
    try {
      if (!signedIn) {
        if (!handle(await onPlay())) { setBusy(null); return; }
        setSignedIn(true);
      }
    } catch (e) {
      setErr(onError(e));
      setBusy(null);
      return;
    }
    try {
      await registerPasskey(defaultPasskeyName() || tp("defaultName"));
      done();
    } catch (e) {
      const code = passkeyErrorCode(e);
      setErr(isSilentWebAuthnError(e) ? null : tp.has(`errors.${code}`) ? tp(`errors.${code}`) : tp("errors.passkey_failed"));
      setBusy(null);
    }
  };

  const tooShort = pw.length > 0 && [...pw].length < minLength;
  const mismatch = pw2.length > 0 && pw !== pw2;

  // Passkey path: signed in already, passkey not stored (cancelled/failed) → retry or continue
  if (signedIn) {
    return (
      <Stack spacing={2} data-testid={`${testPrefix}-passkey-retry`}>
        <Alert severity="info">{t("passkeyFailed")}</Alert>
        {err && <Alert severity="error">{err}</Alert>}
        <Button variant="contained" size="large" startIcon={busy ? <CircularProgress size={16} color="inherit" /> : <KeyRoundedIcon />}
          disabled={!!busy} onClick={() => void passkey()}>{t("passkeyRetry")}</Button>
        <Button onClick={done} disabled={!!busy} data-testid={`${testPrefix}-continue`}>{t("continue")}</Button>
      </Stack>
    );
  }

  return (
    <Stack spacing={2} data-testid={`${testPrefix}-choice`}>
      {playAllowed && (
        <Box>
          <Button variant="contained" size="large" fullWidth disabled={!!busy} onClick={() => void run("play", onPlay)} data-testid={`${testPrefix}-play`}
            startIcon={busy === "play" ? <CircularProgress size={16} color="inherit" /> : <PlayArrowRoundedIcon />}>
            {t("play")}
          </Button>
          <Typography variant="caption" color="text.secondary" component="p" sx={{ mt: 0.75 }}>{t("playNote")}</Typography>
        </Box>
      )}
      {playAllowed && (
        <Button variant="outlined" size="large" fullWidth disabled={!!busy} onClick={() => setOpen((o) => !o)} aria-expanded={open}
          data-testid={`${testPrefix}-choose-password`}
          startIcon={<LockRoundedIcon />} endIcon={<ExpandMoreRoundedIcon sx={{ transform: open ? "rotate(180deg)" : "none", transition: "transform .2s" }} />}>
          {t("secure")}
        </Button>
      )}
      <Collapse in={open} unmountOnExit>
        <Stack spacing={2} sx={{ pt: playAllowed ? 0.5 : 0 }}>
          {playAllowed && <Typography variant="body2" color="text.secondary">{t("secureNote")}</Typography>}
          <Stack component="form" spacing={1.5} data-testid={`${testPrefix}-password-form`}
            onSubmit={(e) => { e.preventDefault(); if ([...pw].length >= minLength && pw === pw2) void run("password", () => onPassword(pw)); }}>
            {/* For password managers: include the username */}
            <input type="email" name="username" autoComplete="username" value={email} readOnly hidden />
            <TextField label={tm("newPassword")} type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="new-password"
              autoFocus={playAllowed} error={tooShort} helperText={!pw ? tm("passwordMin", { min: minLength }) : undefined}
              slotProps={{ htmlInput: { maxLength: 200, "data-testid": `${testPrefix}-password` } }} />
            <PasswordMeter strength={strength} tooShort={tooShort} testId={`${testPrefix}-strength`} />
            <TextField label={tm("repeatPassword")} type="password" value={pw2} onChange={(e) => setPw2(e.target.value)} autoComplete="new-password"
              error={mismatch} helperText={mismatch ? tm("passwordMismatch") : " "}
              slotProps={{ htmlInput: { maxLength: 200, "data-testid": `${testPrefix}-password2` } }} />
            <Typography variant="caption" color="text.secondary">{t("weakNote")}</Typography>
            <Button type="submit" variant={playAllowed ? "outlined" : "contained"} size="large" data-testid={`${testPrefix}-submit`}
              disabled={!!busy || [...pw].length < minLength || pw !== pw2}
              startIcon={busy === "password" ? <CircularProgress size={16} color="inherit" /> : <LockRoundedIcon />}>
              {t("passwordSave")}
            </Button>
          </Stack>
          {passkeys && playAllowed && (
            <>
              <Divider>{tm("or")}</Divider>
              <Box>
                <Button variant="outlined" size="large" fullWidth disabled={!!busy} onClick={() => void passkey()} data-testid={`${testPrefix}-passkey`}
                  startIcon={busy === "passkey" ? <CircularProgress size={16} color="inherit" /> : <KeyRoundedIcon />}>
                  {t("passkey")}
                </Button>
                <Typography variant="caption" color="text.secondary" component="p" sx={{ mt: 0.75 }}>{t("passkeyNote")}</Typography>
              </Box>
            </>
          )}
        </Stack>
      </Collapse>
      {(err || error) && <Alert severity="error" data-testid={`${testPrefix}-error`}>{err || error}</Alert>}
    </Stack>
  );
}
