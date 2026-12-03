"use client";
// Fresh proof for an email-only session (signed in via email code / "play now" more than 10 minutes ago): before the
// first password or a new passkey, a code goes to the account's address (/me/reauth/*) – a stolen 7-day cookie must
// not turn into permanent access.
import { useEffect, useRef, useState } from "react";
import { useTranslations } from "next-intl";
import { Alert, Button, CircularProgress, Stack, Typography } from "@mui/material";
import { useReauthStartMutation, useReauthVerifyMutation } from "@/lib/authApi";
import { PinInput, useManualError } from "./ManualAuth";

export default function ReauthStep({ email, onDone, onCancel }: { email: string; onDone: () => void; onCancel: () => void }) {
  const t = useTranslations("loginLevels.reauth");
  const tm = useTranslations("manual");
  const msg = useManualError();
  const [start, startState] = useReauthStartMutation();
  const [verify, verifyState] = useReauthVerifyMutation();
  const [sentAt, setSentAt] = useState<number | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const [pin, setPin] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const started = useRef(false);

  const send = async () => {
    setErr(null);
    try {
      await start().unwrap();
      setSentAt(Date.now());
      setPin("");
    } catch (e) { setErr(msg(e)); }
  };
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    void send();
  });
  useEffect(() => { const id = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(id); }, []);

  const check = async (code = pin) => {
    if (code.length !== 6 || verifyState.isLoading) return;
    setErr(null);
    try {
      await verify(code).unwrap();
      onDone();
    } catch (e) {
      const d = (e as { data?: { error?: string; attemptsLeft?: number } }).data;
      setErr(msg(e) + (typeof d?.attemptsLeft === "number" ? ` ${tm("attemptsLeft", { count: d.attemptsLeft })}` : ""));
      setPin("");
      if (d?.error === "code_expired" || d?.error === "too_many_attempts") setSentAt(null);
    }
  };

  return (
    <Stack component="form" spacing={2} onSubmit={(e) => { e.preventDefault(); void check(); }} data-testid="reauth-step">
      <Typography variant="body2" color="text.secondary">{t("intro", { email })}</Typography>
      {startState.isLoading && !sentAt && <CircularProgress size={24} sx={{ alignSelf: "center" }} />}
      {sentAt && <PinInput value={pin} onChange={(v) => { setPin(v); setErr(null); }} onComplete={(v) => void check(v)} disabled={verifyState.isLoading} error={!!err} />}
      {err && <Alert severity="error" data-testid="reauth-error">{err}</Alert>}
      <Stack direction="row" spacing={1} sx={{ justifyContent: "space-between", flexWrap: "wrap" }}>
        <Button onClick={onCancel}>{tm("back")}</Button>
        <Stack direction="row" spacing={1}>
          <Button size="small" onClick={() => void send()} disabled={startState.isLoading || (!!sentAt && now - sentAt < 30_000)}>{tm("resend")}</Button>
          {sentAt && (
            <Button type="submit" variant="contained" disabled={pin.length !== 6 || verifyState.isLoading} data-testid="reauth-verify"
              startIcon={verifyState.isLoading ? <CircularProgress size={16} color="inherit" /> : undefined}>{tm("verify")}</Button>
          )}
        </Stack>
      </Stack>
    </Stack>
  );
}
