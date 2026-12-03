"use client";
// Login for manual tenants: email + password (weak password: plus an email code), email code (6 digits) → "play now"
// or set a password/passkey, password reset, TOTP if needed.
import { useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, CircularProgress, Divider, Link as MuiLink, Stack, TextField, Typography } from "@mui/material";
import LockRoundedIcon from "@mui/icons-material/LockRounded";
import MailOutlineRoundedIcon from "@mui/icons-material/MailOutlineRounded";
import { api, errorCode, useLocalLoginMutation } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import { type EmailVerifyResult, type LoginResult, useEmailPasswordMutation, useEmailStartMutation, useEmailVerifyMutation } from "@/lib/manualApi";
import { type LoginStepResult, useLocalLoginCodeMutation } from "@/lib/authApi";
import AccessChoice from "./AccessChoice";
import { PasswordMeter, usePasswordStrength } from "./PasswordStrength";
import type { ChallengeResponse } from "@/lib/types";
import TotpStep from "@/components/TotpStep";
import PasskeyLoginButton from "@/components/PasskeyLogin";
import { markPasswordLogin, usePasskeysAvailable } from "@/lib/passkey";

const LEN = 6;

/** Error code → text (manual.errors.*, otherwise errors.*). */
export function useManualError() {
  const t = useTranslations("manual.errors");
  const te = useTranslations("errors");
  return (e: unknown) => {
    const status = (e as { status?: number | string })?.status;
    const c = errorCode(e) ?? (status === "FETCH_ERROR" ? "network" : undefined);
    if (c && t.has(c)) return t(c);
    if (c && te.has(c)) return te(c);
    return c ? `${te("default")} (${c})` : te("default");
  };
}

/** 6 separate digit fields: auto-advance, backspace goes back, pasting "123456" / "123 456" / "123-456" fills all. */
export function PinInput({ value, onChange, onComplete, disabled, error, autoFocus = true }: {
  value: string; onChange: (v: string) => void; onComplete?: (v: string) => void; disabled?: boolean; error?: boolean; autoFocus?: boolean;
}) {
  const refs = useRef<(HTMLInputElement | null)[]>([]);
  // Position-exact cells (clearing a cell in the middle shifts nothing); reset when the value is cleared externally
  const [digits, setDigits] = useState<string[]>(() => Array.from({ length: LEN }, (_, i) => value[i] ?? ""));
  useEffect(() => { if (value === "") setDigits(Array(LEN).fill("")); }, [value]);
  const update = (next: string[]) => {
    setDigits(next);
    const v = next.join("");
    onChange(v);
    if (next.every(Boolean)) onComplete?.(v);
  };
  const focus = (i: number) => { const el = refs.current[Math.max(0, Math.min(LEN - 1, i))]; el?.focus(); el?.select(); };
  useEffect(() => { if (autoFocus) focus(0); }, [autoFocus]);

  const fill = (from: number, raw: string) => {
    const d = raw.replace(/\D/g, "");
    if (!d) return;
    // A complete code (paste/autofill) always replaces everything
    const start = d.length >= LEN ? 0 : from;
    const next = digits.slice();
    for (let k = 0; k < d.length && start + k < LEN; k++) next[start + k] = d[k];
    update(next);
    focus(Math.min(LEN - 1, start + d.length));
  };

  return (
    <Stack direction="row" spacing={{ xs: 0.75, sm: 1 }} sx={{ justifyContent: "center" }} data-testid="pin-input">
      {digits.map((d, i) => (
        <Box key={i} component="input" ref={(el: HTMLInputElement | null) => { refs.current[i] = el; }}
          value={d} disabled={disabled} inputMode="numeric" pattern="[0-9]*"
          autoComplete={i === 0 ? "one-time-code" : "off"} aria-label={`Ziffer ${i + 1}`} data-testid={`pin-${i}`}
          onChange={(e: React.ChangeEvent<HTMLInputElement>) => {
            const raw = e.target.value.replace(/\D/g, "");
            if (!raw) { const next = digits.slice(); next[i] = ""; update(next); return; }
            if (raw.length >= LEN) { fill(0, raw); return; } // autofill / pasted code
            if (raw.length === 2 && d) { fill(i, raw[0] === d ? raw[1] : raw[0]); return; } // digit overwritten
            fill(i, raw);
          }}
          onPaste={(e: React.ClipboardEvent<HTMLInputElement>) => { e.preventDefault(); fill(i, e.clipboardData.getData("text")); }}
          onKeyDown={(e: React.KeyboardEvent<HTMLInputElement>) => {
            if (e.key === "Backspace") {
              e.preventDefault();
              const next = digits.slice();
              if (next[i]) next[i] = "";
              else if (i > 0) { next[i - 1] = ""; focus(i - 1); }
              update(next);
            } else if (e.key === "ArrowLeft") { e.preventDefault(); focus(i - 1); }
            else if (e.key === "ArrowRight") { e.preventDefault(); focus(i + 1); }
          }}
          onFocus={(e: React.FocusEvent<HTMLInputElement>) => e.target.select()}
          sx={{
            width: { xs: 42, sm: 48 }, height: { xs: 52, sm: 58 }, textAlign: "center", fontSize: 26, fontWeight: 700, fontFamily: "inherit",
            borderRadius: 2, border: 2, borderColor: error ? "error.main" : d ? "primary.main" : "divider", bgcolor: "background.paper",
            color: "text.primary", outline: "none", p: 0, transition: "border-color .15s",
            "&:focus": { borderColor: "primary.main", boxShadow: (th) => `0 0 0 3px ${th.palette.primary.main}33` },
            ...(i === 2 ? { mr: { xs: "6px !important", sm: "10px !important" } } : {}),
          }} />
      ))}
    </Stack>
  );
}

/**
 * Request and verify an email code. With lockedEmail the email input is skipped (e.g. password reset in settings).
 */
export function EmailCodeStep({ tenant, initialEmail = "", lockedEmail, intro, onVerified, onCancel }: {
  tenant: string; initialEmail?: string; lockedEmail?: string; intro?: string;
  onVerified: (r: EmailVerifyResult) => void; onCancel?: () => void;
}) {
  const t = useTranslations("manual");
  const locale = useLocale();
  const msg = useManualError();
  const [email, setEmail] = useState(lockedEmail ?? initialEmail);
  const [sent, setSent] = useState<{ at: number; expiresIn: number } | null>(null);
  const [pin, setPin] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [attemptsLeft, setAttemptsLeft] = useState<number | null>(null);
  const [now, setNow] = useState(Date.now());
  const [start, startState] = useEmailStartMutation();
  const [verify, verifyState] = useEmailVerifyMutation();
  const autoSent = useRef(false);

  useEffect(() => {
    if (!sent) return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [sent]);

  const send = async () => {
    setErr(null);
    setAttemptsLeft(null);
    try {
      const r = await start({ tenant, email: email.trim(), lang: locale === "en" ? "en" : "de" }).unwrap();
      setSent({ at: Date.now(), expiresIn: r.expiresIn });
      setNow(Date.now());
      setPin("");
    } catch (e) {
      setErr(msg(e));
    }
  };
  // With a fixed address (settings) send immediately
  useEffect(() => {
    if (lockedEmail && !autoSent.current) { autoSent.current = true; void send(); }
  });

  const check = async (code = pin) => {
    if (code.length !== LEN || verifyState.isLoading) return;
    setErr(null);
    try {
      onVerified(await verify({ tenant, email: email.trim(), pin: code }).unwrap());
    } catch (e) {
      const d = (e as { data?: { error?: string; attemptsLeft?: number } }).data;
      setAttemptsLeft(typeof d?.attemptsLeft === "number" ? d.attemptsLeft : null);
      setErr(msg(e));
      setPin("");
      if (d?.error === "code_expired" || d?.error === "too_many_attempts") setSent(null);
    }
  };

  const remaining = sent ? Math.max(0, Math.round((sent.at + sent.expiresIn * 1000 - now) / 1000)) : 0;
  const canResend = sent ? now - sent.at > 30_000 : true;

  if (!sent) {
    return (
      <Stack component="form" spacing={2} onSubmit={(e) => { e.preventDefault(); void send(); }}>
        {intro && <Typography color="text.secondary">{intro}</Typography>}
        {!lockedEmail && (
          <TextField type="email" label={t("email")} value={email} onChange={(e) => setEmail(e.target.value)} required autoComplete="email" autoFocus
            slotProps={{ htmlInput: { "data-testid": "code-email" } }} />
        )}
        {err && <Alert severity="error" data-testid="code-error">{err}</Alert>}
        {(!lockedEmail || err) && (
          <Button type="submit" variant="contained" size="large" startIcon={startState.isLoading ? <CircularProgress size={16} color="inherit" /> : <MailOutlineRoundedIcon />}
            disabled={startState.isLoading || !email.includes("@")} data-testid="code-send">{t("sendCode")}</Button>
        )}
        {lockedEmail && startState.isLoading && <CircularProgress sx={{ alignSelf: "center" }} />}
        {onCancel && <Button onClick={onCancel} color="inherit">{t("back")}</Button>}
      </Stack>
    );
  }

  return (
    <Stack component="form" spacing={2} onSubmit={(e) => { e.preventDefault(); void check(); }}>
      <Typography sx={{ fontWeight: 700 }}>{t("codeTitle")}</Typography>
      <Typography variant="body2" color="text.secondary">{t("codeSent", { email: email.trim() })}</Typography>
      <PinInput value={pin} onChange={(v) => { setPin(v); setErr(null); }} onComplete={(v) => void check(v)} disabled={verifyState.isLoading} error={!!err} />
      <Typography variant="caption" color="text.secondary" sx={{ textAlign: "center" }}>
        {remaining > 0 ? t("codeValid", { min: Math.floor(remaining / 60), sec: String(remaining % 60).padStart(2, "0") }) : t("codeExpiredHint")}
      </Typography>
      {err && <Alert severity="error" data-testid="code-error">{err}{attemptsLeft !== null && <> {t("attemptsLeft", { count: attemptsLeft })}</>}</Alert>}
      <Button type="submit" variant="contained" size="large" disabled={pin.length !== LEN || verifyState.isLoading} data-testid="code-verify"
        startIcon={verifyState.isLoading ? <CircularProgress size={16} color="inherit" /> : undefined}>{t("verify")}</Button>
      <Stack direction="row" sx={{ justifyContent: "space-between" }}>
        <Button size="small" color="inherit" onClick={() => { setSent(null); setErr(null); if (lockedEmail) onCancel?.(); }}>
          {lockedEmail ? t("back") : t("changeEmail")}</Button>
        <Button size="small" onClick={send} disabled={!canResend || startState.isLoading}>{t("resend")}</Button>
      </Stack>
      <Typography variant="caption" color="text.secondary">{t("spamHint")}</Typography>
    </Stack>
  );
}

/** Set password (after code/link). Result: session or admin TOTP setup. */
export function SetPasswordStep({ setup, onDone, redirectTo = "/" }: { setup: EmailVerifyResult; onDone?: () => void; redirectTo?: string }) {
  const t = useTranslations("manual");
  const msg = useManualError();
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [code, setCode] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [challenge, setChallenge] = useState<ChallengeResponse | null>(null);
  const [save, state] = useEmailPasswordMutation();
  const min = setup.passwordMinLength || 10;
  const strength = usePasswordStrength(pw, { setup: setup.setup, context: [setup.email.split("@")[0]], min });
  if (challenge) return <TotpStep challenge={challenge} redirectTo={redirectTo} />;

  const tooShort = pw.length > 0 && pw.length < min;
  const mismatch = pw2.length > 0 && pw !== pw2;
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      const r: LoginResult = await save({ setup: setup.setup, password: pw, code: setup.totpRequired ? code : undefined }).unwrap();
      if (r.challenge) { setChallenge(r as ChallengeResponse); return; }
      dispatch(api.util.resetApiState());
      if (onDone) onDone(); else router.replace(redirectTo);
    } catch (x) {
      setErr(msg(x));
    }
  };
  return (
    <Stack component="form" spacing={2} onSubmit={submit} data-testid="set-password">
      <Typography sx={{ fontWeight: 700 }}>{setup.hasPassword ? t("newPasswordTitle") : t("setPasswordTitle")}</Typography>
      <Typography variant="body2" color="text.secondary">{t("setPasswordHint", { email: setup.email })}</Typography>
      {/* For password managers: include the username */}
      <input type="email" name="username" autoComplete="username" value={setup.email} readOnly hidden />
      <TextField label={t("newPassword")} type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="new-password" required autoFocus
        error={tooShort} helperText={!pw ? t("passwordMin", { min }) : undefined} slotProps={{ htmlInput: { maxLength: 200, "data-testid": "new-password" } }} />
      <PasswordMeter strength={strength} tooShort={tooShort} />
      <TextField label={t("repeatPassword")} type="password" value={pw2} onChange={(e) => setPw2(e.target.value)} autoComplete="new-password" required
        error={mismatch} helperText={mismatch ? t("passwordMismatch") : " "} slotProps={{ htmlInput: { maxLength: 200, "data-testid": "repeat-password" } }} />
      {setup.totpRequired && (
        <TextField label={t("totpCode")} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))} required
          helperText={t("totpCodeHint")} slotProps={{ htmlInput: { inputMode: "numeric", autoComplete: "one-time-code", "data-testid": "totp-code" } }} />
      )}
      {err && <Alert severity="error" data-testid="password-error">{err}</Alert>}
      <Button type="submit" variant="contained" size="large" data-testid="password-save"
        disabled={state.isLoading || pw.length < min || pw !== pw2 || (setup.totpRequired && code.length !== 6)}
        startIcon={state.isLoading ? <CircularProgress size={16} color="inherit" /> : <LockRoundedIcon />}>{t("savePassword")}</Button>
    </Stack>
  );
}

/**
 * After the email code/link: "forgot" (and accounts with TOTP) set a new password; a code sign-in of an account
 * that has a password signs in right away (email-only session); otherwise "play now" or set a password/passkey.
 */
export function VerifiedStep({ setup, intent, redirectTo = "/" }: { setup: EmailVerifyResult; intent?: "code" | "forgot" | "first"; redirectTo?: string }) {
  const t = useTranslations("loginLevels");
  const msg = useManualError();
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [save] = useEmailPasswordMutation();
  const playAllowed = setup.playAvailable ?? !setup.totpRequired;
  const auto = intent === "code" && setup.hasPassword && playAllowed;
  const [autoState, setAutoState] = useState<"idle" | "running" | "failed" | ChallengeResponse>(auto ? "running" : "idle");
  const [autoErr, setAutoErr] = useState<string | null>(null);
  const started = useRef(false);
  useEffect(() => {
    if (!auto || started.current) return;
    started.current = true;
    save({ setup: setup.setup, mode: "play" }).unwrap().then((r) => {
      if (r.challenge && r.stage) { setAutoState(r as ChallengeResponse); return; }
      dispatch(api.util.resetApiState());
      router.replace(redirectTo);
    }).catch((e) => { setAutoErr(msg(e)); setAutoState("failed"); });
  }, [auto, save, setup.setup, dispatch, router, redirectTo, msg]);

  if (typeof autoState === "object") return <TotpStep challenge={autoState} redirectTo={redirectTo} />;
  if (autoState === "running") {
    return <Stack spacing={1} sx={{ alignItems: "center" }} data-testid="code-signing-in"><CircularProgress /><Typography color="text.secondary">{t("signingIn")}</Typography></Stack>;
  }
  if (intent === "forgot" || !playAllowed) return <SetPasswordStep setup={setup} redirectTo={redirectTo} />;
  return (
    <Stack spacing={2} data-testid="set-password">
      <Typography sx={{ fontWeight: 700 }}>{t("choiceTitle")}</Typography>
      <Typography variant="body2" color="text.secondary">{t("choiceText", { email: setup.email })}</Typography>
      <AccessChoice testPrefix="setup" email={setup.email} minLength={setup.passwordMinLength || 10} setup={setup.setup}
        context={[setup.email.split("@")[0]]} redirectTo={redirectTo} error={autoErr}
        onPlay={() => save({ setup: setup.setup, mode: "play" }).unwrap()}
        onPassword={(password) => save({ setup: setup.setup, password }).unwrap()}
        onError={msg} />
    </Stack>
  );
}

/** Second step after a correct but weak password: the code the server just mailed. Result: session (or TOTP). */
export function LoginCodeStep({ challenge, email, onResend, onBack, redirectTo = "/" }: {
  challenge: string; email: string; onResend: () => Promise<string | null>; onBack: () => void; redirectTo?: string;
}) {
  const t = useTranslations("loginLevels.loginCode");
  const tm = useTranslations("manual");
  const msg = useManualError();
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [current, setCurrent] = useState(challenge);
  const [pin, setPin] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [sentAt, setSentAt] = useState(() => Date.now());
  const [now, setNow] = useState(() => Date.now());
  const [totp, setTotp] = useState<ChallengeResponse | null>(null);
  const [verify, state] = useLocalLoginCodeMutation();
  useEffect(() => { const id = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(id); }, []);
  if (totp) return <TotpStep challenge={totp} redirectTo={redirectTo} />;

  const check = async (code = pin) => {
    if (code.length !== LEN || state.isLoading) return;
    setErr(null);
    try {
      const r: LoginStepResult = await verify({ challenge: current, pin: code }).unwrap();
      if (r.challenge && r.stage) { setTotp(r as ChallengeResponse); return; }
      dispatch(api.util.resetApiState());
      router.replace(redirectTo);
    } catch (e) {
      const d = (e as { data?: { attemptsLeft?: number } }).data;
      setErr(msg(e) + (typeof d?.attemptsLeft === "number" ? ` ${tm("attemptsLeft", { count: d.attemptsLeft })}` : ""));
      setPin("");
    }
  };
  return (
    <Stack component="form" spacing={2} onSubmit={(e) => { e.preventDefault(); void check(); }} data-testid="login-code-step">
      <Typography sx={{ fontWeight: 700 }}>{t("title")}</Typography>
      <Typography variant="body2" color="text.secondary">{t("text", { email })}</Typography>
      <PinInput value={pin} onChange={(v) => { setPin(v); setErr(null); }} onComplete={(v) => void check(v)} disabled={state.isLoading} error={!!err} />
      {err && <Alert severity="error" data-testid="login-code-error">{err}</Alert>}
      <Button type="submit" variant="contained" size="large" disabled={pin.length !== LEN || state.isLoading} data-testid="login-code-verify"
        startIcon={state.isLoading ? <CircularProgress size={16} color="inherit" /> : undefined}>{tm("verify")}</Button>
      <Stack direction="row" sx={{ justifyContent: "space-between" }}>
        <Button size="small" color="inherit" onClick={onBack}>{tm("back")}</Button>
        <Button size="small" disabled={now - sentAt < 30_000} onClick={async () => {
          setErr(null);
          const next = await onResend();
          if (next) { setCurrent(next); setSentAt(Date.now()); setPin(""); }
        }}>{tm("resend")}</Button>
      </Stack>
      <Typography variant="caption" color="text.secondary">{t("hint")}</Typography>
      <Typography variant="caption" color="text.secondary">{tm("spamHint")}</Typography>
    </Stack>
  );
}

type Mode = "password" | "code" | "forgot" | "first";

/** Complete login for a manual tenant (login page /login/<slug> and single-tenant /login). */
export default function ManualLogin({ tenant, allowNewUsers, initialEmail = "", initialMode = "password", family, invited }: {
  tenant: string; allowNewUsers?: boolean; initialEmail?: string;
  /** Opened via a tenant invite link (?ref=): new accounts are allowed for any address. */
  invited?: boolean;
  /** Family tenant: no company e-mail wording. */
  family?: boolean;
  /** "first": start with the first sign-in (email code → set password), e.g. from an invitation link (?first=1). */
  initialMode?: Mode;
}) {
  const t = useTranslations("manual");
  const msg = useManualError();
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [mode, setMode] = useState<Mode>(initialMode);
  const [login, setLogin] = useState(initialEmail);
  const [password, setPassword] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [challenge, setChallenge] = useState<ChallengeResponse | null>(null);
  const [setup, setSetup] = useState<EmailVerifyResult | null>(null);
  const [codeChallenge, setCodeChallenge] = useState<string | null>(null);
  const [doLogin, state] = useLocalLoginMutation();
  const passkeys = usePasskeysAvailable();

  if (challenge) return <TotpStep challenge={challenge} redirectTo="/" />;
  if (setup) return <VerifiedStep setup={setup} intent={mode === "password" ? undefined : mode} />;
  if (codeChallenge) {
    return <LoginCodeStep challenge={codeChallenge} email={login.trim()} onBack={() => { setCodeChallenge(null); setPassword(""); }}
      onResend={async () => {
        try {
          const r = await doLogin({ login: login.trim(), password, tenant }).unwrap();
          return r.codeRequired && r.challenge ? r.challenge : null;
        } catch { return null; }
      }} />;
  }

  if (mode !== "password") {
    const intro = mode === "forgot" ? t("forgotIntro") : mode === "first" ? (invited ? t("firstIntroInvited") : family ? t("firstIntroFamily") : allowNewUsers ? t("firstIntroOpen") : t("firstIntro")) : t("codeIntro");
    return (
      <Stack spacing={2}>
        <Typography variant="h6">{t(`modeTitle.${mode}`)}</Typography>
        <EmailCodeStep tenant={tenant} initialEmail={login.includes("@") ? login : ""} intro={intro}
          onVerified={setSetup} onCancel={() => setMode("password")} />
      </Stack>
    );
  }

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      const r = await doLogin({ login: login.trim(), password, tenant }).unwrap();
      markPasswordLogin(); // password accepted: the app may suggest adding a passkey afterwards
      if (r.codeRequired && r.challenge) { setCodeChallenge(r.challenge); return; } // weak password → email code
      if (r.challenge) { setChallenge(r as ChallengeResponse); return; }
      dispatch(api.util.resetApiState());
      router.replace("/");
    } catch (x) {
      setErr(msg(x));
    }
  };

  return (
    <Stack spacing={2} data-testid="manual-login">
      <PasskeyLoginButton />
      <Stack component="form" spacing={2} onSubmit={submit}>
        <TextField type="email" label={t("email")} value={login} onChange={(e) => setLogin(e.target.value)} required autoComplete="username webauthn"
          slotProps={{ htmlInput: { "data-testid": "manual-email" } }} />
        <TextField type="password" label={t("password")} value={password} onChange={(e) => setPassword(e.target.value)} required autoComplete="current-password"
          slotProps={{ htmlInput: { "data-testid": "manual-password" } }} />
        {err && <Alert severity="error" data-testid="manual-error">{err}</Alert>}
        <Button type="submit" variant={passkeys ? "outlined" : "contained"} size="large" startIcon={<LockRoundedIcon />} disabled={state.isLoading} data-testid="manual-submit">
          {t("signIn")}
        </Button>
        <MuiLink component="button" type="button" variant="body2" onClick={() => setMode("forgot")} sx={{ alignSelf: "flex-end" }} data-testid="manual-forgot">
          {t("forgot")}
        </MuiLink>
      </Stack>
      <Divider>{t("or")}</Divider>
      <Button variant="outlined" size="large" startIcon={<MailOutlineRoundedIcon />} onClick={() => setMode("code")} data-testid="manual-code">
        {t("withCode")}
      </Button>
      <Box sx={{ textAlign: "center" }}>
        <Typography variant="body2" color="text.secondary" component="span">{allowNewUsers ? t("firstHereOpen") : t("firstHere")} </Typography>
        <MuiLink component="button" type="button" variant="body2" onClick={() => setMode("first")} data-testid="manual-first">
          {allowNewUsers ? t("register") : t("activate")}
        </MuiLink>
      </Box>
    </Stack>
  );
}
