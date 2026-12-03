"use client";
// Security: sign-in level (none/weak/medium/strong/secure) with the session end of email-only sessions, set/change
// password with a live strength meter (manual tenants can also reset via email code), optional two-factor
// authentication, passkeys, sign out everywhere, delete the own account (DeleteAccount.tsx).
import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import {
  Alert, Box, Button, Card, CardContent, Chip, CircularProgress, Divider, IconButton, Stack, TextField, Typography,
} from "@mui/material";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import ShieldRoundedIcon from "@mui/icons-material/ShieldRounded";
import { useRouter } from "next/navigation";
import { useLocale } from "next-intl";
import { api, errorCode, useMeQuery } from "@/lib/api";
import type { Me } from "@/lib/types";
import {
  REAUTH_ERRORS, type PasswordStrength, type SecurityLevel, useLogoutAllMutation, useSetMyPasswordMutation,
} from "@/lib/authApi";
import { PasswordMeter, usePasswordStrength } from "@/components/manual/PasswordStrength";
import ReauthStep from "@/components/manual/ReauthStep";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import {
  type EmailVerifyResult, type Security, useMySecurityQuery, useTotpDisableMutation, useTotpEnableMutation, useTotpSetupMutation,
} from "@/lib/manualApi";
import { EmailCodeStep, SetPasswordStep, useManualError } from "@/components/manual/ManualAuth";
import { PasskeySettings } from "@/components/PasskeySettings";
import { usePasskeysAvailable } from "@/lib/passkey";
import DeleteAccount, { showDeleteAccount } from "@/components/DeleteAccount";

const OFFER_KEY = "tg_totp_offer_dismissed";

function TotpEnable({ onDone, onCancel }: { onDone: () => void; onCancel: () => void }) {
  const t = useTranslations("security");
  const ta = useTranslations("adminLogin");
  const msg = useManualError();
  const [setup, setupState] = useTotpSetupMutation();
  const [enable, enableState] = useTotpEnableMutation();
  const [data, setData] = useState<{ secret: string; qr: string } | null>(null);
  const [code, setCode] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const started = useRef(false);
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    setup().unwrap().then(setData).catch((e) => setErr(msg(e)));
  }, [setup, msg]);
  if (!data) return err ? <Alert severity="error">{err}</Alert> : setupState.isLoading ? <CircularProgress /> : null;
  return (
    <Stack component="form" spacing={2} onSubmit={async (e) => {
      e.preventDefault();
      setErr(null);
      try { await enable(code).unwrap(); onDone(); } catch (x) { setErr(msg(x)); setCode(""); }
    }}>
      <Typography variant="body2" color="text.secondary">{ta("enrollHint")}</Typography>
      <Box sx={{ alignSelf: "center", p: 1, bgcolor: "#fff", borderRadius: 2 }}>
        <Box component="img" src={data.qr} alt="TOTP QR" sx={{ width: 180, height: 180, display: "block" }} data-testid="totp-qr" />
      </Box>
      <Typography variant="caption" color="text.secondary" sx={{ wordBreak: "break-all", textAlign: "center" }}>
        {ta("manualKey")}: <strong>{data.secret}</strong>
      </Typography>
      <TextField label={ta("code")} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))} autoFocus
        slotProps={{ htmlInput: { inputMode: "numeric", autoComplete: "one-time-code", "data-testid": "totp-enable-code" } }} />
      {err && <Alert severity="error">{err}</Alert>}
      <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end" }}>
        <Button onClick={onCancel}>{t("cancel")}</Button>
        <Button type="submit" variant="contained" disabled={code.length !== 6 || enableState.isLoading}>{t("totpActivate")}</Button>
      </Stack>
    </Stack>
  );
}

const MIN_PASSWORD = 10;

const LEVEL_COLOR: Record<SecurityLevel, "default" | "error" | "warning" | "success"> = {
  none: "default", weak: "error", medium: "warning", strong: "success", secure: "success",
};

/** Account level: from /me/security, else /me, else derived (older backends: legacy passwords count as medium). */
export function securityLevel(sec: Security | undefined, me: Me | undefined): SecurityLevel | null {
  if (sec?.level) return sec.level;
  if (me?.security?.level) return me.security.level;
  if (!sec) return null;
  if (sec.totpEnabled || (sec.passkeyCount ?? 0) > 0) return "secure";
  return sec.hasPassword ? sec.passwordStrength ?? "medium" : "none";
}

/** Password form (new password + repeat + meter); `current` adds the current password (+ TOTP code if active). */
function PasswordForm({ email, current, totp, onDone, onCancel, onReauth }: {
  email: string; current: boolean; totp: boolean; onDone: (strength?: PasswordStrength) => void; onCancel: () => void;
  /** Setting a first password needs a fresh confirmation (403 reauth_required) → email code first. */
  onReauth?: () => void;
}) {
  const t = useTranslations("security");
  const tm = useTranslations("manual");
  const msg = useManualError();
  const [save, state] = useSetMyPasswordMutation();
  const [cur, setCur] = useState("");
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [code, setCode] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const strength = usePasswordStrength(pw, { context: [email.split("@")[0]], min: MIN_PASSWORD });
  const tooShort = pw.length > 0 && [...pw].length < MIN_PASSWORD;
  const mismatch = pw2.length > 0 && pw !== pw2;
  return (
    <Stack component="form" spacing={2} data-testid="change-password" onSubmit={async (e) => {
      e.preventDefault();
      setErr(null);
      try {
        const r = await save({ current: current ? cur : undefined, password: pw, code: totp ? code : undefined }).unwrap();
        onDone(r?.strength);
      } catch (x) {
        if (!current && onReauth && REAUTH_ERRORS.includes(errorCode(x) ?? "")) { onReauth(); return; }
        setErr(msg(x));
        setCode("");
      }
    }}>
      {current && <Typography variant="body2" color="text.secondary">{t("changeHint")}</Typography>}
      {/* For password managers: include the username */}
      <input type="email" name="username" autoComplete="username" value={email} readOnly hidden />
      {current && (
        <TextField label={t("currentPassword")} type="password" value={cur} onChange={(e) => setCur(e.target.value)} autoComplete="current-password"
          required autoFocus slotProps={{ htmlInput: { maxLength: 200, "data-testid": "current-password" } }} />
      )}
      <TextField label={tm("newPassword")} type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="new-password" required
        autoFocus={!current} error={tooShort} helperText={!pw ? tm("passwordMin", { min: MIN_PASSWORD }) : undefined}
        slotProps={{ htmlInput: { maxLength: 200, "data-testid": "new-password" } }} />
      <PasswordMeter strength={strength} tooShort={tooShort} />
      <TextField label={tm("repeatPassword")} type="password" value={pw2} onChange={(e) => setPw2(e.target.value)} autoComplete="new-password" required
        error={mismatch} helperText={mismatch ? tm("passwordMismatch") : " "} slotProps={{ htmlInput: { maxLength: 200, "data-testid": "repeat-password" } }} />
      {current && totp && (
        <TextField label={tm("totpCode")} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))} required
          helperText={tm("totpCodeHint")} slotProps={{ htmlInput: { inputMode: "numeric", autoComplete: "one-time-code", "data-testid": "totp-code" } }} />
      )}
      {err && <Alert severity="error" data-testid="password-error">{err}</Alert>}
      <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end" }}>
        <Button onClick={onCancel}>{t("cancel")}</Button>
        <Button type="submit" variant="contained" data-testid="password-save"
          disabled={state.isLoading || (current && !cur) || [...pw].length < MIN_PASSWORD || pw !== pw2 || (current && totp && code.length !== 6)}
          startIcon={state.isLoading ? <CircularProgress size={16} color="inherit" /> : undefined}>{tm("savePassword")}</Button>
      </Stack>
    </Stack>
  );
}

/** Level badge + one sentence, session end of email-only sessions, upgrade hint for none/weak. */
function LevelInfo({ level, expiresAt }: { level: SecurityLevel; expiresAt: string | null | undefined }) {
  const t = useTranslations("loginLevels");
  const locale = useLocale();
  return (
    <Box data-testid="security-level" data-level={level}>
      <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
        <Typography sx={{ fontWeight: 600, flex: 1 }}>{t("levelTitle")}</Typography>
        <Chip size="small" color={LEVEL_COLOR[level]} label={t(`level.${level}`)} data-testid="security-level-badge" />
      </Stack>
      <Typography variant="body2" color="text.secondary">{t(`levelText.${level}`)}</Typography>
      {expiresAt && (
        <Typography variant="body2" sx={{ mt: 0.5 }} data-testid="security-session-expiry">
          {t("sessionUntil", { date: new Date(expiresAt).toLocaleString(locale, { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }) })}
        </Typography>
      )}
      {(level === "none" || level === "weak") && <Alert severity="info" sx={{ mt: 1 }} data-testid="security-upgrade">{t(level === "none" ? "upgradeNone" : "upgradeWeak")}</Alert>}
    </Box>
  );
}

/** Ends every session of the account (this one too) → back to the sign-in. */
function LogoutEverywhere() {
  const t = useTranslations("loginLevels");
  const ts = useTranslations("security");
  const msg = useManualError();
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [logoutAll, state] = useLogoutAllMutation();
  const [confirm, setConfirm] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  return (
    <Box>
      <Typography sx={{ fontWeight: 600 }}>{t("logoutAll")}</Typography>
      <Typography variant="body2" color="text.secondary">{t("logoutAllHint")}</Typography>
      {!confirm ? (
        <Button variant="outlined" color="error" sx={{ mt: 1 }} onClick={() => setConfirm(true)} data-testid="logout-all">{t("logoutAll")}</Button>
      ) : (
        <Stack direction="row" spacing={1} sx={{ mt: 1, flexWrap: "wrap" }}>
          <Button onClick={() => setConfirm(false)}>{ts("cancel")}</Button>
          <Button variant="contained" color="error" disabled={state.isLoading} data-testid="logout-all-confirm"
            startIcon={state.isLoading ? <CircularProgress size={16} color="inherit" /> : undefined}
            onClick={async () => {
              setErr(null);
              try {
                await logoutAll().unwrap();
                dispatch(api.util.resetApiState());
                router.replace("/login");
              } catch (x) { setErr(msg(x)); }
            }}>{t("logoutAllConfirm")}</Button>
        </Stack>
      )}
      {err && <Alert severity="error" sx={{ mt: 1 }}>{err}</Alert>}
    </Box>
  );
}

export default function SecuritySettings() {
  const t = useTranslations("security");
  const ta = useTranslations("adminLogin");
  const msg = useManualError();
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const { data: sec } = useMySecurityQuery();
  const [disable, disableState] = useTotpDisableMutation();
  const tl = useTranslations("loginLevels");
  const [pwFlow, setPwFlow] = useState<"off" | "reauth" | "set" | "change" | "code" | EmailVerifyResult>("off");
  const [totp, setTotp] = useState<"off" | "enable" | "disable">("off");
  const [code, setCode] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const passkeys = usePasskeysAvailable();
  if (!me || !sec || me.visitor) return null;
  if (sec.ssoManaged) return ( // SSO tenant, non-admin: password, passkeys and MFA live at the identity provider
    <Card id="security" data-testid="security-settings">
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <ShieldRoundedIcon color="primary" />
          <Typography variant="h6">{t("title")}</Typography>
        </Stack>
        <Alert severity="info" data-testid="security-sso-managed">{t("ssoManaged")}</Alert>
      </CardContent>
    </Card>
  );
  const manual = sec.authMode === "manual";
  if (!manual && !sec.hasPassword) return null; // SSO-only accounts: nothing to manage
  const level = manual ? securityLevel(sec, me) : null;
  const strength = sec.passwordStrength ?? null;
  const saved = (st?: PasswordStrength) => {
    setPwFlow("off");
    dispatch(pushToast({ message: st ? t("passwordSavedStrength", { strength: tl(`strength.${st}`) }) : t("passwordChanged"), severity: "success" }));
  };

  return (
    <Card id="security" data-testid="security-settings">
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <ShieldRoundedIcon color="primary" />
          <Typography variant="h6">{t("title")}</Typography>
        </Stack>
        <Stack spacing={2}>
          {level && <><LevelInfo level={level} expiresAt={sec.sessionExpiresAt ?? me.security?.sessionExpiresAt} /><Divider /></>}
          <Box>
            <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
              <Typography sx={{ fontWeight: 600, flex: 1 }}>{t("password")}</Typography>
              {sec.hasPassword && strength && <Chip size="small" variant="outlined" label={tl(`strength.${strength}`)} data-testid="password-strength-chip" />}
            </Stack>
            <Typography variant="body2" color="text.secondary">
              {sec.hasPassword ? (manual ? t("passwordSet") : t("passwordSetLocal")) : t("passwordNotSet")}
            </Typography>
            {pwFlow === "off" && (
              <Stack direction="row" spacing={1} sx={{ mt: 1, flexWrap: "wrap", alignItems: "center" }}>
                <Button variant="outlined" onClick={() => setPwFlow(sec.hasPassword ? "change" : !manual ? "code" : sec.reauthRequired ? "reauth" : "set")} data-testid="security-password">
                  {sec.hasPassword ? t("changePassword") : t("setPassword")}
                </Button>
                {/* Forgot password: reset via email code (manual tenants only) */}
                {sec.hasPassword && manual && (
                  <Button onClick={() => setPwFlow("code")} data-testid="security-password-reset">{t("resetViaEmail")}</Button>
                )}
              </Stack>
            )}
            {(pwFlow === "change" || pwFlow === "set") && (
              <Box sx={{ mt: 1.5 }}>
                <PasswordForm email={me.user.email} current={pwFlow === "change"} totp={sec.totpEnabled} onCancel={() => setPwFlow("off")} onDone={saved}
                  onReauth={() => setPwFlow("reauth")} />
              </Box>
            )}
            {pwFlow === "reauth" && (
              <Box sx={{ mt: 1.5 }}>
                <ReauthStep email={me.user.email} onCancel={() => setPwFlow("off")} onDone={() => setPwFlow("set")} />
              </Box>
            )}
            {pwFlow === "code" && (
              <Box sx={{ mt: 1.5 }}>
                <EmailCodeStep tenant={me.tenant.slug} lockedEmail={me.user.email} intro={t("passwordIntro", { email: me.user.email })}
                  onVerified={setPwFlow} onCancel={() => setPwFlow("off")} />
              </Box>
            )}
            {typeof pwFlow === "object" && (
              <Box sx={{ mt: 1.5 }}>
                <SetPasswordStep setup={pwFlow} onDone={() => {
                  setPwFlow("off");
                  dispatch(pushToast({ message: t("passwordChanged"), severity: "success" }));
                }} />
              </Box>
            )}
          </Box>
          <Divider />
          <Box>
            <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
              <Typography sx={{ fontWeight: 600, flex: 1 }}>{t("totp")}</Typography>
              <Chip size="small" color={sec.totpEnabled ? "success" : "default"} label={sec.totpEnabled ? t("on") : t("off")} data-testid="totp-status" />
            </Stack>
            <Typography variant="body2" color="text.secondary">{t("totpHint")}</Typography>
            {!sec.hasPassword && <Alert severity="info" sx={{ mt: 1 }}>{t("totpNeedsPassword")}</Alert>}
            {sec.hasPassword && !sec.totpEnabled && totp === "off" && (
              <Button variant="outlined" sx={{ mt: 1 }} onClick={() => setTotp("enable")} data-testid="totp-enable">{t("totpEnable")}</Button>
            )}
            {totp === "enable" && (
              <Box sx={{ mt: 1.5 }}>
                <TotpEnable onCancel={() => setTotp("off")} onDone={() => {
                  setTotp("off");
                  dispatch(pushToast({ message: t("totpEnabled"), severity: "success" }));
                }} />
              </Box>
            )}
            {sec.totpEnabled && sec.totpRequired && <Alert severity="info" sx={{ mt: 1 }}>{t("totpRequired")}</Alert>}
            {sec.totpEnabled && !sec.totpRequired && totp === "off" && (
              <Button color="error" variant="outlined" sx={{ mt: 1 }} onClick={() => setTotp("disable")} data-testid="totp-disable">{t("totpDisable")}</Button>
            )}
            {totp === "disable" && (
              <Stack component="form" spacing={1.5} sx={{ mt: 1.5 }} onSubmit={async (e) => {
                e.preventDefault();
                setErr(null);
                try {
                  await disable(code).unwrap();
                  setTotp("off");
                  setCode("");
                  dispatch(pushToast({ message: t("totpDisabled"), severity: "success" }));
                } catch (x) { setErr(msg(x)); setCode(""); }
              }}>
                <Typography variant="body2">{t("totpDisableHint")}</Typography>
                <TextField label={ta("code")} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))} autoFocus
                  slotProps={{ htmlInput: { inputMode: "numeric", autoComplete: "one-time-code" } }} />
                {err && <Alert severity="error">{err}</Alert>}
                <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end" }}>
                  <Button onClick={() => { setTotp("off"); setErr(null); }}>{t("cancel")}</Button>
                  <Button type="submit" color="error" variant="contained" disabled={code.length !== 6 || disableState.isLoading}>{t("totpDisable")}</Button>
                </Stack>
              </Stack>
            )}
          </Box>
          {passkeys && sec.passkeys !== false && !me.impersonation && <><Divider /><PasskeySettings /></>}
          {manual && !me.impersonation && <><Divider /><LogoutEverywhere /></>}
          {manual && !me.impersonation && showDeleteAccount(sec.accountDeletion) && <><Divider /><DeleteAccount blocked={sec.accountDeletion ?? ""} /></>}
        </Stack>
      </CardContent>
    </Card>
  );
}

const UPGRADE_KEY = "tg_login_upgrade_dismissed";

/**
 * Profile hint: accounts without (or with a weak) password get a dismissible "set a password / passkey" hint
 * (stays signed in, no email codes); everyone else the TOTP offer.
 */
export function SecurityOffer() {
  const tl = useTranslations("loginLevels");
  const { data: me } = useMeQuery();
  const { data: sec } = useMySecurityQuery();
  const [dismissed, setDismissed] = useState(true);
  useEffect(() => {
    try { setDismissed(localStorage.getItem(UPGRADE_KEY) === "1"); } catch { setDismissed(false); }
  }, []);
  const level = securityLevel(sec, me);
  if (!level) return null;
  if (level !== "none" && level !== "weak") return <TotpOffer />;
  if (dismissed) return null;
  return (
    <Alert severity="info" icon={<ShieldRoundedIcon />} data-testid="security-offer"
      action={<>
        <Button color="inherit" size="small" component={Link} href="/settings#security">{tl("upgradeAction")}</Button>
        <IconButton size="small" color="inherit" aria-label="close"
          onClick={() => { setDismissed(true); try { localStorage.setItem(UPGRADE_KEY, "1"); } catch { /* ignore */ } }}>
          <CloseRoundedIcon fontSize="small" />
        </IconButton>
      </>}>
      {tl(level === "none" ? "offerNone" : "offerWeak")}
    </Alert>
  );
}

/** Subtle hint (profile): set up two-factor authentication – dismissible. */
export function TotpOffer() {
  const t = useTranslations("security");
  const { data: sec } = useMySecurityQuery();
  const [dismissed, setDismissed] = useState(true);
  useEffect(() => {
    try { setDismissed(localStorage.getItem(OFFER_KEY) === "1"); } catch { setDismissed(false); }
  }, []);
  if (!sec || dismissed || !sec.hasPassword || sec.totpEnabled || sec.ssoManaged) return null;
  return (
    <Alert severity="info" icon={<ShieldRoundedIcon />} data-testid="totp-offer"
      action={<>
        <Button color="inherit" size="small" component={Link} href="/settings#security">{t("offerAction")}</Button>
        <IconButton size="small" color="inherit" aria-label="close"
          onClick={() => { setDismissed(true); try { localStorage.setItem(OFFER_KEY, "1"); } catch { /* ignore */ } }}>
          <CloseRoundedIcon fontSize="small" />
        </IconButton>
      </>}>
      {t("offer")}
    </Alert>
  );
}
