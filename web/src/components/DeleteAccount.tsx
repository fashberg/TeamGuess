"use client";
// Settings → Security → "Delete account" (self-service, manual sign-in accounts only). The dialog explains the
// soft delete (hidden immediately, purged after 30 days, restored by signing in again with the same address) and
// asks for a random 6-digit code from the server (POST /api/me/delete/start). After POST /api/me/delete every
// session is gone → goodbye page.
import { useState } from "react";
import { useTranslations } from "next-intl";
import { useRouter } from "next/navigation";
import {
  Alert, Box, Button, CircularProgress, DialogActions, DialogContent, DialogTitle, Stack, TextField, Typography,
} from "@mui/material";
import { api, errorCode } from "@/lib/api";
import { useDeleteAccountMutation, useDeleteAccountStartMutation } from "@/lib/authApi";
import { useAppDispatch } from "@/lib/hooks";
import GuardedDialog from "@/components/GuardedDialog";

/** Refusal reasons that still show the item (with an explanation instead of the button). */
const EXPLAINED = ["last_admin", "super_admin"];

/** Shown for "" (allowed) and the explained refusals; every other reason hides the item. */
export const showDeleteAccount = (reason: string | undefined) => reason !== undefined && (reason === "" || EXPLAINED.includes(reason));

export default function DeleteAccount({ blocked }: { blocked: string }) {
  const t = useTranslations("accountDeletion");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const [start, startState] = useDeleteAccountStartMutation();
  const [del, delState] = useDeleteAccountMutation();
  const [open, setOpen] = useState(false);
  const [code, setCode] = useState<string | null>(null);
  const [days, setDays] = useState(30);
  const [input, setInput] = useState("");
  const [err, setErr] = useState<string | null>(null);

  const message = (x: unknown) => {
    const c = errorCode(x);
    if (c === "invalid_code") {
      const left = (x as { data?: { attemptsLeft?: number } }).data?.attemptsLeft ?? 0;
      return t("errors.invalid_code", { left });
    }
    return c && t.has(`errors.${c}`) ? t(`errors.${c}`) : t("errors.generic");
  };
  const begin = async () => {
    setErr(null);
    setInput("");
    setCode(null);
    setOpen(true);
    try {
      const r = await start().unwrap();
      setCode(r.code);
      if (r.retentionDays) setDays(r.retentionDays);
    } catch (x) { setErr(message(x)); }
  };
  const confirm = async () => {
    setErr(null);
    try {
      await del(input).unwrap();
      router.replace("/goodbye"); // before the reset, so the app layout doesn't bounce to the sign-in first
      dispatch(api.util.resetApiState());
    } catch (x) {
      const c = errorCode(x);
      if (c === "code_expired" || c === "too_many_attempts") setCode(null); // a new code is needed
      setErr(message(x));
    }
  };
  const digits = input.replace(/\D/g, "");

  return (
    <Box data-testid="delete-account">
      <Typography sx={{ fontWeight: 600 }}>{t("title")}</Typography>
      <Typography variant="body2" color="text.secondary">{t("hint")}</Typography>
      {blocked ? (
        <Alert severity="info" sx={{ mt: 1 }} data-testid="delete-account-blocked">
          {t.has(`blocked.${blocked}`) ? t(`blocked.${blocked}`) : t(`errors.${blocked}`)}
        </Alert>
      ) : (
        <Button variant="outlined" color="error" sx={{ mt: 1 }} onClick={begin} data-testid="delete-account-start">{t("button")}</Button>
      )}
      <GuardedDialog open={open} onClose={() => setOpen(false)} fullWidth maxWidth="xs">
        <Box component="form" onSubmit={(e) => { e.preventDefault(); if (code && digits.length === 6) void confirm(); }}>
          <DialogTitle>{t("dialogTitle")}</DialogTitle>
          <DialogContent>
            <Stack spacing={2}>
              <Typography variant="body2">{t("intro")}</Typography>
              <Typography variant="body2">{t("restoreNote", { days })}</Typography>
              {startState.isLoading && <CircularProgress size={24} sx={{ alignSelf: "center" }} />}
              {code && (
                <>
                  <Typography sx={{ fontWeight: 600 }} data-testid="delete-account-code">
                    {t("codePrompt", { code })}
                  </Typography>
                  <TextField label={t("codeLabel")} value={input} autoFocus autoComplete="off"
                    onChange={(e) => setInput(e.target.value)}
                    slotProps={{ htmlInput: { inputMode: "numeric", maxLength: 7, "data-testid": "delete-account-input" } }} />
                </>
              )}
              {err && <Alert severity="error" data-testid="delete-account-error">{err}</Alert>}
            </Stack>
          </DialogContent>
          <DialogActions>
            <Button onClick={() => setOpen(false)}>{t("cancel")}</Button>
            {code ? (
              <Button type="submit" variant="contained" color="error" disabled={digits.length !== 6 || delState.isLoading}
                startIcon={delState.isLoading ? <CircularProgress size={16} color="inherit" /> : undefined}
                data-testid="delete-account-confirm">{t("confirm")}</Button>
            ) : !startState.isLoading && (
              <Button variant="contained" color="error" onClick={begin}>{t("button")}</Button>
            )}
          </DialogActions>
        </Box>
      </GuardedDialog>
    </Box>
  );
}
