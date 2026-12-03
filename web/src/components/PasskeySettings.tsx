"use client";
// Passkeys in the security settings: list, add (with a name), rename, delete – plus the one-time suggestion after a
// password login (PasskeyOffer). Hidden while impersonating and for platform admins visiting a tenant.
import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import {
  Alert, Box, Button, CircularProgress, DialogActions, DialogContent, DialogTitle, IconButton, Stack, TextField, Tooltip, Typography,
} from "@mui/material";
import KeyRoundedIcon from "@mui/icons-material/KeyRounded";
import EditRoundedIcon from "@mui/icons-material/EditRounded";
import DeleteOutlineRoundedIcon from "@mui/icons-material/DeleteOutlineRounded";
import CloseRoundedIcon from "@mui/icons-material/CloseRounded";
import { startRegistration } from "@simplewebauthn/browser";
import GuardedDialog from "@/components/GuardedDialog";
import { errorCode, useMeQuery } from "@/lib/api";
import { useMySecurityQuery } from "@/lib/manualApi";
import ReauthStep from "@/components/manual/ReauthStep";
import { useAppDispatch } from "@/lib/hooks";
import { pushToast } from "@/lib/store";
import { defaultPasskeyName as defaultName, isSilentWebAuthnError, passkeyErrorCode, usePasskeyOfferState, usePasskeysAvailable } from "@/lib/passkey";
import {
  type Passkey, useMyPasskeysQuery, usePasskeyDeleteMutation, usePasskeyRegisterFinishMutation, usePasskeyRegisterStartMutation,
  usePasskeyRenameMutation,
} from "@/lib/passkeyApi";

const MAX_NAME = 60;

function usePasskeyError() {
  const t = useTranslations("passkeys.errors");
  const te = useTranslations("errors");
  return (e: unknown) => {
    const c = passkeyErrorCode(e);
    return t.has(c) ? t(c) : te.has(c) ? te(c) : `${te("default")} (${c})`;
  };
}

export function PasskeySettings() {
  const t = useTranslations("passkeys");
  const tc = useTranslations("common");
  const locale = useLocale();
  const dispatch = useAppDispatch();
  const msg = usePasskeyError();
  const available = usePasskeysAvailable();
  const { data: me } = useMeQuery();
  const hidden = !me || !!me.impersonation || !!me.visitor;
  const { data } = useMyPasskeysQuery(undefined, { skip: hidden || !available });
  const [regStart] = usePasskeyRegisterStartMutation();
  const [regFinish] = usePasskeyRegisterFinishMutation();
  const [rename, renameState] = usePasskeyRenameMutation();
  const [remove, removeState] = usePasskeyDeleteMutation();
  const [adding, setAdding] = useState<string | null>(null); // name being entered, null = closed
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [editing, setEditing] = useState<{ id: string; name: string } | null>(null);
  const [deleting, setDeleting] = useState<Passkey | null>(null);
  // email-only session older than 10 minutes: confirm an email code before adding (403 reauth_required)
  const { data: sec } = useMySecurityQuery(undefined, { skip: hidden });
  const [reauth, setReauth] = useState(false);
  const [reauthed, setReauthed] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const ready = !hidden && available && !!data;
  // /settings?passkey=add#passkeys (from the suggestion): scroll here and open the add form right away – once
  useEffect(() => {
    if (!ready) return;
    const url = new URL(window.location.href);
    if (url.searchParams.get("passkey") !== "add") return;
    url.searchParams.delete("passkey");
    window.history.replaceState(window.history.state, "", url.pathname + url.search + url.hash);
    setErr(null);
    setAdding(defaultName());
    box.current?.scrollIntoView({ behavior: "smooth", block: "center" });
  }, [ready]);
  if (!ready) return null;
  const date = (s: string) => new Date(s).toLocaleDateString(locale, { year: "numeric", month: "short", day: "numeric" });

  const add = async (e: React.FormEvent) => {
    e.preventDefault();
    if (adding === null) return;
    setErr(null);
    setBusy(true);
    try {
      const opts = await regStart().unwrap();
      const response = await startRegistration({ optionsJSON: opts.publicKey });
      await regFinish({ name: adding.trim() || defaultName() || t("defaultName"), response }).unwrap();
      setAdding(null);
      dispatch(pushToast({ message: t("added"), severity: "success" }));
    } catch (x) {
      if (errorCode(x) === "reauth_required") { setReauthed(false); setReauth(true); }
      else if (!isSilentWebAuthnError(x)) setErr(msg(x));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Box id="passkeys" ref={box} sx={{ scrollMarginTop: 80 }} data-testid="passkey-settings">
      <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
        <KeyRoundedIcon fontSize="small" color="primary" />
        <Typography sx={{ fontWeight: 600, flex: 1 }}>{t("title")}</Typography>
      </Stack>
      <Typography variant="body2" color="text.secondary">{t("hint")}</Typography>
      {data.passkeys.length > 0 && (
        <Stack spacing={1} sx={{ mt: 1.5 }} data-testid="passkey-list">
          {data.passkeys.map((p) => (
            <Stack key={p.id} direction="row" spacing={1} data-testid="passkey-row"
              sx={{ alignItems: "center", p: 1, pl: 1.5, borderRadius: 1, bgcolor: "action.hover" }}>
              <Box sx={{ flex: 1, minWidth: 0 }}>
                <Typography sx={{ fontWeight: 600, overflowWrap: "anywhere" }}>{p.name || t("defaultName")}</Typography>
                <Typography variant="caption" color="text.secondary">
                  {t("created", { date: date(p.createdAt) })}{" · "}{p.lastUsedAt ? t("lastUsed", { date: date(p.lastUsedAt) }) : t("neverUsed")}
                </Typography>
              </Box>
              <Tooltip title={t("rename")}>
                <IconButton size="small" aria-label={t("rename")} onClick={() => setEditing({ id: p.id, name: p.name })} data-testid="passkey-rename">
                  <EditRoundedIcon fontSize="small" />
                </IconButton>
              </Tooltip>
              <Tooltip title={t("delete")}>
                <IconButton size="small" aria-label={t("delete")} onClick={() => setDeleting(p)} data-testid="passkey-delete">
                  <DeleteOutlineRoundedIcon fontSize="small" />
                </IconButton>
              </Tooltip>
            </Stack>
          ))}
        </Stack>
      )}
      {reauth ? (
        <Stack sx={{ mt: 1.5 }}>
          <ReauthStep email={me!.user.email} onCancel={() => { setReauth(false); setAdding(null); }}
            onDone={() => { setReauth(false); setReauthed(true); setAdding((a) => a ?? defaultName()); }} />
        </Stack>
      ) : adding === null ? (
        <Button variant="outlined" sx={{ mt: 1.5 }} startIcon={<KeyRoundedIcon />} data-testid="passkey-add" onClick={() => {
          setErr(null);
          setAdding(defaultName());
          if (sec?.reauthRequired && !reauthed) setReauth(true);
        }}>{t("add")}</Button>
      ) : (
        <Stack component="form" spacing={1.5} sx={{ mt: 1.5 }} onSubmit={add}>
          <TextField label={t("name")} value={adding} onChange={(e) => setAdding(e.target.value.slice(0, MAX_NAME))} autoFocus
            helperText={t("nameHint")} slotProps={{ htmlInput: { maxLength: MAX_NAME, "data-testid": "passkey-name" } }} />
          {err && <Alert severity="error" data-testid="passkey-error">{err}</Alert>}
          <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end" }}>
            <Button onClick={() => { setAdding(null); setErr(null); }}>{tc("cancel")}</Button>
            <Button type="submit" variant="contained" disabled={busy} data-testid="passkey-create"
              startIcon={busy ? <CircularProgress size={16} color="inherit" /> : <KeyRoundedIcon />}>{t("create")}</Button>
          </Stack>
        </Stack>
      )}

      <GuardedDialog open={!!editing} onClose={() => setEditing(null)} fullWidth maxWidth="xs">
        <Box component="form" onSubmit={async (e: React.FormEvent) => {
          e.preventDefault();
          if (!editing) return;
          try {
            await rename({ id: editing.id, name: editing.name.trim() || t("defaultName") }).unwrap();
            setEditing(null);
          } catch (x) { dispatch(pushToast({ message: msg(x), severity: "error" })); }
        }}>
          <DialogTitle>{t("rename")}</DialogTitle>
          <DialogContent>
            <TextField label={t("name")} value={editing?.name ?? ""} fullWidth autoFocus sx={{ mt: 1 }}
              onChange={(e) => setEditing((x) => (x ? { ...x, name: e.target.value.slice(0, MAX_NAME) } : x))}
              slotProps={{ htmlInput: { maxLength: MAX_NAME, "data-testid": "passkey-rename-input" } }} />
          </DialogContent>
          <DialogActions>
            <Button onClick={() => setEditing(null)}>{tc("cancel")}</Button>
            <Button type="submit" variant="contained" disabled={renameState.isLoading} data-testid="passkey-rename-save">{tc("save")}</Button>
          </DialogActions>
        </Box>
      </GuardedDialog>

      <GuardedDialog open={!!deleting} onClose={() => setDeleting(null)} fullWidth maxWidth="xs">
        <DialogTitle>{t("deleteTitle")}</DialogTitle>
        <DialogContent><Typography>{t("deleteText", { name: deleting?.name || t("defaultName") })}</Typography></DialogContent>
        <DialogActions>
          <Button onClick={() => setDeleting(null)}>{tc("cancel")}</Button>
          <Button color="error" variant="contained" disabled={removeState.isLoading} data-testid="passkey-delete-confirm" onClick={async () => {
            if (!deleting) return;
            try {
              await remove(deleting.id).unwrap();
              setDeleting(null);
              dispatch(pushToast({ message: t("deleted"), severity: "success" }));
            } catch (x) { dispatch(pushToast({ message: msg(x), severity: "error" })); }
          }}>{t("delete")}</Button>
        </DialogActions>
      </GuardedDialog>
    </Box>
  );
}

/** One-time suggestion after a password login (this session) while the account has no passkey yet – dismissible. */
export function PasskeyOffer() {
  const t = useTranslations("passkeys");
  const available = usePasskeysAvailable();
  const { data: me } = useMeQuery();
  const { show, dismiss } = usePasskeyOfferState();
  const skip = !show || !available || !me || !!me.impersonation || !!me.visitor;
  const { data } = useMyPasskeysQuery(undefined, { skip });
  if (skip || !data || data.passkeys.length > 0) return null;
  return (
    <Alert severity="info" icon={<KeyRoundedIcon />} data-testid="passkey-offer"
      action={<>
        <Button color="inherit" size="small" component={Link} href="/settings?passkey=add#passkeys" onClick={dismiss}
          data-testid="passkey-offer-action">{t("offerAction")}</Button>
        <IconButton size="small" color="inherit" aria-label="close" onClick={dismiss} data-testid="passkey-offer-dismiss">
          <CloseRoundedIcon fontSize="small" />
        </IconButton>
      </>}>
      {t("offer")}
    </Alert>
  );
}
