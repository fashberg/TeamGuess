"use client";
// Email delivery (SMTP) – super admins only; emails for login codes and password resets of manual tenants.
import { useEffect, useState } from "react";
import { useTranslations } from "next-intl";
import {
  Alert, Box, Button, Card, CardContent, Chip, CircularProgress, FormControlLabel, MenuItem, Stack, Switch, TextField, Typography,
} from "@mui/material";
import MailOutlineRoundedIcon from "@mui/icons-material/MailOutlineRounded";
import { errorCode } from "@/lib/api";
import { type SmtpSettings as Smtp, useSaveSmtpMutation, useSmtpQuery, useTestSmtpMutation } from "@/lib/manualApi";
import { useErrorMessage } from "@/lib/useSafe";

type Form = Omit<Smtp, "hasPassword">;

export default function SmtpSettings({ ownEmail }: { ownEmail: string }) {
  const t = useTranslations("smtp");
  const tc = useTranslations("common");
  const errMsg = useErrorMessage();
  const { data, error, isLoading } = useSmtpQuery();
  const [save, saveState] = useSaveSmtpMutation();
  const [test, testState] = useTestSmtpMutation();
  const [form, setForm] = useState<Form | null>(null);
  const [password, setPassword] = useState("");
  const [to, setTo] = useState(ownEmail);
  const [saved, setSaved] = useState(false);
  const [fieldErr, setFieldErr] = useState<{ field?: string; msg: string } | null>(null);
  const [testResult, setTestResult] = useState<{ ok: boolean; text: string } | null>(null);

  useEffect(() => {
    if (!data) return;
    const s = data.settings;
    setForm({ enabled: s.enabled, host: s.host, port: s.port || 587, user: s.user, from: s.from, tls: s.tls || "starttls" });
    setPassword("");
  }, [data]);

  const notAvailable = (error as { status?: number } | undefined)?.status === 404;
  // Endpoint not available (yet): show the form anyway (saving then reports the error)
  useEffect(() => {
    if (notAvailable) setForm((f) => f ?? { enabled: false, host: "", port: 587, user: "", from: "", tls: "starttls" });
  }, [notAvailable]);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => { setForm((f) => f && { ...f, [k]: v }); setSaved(false); setFieldErr(null); };

  const submit = async () => {
    if (!form) return;
    setFieldErr(null);
    const body: Form & { password?: string } = { ...form, port: Number(form.port) || 0 };
    // no user name = no SMTP login (the server drops a stored password); with a user name a password is required
    if (!form.user.trim()) body.password = "";
    else if (password) body.password = password;
    else if (!data?.settings.hasPassword) { setFieldErr({ field: "password", msg: t("passwordRequired") }); return; }
    try {
      await save(body).unwrap();
      setSaved(true);
    } catch (e) {
      const d = (e as { data?: { error?: string; field?: string } }).data;
      setFieldErr(d?.error === "invalid_smtp" ? { field: d.field, msg: t("invalid", { field: d.field ? t(`fields.${d.field}`) : "?" }) } : { msg: errMsg(e) });
    }
  };

  const runTest = async () => {
    setTestResult(null);
    try {
      const r = await test({ to: to.trim() || undefined }).unwrap();
      setTestResult(r.ok ? { ok: true, text: t("testOk", { to: to.trim() || ownEmail }) } : { ok: false, text: t("testFailed", { error: r.error ?? "?" }) });
    } catch (e) {
      const d = (e as { data?: { error?: string; field?: string } }).data;
      if (d?.error === "invalid_smtp") { setTestResult({ ok: false, text: t("invalid", { field: d.field ? t(`fields.${d.field}`) : "?" }) }); return; }
      setTestResult({ ok: false, text: t("testFailed", { error: errorCode(e) ?? errMsg(e) }) });
    }
  };

  const hasUser = !!form?.user.trim();
  const fe = (field: string) => (fieldErr?.field === field ? { error: true } : {});

  return (
    <Card data-testid="smtp-card">
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1 }}>
          <MailOutlineRoundedIcon color="primary" />
          <Typography variant="h6" sx={{ flex: 1 }}>{t("title")}</Typography>
          {data && <Chip size="small" variant="outlined" label={t(`source.${data.source}`)} data-testid="smtp-source" />}
        </Stack>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>{t("intro")}</Typography>
        {isLoading && <CircularProgress size={24} />}
        {notAvailable && <Alert severity="warning">{t("notAvailable")}</Alert>}
        {error && !notAvailable && <Alert severity="error">{errMsg(error)}</Alert>}
        {form && (
          <Stack spacing={2}>
            <FormControlLabel control={<Switch checked={form.enabled} onChange={(e) => set("enabled", e.target.checked)} data-testid="smtp-enabled" />}
              label={t("enabled")} />
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
              <TextField label={t("fields.host")} value={form.host} onChange={(e) => set("host", e.target.value)} fullWidth {...fe("host")}
                placeholder="smtp.example.com" slotProps={{ htmlInput: { "data-testid": "smtp-host" } }} />
              <TextField label={t("fields.port")} type="number" value={form.port} onChange={(e) => set("port", Number(e.target.value))} sx={{ width: { sm: 120 } }} {...fe("port")} />
              <TextField select label={t("fields.tls")} value={form.tls} onChange={(e) => set("tls", e.target.value as Form["tls"])} sx={{ minWidth: { sm: 170 } }} {...fe("tls")}>
                <MenuItem value="starttls">STARTTLS</MenuItem>
                <MenuItem value="tls">TLS (SMTPS)</MenuItem>
                <MenuItem value="none">{t("tlsNone")}</MenuItem>
              </TextField>
            </Stack>
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
              <TextField label={t("fields.user")} value={form.user} onChange={(e) => set("user", e.target.value)} fullWidth {...fe("user")} autoComplete="off" />
              <TextField label={t("fields.password")} type="password" value={hasUser ? password : ""} fullWidth {...fe("password")} autoComplete="new-password"
                disabled={!hasUser} required={hasUser} data-testid="smtp-password"
                onChange={(e) => { setPassword(e.target.value); setSaved(false); setFieldErr(null); }}
                placeholder={hasUser && data?.settings.hasPassword ? "************" : ""}
                helperText={!hasUser ? t("noLogin") : data?.settings.hasPassword ? t("passwordSet") : undefined} />
            </Stack>
            <TextField label={t("fields.from")} value={form.from} onChange={(e) => set("from", e.target.value)} {...fe("from")}
              placeholder="TeamGuess <noreply@example.com>" helperText={t("fromHint")} />
            {fieldErr && <Alert severity="error" data-testid="smtp-error">{fieldErr.msg}</Alert>}
            {saved && <Alert severity="success">{t("saved")}</Alert>}
            <Stack direction="row" spacing={1}>
              <Button variant="contained" onClick={submit} disabled={saveState.isLoading} data-testid="smtp-save">{tc("save")}</Button>
            </Stack>
            <Box sx={{ borderTop: 1, borderColor: "divider", pt: 2 }}>
              <Typography variant="subtitle2" sx={{ mb: 1 }}>{t("testTitle")}</Typography>
              <Stack direction={{ xs: "column", sm: "row" }} spacing={1}>
                <TextField size="small" type="email" label={t("testTo")} value={to} onChange={(e) => setTo(e.target.value)} fullWidth />
                <Button variant="outlined" onClick={runTest} disabled={testState.isLoading} sx={{ whiteSpace: "nowrap" }} data-testid="smtp-test"
                  startIcon={testState.isLoading ? <CircularProgress size={16} /> : undefined}>{t("testSend")}</Button>
              </Stack>
              <Typography variant="caption" color="text.secondary">{t("testHint")}</Typography>
              {testResult && <Alert severity={testResult.ok ? "success" : "error"} sx={{ mt: 1 }} data-testid="smtp-test-result">{testResult.text}</Alert>}
            </Box>
          </Stack>
        )}
      </CardContent>
    </Card>
  );
}
