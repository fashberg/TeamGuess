"use client";
import { useState } from "react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Stack, TextField, Typography } from "@mui/material";
import { api, errorCode, useLocalTotpMutation } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import type { ChallengeResponse } from "@/lib/types";

/** Second factor: setup (QR code) or TOTP code prompt. */
export default function TotpStep({ challenge, redirectTo = "/admin" }: { challenge: ChallengeResponse; redirectTo?: string }) {
  const t = useTranslations("adminLogin");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [code, setCode] = useState("");
  const [verify, state] = useLocalTotpMutation();
  const [err, setErr] = useState<string | null>(null);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      await verify({ challenge: challenge.challenge, code }).unwrap();
      dispatch(api.util.resetApiState());
      router.replace(redirectTo);
    } catch (x) {
      setErr(errorCode(x) ?? "error");
      setCode("");
    }
  };

  return (
    <Stack component="form" onSubmit={submit} spacing={2}>
      {challenge.stage === "enroll" ? (
        <>
          <Typography sx={{ fontWeight: 700 }}>{t("enrollTitle")}</Typography>
          <Typography variant="body2" color="text.secondary">{t("enrollHint")}</Typography>
          {challenge.qr && (
            <Box sx={{ alignSelf: "center", p: 1, bgcolor: "#fff", borderRadius: 2 }}>
              <Box component="img" src={challenge.qr} alt="TOTP QR" sx={{ width: 200, height: 200, display: "block" }} data-testid="totp-qr" />
            </Box>
          )}
          <Typography variant="caption" color="text.secondary" sx={{ wordBreak: "break-all", textAlign: "center" }}>
            {t("manualKey")}: <strong>{challenge.secret}</strong>
          </Typography>
        </>
      ) : (
        <Typography sx={{ fontWeight: 700 }}>{t("codeTitle")}</Typography>
      )}
      <TextField label={t("code")} value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))} autoFocus
        slotProps={{ htmlInput: { inputMode: "numeric", autoComplete: "one-time-code", "data-testid": "totp-code" } }} />
      {err && <Alert severity="error">{t.has(`errors.${err}`) ? t(`errors.${err}`) : err}</Alert>}
      <Button type="submit" variant="contained" size="large" disabled={code.length !== 6 || state.isLoading}>{t("verify")}</Button>
    </Stack>
  );
}
